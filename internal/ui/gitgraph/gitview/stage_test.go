package gitview

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// GG-31 (DEVDESK-923), criterion 1: `space` on a file stages it and `space` on a staged file unstages it, without
// changing a byte of what the file holds. The contract of production the tests hold is in stage_helpers_test.go.

// TestTheChangesLevelStartsWithAllChangesAndCountsWhatWouldBeStaged: the first row is `All changes (n)`, n being the
// distinct paths a "stage all" stages (a folder counts for one, a staged file, a conflict and a submodule whose folder is
// missing for none), and it is there with n = 0.
func TestTheChangesLevelStartsWithAllChangesAndCountsWhatWouldBeStaged(t *testing.T) {
	r := repoWith(t, "mod.txt", "gone.txt", "staged.txt")
	r.WriteFile("mod.txt", "changed\n")
	if err := os.Remove(r.Path("gone.txt")); err != nil {
		t.Fatal(err)
	}
	r.WriteFile("staged.txt", "staged\n")
	literalAdd(t, r, "staged.txt")
	r.WriteFile("new.txt", "new\n")
	r.WriteFile("dir/a.txt", "a\n")

	m := onLevel(t, openedWritable(t, r.Root), keymap.GitChanges)
	rows := m.changes.Items()
	if len(rows) == 0 || !rows[0].all {
		t.Fatalf("the first row is not `All changes`: %+v", rows)
	}
	for _, row := range rows[1:] {
		if row.all {
			t.Error("two `All changes` rows")
		}
	}
	// mod.txt, gone.txt, new.txt and dir/: the staged file is not to be staged
	if screen := stripANSI(m.Render()); !strings.Contains(screen, "All changes (4)") {
		t.Errorf("the row does not say 4:\n%s", screen)
	}

	clean := onLevel(t, openedWritable(t, repoWith(t).Root), keymap.GitChanges)
	if rows := clean.changes.Items(); len(rows) != 1 || !rows[0].all || !strings.Contains(stripANSI(clean.Render()), "All changes (0)") {
		t.Errorf("a clean repository has the rows %+v:\n%s", rows, stripANSI(clean.Render()))
	}
}

// A conflict and a submodule whose folder is gone are not counted: `space` refuses both rows, so "stage all" skips them.
func TestAllChangesDoesNotCountTheRowsSpaceRefuses(t *testing.T) {
	r := conflictWorld(t)
	r.WriteFile("other.txt", "x\n")
	m := onLevel(t, openedWritable(t, r.Root), keymap.GitChanges)
	if screen := stripANSI(m.Render()); !strings.Contains(screen, "All changes (1)") {
		t.Errorf("the conflict is counted:\n%s", screen)
	}
}

// The filter is about the files: it hides the row that stands for all of them, so a filter that matches nothing leaves an
// empty table, as every other table (Rule 139).
func TestTheFilterHidesTheAllChangesRow(t *testing.T) {
	r := repoWith(t, "mod.txt")
	r.WriteFile("mod.txt", "changed\n")
	f := opensOnChanges(t, r)
	f.key("/")
	f.typ("zzz")
	if got := f.m.changes.Visible(); len(got) != 0 {
		t.Errorf("the filter left %d row(s): %+v", len(got), got)
	}
}

