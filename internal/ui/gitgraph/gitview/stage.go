package gitview

import (
	"context"
	"errors"
	"log"
	"regexp"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
)

// `space` in the Changes level (GG-31): on a file it stages it or, on a staged row, unstages it; on `All changes (n)` it
// stages every change listed, after a confirmation (stage_all.go). The key is the confirmation for one file: the action
// moves a file into the index or out of it and changes no byte of what it holds, and the same key undoes it.
//
// The commands are three closed shapes the executor holds (internal/gitexec/stage.go): `add -- <path>...`,
// `restore --staged -- <path>...` and, on a branch with no commit, `rm --cached -- <path>`. Nothing here forces an
// ignored file in, widens a path into "everything", reads a path from a file, reaches the work tree or resets: the
// static guard TestTheStageNeverForces reads this file and stage_all.go. A path is a file name, handed after `--`, and
// never part of an option.
//
// Order: the key is greyed or lit by stageAvailability (one reading for the header, the key and the check startWrite
// makes, Rule 130); startWrite reads the platform, the registry and the display; the check right before the command
// (recheck.go) holds the basis, the audit, the locks and, for a stage, how the repository uses Git LFS; Run starts the one
// command and classifyStage reads what git said.

// stageRun is the one place a stage or an unstage starts git, `add`, `restore` and `rm` alike. A test replaces it to
// count the starts or to make git answer a text no repository produces: global, so no t.Parallel.
var stageRun = gitexec.Run

// stageRow is the row as the decisions of internal/ui/gitgraph read it.
func (r changeRow) stageRow() gitgraph.StageRow {
	a := gitgraph.AreaUnstaged
	switch r.Area {
	case areaStaged:
		a = gitgraph.AreaStaged
	case areaUntracked:
		a = gitgraph.AreaUntracked
	case areaConflict:
		a = gitgraph.AreaConflict
	}
	return gitgraph.StageRow{File: r.File, Area: a}
}

// stageRows are the rows of the level that are changes, as the decisions read them.
func (m Model) stageRows() []gitgraph.StageRow {
	var out []gitgraph.StageRow
	for _, r := range m.changes.Items() {
		if !r.all {
			out = append(out, r.stageRow())
		}
	}
	return out
}

// stageFacts is what the decisions need of the repository besides the row: HEAD names no commit yet, and the status the
// view holds is the whole of it.
func (m Model) stageFacts() gitgraph.StageFacts {
	return gitgraph.StageFacts{Unborn: m.unborn(), StatusWhole: !m.statusUnchecked()}
}

// stageAvailability is space: stage or unstage a file, or stage every change, at Changes only. One reading for the
// header, the handler and the check startWrite makes; the footer says the reason at the level the registry gives it
// (stageRefusal), not at the generic Warn of a greyed key.
func (m Model) stageAvailability() shortcut.Availability {
	if r, refused := m.stageRefusal(); refused {
		return r.Availability()
	}
	return shortcut.Availability{}
}

// stageRefusal is why space does nothing on the row under the cursor, and false when it acts. In this order: the cell of
// the table, a bare repository, the platform, a status not read yet, no row, then what the row says (gitgraph.StageRefusal
// for a file, gitgraph.PlanStageAll for `All changes`). Not knowing the status yet is not knowing there is nothing to stage.
func (m Model) stageRefusal() (gitgraph.Refusal, bool) {
	warn := func(a shortcut.Availability) (gitgraph.Refusal, bool) {
		return gitgraph.Refusal{Level: components.LevelWarning, Text: a.Reason}, true
	}
	s := m.selection()
	if a, ok := m.cell(keymap.Space, s); ok {
		return warn(a)
	}
	if m.level != keymap.GitChanges {
		return warn(reasonNotYet.Availability())
	}
	if m.bare() {
		return warn(gitgraph.ReasonBareRepository.Availability())
	}
	if a, ok := m.writesRefusal(); ok {
		return warn(a)
	}
	if m.repoFail != nil || !m.statusInfo.Read {
		return reasonStateUnread, true
	}
	if !s.has {
		return reasonNothingSelected, true
	}
	row, _ := m.changes.Selected()
	if row.all {
		_, r, refused := gitgraph.PlanStageAll(m.stageRows(), m.stageFacts())
		return r, refused
	}
	return gitgraph.StageRefusal(row.stageRow(), m.stageFacts())
}

