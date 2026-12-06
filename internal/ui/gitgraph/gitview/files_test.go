package gitview

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// GG-41: `enter` on a commit lists the files it changed, `enter` on a file shows that file's diff, and
// `esc` goes back to the commits.

// commitAll records the changes of the work tree as one commit.
func commitAll(t *testing.T, r *gitrepo.Repo, message string) {
	t.Helper()
	r.Git("add", "-A")
	r.Git("commit", "-q", "--allow-empty", "-m", message)
}

// listed presses enter on the commit under the cursor and runs the read.
func listed(t *testing.T, m Model) Model {
	t.Helper()
	next, cmd := press(t, m, "enter")
	return drive(t, next, cmd)
}

// fileRows is the rows of the list, the entry for the whole commit included.
func fileRows(m Model) []fileRow {
	if m.files == nil {
		return nil
	}
	return m.files.table.Visible()
}

// onFile puts the cursor of the list on the row of a path.
func onFile(t *testing.T, m Model, path string) Model {
	t.Helper()
	for i, row := range fileRows(m) {
		if !row.all && row.File.Path == path {
			m.files.table.SetCursor(i)
			return m
		}
	}
	t.Fatalf("no row for %q in %v", path, fileRows(m))
	return m
}

// withFiles replaces the read of the files.
func withFiles(m Model, read func(ctx context.Context, repo string, req gitread.CommitFilesRequest) (gitread.CommitFiles, error)) Model {
	m.reads.files = read
	return m
}

func TestEnterOnACommitListsItsFilesAndTheFirstRowIsTheWholeCommit(t *testing.T) {
	r := newRepo(t)
	r.WriteFile("src/c.txt", "the third file\n")
	r.WriteFile("src/d.txt", "the fourth file\n")
	r.WriteFile("README.md", "# changed\n")
	r.Git("rm", "-q", "src/b.txt")
	commitAll(t, r, "several files")
	m := opened(t, r.Root)

	m = listed(t, m)
	if !m.onFiles() || m.Level() != keymap.GitGraph {
		t.Fatal("enter did not open the files")
	}
	rows := fileRows(m)
	if len(rows) != 5 || !rows[0].all || rows[0].path != "All files" {
		t.Fatalf("rows: %+v", rows)
	}
	want := map[string]byte{"README.md": 'M', "src/b.txt": 'D', "src/c.txt": 'A', "src/d.txt": 'A'}
	for _, row := range rows[1:] {
		if want[row.File.Path] != row.File.Status || !strings.HasPrefix(row.what, string(row.File.Status)+" ") {
			t.Errorf("%+v", row)
		}
		delete(want, row.File.Path)
	}
	if len(want) != 0 {
		t.Errorf("not listed: %v", want)
	}
	if cur := m.files.table.Cursor(); cur != 0 {
		t.Errorf("the cursor is on row %d, want the entry for the whole commit", cur)
	}
	screen := stripANSI(screen(m))
	for _, w := range []string{"Status", "Path", "All files", "M modified", "D deleted", "A added", "src/c.txt", "Commit " + m.files.short + " changed 4 files"} {
		if !strings.Contains(screen, w) {
			t.Errorf("the screen lacks %q:\n%s", w, screen)
		}
	}
	// the header counts the files, not the entry for the whole commit, and the tab row stays on Graph
	var count string
	for _, h := range m.GetHeaderInfo("") {
		if h.Key == "Files" {
			count = h.Value
		}
	}
	if count != "4" {
		t.Errorf("the header counts %q files, want 4", count)
	}
	if testutil.ShortcutDisabled(m.GetShortcuts(), "enter") {
		t.Error("enter is greyed on a file")
	}
}

