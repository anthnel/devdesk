package gitview

import (
	"context"
	"errors"
	"log"
	"regexp"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// The field of a commit (GG-32): `N` at the Changes level reads the identity and the signing once, in ONE numbered Cmd
// (never in Update, never when the view opens), and opens a field of one line over the whole body. It IS the
// confirmation (GitFormConfirms): there is no button, enter commits and esc closes. What commit.go does with the message
// is the write.

// noteCheckingIdentity is what the footer says while the press waits for git's answer about the identity.
const noteCheckingIdentity = "Checking the git identity..."

// maxCommitInput bounds what the field takes: far over the thousand characters a message may have, so that a longer
// paste is said as too long and not silently cut.
const maxCommitInput = 4096

// commitFormSeq numbers the fields and commitReadSeq the reads a press waits for, both of the whole process and moved
// only in Update: the router builds the view again on a context switch, and a counter of the model would restart at 0,
// so an answer of an older press could be taken for the new one's.
var (
	commitFormSeq atomic.Int64
	commitReadSeq atomic.Int64
)

// commitForm is the open field.
type commitForm struct {
	id    int
	input components.WrappedInput
	// wrap is the width of the fold of the input, which it cannot change: a new window width makes a new input.
	wrap int
	// cfg is what the press read of the identity: the field shows who the commit is by.
	cfg gitread.CommitConfig
	// hooks is what the press read of the hooks a commit would start, frozen with the field: the field names them and the
	// fingerprint (hooks.Print) is compared again in the Cmd, right before git (GG-33a).
	hooks      gitread.CommitHooks
	validation components.Validation
}

// commitRead is the read a press of N waits for, nil when none runs.
type commitRead struct {
	seq int
	gen int
}

// commitReadMsg is git's answer about the identity and the signing, with the numbers of the press and of the generation
// of reads it answers.
type commitReadMsg struct {
	seq  int
	gen  int
	repo string
	cfg  gitread.CommitConfig
	// hooks is what the same press read of the hooks.
	hooks gitread.CommitHooks
	err   error
}

func (commitReadMsg) gitviewAnswer() {}

// readCommitConfig asks the identity and the signing; a reader without the read cannot say, which is a refusal.
func (r reader) readCommitConfig(ctx context.Context, repo string) (gitread.CommitConfig, error) {
	if r.commitConfig == nil {
		return gitread.CommitConfig{}, errNoReader
	}
	return r.commitConfig(ctx, repo)
}

// readCommitHooks asks which hooks a commit would start; a reader without the read cannot say.
func (r reader) readCommitHooks(ctx context.Context, repo string) (gitread.CommitHooks, error) {
	if r.commitHooks == nil {
		return gitread.CommitHooks{}, errNoReader
	}
	return r.commitHooks(ctx, repo)
}

// readCommitConfigCmd is the Cmd of the press: the identity and the hooks, each read once, copies in, one message out
// (Rule 110).
func readCommitConfigCmd(ctx context.Context, seq, gen int, repo string, r reader) tea.Cmd {
	return func() tea.Msg {
		msg := commitReadMsg{seq: seq, gen: gen, repo: repo}
		if msg.cfg, msg.err = r.readCommitConfig(ctx, repo); msg.err != nil {
			return msg
		}
		msg.hooks, msg.err = r.readCommitHooks(ctx, repo)
		return msg
	}
}

// handleNewCommit is N at the Changes level. It reads nothing in Update: what is refused is said from what the view
// displays, and what can be asked is ONE Cmd whose answer opens the field.
func (m Model) handleNewCommit() (tea.Model, tea.Cmd) {
	if r, refused := m.commitRefusal(); refused {
		return m, r.Post(&m.footer)
	}
	if m.numberedReadRunning() {
		return m, nil
	}
	if r, held := m.heldElsewhere(); held {
		return m, r.Post(&m.footer)
	}
	if m.reading() || m.repoFail != nil || !m.haveHead || !m.haveState {
		return m, reasonStateUnread.Post(&m.footer)
	}
	// what the last commit said of its hooks is about that commit: the next one starts without it
	m.hookEffects, m.hookSaying = nil, false
	m.commitPre = &commitRead{seq: int(commitReadSeq.Add(1)), gen: m.gen}
	return m, readCommitConfigCmd(m.ctx, m.commitPre.seq, m.gen, m.repo, m.reads)
}

// dropCommitRead ends the wait for the identity: an answer that arrives later is dropped.
func (m *Model) dropCommitRead() { m.commitPre = nil }

// handleCommitRead takes the answer of the press: the one of the read that waits, in the generation on screen, or it is
// dropped. What it learned is kept until the next full read of the repository (the identity and the signing of a
// repository do not change under the user's eyes), so a refusal greys the key with its sentence; else the field opens.
func (m Model) handleCommitRead(msg commitReadMsg) (tea.Model, tea.Cmd) {
	if m.commitPre == nil || msg.seq != m.commitPre.seq || !m.current(msg.gen) || msg.repo != m.repo {
		return m, nil
	}
	m.commitPre = nil
	if errors.Is(msg.err, context.Canceled) {
		return m, nil
	}
	if msg.err != nil {
		log.Printf("ERROR [ui/gitgraph] commit: the identity could not be read: %s", gitgraph.Drawable(logText(msg.err)))
		return m, gitgraph.ReasonCheckFailed.Post(&m.footer)
	}
	cfg := msg.cfg
	m.commitKnown = &cfg
	if r, refused := m.commitRefusal(); refused {
		return m, r.Post(&m.footer)
	}
	// a repository whose hooks cannot be ruled out would run some that the field cannot name (GG-33a, Q2 b)
	if msg.hooks.Unknown {
		return m, gitgraph.ReasonCommitHooksUnknown.Post(&m.footer)
	}
	if m.level != keymap.GitChanges {
		return m, nil
	}
	return m.openCommitForm(cfg, msg.hooks)
}

// commitWrapWidth is the width the message folds at: the window less the margins, at most 80 characters (Rule 133).
func commitWrapWidth(width int) int { return min(max(width-6, 20), 80) }

// newCommitInput makes the field for a window of this width.
func newCommitInput(width int) (components.WrappedInput, int) {
	wrap := commitWrapWidth(width)
	in := components.NewWrappedInput(wrap, maxCommitInput, "commit message")
	in.SetDisplayWidth(width)
	return in, wrap
}

// openCommitForm opens the field with the draft a closed or refused one left.
func (m Model) openCommitForm(cfg gitread.CommitConfig, hooks gitread.CommitHooks) (tea.Model, tea.Cmd) {
	in, wrap := newCommitInput(m.width)
	in.SetValue(m.commitDraft)
	f := &commitForm{id: int(commitFormSeq.Add(1)), input: in, wrap: wrap, cfg: cfg, hooks: hooks}
	m.commitForm = f
	m.footer.Clear()
	return m, f.input.Focus()
}

// closeCommitForm drops the field.
func (m *Model) closeCommitForm() { m.commitForm = nil }

// closeCommit drops everything of a commit that is open or waited for: the field, the question and the read.
func (m *Model) closeCommit() {
	m.closeCommitForm()
	m.closeCommitAsk()
	m.dropCommitRead()
}

// fitCommitForm gives the field the width the window has (called from resize: the input is state). The fold of an input is
// fixed when it is made, so a window of another width makes the field again with the text it holds.
func (m *Model) fitCommitForm() {
	f := m.commitForm
	if f == nil {
		return
	}
	if want := commitWrapWidth(m.width); want != f.wrap {
		in, wrap := newCommitInput(m.width)
		in.SetValue(f.input.Value())
		in.SetInvalid(f.validation.Invalid("message"))
		in.Focus()
		f.input, f.wrap = in, wrap
		return
	}
	f.input.SetDisplayWidth(m.width)
}

// messageErrors are the problems of the message, in the words of the underlined field (Rule 140). A field that is full
// has cut what was pasted past its limit (maxCommitInput), so the count of the cleaned text would be the field's and not
// the user's: the message is refused with a sentence that says so and gives no count of what was pasted.
func messageErrors(raw, clean string) []components.FieldError {
	if utf8.RuneCountInString(raw) >= maxCommitInput {
		return []components.FieldError{{Key: "message", Text: gitgraph.CommitMessageCut(maxCommitInput)}}
	}
	if s, bad := gitgraph.CommitMessageProblem(clean); bad {
		return []components.FieldError{{Key: "message", Text: s}}
	}
	return nil
}

// syncCommitMarks judges the field again after a change, once a submit was refused (Validation says nothing before), and
// restyles it (Update only: the style is state). A sentence about the field takes the footer, where a message of an
// earlier press would hide it.
func (m *Model) syncCommitMarks() {
	f := m.commitForm
	raw := f.input.Value()
	f.validation.Revalidate(messageErrors(raw, gitgraph.CleanCommitMessage(raw)))
	f.input.SetInvalid(f.validation.Invalid("message"))
	if f.validation.Status().Text != "" {
		m.footer.Clear()
	}
}

// updateCommitForm routes a key to the open field: enter commits, esc closes it and keeps the text, and everything else is
// text, so a letter, ?, : and q are characters and no key of the table acts (Rule 135: tab goes nowhere).
func (m Model) updateCommitForm(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.commitDraft = m.commitForm.input.Value()
		m.closeCommitForm()
		return m, nil
	case "tab", "shift+tab":
		return m, nil
	case "enter":
		return m.submitCommit()
	}
	return m.editCommitMessage(msg)
}