func TestSpaceStagesTheFileUnderTheCursorAndOnlyIt(t *testing.T) {
	r := repoWith(t, "a.txt", "b.txt")
	r.WriteFile("a.txt", "changed a\n")
	r.WriteFile("b.txt", "changed b\n")
	r.WriteFile("c.txt", "untracked\n")
	spies := countStages(t)
	f := newFlow(t, fileRowAt(t, openedWritable(t, r.Root), areaUnstaged, "a.txt"))

	s := spaceOn(f)
	if !s.started || s.res.Outcome != OutcomeDone {
		t.Fatalf("space did not stage the file: started %v, outcome %v, footer %q", s.started, s.res.Outcome, s.text)
	}
	if got, want := porcelain(t, r), []string{"M  a.txt", " M b.txt", "?? c.txt"}; !slices.Equal(got, want) {
		t.Errorf("status = %q, want %q", got, want)
	}
	if specs := spies.all(); len(specs) != 1 || specs[0].Sub != "add" || len(specs[0].Opts) != 0 || !slices.Equal(specs[0].Paths, []string{"a.txt"}) {
		t.Errorf("git was started with %+v, want one `add -- a.txt`", specs)
	}
	if s.text != "Staged a.txt" || s.level != components.LevelInfo {
		t.Errorf("footer %q at %v, want %q at Info", s.text, s.level, "Staged a.txt")
	}
	if s.res.Snapshot.Reread != RereadStatus {
		t.Errorf("the write reads %b again, want the status alone", s.res.Snapshot.Reread)
	}
	// the list is read again by message: the file is now a Staged row
	if screen := selectedFile(f.m); !strings.Contains(stripANSI(f.m.Render()), "Staged") || screen == "" {
		t.Errorf("the list was not read again:\n%s", stripANSI(f.m.Render()))
	}
}

// What a file holds is never touched: the work tree is the same bytes, the index goes back to what HEAD has.
func TestSpaceUnstagesAndTheContentStaysAsItIs(t *testing.T) {
	r := repoWith(t, "a.txt")
	r.WriteFile("a.txt", "staged version\n")
	literalAdd(t, r, "a.txt")
	spies := countStages(t)
	f := newFlow(t, fileRowAt(t, openedWritable(t, r.Root), areaStaged, "a.txt"))

	s := spaceOn(f)
	if !s.started || s.res.Outcome != OutcomeDone {
		t.Fatalf("space did not unstage: started %v, outcome %v, footer %q", s.started, s.res.Outcome, s.text)
	}
	if data, _ := os.ReadFile(r.Path("a.txt")); string(data) != "staged version\n" {
		t.Errorf("the file now holds %q", data)
	}
	if got, want := porcelain(t, r), []string{" M a.txt"}; !slices.Equal(got, want) {
		t.Errorf("status = %q, want %q", got, want)
	}
	if specs := spies.all(); len(specs) != 1 || specs[0].Sub != "restore" || !slices.Equal(specs[0].Opts, []string{"--staged"}) || !slices.Equal(specs[0].Paths, []string{"a.txt"}) {
		t.Errorf("git was started with %+v, want one `restore --staged -- a.txt`", specs)
	}
	if s.text != "Unstaged a.txt" || s.level != components.LevelInfo {
		t.Errorf("footer %q at %v", s.text, s.level)
	}
	if s.res.Snapshot.Reread != RereadStatus {
		t.Errorf("the write reads %b again, want the status alone", s.res.Snapshot.Reread)
	}
}

// Q3: a file staged and changed again (`MM`) goes both ways with no question. The version staged in between is replaced,
// which the help says.
func TestAFileStagedAndChangedAgainGoesBothWaysWithNoQuestion(t *testing.T) {
	setup := func(t *testing.T) *gitrepo.Repo {
		r := repoWith(t, "both.txt")
		r.WriteFile("both.txt", "v2\n")
		literalAdd(t, r, "both.txt")
		r.WriteFile("both.txt", "v3\n")
		return r
	}
	t.Run("unstage", func(t *testing.T) {
		r := setup(t)
		f := newFlow(t, fileRowAt(t, openedWritable(t, r.Root), areaStaged, "both.txt"))
		s := spaceOn(f)
		if !s.started || f.m.stageAll != nil {
			t.Fatalf("started %v, confirmation %v: unstaging MM asks nothing", s.started, f.m.stageAll != nil)
		}
		if data, _ := os.ReadFile(r.Path("both.txt")); string(data) != "v3\n" {
			t.Errorf("the work tree holds %q", data)
		}
		if got, want := strings.TrimSpace(r.Git("rev-parse", ":both.txt")), strings.TrimSpace(r.Git("rev-parse", "HEAD:both.txt")); got != want {
			t.Errorf("the index holds %s, HEAD has %s", got, want)
		}
	})
	t.Run("stage", func(t *testing.T) {
		r := setup(t)
		f := newFlow(t, fileRowAt(t, openedWritable(t, r.Root), areaUnstaged, "both.txt"))
		s := spaceOn(f)
		if !s.started || f.m.stageAll != nil {
			t.Fatalf("started %v, confirmation %v: staging MM asks nothing", s.started, f.m.stageAll != nil)
		}
		if got := strings.TrimSpace(r.Git("show", ":both.txt")); got != "v3" {
			t.Errorf("the index holds %q, want the work tree's version", got)
		}
		if got := porcelain(t, r); !slices.Equal(got, []string{"M  both.txt"}) {
			t.Errorf("status = %q", got)
		}
	})
}