func TestTheListIsReadWhenEnterIsPressedAndNeverAtTheOpening(t *testing.T) {
	r := newRepo(t)
	isolate(t)
	var reads atomic.Int64
	read := func(ctx context.Context, repo string, req gitread.CommitFilesRequest) (gitread.CommitFiles, error) {
		reads.Add(1)
		return gitread.ReadCommitFiles(ctx, repo, req)
	}
	m := withFiles(sized(New(r.Root)), read)
	m = drive(t, m, m.Init())
	if reads.Load() != 0 {
		t.Fatalf("the opening read the files of a commit %d times", reads.Load())
	}
	next, cmd := press(t, m, "enter")
	if reads.Load() != 0 || !next.files.reading {
		t.Fatal("Update read the files itself (Rule 110)")
	}
	if got := stripANSI(next.RenderFooter(testWidth)); !strings.Contains(got, noteReadingFiles) || !next.WantsBlink() {
		t.Errorf("the footer does not say the list is read, with the dot: %q", got)
	}
	if body := stripANSI(next.Render()); !strings.Contains(body, "Status") || !strings.Contains(body, "Path") {
		t.Errorf("the body is not the table while it loads:\n%s", body)
	}
	next = drive(t, next, cmd)
	if reads.Load() != 1 || next.files.reading {
		t.Errorf("%d reads, reading=%v", reads.Load(), next.files.reading)
	}
	// moving, filtering, ctrl+r and the way back read no list
	for _, key := range []string{"down", "up", "ctrl+r", "esc"} {
		next = pressed(t, next, key)
	}
	if reads.Load() != 1 {
		t.Errorf("%d reads of the files", reads.Load())
	}
}

func TestEnterOnAFileOpensThatFileDiffOnlyAndEscComesBackToTheList(t *testing.T) {
	r := newRepo(t)
	r.WriteFile("src/c.txt", "the third file\n")
	r.WriteFile("src/d.txt", "the fourth file\n")
	commitAll(t, r, "adds c and d")
	m := onFile(t, listed(t, opened(t, r.Root)), "src/d.txt")

	m, src := diffOf(t, m)
	if src.req.Path != "src/d.txt" || src.req.From != "" || src.req.Target != gitread.DiffCommit || src.req.Commit != r.Head() {
		t.Errorf("request %+v", src.req)
	}
	if !strings.Contains(src.Name(), "src/d.txt") || !strings.Contains(src.Name(), r.Head()[:8]) {
		t.Errorf("name %q", src.Name())
	}
	text, _ := textOf(t, src)
	if !strings.Contains(text, "+the fourth file") || strings.Contains(text, "the third file") || strings.Count(text, "diff --git") != 1 {
		t.Errorf("the diff of that file only was expected:\n%s", text)
	}

	// the whole commit: the first row
	m.files.table.SetCursor(0)
	_, whole := diffOf(t, m)
	if whole.req.Path != "" || whole.Name() != "commit "+r.Head()[:8] {
		t.Errorf("the whole commit: %+v %q", whole.req, whole.Name())
	}
	if text, _ := textOf(t, whole); !strings.Contains(text, "src/c.txt") || !strings.Contains(text, "src/d.txt") {
		t.Errorf("the whole commit:\n%s", text)
	}

	// esc closes the list and the commit is under the cursor
	back := pressed(t, m, "esc")
	if back.onFiles() || back.files != nil {
		t.Error("esc left the list open")
	}
	if row, ok := back.graph.Selected(); !ok || row.Commit.Hash != r.Head() {
		t.Errorf("the cursor of the commits moved: %+v", row)
	}
}