// spaceWord is what the header says space does on the row under the cursor.
func (m Model) spaceWord() string {
	if m.level != keymap.GitChanges {
		return "Stage"
	}
	row, ok := m.changes.Selected()
	switch {
	case ok && row.all:
		return "Stage all"
	case ok && row.Area == areaStaged:
		return "Unstage"
	}
	return "Stage"
}

// handleSpace is the space key at the Changes level (the other levels grey it by their cell).
func (m Model) handleSpace() (tea.Model, tea.Cmd) {
	if r, refused := m.stageRefusal(); refused {
		return m, r.Post(&m.footer)
	}
	row, _ := m.changes.Selected()
	if row.all {
		return m.openStageAll()
	}
	return m.startStage(row)
}

// stagePrecheck is the check startWrite makes before it numbers the operation: the reading the header and the key make,
// read again, so a write asked for by another path than the key meets the same refusals.
func stagePrecheck(m Model) (gitgraph.Refusal, bool) { return m.stageRefusal() }

// startStage stages the file of the row, or unstages it when the row is a staged one.
func (m Model) startStage(row changeRow) (tea.Model, tea.Cmd) {
	sr := row.stageRow()
	unstage := row.Area == areaStaged
	op := keymap.ActStage
	if unstage {
		op = keymap.ActUnstage
	}
	paths := gitgraph.StagePaths(sr)
	kind := gitgraph.UnstageForm(m.stageFacts())
	out := &stageOutcome{}
	w := Write{
		Op:       op,
		Touched:  RereadStatus,
		Running:  runningWord(op, sr.File.Path),
		Precheck: stagePrecheck,
		Run:      stageRunner(op, kind, paths, out),
		Say:      func() string { return out.sayFile(sr, unstage) },
		Warned:   func() bool { return !unstage && out.warns() },
	}
	if !unstage {
		w.Converts = paths
	}
	m.stageCursor = m.cursorAfter(unstage)
	return m.startStageWrite(w)
}

// startStageWrite starts the write and forgets the place the cursor was to go to when nothing started.
func (m Model) startStageWrite(w Write) (tea.Model, tea.Cmd) {
	next, cmd := m.startWrite(w)
	if nm, ok := next.(Model); ok && !nm.op.running() {
		nm.stageCursor = nil
		return nm, cmd
	}
	return next, cmd
}

// runningWord is what the derived line of the footer says while the command runs.
func runningWord(op keymap.GitAction, path string) string {
	if op == keymap.ActUnstage {
		return "Unstaging " + gitgraph.Subject(path) + "..."
	}
	return "Staging " + gitgraph.Subject(path) + "..."
}

// stageSpec is the one command of a stage or an unstage, as the executor holds it: `add`, `restore --staged`, or, on a
// branch with no commit where `restore` cannot resolve HEAD, `rm --cached` of the one path. The paths are handed after
// the `--` the executor writes; none is an option.
func stageSpec(op keymap.GitAction, kind gitgraph.UnstageKind, paths []string) gitexec.Spec {
	switch {
	case op != keymap.ActUnstage:
		return gitexec.Spec{Profile: gitexec.WriteLocal, Sub: "add", Paths: paths}
	case kind == gitgraph.UnstageRemove:
		return gitexec.Spec{Profile: gitexec.WriteLocal, Sub: "rm", Opts: []string{"--cached"}, Paths: paths}
	}
	return gitexec.Spec{Profile: gitexec.WriteLocal, Sub: "restore", Opts: []string{"--staged"}, Paths: paths}
}

// stageRunner is the Run of a stage or an unstage: one command through stageRun, then what git said is read. It touches
// nothing of the model (it runs in a Cmd, Rule 110).
func stageRunner(op keymap.GitAction, kind gitgraph.UnstageKind, paths []string, out *stageOutcome) func(context.Context, string) (gitexec.Result, error) {
	return func(ctx context.Context, repo string) (gitexec.Result, error) {
		spec := stageSpec(op, kind, paths)
		spec.Repo = repo
		res, err := stageRun(ctx, spec)
		if err != nil {
			err = classifyStage(op, res, err)
			var refusal *refusalError
			if errors.As(err, &refusal) && !refusal.failed {
				log.Printf("WARN [ui/gitgraph] %s refused: %s", op, gitgraph.Drawable(logText(err)))
			}
			return res, err
		}
		out.read(res.Stderr)
		return res, nil
	}
}