// Criterion 1, the branch with no commit: `restore --staged` cannot resolve HEAD there, so the one form is
// `rm --cached` of the one path, and the file keeps its content.
func TestSpaceUnstagesOnAnUnbornBranchWithRmCached(t *testing.T) {
	r := gitrepo.Unborn(t)
	before, err := os.ReadFile(r.Path("README.md"))
	if err != nil {
		t.Fatal(err)
	}
	spies := countStages(t)
	f := newFlow(t, fileRowAt(t, openedWritable(t, r.Root), areaStaged, "README.md"))

	s := spaceOn(f)
	if !s.started || s.res.Outcome != OutcomeDone {
		t.Fatalf("space did not unstage: started %v, outcome %v, footer %q", s.started, s.res.Outcome, s.text)
	}
	specs := spies.all()
	if len(specs) != 1 || specs[0].Sub != "rm" || !slices.Equal(specs[0].Opts, []string{"--cached"}) || !slices.Equal(specs[0].Paths, []string{"README.md"}) {
		t.Errorf("git was started with %+v, want one `rm --cached -- README.md`", specs)
	}
	if after, _ := os.ReadFile(r.Path("README.md")); string(after) != string(before) {
		t.Errorf("the file changed: %q -> %q", before, after)
	}
	if !slices.Contains(porcelain(t, r), "?? README.md") {
		t.Errorf("status = %q, want README.md untracked", porcelain(t, r))
	}
	if s.text != "Unstaged README.md" {
		t.Errorf("footer %q", s.text)
	}
}

// Q5: a staged rename goes back as both names, or the deletion of the old name would stay in the index.
func TestUnstagingARenameRestoresBothPaths(t *testing.T) {
	r := repoWith(t, "old.txt")
	r.Git("mv", "old.txt", "new.txt")
	spies := countStages(t)
	f := newFlow(t, fileRowAt(t, openedWritable(t, r.Root), areaStaged, "new.txt"))

	s := spaceOn(f)
	if !s.started || s.res.Outcome != OutcomeDone {
		t.Fatalf("started %v, outcome %v, footer %q", s.started, s.res.Outcome, s.text)
	}
	if specs := spies.all(); len(specs) != 1 || !slices.Equal(specs[0].Paths, []string{"old.txt", "new.txt"}) {
		t.Errorf("git was started with %+v, want both paths, the old one first", specs)
	}
	if got, want := porcelain(t, r), []string{" D old.txt", "?? new.txt"}; !slices.Equal(got, want) {
		t.Errorf("status = %q, want %q (the index as before the move)", got, want)
	}
	if want := "Unstaged the rename of old.txt to new.txt"; s.text != want {
		t.Errorf("footer %q, want %q", s.text, want)
	}
}