func TestARenameNamesBothHalvesAndACopyOnlyTheNewName(t *testing.T) {
	r := newRepo(t)
	body := strings.Repeat("a line long enough to be found again after a move\n", 12)
	r.CommitFile("old.txt", body, "to be renamed")
	r.CommitFile("source.txt", body+"one\n", "to be copied")
	r.Git("mv", "old.txt", "new name.txt")
	r.WriteFile("source.txt", body+"one\ntwo\n")
	r.WriteFile("copy.txt", body+"one\n")
	commitAll(t, r, "rename and copy")
	m := listed(t, opened(t, r.Root))

	var renamed, copied fileRow
	for _, row := range fileRows(m) {
		switch row.File.Status {
		case 'R':
			renamed = row
		case 'C':
			copied = row
		}
	}
	if !strings.Contains(renamed.path, "old.txt → new name.txt") || !strings.Contains(renamed.what, "renamed") || !strings.HasSuffix(renamed.what, "%") {
		t.Errorf("rename: %+v", renamed)
	}
	if !strings.Contains(copied.path, "source.txt → copy.txt") || !strings.Contains(copied.what, "copied") {
		t.Errorf("copy: %+v", copied)
	}
	_, src := diffOf(t, onFile(t, m, "new name.txt"))
	if src.req.Path != "new name.txt" || src.req.From != "old.txt" {
		t.Errorf("a rename asks for both names: %+v", src.req)
	}
	if text, _ := textOf(t, src); !strings.Contains(text, "deleted file mode") || !strings.Contains(text, "new file mode") {
		t.Errorf("both halves of the rename were expected:\n%s", text)
	}
	_, src = diffOf(t, onFile(t, m, "copy.txt"))
	if src.req.Path != "copy.txt" || src.req.From != "" {
		t.Errorf("a copy asks for the new name only: %+v", src.req)
	}
	// so the diff shows the whole file as added: the old name is not in the request
	if text, _ := textOf(t, src); !strings.Contains(text, "new file mode") || strings.Contains(text, "source.txt") {
		t.Errorf("a copy opens the diff of an added file:\n%s", text)
	}
}

func TestABinaryAFileOfTypeChangeAndASubmoduleAreChosenLikeAnyOther(t *testing.T) {
	skip.OnWindows(t, "a symbolic link needs a privilege there")
	r := gitrepo.WithSubmodule(t)
	r.CommitFile("bin.dat", "a\x00b\n", "binary")
	r.CommitFile("gone.txt", "bye\n", "to delete")
	r.CommitFile("link-me.txt", "plain\n", "to become a link")
	r.WriteFile("bin.dat", "a\x00c\n")
	r.Git("rm", "-q", "gone.txt", "link-me.txt")
	if err := os.Symlink("bin.dat", filepath.Join(r.Root, "link-me.txt")); err != nil {
		t.Fatal(err)
	}
	r.Submodules["libs/sub"].CommitFile("lib2.txt", "x\n", "moves the submodule")
	commitAll(t, r, "binary, deletion, type change and a submodule")
	m := listed(t, opened(t, r.Root))
	for path, want := range map[string]string{
		"bin.dat": "Binary files", "gone.txt": "deleted file mode", "link-me.txt": "new file mode 120000", "libs/sub": "Subproject commit",
	} {
		_, src := diffOf(t, onFile(t, m, path))
		if text, _ := textOf(t, src); !strings.Contains(text, want) {
			t.Errorf("%s: %q not in\n%s", path, want, text)
		}
	}
	for _, row := range fileRows(m) {
		if row.File.Path == "link-me.txt" && row.File.Status != 'T' {
			t.Errorf("type change: %+v", row)
		}
	}
}

// the names of a repository are text to show and file names to give, from the list to the viewer
func TestHostileNamesAreShownAsTextAndGivenAsFileNames(t *testing.T) {
	skip.OnWindows(t, "a file name cannot hold these characters")
	r := newRepo(t)
	out := filepath.Join(t.TempDir(), "x")
	names := []string{"-x", "--output=" + out, ":(top)f", "*", "é à 日本語.txt", "esc\x1b[2Jseq.txt", "line\nfeed.txt",
		"bidi\u202e.txt", strings.Repeat("d/", 100) + strings.Repeat("n", 90)}
	for _, n := range names {
		r.WriteFile(n, "content of the file\n")
	}
	commitAll(t, r, "awkward names")
	m := listed(t, opened(t, r.Root))

	shown := screen(m)
	for _, bad := range []string{"\x1b[2J", "\u202e"} {
		if strings.Contains(shown, bad) {
			t.Errorf("an escape sequence of the repository reached the screen: %q", bad)
		}
	}
	for _, row := range fileRows(m) {
		if strings.ContainsAny(row.path, "\x1b\n\u202e") {
			t.Errorf("the cell holds control characters: %q", row.path)
		}
	}
	for _, n := range names {
		_, src := diffOf(t, onFile(t, m, n))
		if src.req.Path != n {
			t.Errorf("the request names %q, want %q", src.req.Path, n)
		}
		text, _ := textOf(t, src)
		if strings.Count(text, "diff --git") != 1 || !strings.Contains(text, "+content of the file") {
			t.Errorf("%q: the diff of that file only was expected:\n%s", n, text)
		}
	}
	if _, err := os.Stat(out); err == nil {
		t.Errorf("%s was written", out)
	}
}