// stageOutcome is what a successful command said: git warns and goes on for a folder that is a repository of its own
// and for a file whose line endings the configuration converts. It lives in the closure of one Write and is written by
// the one Cmd of that write, then read by it.
type stageOutcome struct {
	embedded string // the folder git said it added as an embedded repository
	crlf     bool
	toCRLF   bool
	// converted are the files git said it will convert the line endings of, each once: a lot says how many
	converted map[string]bool
}

var (
	embeddedLine = regexp.MustCompile(`^warning: adding embedded git repository: (.+)$`)
	crlfLine     = regexp.MustCompile(`^warning: in the working copy of '(.+)', (LF|CRLF) will be replaced by (?:CRLF|LF) the next time Git touches it$`)
)

// read takes the two warnings git printed for a stage that worked, each from a whole line (the text is English: the
// executor runs git with LC_ALL=C, and the dated table is measured_stage_test.go).
func (o *stageOutcome) read(stderr string) {
	for _, line := range textLines(boundedText(stderr)) {
		if m := embeddedLine.FindStringSubmatch(line); m != nil && o.embedded == "" {
			o.embedded = m[1]
		}
		if m := crlfLine.FindStringSubmatch(line); m != nil {
			if !o.crlf {
				o.crlf, o.toCRLF = true, m[2] == "LF"
			}
			if o.converted == nil {
				o.converted = map[string]bool{}
			}
			o.converted[m[1]] = true
		}
	}
}

func (o *stageOutcome) warns() bool { return o.embedded != "" || o.crlf }

// sayFile is the sentence of the footer for one file: what was done, or, when git warned, what it warned of.
func (o *stageOutcome) sayFile(sr gitgraph.StageRow, unstage bool) string {
	switch {
	case unstage:
		return gitgraph.UnstagedSentence(sr)
	case o.embedded != "":
		return gitgraph.StagedEmbeddedSentence(sr.File.Path)
	case o.crlf:
		return gitgraph.StagedLineEndingsSentence(sr.File.Path, o.toCRLF)
	}
	return gitgraph.StagedSentence(sr)
}

// The lines git says a failed stage or unstage on, each read whole and from its start. They are measured
// (docs/measurements/2026-12-11-stage-unstage.md, measured_stage_test.go) except the path that is too long, which is
// derived from the message of the C library of each platform until the Windows probe has run.
var (
	// `add` and `rm` say `fatal: ... any files`, `restore --staged` says `error: ... any file(s) known to git` (restore-missing)
	pathspecMissingLine = regexp.MustCompile(`^(?:fatal: pathspec '.*' did not match any files|error: pathspec '.*' did not match any file\(s\) known to git)$`)
	safeCRLFLine        = regexp.MustCompile(`^fatal: (?:LF|CRLF) would be replaced by (?:CRLF|LF) in (.+)$`)
	tooLongLine         = regexp.MustCompile(`^error: open\("(.+)"\): (?:Filename too long|File name too long)$`)
	indexLockLine       = regexp.MustCompile(`^fatal: Unable to create '.+\.lock': File exists\.$`)
)

const (
	ignoredHeader  = "The following paths are ignored by one of your .gitignore files:"
	unbornDiffLine = "error: the following file has staged content different from both the"
	hintLinePrefix = "hint:"
)

