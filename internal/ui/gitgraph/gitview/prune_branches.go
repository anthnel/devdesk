package gitview

import (
	"context"
	"errors"
	"log"
	"strconv"
	"strings"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// `P` on the Branches level (GG-29b): delete, in one go, the local branches HEAD already holds that are safe to lose.
//
// The prune builds no command of its own. Every branch of the frozen list is deleted by deleteOne, the function of the
// deletion of ONE branch of D (delete_branch.go), once, with the judge of the prune (gitgraph.JudgePrune), so each
// branch is read again right before its own deletion and goes only if it is still merged, still the commit the user
// was shown, still not another work tree's, and has been pushed. Nothing here spells a command, an option or a
// reference namespace (TestThePruneNeverForces, TestThePruneBuildsNoCommandOfItsOwn).
//
//   - the key is lit on the Branches level whatever the row (it acts on the repository, not on a row) and greyed with
//     its reason otherwise: ONE availability for the header, the key and the check startWrite makes (Rule 130);
//   - pressing it starts ONE numbered Cmd that lists the merged branches (gitread.ReadMergedBranches, two processes);
//     its answer is judged in Update from what the view already holds (the references of the remotes tell which
//     branches are defaults, prune_defaults.go): nothing to prune is said in the footer, else a confirmation lists what
//     goes and what is kept, with Cancel focused;
//   - the pick is ONE write for the whole lot, which cannot be stopped once started, and its bilan is one sentence.

// pruneGeneration numbers the confirmations of the whole process and pruneReadSeq the reads that precede them: both are
// moved only in Update, and are the package's and not the model's, for the reason opGen is.
var pruneGeneration, pruneReadSeq atomic.Int64

// pruneLabel is the button that deletes.
const pruneLabel = "Delete"

// notePruneChecking is what the footer says while the read of the merged branches runs.
const notePruneChecking = "Looking for merged branches..."

// notePruneUninterruptible is what esc says while the lot runs: a reference update killed half way has nothing to
// gain, and a lot that stopped in the middle would be a list nobody was shown.
const notePruneUninterruptible = "Pruning branches can't be interrupted once started"

// pruneExplanation says what the lot does and where to find what it deleted; pruneExplanationShort is the same on one
// line for a terminal that has no room for the long one.
const (
	pruneExplanation      = "Each one is deleted only if it is still merged and has not moved; never forced. Their tips are written to the log."
	pruneExplanationShort = "Never forced. Tips are written to the log."
)

// What the confirmation shows: at most pruneMaxNames names, each cut at pruneNameCells, in a text pruneModalCells wide
// (so that it fits 80 columns with its border and padding).
const (
	pruneMaxNames   = 20
	pruneNameCells  = 40
	pruneModalCells = 68
)

// pruneTarget is what a prune is for, frozen when the answer of the read is judged: the branches in name order, each with
// the commit it was on and the picture of HEAD and the status the view displayed, and the counts the confirmation says.
type pruneTarget struct {
	gen      int
	branches []deleteTarget
	// notPushed, protected and over are what the selection kept, gone how many of the branches have lost their upstream.
	notPushed, protected, over, gone int
	// unread says the read of the merged branches was cut: more exist than it listed (a lower bound for over).
	unread bool
	// noHead are the remotes that do not say where their HEAD points: the conventional names are kept for them.
	noHead []string
}

// pruneConfirm is the open confirmation.
type pruneConfirm struct {
	target pruneTarget
	modal  *components.ChoiceModal
}

// pruneRead is the read a press of P waits for.
type pruneRead struct {
	seq, gen int
	head     Basis
	cancel   context.CancelFunc
}

// pruneReadMsg is the answer of that read.
type pruneReadMsg struct {
	seq, gen int
	repo     string
	merged   gitread.MergedBranches
	err      error
}

// prunePickedMsg and pruneCancelledMsg are the answers of the confirmation, with the number of its opening.
type prunePickedMsg struct {
	gen   int
	label string
}

type pruneCancelledMsg struct{ gen int }

func (pruneReadMsg) gitviewAnswer()      {}
func (prunePickedMsg) gitviewAnswer()    {}
func (pruneCancelledMsg) gitviewAnswer() {}

// pruneRefusal is the reason a prune cannot start, from what the view displays and without a process: the one
// computation the header, the key and the check of startWrite read. Not knowing the references yet is not knowing the
// default branches cannot be read.
func (m Model) pruneRefusal() (gitgraph.Refusal, bool) {
	for _, g := range keymap.GitGreys() {
		if g.Key == keymap.Prune && g.Level == m.level {
			if r, ok := gitgraph.CellRefusal(g); ok {
				return r, true
			}
		}
	}
	switch {
	case m.detached():
		return gitgraph.ReasonHeadDetached, true
	case m.unborn():
		return gitgraph.ReasonNoCommit, true
	case m.haveState && m.facts.State.Operation != gitlock.OpNone:
		return gitgraph.OperationInProgress(m.facts.State.Operation), true
	}
	if a, ok := m.writesRefusal(); ok {
		return gitgraph.Refusal{Level: components.LevelWarning, Text: a.Reason}, true
	}
	if _, _, known := m.pruneDefaults(); m.refsRead && !known {
		return gitgraph.ReasonBranchPruneDefaultUnknown, true
	}
	return gitgraph.Refusal{}, false
}

// pruneAvailability is P.
func (m Model) pruneAvailability() shortcut.Availability {
	if r, refused := m.pruneRefusal(); refused {
		return r.Availability()
	}
	return shortcut.Availability{}
}

// handlePrune is P. It reads nothing itself (Rule 110).
func (m Model) handlePrune(a shortcut.Availability) (tea.Model, tea.Cmd) {
	if m.numberedReadRunning() {
		// a read a key started is still running: one at a time, and the footer says what it does
		return m, nil
	}
	if !a.Enabled() {
		return m.refuse(a)
	}
	basis, ok := m.basis()
	if !ok || !m.refsRead || m.reading() || m.repoFail != nil {
		return m, reasonStateUnread.Post(&m.footer)
	}
	if r, held := m.heldElsewhere(); held {
		return m, r.Post(&m.footer)
	}
	return m.startPruneRead(basis)
}

// startPruneRead starts the one read the prune waits for.
func (m Model) startPruneRead(head Basis) (tea.Model, tea.Cmd) {
	base := m.ctx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithCancel(base)
	seq := int(pruneReadSeq.Add(1))
	m.prunePre = &pruneRead{seq: seq, gen: m.gen, head: head, cancel: cancel}
	reads, repo, gen := m.reads, m.repo, m.gen
	return m, func() tea.Msg {
		merged, err := readMergedBranches(ctx, reads, repo, head.Head)
		return pruneReadMsg{seq: seq, gen: gen, repo: repo, merged: merged, err: err}
	}
}

// readMergedBranches is what the Cmd reads; a view with no such read is a check that failed, never a repository with
// nothing to prune.
func readMergedBranches(ctx context.Context, reads reader, repo, head string) (gitread.MergedBranches, error) {
	if reads.mergedBranches == nil {
		return gitread.MergedBranches{}, errors.New("no read of the merged branches")
	}
	return reads.mergedBranches(ctx, repo, head)
}

// dropPruneRead ends the read of a prune that runs, if any: its answer, when it comes, is not waited for.
func (m *Model) dropPruneRead() {
	if m.prunePre != nil {
		m.prunePre.cancel()
		m.prunePre = nil
	}
}

// closePrune closes the confirmation of a prune and ends its read.
func (m *Model) closePrune() {
	m.pruneConfirm = nil
	m.dropPruneRead()
}

// pruneBranchesOf is the branches the read gave, as the selection reads them.
func pruneBranchesOf(refs []gitread.Ref) []gitgraph.PruneBranch {
	out := make([]gitgraph.PruneBranch, 0, len(refs))
	for _, r := range refs {
		out = append(out, gitgraph.PruneBranch{
			Name: r.Name, Tip: r.Commit, Upstream: r.Upstream, UpstreamFull: r.UpstreamFull, UpstreamRemote: r.UpstreamRemote,
			Worktree: r.Worktree, Current: r.Current, Gone: r.Track.Gone, Ahead: r.Track.Ahead,
		})
	}
	return out
}

// handlePruneRead takes the answer of the read: nothing to prune, a refusal, or the confirmation. An answer of another
// read, another generation or another repository does nothing. The selection is made here, in Update, from the
// references the view holds: it costs no process.
func (m Model) handlePruneRead(msg pruneReadMsg) (tea.Model, tea.Cmd) {
	r := m.prunePre
	if r == nil || r.seq != msg.seq || r.gen != msg.gen || msg.gen != m.gen || msg.repo != m.repo {
		return m, nil
	}
	m.dropPruneRead()
	switch {
	case errors.Is(msg.err, context.Canceled):
		return m, nil
	case msg.err != nil:
		log.Printf("ERROR [ui/gitgraph] prune: the merged branches could not be read: %s", gitgraph.Drawable(logText(msg.err)))
		return m, gitgraph.ReasonCheckFailed.Post(&m.footer)
	}
	defaults, upstreams, known := m.pruneDefaults()
	if !known {
		return m, gitgraph.ReasonBranchPruneDefaultUnknown.Post(&m.footer)
	}
	noHead := m.remotesWithoutHead()
	sel := gitgraph.SelectPrunable(gitgraph.PruneFacts{
		Merged: pruneBranchesOf(msg.merged.Branches), Into: intoOf(r.head), Defaults: defaults, DefaultUpstreams: upstreams,
		ProtectConventional: len(noHead) > 0,
	})
	if len(sel.Prunable) == 0 {
		return m, gitgraph.BranchPruneNothingKept(sel.NotPushed).Post(&m.footer)
	}
	t := pruneTarget{gen: int(pruneGeneration.Add(1)), notPushed: sel.NotPushed, protected: sel.Protected, over: sel.Over,
		unread: msg.merged.Truncated, noHead: noHead}
	for _, b := range sel.Prunable {
		t.branches = append(t.branches, deleteTarget{branch: b.Name, tip: b.Tip, head: r.head})
		if b.Gone {
			t.gone++
		}
	}
	m.pruneConfirm = &pruneConfirm{target: t, modal: newPruneModal(t, m.width, m.height)}
	return m, nil
}

// pruneFacts are the lines of facts the confirmation says besides the explanation, in the order they are shown, which
// is also the order they give way in, from the last: what was kept because it was never pushed, what has lost its
// upstream, what is protected, and what is left for another P.
func pruneFacts(t pruneTarget) []string {
	var out []string
	if kept := gitgraph.PruneKept(t.notPushed); kept != "" {
		out = append(out, kept)
	}
	if t.gone > 0 {
		out = append(out, strconv.Itoa(t.gone)+" with their upstream gone")
	}
	if t.protected > 0 {
		out = append(out, strconv.Itoa(t.protected)+" kept (current, default or checked out elsewhere)")
	}
	switch {
	case t.over > 0 && t.unread:
		out = append(out, "and at least "+strconv.Itoa(t.over)+" more merged branches are left for another P")
	case t.over > 0:
		out = append(out, "and "+strconv.Itoa(t.over)+" more merged branches are left for another P")
	case t.unread:
		out = append(out, "and more merged branches were not read: they are left for another P")
	}
	return out
}

// noHeadFact says the conventional names are kept as well, for the remotes that do not say where their HEAD points: the
// first fact to survive a short terminal after the explanation, since it says why a name is not in the list.
func noHeadFact(remotes []string) string {
	const kept = "develop, dev, trunk, release/* kept too"
	switch len(remotes) {
	case 0:
		return ""
	case 1:
		return cut(components.Printable(remotes[0]), 15) + " has no HEAD: " + kept
	}
	return strconv.Itoa(len(remotes)) + " remotes have no HEAD: " + kept
}

// pruneLayout is what the confirmation shows. The richest layout that fits is the one drawn; the order of what is given
// up is: the blank lines between paragraphs, the lines of facts from the last one, the names down to one line with the
// count of the others, the line about the remotes with no HEAD, the long explanation for the short one. The title, a line
// of names and the explanation are what stays.
type pruneLayout struct {
	// names is how many names are listed in a paragraph of their own, none when oneLine.
	names   int
	oneLine bool
	blanks  bool
	noHead  bool
	facts   int
	// explain is 0 for none, 1 for the short sentence and 2 for the long one.
	explain int
}

// pruneContent is what the layouts are made of.
type pruneContent struct {
	names  []string
	total  int
	noHead string
	facts  []string
	width  int
}

// namesLine is the first names on one line, then `+N more` for the others on the same line.
func (c pruneContent) namesLine() string {
	suffix := func(shown int) string {
		if more := c.total - shown; more > 0 {
			return " +" + strconv.Itoa(more) + " more"
		}
		return ""
	}
	line := c.names[0]
	shown := 1
	for ; shown < len(c.names); shown++ {
		if next := line + "  " + c.names[shown]; ansi.StringWidth(next+suffix(shown+1)) <= c.width {
			line = next
			continue
		}
		break
	}
	return line + suffix(shown)
}

// message is the text of a layout: the names, the lines of facts (the remotes with no HEAD first) and the explanation,
// each paragraph wrapped to the width and separated by a blank line only when the layout has room for them.
func (c pruneContent) message(l pruneLayout) string {
	var parts []string
	switch {
	case l.oneLine && len(c.names) > 0:
		parts = append(parts, c.namesLine())
	case l.names > 0:
		block := ansi.Wrap(strings.Join(c.names[:l.names], "  "), c.width, "")
		if more := c.total - l.names; more > 0 {
			block += "\nand " + strconv.Itoa(more) + " more"
		}
		parts = append(parts, block)
	}
	var lines []string
	if l.noHead && c.noHead != "" {
		lines = append(lines, ansi.Wrap(c.noHead, c.width, ""))
	}
	for _, f := range c.facts[:l.facts] {
		lines = append(lines, ansi.Wrap(f, c.width, ""))
	}
	if len(lines) > 0 {
		parts = append(parts, strings.Join(lines, "\n"))
	}
	switch l.explain {
	case 1:
		parts = append(parts, pruneExplanationShort)
	case 2:
		parts = append(parts, ansi.Wrap(pruneExplanation, c.width, ""))
	}
	sep := "\n"
	if l.blanks {
		sep = "\n\n"
	}
	return strings.Join(parts, sep)
}

// layouts are the layouts to try, the richest first.
func (c pruneContent) layouts() []pruneLayout {
	n := len(c.names)
	out := []pruneLayout{{names: n, blanks: true, noHead: true, facts: len(c.facts), explain: 2}}
	for k := len(c.facts); k >= 0; k-- {
		out = append(out, pruneLayout{names: n, noHead: true, facts: k, explain: 2})
	}
	return append(out,
		pruneLayout{oneLine: true, noHead: true, explain: 2},
		pruneLayout{oneLine: true, explain: 2},
		pruneLayout{oneLine: true, explain: 1},
		pruneLayout{oneLine: true},
		pruneLayout{},
	)
}

// newPruneModal is the confirmation: what goes in the title and the first names, what is kept and why, the explanation,
// then Delete and Cancel, Cancel having the focus. It fits the viewport it is given, so the title and the buttons are
// always on screen. The richest layout that fits is drawn in the frame of every other modal; when even a line of names
// with the explanation does not fit that, the frame gives up its blank lines (ChoiceModal.Compact) and the richest layout
// that fits is drawn in it, down to a line of names with the count of the others and the sentence that says nothing is
// forced and where the tips are written.
func newPruneModal(t pruneTarget, width, height int) *components.ChoiceModal {
	count := len(t.branches)
	title := "Prune " + strconv.Itoa(count) + " merged " + gitgraph.BranchNoun(count) + "?"
	c := pruneContent{total: count, noHead: noHeadFact(t.noHead), facts: pruneFacts(t), width: pruneModalCells}
	if width > 0 {
		c.width = min(c.width, max(width-10, 20))
	}
	for _, b := range t.branches[:min(count, pruneMaxNames)] {
		c.names = append(c.names, cut(components.Printable(b.branch), pruneNameCells))
	}
	build := func(l pruneLayout, compact bool) *components.ChoiceModal {
		modal := components.NewChoiceModal(title, c.message(l), pruneLabel)
		if compact {
			modal.Compact()
		}
		return modal
	}
	fits := func(m *components.ChoiceModal) bool { return height <= 0 || lipgloss.Height(m.View()) <= height }
	layouts := c.layouts()
	// the layouts that keep the long explanation are tried in the ordinary frame first, then every one in the compact frame
	for _, l := range layouts {
		if l.explain < 2 {
			break
		}
		if modal := build(l, false); fits(modal) {
			return modal
		}
	}
	for _, l := range layouts {
		if modal := build(l, true); fits(modal) {
			return modal
		}
	}
	return build(pruneLayout{}, true)
}

// refitPruneModal builds the confirmation again for a new size, keeping the focus.
func (m *Model) refitPruneModal() {
	if m.pruneConfirm == nil {
		return
	}
	focus := m.pruneConfirm.modal.Focus()
	m.pruneConfirm.modal = newPruneModal(m.pruneConfirm.target, m.width, m.height)
	m.pruneConfirm.modal.SetFocus(focus)
}

// updatePruneModal hands a key to the confirmation and tags its answer with the number of its opening.
func (m Model) updatePruneModal(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.pruneConfirm.modal, cmd = m.pruneConfirm.modal.Update(msg)
	gen := m.pruneConfirm.target.gen
	if cmd == nil {
		return m, nil
	}
	return m, func() tea.Msg {
		switch answer := cmd().(type) {
		case components.ChoiceModalPickedMsg:
			return prunePickedMsg{gen: gen, label: answer.Label}
		case components.ChoiceModalCancelledMsg:
			return pruneCancelledMsg{gen: gen}
		default:
			return answer
		}
	}
}

// handlePruneCancelled closes the confirmation of that opening and does nothing else.
func (m Model) handlePruneCancelled(msg pruneCancelledMsg) (tea.Model, tea.Cmd) {
	if m.pruneConfirm == nil || m.pruneConfirm.target.gen != msg.gen {
		return m, nil
	}
	m.pruneConfirm = nil
	return m, nil
}

// handlePrunePicked is the Delete button. The answer is the one of the open confirmation or it does nothing; the
// availability is read again and the frozen picture of HEAD is compared with what the view displays now (prunePrecheck,
// which startWrite asks), and only then does the write start (which checks the repository itself before it runs git).
func (m Model) handlePrunePicked(msg prunePickedMsg) (tea.Model, tea.Cmd) {
	if m.pruneConfirm == nil || m.pruneConfirm.target.gen != msg.gen {
		return m, nil
	}
	t := m.pruneConfirm.target
	m.pruneConfirm = nil
	if msg.label != pruneLabel {
		return m, nil
	}
	return m.startWrite(m.pruneWrite(t))
}

// prunePrecheck is what startWrite asks before it numbers the operation: the availability the key read, asked again,
// and the picture of HEAD and the status compared with the display. The tips of the branches are not compared here: each
// is read again right before its own deletion, and a branch that moved is skipped and said.
func (m Model) prunePrecheck(t pruneTarget) (gitgraph.Refusal, bool) {
	if r, refused := m.pruneRefusal(); refused {
		return r, true
	}
	now, ok := m.basis()
	if !ok || len(t.branches) == 0 || t.branches[0].head != now {
		return gitgraph.ReasonRepositoryChanged, true
	}
	return gitgraph.Refusal{}, false
}

// pruneWrite is the Write of the prune, from copies of what was frozen (Rule 110). Only the references change, and what
// a lot says is one bilan: the run is done whatever came of each branch, and the sentence and its level carry it.
func (m Model) pruneWrite(t pruneTarget) Write {
	reads := m.reads
	branches := append([]deleteTarget(nil), t.branches...)
	refs := make([]string, 0, len(branches))
	for _, b := range branches {
		refs = append(refs, "refs/heads/"+b.branch)
	}
	var report gitgraph.PruneReport
	return Write{
		Op:                  keymap.ActPruneBranches,
		Refs:                refs,
		Touched:             RereadRefs,
		Running:             "Pruning " + strconv.Itoa(len(branches)) + " " + gitgraph.BranchNoun(len(branches)) + "...",
		Uninterruptible:     true,
		UninterruptibleNote: notePruneUninterruptible,
		Precheck:            func(m Model) (gitgraph.Refusal, bool) { return m.prunePrecheck(t) },
		Say:                 func() string { return gitgraph.PruneSummary(report) },
		Level:               func() components.Level { return gitgraph.PruneLevel(report) },
		Run: func(ctx context.Context, repo string) (gitexec.Result, error) {
			return runPrune(ctx, repo, reads, branches, &report)
		},
	}
}

// runPrune deletes the frozen branches one after the other, in the order they were frozen, and records what came of each
// in report. A stop is honored before the first branch; after it the lot runs to its end under a context nothing
// cancels, and a lock of the repository itself ends it early, what is left being said as not processed.
func runPrune(ctx context.Context, repo string, reads reader, branches []deleteTarget, report *gitgraph.PruneReport) (gitexec.Result, error) {
	if err := ctx.Err(); err != nil {
		return gitexec.Result{}, &localStepError{err: err}
	}
	ctx = context.WithoutCancel(ctx)
	for i, t := range branches {
		var out deleteOutcome
		res, err := deleteOne(ctx, repo, reads, t, &out, gitgraph.JudgePrune)
		result, stop := pruneOutcome(ctx, repo, t, out, res, err)
		*report = append(*report, result)
		if !stop {
			continue
		}
		for _, rest := range branches[i+1:] {
			*report = append(*report, gitgraph.PruneResult{Branch: rest.branch, Tip: rest.tip, Status: gitgraph.PruneNotProcessed})
		}
		break
	}
	return gitexec.Result{}, nil
}

// pruneOutcome says what came of one branch, and whether the lot must stop. The journal keeps, for each branch that went,
// the full commit it was on (what a user needs to get it back) and, for each that did not, why, in git's words: neither
// is ever in the footer.
func pruneOutcome(ctx context.Context, repo string, t deleteTarget, out deleteOutcome, res gitexec.Result, err error) (gitgraph.PruneResult, bool) {
	r := gitgraph.PruneResult{Branch: t.branch, Tip: t.tip}
	name := gitgraph.Drawable(t.branch)
	if err == nil {
		r.Status, r.MovedAfter, r.Warned = gitgraph.PruneDeleted, out.moved, out.warned
		if out.warned {
			// git deleted a branch merged into its upstream and not into HEAD: HEAD moved since the question
			log.Printf("WARN [ui/gitgraph] prune: git warned while deleting %s (was %s): %s", name, t.tip, gitgraph.Drawable(warningLines(res.Stderr)))
		}
		if out.moved {
			log.Printf("WARN [ui/gitgraph] prune: deleted %s, git printed another commit than %s", name, t.tip)
		} else {
			log.Printf("INFO [ui/gitgraph] prune: deleted %s (was %s)", name, t.tip)
		}
		return r, false
	}
	log.Printf("WARN [ui/gitgraph] prune: %s not deleted: %s", name, gitgraph.Drawable(logText(err)))
	var refusal *refusalError
	if errors.As(err, &refusal) {
		r.Status, r.Reason = refusedAs(refusal.refusal.Code)
		return r, false
	}
	if held, locked := lockOf(ctx, repo, res, err); locked {
		r.Status, r.Reason = gitgraph.PruneRefused, gitgraph.PruneLocked
		// the lock of the branch's own reference is that branch's; any other is the repository's, and every deletion
		// that follows would meet it
		return r, held.Rel != "refs/heads/"+t.branch+".lock"
	}
	r.Status, r.Reason = gitgraph.PruneRefused, gitgraph.PruneOther
	return r, false
}

// refusedAs is the status and the reason a refusal of the deletion of one branch comes to in the bilan.
func refusedAs(code gitgraph.Code) (gitgraph.PruneStatus, gitgraph.PruneReason) {
	switch code {
	case gitgraph.CodeBranchNotFound:
		return gitgraph.PruneGone, 0
	case gitgraph.CodeRepositoryChanged:
		return gitgraph.PruneMoved, 0
	case gitgraph.CodeBranchElsewhere:
		return gitgraph.PruneRefused, gitgraph.PruneElsewhere
	case gitgraph.CodeBranchNotMerged, gitgraph.CodeBranchDeleteUnmerged:
		return gitgraph.PruneRefused, gitgraph.PruneNotMerged
	case gitgraph.CodeBranchNotInUpstream, gitgraph.CodeBranchUnpushed:
		return gitgraph.PruneRefused, gitgraph.PruneNotPushed
	}
	return gitgraph.PruneRefused, gitgraph.PruneOther
}

// lockOf recognizes git's refusal of a lock in what a deletion that failed printed.
func lockOf(ctx context.Context, repo string, res gitexec.Result, err error) (gitlock.Held, bool) {
	text := res.Stderr
	var exit *gitexec.ExitError
	if errors.As(err, &exit) {
		text += "\n" + exit.Detail
	}
	return gitlock.InText(ctx, repo, strings.TrimSpace(text))
}

// renderPrune is the confirmation, centered in the viewport.
func (m Model) renderPrune() string {
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, m.pruneConfirm.modal.View(),
		lipgloss.WithWhitespaceStyle(lipgloss.NewStyle().Background(theme.ColorBackground)))
}

// warningLines are the lines git started with `warning:`, for the log.
func warningLines(stderr string) string {
	var out []string
	for _, line := range textLines(stderr) {
		if strings.HasPrefix(line, "warning:") {
			out = append(out, line)
		}
	}
	return strings.Join(out, " ")
}