func TestAnEmptyCommitKeepsTheEntryForTheWholeCommitAndARootCommitListsWhatItAdded(t *testing.T) {
	r := newRepo(t)
	commitAll(t, r, "nothing changed")
	m := opened(t, r.Root)
	m = listed(t, m)
	if rows := fileRows(m); len(rows) != 1 || !rows[0].all {
		t.Errorf("an empty commit lists only the entry for the whole commit: %v", rows)
	}
	if got := stripANSI(screen(m)); !strings.Contains(got, "changed no file") || !strings.Contains(got, "Status") || !strings.Contains(got, "All files") {
		t.Errorf("an empty commit says nothing, or has no table:\n%s", got)
	}
	// the entry opens the diff of the whole commit, which says there is nothing in it
	_, src := diffOf(t, m)
	if text, notes := textOf(t, src); text != "" || !slices.Contains(notes, noteDiffEmpty) {
		t.Errorf("the diff of an empty commit: %q %q", text, notes)
	}
	// the root commit lists what it added
	m = pressed(t, m, "esc")
	m.graph.SetCursor(len(m.graph.Visible()) - 1)
	m = listed(t, m)
	if rows := fileRows(m); len(rows) < 2 || rows[1].File.Status != 'A' {
		t.Errorf("root commit: %+v", rows)
	}
}

func TestACommitOverTheCapSaysHowManyFilesAreNotShown(t *testing.T) {
	r := newRepo(t)
	for i := 0; i < 8; i++ {
		r.WriteFile("many/f"+string(rune('a'+i))+".txt", "x\n")
	}
	commitAll(t, r, "eight files")
	m := withFiles(opened(t, r.Root), func(ctx context.Context, repo string, req gitread.CommitFilesRequest) (gitread.CommitFiles, error) {
		req.MaxFiles = 3
		return gitread.ReadCommitFiles(ctx, repo, req)
	})
	m = listed(t, m)
	if n := len(fileRows(m)); n != 4 {
		t.Errorf("%d rows, want the entry and 3 files", n)
	}
	if got := footerText(m); !strings.Contains(got, "changed 8 files — 5 not shown") {
		t.Errorf("footer %q", got)
	}
	// the entry still opens the whole commit
	m.files.table.SetCursor(0)
	_, src := diffOf(t, m)
	if text, _ := textOf(t, src); strings.Count(text, "diff --git") != 8 {
		t.Errorf("the whole commit has 8 files:\n%s", text)
	}
	// a read that was cut says the count is a lower bound
	c := &commitFiles{short: "1a2b3c4d", table: newFilesTable()}
	c.set(gitread.CommitFiles{Files: make([]gitread.CommitFile, 3), Total: 40, Truncated: true})
	if got := c.note(); got != "Commit 1a2b3c4d changed more than 40 files — only the first 3 are listed" {
		t.Errorf("note %q", got)
	}
}

func TestAStaleAnswerIsIgnoredAndEscCancelsTheRead(t *testing.T) {
	r := newRepo(t)
	m := opened(t, r.Root)
	started, ended := make(chan struct{}), make(chan struct{})
	m = withFiles(m, func(ctx context.Context, _ string, _ gitread.CommitFilesRequest) (gitread.CommitFiles, error) {
		close(started)
		<-ctx.Done()
		close(ended)
		return gitread.CommitFiles{}, ctx.Err()
	})
	next, cmd := press(t, m, "enter")
	answer := make(chan CommitFilesReadMsg, 1)
	go func() { answer <- cmd().(CommitFilesReadMsg) }()
	<-started

	// an answer of another read is not the list's
	stale, _ := feed(t, next, CommitFilesReadMsg{seq: next.files.seq + 1, Files: gitread.CommitFiles{Files: []gitread.CommitFile{{Status: 'A', Path: "x"}}, Total: 1}})
	if len(fileRows(stale)) != 0 || !stale.files.reading {
		t.Errorf("a stale answer was taken: %+v", fileRows(stale))
	}
	// esc ends the read and goes back to the commits
	back, bcmd := press(t, next, "esc")
	if back.onFiles() {
		t.Error("esc left the list open")
	}
	if _, left := testutil.MsgOf[LeaveMsg](bcmd); left {
		t.Error("esc left the view: it closes the list first")
	}
	<-ended
	late := <-answer
	if after, _ := feed(t, back, late); after.files != nil {
		t.Error("the answer of a cancelled read opened the list")
	}
	// and a list opened since is not changed by it either
	again, _ := press(t, back, "enter")
	if again, _ = feed(t, again, late); !again.files.reading {
		t.Error("the answer of the first read settled the second")
	}
}