// Q6: the deletion of a tracked file is staged like a change, and the sentence says it.
func TestStagingADeletion(t *testing.T) {
	r := repoWith(t, "keep.txt", "gone.txt")
	if err := os.Remove(r.Path("gone.txt")); err != nil {
		t.Fatal(err)
	}
	f := newFlow(t, fileRowAt(t, openedWritable(t, r.Root), areaUnstaged, "gone.txt"))
	s := spaceOn(f)
	if !s.started || s.res.Outcome != OutcomeDone {
		t.Fatalf("started %v, outcome %v, footer %q", s.started, s.res.Outcome, s.text)
	}
	if got := porcelain(t, r); !slices.Equal(got, []string{"D  gone.txt"}) {
		t.Errorf("status = %q", got)
	}
	if want := "Staged the deletion of gone.txt"; s.text != want || s.level != components.LevelInfo {
		t.Errorf("footer %q at %v, want %q at Info", s.text, s.level, want)
	}
}

// Q7: an untracked folder is one row and is staged as it is: everything in it that is not ignored, recursively, and
// nothing that is.
func TestStagingAnUntrackedFolderStagesWhatIsNotIgnored(t *testing.T) {
	r := gitrepo.New(t)
	r.CommitFile(".gitignore", "*.log\n", "ignore logs")
	r.WriteFile("d/1.txt", "1\n")
	r.WriteFile("d/sub/2.txt", "2\n")
	r.WriteFile("d/skip.log", "ignored\n")
	f := newFlow(t, fileRowAt(t, openedWritable(t, r.Root), areaUntracked, "d/"))

	s := spaceOn(f)
	if !s.started || s.res.Outcome != OutcomeDone {
		t.Fatalf("started %v, outcome %v, footer %q", s.started, s.res.Outcome, s.text)
	}
	if got, want := stagedOf(t, r), []string{"A  d/1.txt", "A  d/sub/2.txt"}; !slices.Equal(got, want) {
		t.Errorf("staged = %q, want %q", got, want)
	}
	if want := "Staged d/ (folder)"; s.text != want || s.level != components.LevelInfo {
		t.Errorf("footer %q at %v, want %q at Info", s.text, s.level, want)
	}
}