// classifyStage turns what git said into what the view says, each from lines it reads whole (the dated table is
// measured_stage_test.go). A lock, a cancellation, the time limit and a signal are returned as they came: the machinery
// reads the lock (lockFailure) and the executor's own sentences say the rest. A refusal git made with nothing changed is
// a refusal of the registry (an ignored file is never forced, a path that is gone means the repository changed, line
// endings the configuration refuses to convert, a file staged and changed since on a branch with no commit); a failure is
// the generic sentence of its action. Git's words are in the log and nowhere else.
func classifyStage(op keymap.GitAction, res gitexec.Result, err error) error {
	var exit *gitexec.ExitError
	if err == nil || !errors.As(err, &exit) || exit.Signal != "" {
		return err
	}
	lines := textLines(boundedText(res.Stderr + "\n" + exit.Detail))
	for _, line := range lines {
		if indexLockLine.MatchString(strings.TrimSpace(line)) {
			return err
		}
	}
	refused := func(r gitgraph.Refusal, reread Reads) error {
		return &refusalError{refusal: r, reread: reread, cause: err}
	}
	for i, line := range lines {
		switch {
		case pathspecMissingLine.MatchString(line):
			return refused(gitgraph.ReasonRepositoryChanged, RereadEverything)
		case line == ignoredHeader:
			return refused(gitgraph.StageIgnored(firstPath(lines[i+1:])), RereadStatus)
		case op == keymap.ActUnstage && line == unbornDiffLine:
			return refused(gitgraph.ReasonUnstageUnbornChanged, RereadStatus)
		}
		if m := safeCRLFLine.FindStringSubmatch(line); m != nil {
			return refused(gitgraph.StageLineEndings(m[1]), RereadStatus)
		}
		if m := tooLongLine.FindStringSubmatch(line); m != nil {
			return &refusalError{refusal: gitgraph.StagePathTooLong(m[1]), reread: RereadStatus, failed: true, cause: err}
		}
	}
	generic := gitgraph.ReasonStageFailed
	if op == keymap.ActUnstage {
		generic = gitgraph.ReasonUnstageFailed
	}
	return &refusalError{refusal: generic, reread: RereadStatus, failed: true, cause: err}
}

// firstPath is the first line of what follows a header that is not a hint: the paths git lists, one a line.
func firstPath(lines []string) string {
	for _, l := range lines {
		if l != "" && !strings.HasPrefix(l, hintLinePrefix) {
			return l
		}
	}
	return ""
}

// stageCursor is where the cursor goes when the list is read again after a stage or an unstage (Q9): a series is staged
// with the keyboard alone, so the cursor does not follow a file into its new area.
type stageCursor struct {
	kind  cursorKind
	key   string
	index int
}

type cursorKind int

const (
	// cursorKey is the row of this key: the next file to stage.
	cursorKey cursorKind = iota + 1
	// cursorIndex is this position: where the file was, which an unstage leaves to the file that follows it.
	cursorIndex
	// cursorLast is the last row: a stage of the last file of the area.
	cursorLast
	// cursorFirstStaged is the first row of the Staged area: after "stage all".
	cursorFirstStaged
	// cursorTop is the first row, `All changes`: after a commit, whose staged rows are gone.
	cursorTop
)

// cursorAfter is where the cursor goes once the row under it is staged or unstaged: after an unstage it stays where it
// was; after a stage it goes to the next file that is not staged yet, or to the last row when there is none.
func (m Model) cursorAfter(unstage bool) *stageCursor {
	i := m.changes.Cursor()
	if unstage {
		return &stageCursor{kind: cursorIndex, index: i}
	}
	rows := m.changes.Visible()
	for j := i + 1; j < len(rows); j++ {
		if r := rows[j]; !r.all && (r.Area == areaUnstaged || r.Area == areaUntracked) {
			return &stageCursor{kind: cursorKey, key: rowKey(r)}
		}
	}
	return &stageCursor{kind: cursorLast}
}

// applyStageCursor puts the cursor where the write that ended meant it to go, once the list is read again, and
// forgets the intention: a later read does not move the cursor.
func (m *Model) applyStageCursor() {
	c := m.stageCursor
	m.stageCursor = nil
	rows := m.changes.Visible()
	if c == nil || len(rows) == 0 {
		return
	}
	switch c.kind {
	case cursorKey:
		followCursor(&m.changes, c.key, rowKey)
	case cursorIndex:
		m.changes.SetCursor(min(c.index, len(rows)-1))
	case cursorLast:
		m.changes.SetCursor(len(rows) - 1)
	case cursorTop:
		m.changes.SetCursor(0)
	case cursorFirstStaged:
		for i, r := range rows {
			if !r.all && r.Area == areaStaged {
				m.changes.SetCursor(i)
				return
			}
		}
	}
}