func TestAFailedReadSaysSoAndStaysATable(t *testing.T) {
	r := newRepo(t)
	m := opened(t, r.Root)
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"git":            {errors.New("fatal: bad object"), "Cannot read the files of this commit — "},
		"partial clone":  {gitread.ErrWouldFetch, "Diff needs objects from the remote"},
		"unexpected out": {gitread.ErrUnexpectedOutput, "git printed something this view does not know"},
	} {
		t.Run(name, func(t *testing.T) {
			f := withFiles(m, func(context.Context, string, gitread.CommitFilesRequest) (gitread.CommitFiles, error) {
				return gitread.CommitFiles{}, tc.err
			})
			f = listed(t, f)
			got := footerText(f)
			if !strings.Contains(got, tc.want) || !strings.Contains(stripANSI(f.Render()), "Status") {
				t.Errorf("footer %q, body\n%s", got, f.Render())
			}
			if back := pressed(t, f, "esc"); back.files != nil {
				t.Error("esc does not close a list that failed")
			}
		})
	}
}

func TestTabClosesTheListAndTheFilterOnlyCoversItsRows(t *testing.T) {
	r := newRepo(t)
	r.WriteFile("src/c.txt", "c\n")
	r.WriteFile("docs/d.txt", "d\n")
	commitAll(t, r, "two files")
	m := listed(t, opened(t, r.Root))

	m = pressed(t, m, "/")
	if !m.InEditMode() {
		t.Fatal("/ did not open the filter of the list")
	}
	for _, k := range "docs" {
		m = pressed(t, m, string(k))
	}
	m = pressed(t, m, "enter")
	if rows := fileRows(m); len(rows) != 1 || rows[0].File.Path != "docs/d.txt" {
		t.Errorf("the filter left %+v", rows)
	}
	// the Graph level's own filter bar is untouched
	if m.graph.FilterBar().SearchQuery() != "" {
		t.Error("the filter of the commits holds the query of the list")
	}
	m = pressed(t, m, "esc") // the filter first? the filter is applied, esc closes the list
	if m.files != nil {
		t.Error("esc did not close the list")
	}
	m = listed(t, m)
	m = pressed(t, m, "tab")
	if m.files != nil || m.Level() != keymap.GitChanges {
		t.Errorf("tab: files %v, level %s", m.files != nil, m.Level())
	}
}

func TestARefreshKeepsTheListOfACommit(t *testing.T) {
	r := newRepo(t)
	m := listed(t, opened(t, r.Root))
	hash := m.files.hash
	m = pressed(t, m, "ctrl+r")
	if h, _, ok := m.CommitFiles(); !ok || h != hash {
		t.Errorf("a refresh dropped the list: %q %v", h, ok)
	}
	if got := stripANSI(screen(m)); !strings.Contains(got, "All files") {
		t.Errorf("the list is gone from the screen:\n%s", got)
	}
}

// a partial clone that would download an object: the key is greyed with the reason and nothing starts
func TestEnterOnACommitOfAPartialCloneIsGreyed(t *testing.T) {
	m := openedWith(t, newRepo(t).Root, okGit("2.40.0"))
	m.haveState, m.facts.State = true, gitread.RepoState{Partial: true}
	next, cmd := press(t, m, "enter")
	if !testutil.ShortcutDisabled(m.GetShortcuts(), "enter") || next.files != nil || cmd == nil {
		t.Fatalf("enter on a partial clone: greyed=%v", testutil.ShortcutDisabled(m.GetShortcuts(), "enter"))
	}
	if !strings.Contains(next.footer.Text(), "Diff needs objects from the remote") {
		t.Errorf("footer %q", next.footer.Text())
	}
}