// Q7: a folder that is a repository of its own is staged by git as one entry, a gitlink, and none of its files: the
// result says so at Warn, since the user may have meant the files.
func TestStagingAnEmbeddedRepositoryIsSaidAtWarn(t *testing.T) {
	r := repoWith(t, "a.txt")
	inner := r.Path("inner")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	rawGit(t, r, "-C", inner, "init", "-q")
	if err := os.WriteFile(r.Path("inner", "f.txt"), []byte("f\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rawGit(t, r, "-C", inner, "add", "f.txt")
	rawGit(t, r, "-C", inner, "commit", "-q", "-m", "inner")

	f := newFlow(t, fileRowAt(t, openedWritable(t, r.Root), areaUntracked, "inner/"))
	s := spaceOn(f)
	if !s.started || s.res.Outcome != OutcomeDone {
		t.Fatalf("started %v, outcome %v, footer %q", s.started, s.res.Outcome, s.text)
	}
	if got := indexOf(t, r); !strings.Contains(got, "160000") || strings.Contains(got, "inner/f.txt") {
		t.Errorf("the index is not a gitlink alone:\n%s", got)
	}
	if want := "Staged inner/ as an embedded repository, not as its files"; s.text != want || s.level != components.LevelWarning {
		t.Errorf("footer %q at %v, want %q at Warn", s.text, s.level, want)
	}
}

// Criterion 2: a name that looks like an option, a glob or a pathspec is a file name. Each is staged alone and unstaged
// alone, whatever the other files are called.
func TestHostileNamesAreStagedLiterally(t *testing.T) {
	// the last four are the names a terminal cannot show as they are: a line feed, a leading and a trailing space, bytes that
	// are not UTF-8 (review of GG-31, point 5)
	names := []string{"-x", "*", "?", "[", "a b", ":(top)x", ":/x", "HEAD", "--", "-",
		"line\nbreak", " leading", "trailing ", "bad\xff\xfeutf8"}
	for _, name := range names {
		t.Run("stage "+fmt.Sprintf("%q", name), func(t *testing.T) {
			// a file cannot be called :/x: the form is a folder called : holding x (docs/measurements/2026-12-11-stage-unstage.md,
			// add-literal), which the Changes level lists as the folder ":/"
			row := name
			if name == ":/x" {
				row = ":/"
			}
			r := repoWith(t, "keep.txt")
			r.WriteFile(name, "hostile\n")
			r.WriteFile("decoy.txt", "decoy\n")
			spies := countStages(t)
			f := newFlow(t, fileRowAt(t, openedWritable(t, r.Root), areaUntracked, row))
			s := spaceOn(f)
			if !s.started || s.res.Outcome != OutcomeDone {
				t.Fatalf("started %v, outcome %v, footer %q", s.started, s.res.Outcome, s.text)
			}
			if specs := spies.all(); len(specs) != 1 || !slices.Equal(specs[0].Paths, []string{row}) || len(specs[0].Revs) != 0 {
				t.Errorf("git was started with %+v", specs)
			}
			if got := stagedOf(t, r); len(got) != 1 || got[0] != "A  "+name {
				t.Errorf("staged = %q, want only %q", got, name)
			}
			if !slices.Contains(porcelain(t, r), "?? decoy.txt") {
				t.Errorf("the decoy was staged: %q", porcelain(t, r))
			}
		})
		t.Run("unstage "+fmt.Sprintf("%q", name), func(t *testing.T) {
			r := repoWith(t, "keep.txt")
			r.WriteFile(name, "hostile\n")
			r.WriteFile("other.txt", "other\n")
			literalAdd(t, r, name, "other.txt")
			f := newFlow(t, fileRowAt(t, openedWritable(t, r.Root), areaStaged, name))
			s := spaceOn(f)
			if !s.started || s.res.Outcome != OutcomeDone {
				t.Fatalf("started %v, outcome %v, footer %q", s.started, s.res.Outcome, s.text)
			}
			if got := stagedOf(t, r); len(got) != 1 || got[0] != "A  other.txt" {
				t.Errorf("staged = %q, want only other.txt", got)
			}
		})
	}
}

// Q9: the cursor does not follow the file into its new area: it goes to the next file of the area the file left, so a
// series is staged with the keyboard alone; at the end of the area it stays on the last row.
func TestTheCursorStaysInPlaceAfterSpace(t *testing.T) {
	r := repoWith(t, "a.txt", "b.txt", "c.txt")
	for _, n := range []string{"a.txt", "b.txt", "c.txt"} {
		r.WriteFile(n, "changed "+n+"\n")
	}
	f := newFlow(t, fileRowAt(t, openedWritable(t, r.Root), areaUnstaged, "a.txt"))
	for i, want := range []string{"Unstaged b.txt", "Unstaged c.txt"} {
		if s := spaceOn(f); !s.started || s.res.Outcome != OutcomeDone {
			t.Fatalf("stage %d: started %v, footer %q", i+1, s.started, s.text)
		}
		if got := selectedFile(f.m); got != want {
			t.Errorf("after stage %d the cursor is on %q, want %q", i+1, got, want)
		}
	}
	if s := spaceOn(f); !s.started {
		t.Fatalf("the last stage did not start: %q", s.text)
	}
	rows := f.m.changes.Visible()
	if got, ok := f.m.changes.Selected(); !ok || got.all || got.Area != areaStaged || got.File.Path != rows[len(rows)-1].File.Path {
		t.Errorf("after the last stage the cursor is on %q, want the last row, a staged one", selectedFile(f.m))
	}

	// unstaging: the rows below move up, so the cursor is where it was
	f = newFlow(t, fileRowAt(t, f.m, areaStaged, "a.txt"))
	if s := spaceOn(f); !s.started {
		t.Fatalf("unstage did not start: %q", s.text)
	}
	if got := selectedFile(f.m); got != "Staged b.txt" {
		t.Errorf("after an unstage the cursor is on %q, want Staged b.txt", got)
	}
}

// Rule 110: the key reads nothing (Update starts no git command), and the list is read again by message after the result,
// the status alone.
func TestTheListIsReadAgainByMessageAndUpdateReadsNothing(t *testing.T) {
	r := repoWith(t, "a.txt")
	r.WriteFile("a.txt", "changed\n")
	m := fileRowAt(t, openedWritable(t, r.Root), areaUnstaged, "a.txt")
	f := newFlow(t, m)

	var events []gitreadEvent
	stop := observeReads(&events)
	_, cmd := press(t, f.m, keymap.Space)
	stop()
	if len(events) != 0 {
		t.Fatalf("Update started %d git command(s) for the key: %+v", len(events), events)
	}
	if cmd == nil {
		t.Fatal("space returned nothing")
	}

	f.key(keymap.Space)
	if !f.started() {
		text, _ := f.said()
		t.Fatalf("nothing started: %q", text)
	}
	// the result of the write comes first (its own check reads the repository in the same Cmd), then the view reads
	res := f.run.work().(GitOpResultMsg)
	stop = observeReads(&events)
	f.m = f.g.settle(f.m, res)
	stop()
	var subs []string
	for _, e := range events {
		if e.Done {
			subs = append(subs, e.Sub)
		}
	}
	if !slices.Equal(subs, []string{"status"}) {
		t.Errorf("after the result the view read %q, want the status alone", subs)
	}
}

// The header names the same keys on every row of the level (Rule 130): only what is greyed changes.
func TestTheHeaderKeysDoNotChangeFromOneRowToAnother(t *testing.T) {
	r := conflictWorld(t)
	r.WriteFile("staged.txt", "s\n")
	literalAdd(t, r, "staged.txt")
	r.WriteFile("new.txt", "n\n")
	m := onLevel(t, openedWritable(t, r.Root), keymap.GitChanges)
	var first []string
	for i := range m.changes.Visible() {
		m.changes.SetCursor(i)
		keys := testutil.ShortcutKeys(m.GetShortcuts())
		if first == nil {
			first = keys
			continue
		}
		if !slices.Equal(keys, first) {
			t.Errorf("row %d (%s): keys %q, the first row has %q", i, selectedFile(m), keys, first)
		}
	}
	if !testutil.HasShortcut(m.GetShortcuts(), keymap.Space) {
		t.Error("space is not in the header at the Changes level")
	}
}

// conflictWorld is a repository in the middle of a merge that conflicts on c.txt.
func conflictWorld(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := gitrepo.New(t)
	r.CommitFile("c.txt", "base\n", "add c")
	r.Git("checkout", "-q", "-b", "other")
	r.CommitFile("c.txt", "other\n", "other side")
	r.Git("checkout", "-q", "main")
	r.CommitFile("c.txt", "main\n", "main side")
	if res := r.Try("merge", "other"); res.Err == nil {
		t.Fatal("the merge did not conflict")
	}
	return r
}

// the text a stage says, as the registry helpers say it: the tests above spell the sentences, this keeps the two in step.
func TestTheSentencesOfTheViewAreTheOnesOfTheRegistryHelpers(t *testing.T) {
	file := func(area gitgraph.StageArea, letters string, path string) gitgraph.StageRow {
		return gitgraph.StageRow{Area: area, File: statusFile(letters, path)}
	}
	if got := gitgraph.StagedSentence(file(gitgraph.AreaUnstaged, ".M", "a.txt")); got != "Staged a.txt" {
		t.Errorf("StagedSentence = %q", got)
	}
	if got := gitgraph.UnstagedSentence(file(gitgraph.AreaStaged, "M.", "a.txt")); got != "Unstaged a.txt" {
		t.Errorf("UnstagedSentence = %q", got)
	}
	if got := gitgraph.StagedAllSentence(3); got != "Staged 3 files" {
		t.Errorf("StagedAllSentence = %q", got)
	}
}
