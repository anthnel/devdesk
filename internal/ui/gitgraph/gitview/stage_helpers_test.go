package gitview

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-31 (DEVDESK-923): `space` on a file of the Changes level stages or unstages it, and `space` on the first row,
// `All changes (n)`, stages every change listed after a confirmation. The tests drive the key the way the router does
// (the flow of branch_helpers_test.go: a rig for the registry, the Cmds run, the answers fed back), on real
// repositories of the harness and the real git, and read the result from the repository, the registry and the footer.
//
// The contract of production they hold (package gitview unless said otherwise; red until the story's code exists):
//
//	changeRow.all bool                   // the row `All changes (n)`, ALWAYS the first row of the Changes level, even with no
//	                                     // file (n = 0); its Path cell reads `All changes (n)`; n counts the distinct paths a
//	                                     // "stage all" would stage: the Unstaged and Untracked rows (a folder is one), no
//	                                     // Conflict row, no submodule whose folder is missing. A filter hides it (its Search
//	                                     // is empty), so a filter that matches nothing leaves no row.
//	changeRows(files) []changeRow        // returns that row first, then the rows it returned before
//	(Model).stageAvailability() shortcut.Availability   // the ONE availability of space (Rule 130): the header
//	                                     // (availability().Space), the handler and Write.Precheck read it
//	var stageRun = gitexec.Run           // the one start of git by a stage or an unstage, `add`, `restore` and `rm` alike:
//	                                     // a test counts it or keeps its Specs (countStages)
//	Model.stageAll *stageAllConfirm      // the open confirmation of "stage all", nil otherwise (it holds the keyboard)
//	type stageAllPickedMsg struct { gen int; label string }   // an Answer
//	type stageAllCancelledMsg struct{ gen int }               // an Answer
//	const stageAllLabel = "Stage"        // the button; Cancel has the focus and no letter answers
//	var stageAllGeneration atomic.Int64  // moved in Update only; the package's, not the model's
//	reader.repoFilters func(ctx context.Context, repo string) ([]string, error)        // production gitread.ReadRepositoryFilterDrivers
//	reader.pathFilters func(ctx context.Context, repo string, paths []string) ([]gitread.PathFilter, bool, error)   // gitread.ReadPathFilters
//	Write.Converts []string               // the paths an action converts through a filter: recheck reads them only when the audit refuses
//	classifyStage(res gitexec.Result, err error) error   // the failure of a stage or an unstage: a *refusalError of the registry
//
// The cursor (Q9): after a stage the cursor is on the row that followed the file in the same area (the next file to
// stage: a series is staged with the keyboard alone), on the new last row when there is none; after an unstage it is
// where it was; after "stage all" it is on the first Staged row. The sentences are gitgraph's (StagedSentence, ...).

// changeFiles are the rows of the Changes level that are files: every row but `All changes (n)`.
func changeFiles(m Model) []changeRow { return onlyFiles(m.changes.Items()) }

// onlyFiles drops the row `All changes (n)`.
func onlyFiles(rows []changeRow) []changeRow {
	return slices.DeleteFunc(slices.Clone(rows), func(r changeRow) bool { return r.all })
}

// allRowAt puts the cursor of the Changes level on `All changes (n)` and returns the model.
func allRowAt(t *testing.T, m Model) Model {
	t.Helper()
	m = onLevel(t, m, keymap.GitChanges)
	for i, r := range m.changes.Visible() {
		if r.all {
			m.changes.SetCursor(i)
			return m
		}
	}
	t.Fatalf("the Changes level has no `All changes` row:\n%s", stripANSI(m.Render()))
	return m
}

// fileRowAt puts the cursor of the Changes level on the row of the area with this path.
func fileRowAt(t *testing.T, m Model, a area, path string) Model {
	t.Helper()
	m = onLevel(t, m, keymap.GitChanges)
	for i, r := range m.changes.Visible() {
		if !r.all && r.Area == a && r.File.Path == path {
			m.changes.SetCursor(i)
			return m
		}
	}
	t.Fatalf("no %s row for %q:\n%s", a, path, stripANSI(m.Render()))
	return m
}

// selectedFile is the area and the path of the row under the cursor, "all" for `All changes (n)`.
func selectedFile(m Model) string {
	r, ok := m.changes.Selected()
	switch {
	case !ok:
		return "none"
	case r.all:
		return "all"
	}
	return r.Area.String() + " " + r.File.Path
}

// porcelain is the status of the repository as git prints it for a script, one entry per element, untracked files
// one by one (so a folder is listed by its files).
func porcelain(t *testing.T, r *gitrepo.Repo) []string {
	t.Helper()
	res := r.Try("status", "--porcelain=v1", "-z", "--untracked-files=all")
	if res.Err != nil {
		t.Fatalf("git status: %v\n%s", res.Err, res.Stderr)
	}
	var out []string
	for _, e := range strings.Split(res.Stdout, "\x00") {
		if e != "" {
			out = append(out, e)
		}
	}
	return out
}