// ctrl+r while the list is being read starts a new generation of reads for the repository, and the list's
// read goes on: the files of a commit hash do not depend on the generation.
func TestARefreshWhileTheListIsReadDoesNotEndItsRead(t *testing.T) {
	r := newRepo(t)
	r.WriteFile("src/c.txt", "c\n")
	commitAll(t, r, "adds c")
	m := opened(t, r.Root)
	release := make(chan struct{})
	var ended atomic.Bool
	m = withFiles(m, func(ctx context.Context, repo string, req gitread.CommitFilesRequest) (gitread.CommitFiles, error) {
		<-release
		ended.Store(ctx.Err() != nil)
		return gitread.ReadCommitFiles(ctx, repo, req)
	})
	next, cmd := press(t, m, "enter")
	answer := make(chan tea.Msg, 1)
	go func() { answer <- cmd() }()

	for name, msg := range map[string]tea.Msg{
		"ctrl+r": testutil.Key("ctrl+r"),
		"focus":  shared.TerminalFocusMsg{Focused: true, Resume: true},
	} {
		var refresh tea.Cmd
		next, refresh = feed(t, next, msg)
		if refresh == nil {
			t.Fatalf("%s started no refresh", name)
		}
		next = drive(t, next, refresh)
		if next.files == nil || !next.files.reading {
			t.Fatalf("%s: the list is gone or no longer reading", name)
		}
	}
	close(release)
	next, _ = feed(t, next, (<-answer))
	if ended.Load() {
		t.Error("the refresh ended the read of the list")
	}
	if rows := fileRows(next); len(rows) != 2 || !rows[0].all || rows[1].File.Path != "src/c.txt" {
		t.Errorf("the list after a refresh: %+v", rows)
	}
	if got := footerText(next); !strings.Contains(got, "changed 1 file") || strings.Contains(got, "changed no file") {
		t.Errorf("footer %q", got)
	}
}

// A read of the list that ends without an answer while the list is open is never "changed no file".
func TestACancelledReadOfAnOpenListIsNotAnEmptyCommit(t *testing.T) {
	m := opened(t, newRepo(t).Root)
	m = withFiles(m, func(ctx context.Context, _ string, _ gitread.CommitFilesRequest) (gitread.CommitFiles, error) {
		return gitread.CommitFiles{}, context.Canceled
	})
	m = listed(t, m)
	got := footerText(m)
	if strings.Contains(got, "changed no file") || !strings.Contains(got, "interrupted") {
		t.Errorf("footer %q", got)
	}
	if m.files == nil || m.files.loaded {
		t.Error("the list took an answer that was not one")
	}
}

// The risk of a partial clone is not known before the kind of the repository is: until then the key is
// greyed, with its reason, and starts nothing.
func TestEnterWaitsForTheKindOfTheRepositoryBeforeItListsOrShowsAnything(t *testing.T) {
	isolate(t)
	m := sized(New(newRepo(t).Root))
	page := gitread.CommitPage{Commits: []gitread.Commit{{Hash: strings.Repeat("a", 40), Subject: "one"}}}
	m, _ = feed(t, m, enteredMsg{})
	m, _ = feed(t, m, FactsReadMsg{gen: m.gen})
	m, _ = feed(t, m, CommitsReadMsg{gen: m.gen, Page: page})
	if m.haveState {
		t.Fatal("the state is known")
	}
	if !testutil.ShortcutDisabled(m.GetShortcuts(), "enter") {
		t.Error("enter is lit before the kind of the repository is known")
	}
	next, cmd := press(t, m, "enter")
	if next.files != nil || !strings.Contains(next.footer.Text(), reasonStateUnread.Text) {
		t.Errorf("enter listed before the state: files %v, footer %q", next.files != nil, next.footer.Text())
	}
	if _, ok := testutil.MsgOf[CommitFilesReadMsg](cmd); ok {
		t.Error("a read started")
	}
}