// pasteBreak is a run of line breaks and tabs with the white space around it: one break of a paste, whatever it is made
// of ("\r\n" is one, not two), which becomes a single space.
var pasteBreak = regexp.MustCompile(`[ \t\f\r\n\x{0085}\x{2028}\x{2029}]*[\t\r\n\x{0085}\x{2028}\x{2029}][ \t\f\r\n\x{0085}\x{2028}\x{2029}]*`)

// handleCommitPaste is a paste (Rule 111): text for the field, and no key. A line break, a tab and the other separators
// of lines, with the blanks around them, become one space before the input sees them, so the field never holds more than
// one line and the folded text is the one the commit will say.
func (m Model) handleCommitPaste(msg tea.PasteMsg) (tea.Model, tea.Cmd) {
	msg.Content = pasteBreak.ReplaceAllString(msg.Content, " ")
	return m.editCommitMessage(msg)
}

// editCommitMessage hands a key or a paste to the input and judges the field again.
func (m Model) editCommitMessage(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.commitForm.input, cmd = m.commitForm.input.Update(msg)
	m.syncCommitMarks()
	return m, cmd
}

// submitCommit is enter: the message is cleaned, judged, and the write starts (a detached HEAD asks first). A message
// that is empty or too long underlines the field, says why in the footer, and starts nothing.
func (m Model) submitCommit() (tea.Model, tea.Cmd) {
	f := m.commitForm
	raw := f.input.Value()
	clean := gitgraph.CleanCommitMessage(raw)
	ok := f.validation.Submit(messageErrors(raw, clean))
	f.input.SetInvalid(f.validation.Invalid("message"))
	if !ok {
		m.footer.Clear()
		return m, nil
	}
	t := m.commitTargetNow(clean)
	t.hooks = f.hooks
	if t.place.Detached {
		return m.openCommitQuestion(t, raw)
	}
	return m.startCommit(t)
}