// stagedOf are the entries of the porcelain whose index letter says something (staged), as "<letters> <path>".
func stagedOf(t *testing.T, r *gitrepo.Repo) []string {
	t.Helper()
	var out []string
	for _, e := range porcelain(t, r) {
		if len(e) > 3 && e[0] != ' ' && e[0] != '?' {
			out = append(out, e)
		}
	}
	return out
}

// indexOf is the index as git prints it: mode, object, stage and path of every entry.
func indexOf(t *testing.T, r *gitrepo.Repo) string {
	t.Helper()
	res := r.Try("ls-files", "--stage")
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	return res.Stdout
}

// literalAdd stages a path the way a person does at the command line, with the glob and the magic of the pathspec turned
// off, to arrange a repository whose names look like globs.
func literalAdd(t *testing.T, r *gitrepo.Repo, paths ...string) {
	t.Helper()
	args := append([]string{"--literal-pathspecs", "add", "--"}, paths...)
	if res := r.Try(args...); res.Err != nil {
		t.Fatalf("git add: %v\n%s", res.Err, res.Stderr)
	}
}

// commitFileAs commits a file under any name, with the plumbing of the harness (no filter, no hook).
func commitFileAs(r *gitrepo.Repo, name, content string) { r.CommitFile(name, content, "add "+name) }

// stageSpies keep the Specs the view started git with for a stage or an unstage.
type stageSpies struct {
	mu    sync.Mutex
	specs []gitexec.Spec
}

func (s *stageSpies) all() []gitexec.Spec {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.specs)
}

func (s *stageSpies) count() int { return len(s.all()) }

// countStages replaces the seam through which a stage and an unstage start git, to count the starts and keep the Specs; git
// still runs. Global, so no t.Parallel.
func countStages(t *testing.T) *stageSpies {
	t.Helper()
	spies := &stageSpies{}
	old := stageRun
	stageRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		spies.mu.Lock()
		spies.specs = append(spies.specs, s)
		spies.mu.Unlock()
		return old(ctx, s)
	}
	t.Cleanup(func() { stageRun = old })
	return spies
}

// stubStage makes git answer a stage with a text no repository produces on demand.
func stubStage(t *testing.T, res gitexec.Result, err error) {
	t.Helper()
	old := stageRun
	stageRun = func(context.Context, gitexec.Spec) (gitexec.Result, error) { return res, err }
	t.Cleanup(func() { stageRun = old })
}

// opensOnChanges opens the repository writable and puts the view on the Changes level.
func opensOnChanges(t *testing.T, r *gitrepo.Repo) *flow {
	t.Helper()
	m := onLevel(t, openedWritable(t, r.Root), keymap.GitChanges)
	return newFlow(t, m)
}

// pressSpace presses space on the row and runs the write the registry admits, when one starts. started says whether the
// key started a write; res is its result.
type spaced struct {
	f       *flow
	started bool
	res     GitOpResultMsg
	text    string // the footer right after the result (or after the key when nothing started)
	level   components.Level
}

func spaceOn(f *flow) spaced {
	f.t.Helper()
	f.key(keymap.Space)
	s := spaced{f: f}
	if !f.started() {
		s.text, s.level = f.said()
		return s
	}
	s.started = true
	s.res = f.result()
	s.text, s.level = f.g.footer, f.g.level
	return s
}

// the sentence of a stage of this row, as the registry's helpers say it.
func hasText(footer, want string) bool { return strings.HasPrefix(footer, want) }

// repoWith is a repository with committed files, ready for a test to change.
func repoWith(t *testing.T, files ...string) *gitrepo.Repo {
	t.Helper()
	r := gitrepo.New(t)
	for _, f := range files {
		commitFileAs(r, f, "base "+f+"\n")
	}
	return r
}

// gitreadEvent is what gitread.Observe reports for a command of a read.
type gitreadEvent = gitread.Event

// observeReads collects the commands the reads run until the returned function is called.
func observeReads(events *[]gitreadEvent) (stop func()) {
	var mu sync.Mutex
	*events = nil
	stopObserving := gitread.Observe(func(e gitread.Event) {
		mu.Lock()
		*events = append(*events, e)
		mu.Unlock()
	})
	return func() { stopObserving(); mu.Lock(); mu.Unlock() }
}

// statusFile is a status entry from its two letters ("." is unchanged) and its path.
func statusFile(letters, path string) gitread.StatusFile {
	return gitread.StatusFile{Kind: gitread.FileOrdinary, Index: letters[0], Worktree: letters[1], Path: path}
}