// ── What the field shows ────────────────────────────────────────────────────────────────────────────────────

// commitFormStatus is the derived line of the footer while the field is open: the sentence about the field, or the hint
// on the width of the subject, which refuses nothing.
func (m Model) commitFormStatus() components.Status {
	f := m.commitForm
	if s := f.validation.Status(); s.Text != "" {
		return s
	}
	if hint, ok := gitgraph.SubjectHint(gitgraph.CleanCommitMessage(f.input.Value())); ok {
		return components.Status{Text: hint, Level: components.LevelInfo}
	}
	return components.Status{}
}

// renderCommitForm draws the field on the whole body, every line painted (Rules 115, 131): the title, who the commit is
// by, the field, and what stays as it is.
func (m Model) renderCommitForm() string {
	f := m.commitForm
	w := m.width
	paint := func(s string) string { return theme.PadWithBg(s, w) }
	place := m.commitPlace()
	lines := []string{
		theme.EmptyLineBg(w),
		paint(theme.Bg("  " + gitgraph.CommitTitle(place))),
		theme.EmptyLineBg(w),
	}
	author := gitgraph.IdentityLine(f.cfg.AuthorName, f.cfg.AuthorEmail)
	lines = append(lines, paint(theme.Bg("  Author "+theme.IconChevronRight+" "+author)))
	if committer := gitgraph.IdentityLine(f.cfg.CommitterName, f.cfg.CommitterEmail); committer != author {
		lines = append(lines, paint(theme.Bg("  Committer "+theme.IconChevronRight+" "+committer)))
	}
	// the hooks the commit will run, named before it starts (GG-33a): the field stays the confirmation
	for _, line := range gitgraph.HooksLine(f.hooks) {
		lines = append(lines, paint(theme.Bg("  "+line)))
	}
	// the signature the commit will carry, said as the hooks are: the one thing to do before enter is to unlock the agent (GG-34, Q9)
	if f.cfg.Signs {
		lines = append(lines, paint(theme.Bg("  "+gitgraph.SignedWith(f.cfg.Format))))
	}
	lines = append(lines,
		theme.EmptyLineBg(w),
		paint(fieldPrefix("Message "+theme.IconChevronRight, true)),
		f.input.View(),
	)
	if note, ok := gitgraph.NotStagedNote(place.Unstaged, place.More); ok {
		lines = append(lines, theme.EmptyLineBg(w), paint(theme.Bg("  "+note)))
	}
	for len(lines) < m.height {
		lines = append(lines, theme.EmptyLineBg(w))
	}
	return strings.Join(lines[:max(min(len(lines), m.height), 1)], "\n")
}

// commitFormShortcuts is the header while the field is open: the two keys that act, and nothing of the table (every
// other key is text). There is no ←→: there is no button to choose.
func (m Model) commitFormShortcuts() shortcut.Shortcuts {
	return shortcut.Shortcuts{
		{Key: "enter", Description: commitLabel},
		{Key: "esc", Description: "Cancel"},
	}
}
