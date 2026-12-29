package gitview

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	uiviewer "github.com/anthnel/devdesk/internal/ui/viewer"
	"github.com/anthnel/devdesk/internal/viewer"
)

// GG-19: `enter` on a commit or on a file shows its diff in the document viewer, read-only, with
// what the repository holds neutralised and nothing of the repository run.

// diffOf presses enter on the row under the cursor and returns the source the view hands the
// router, or fails when it asks for nothing.
func diffOf(t *testing.T, m Model) (Model, *DiffSource) {
	t.Helper()
	next, cmd := press(t, m, "enter")
	open, ok := testutil.MsgOf[uiviewer.OpenRequestMsg](cmd)
	if !ok {
		t.Fatalf("enter asked for no document (footer %q)", next.footer.Text())
	}
	src, ok := open.Source.(*DiffSource)
	if !ok {
		t.Fatalf("the document is a %T, want a DiffSource", open.Source)
	}
	return next, src
}

// commitDiffOf opens the files of the commit under the cursor, reads them and opens the diff of the first
// row, which is the whole commit: what `enter` on a commit was before the list of files existed.
func commitDiffOf(t *testing.T, m Model) (Model, *DiffSource) {
	t.Helper()
	next, cmd := press(t, m, "enter")
	return diffOf(t, drive(t, next, cmd))
}

// loaded is what the viewer holds once it has read a source, as the router builds it.
func loaded(t *testing.T, src viewer.Source) uiviewer.Model {
	t.Helper()
	isolate(t)
	v := uiviewer.NewWithSource(nil, src)
	v.OriginView = command.ViewGit
	next, _ := v.Update(tea.WindowSizeMsg{Width: testWidth, Height: testHeight})
	v = next.(uiviewer.Model)
	for _, msg := range testutil.Msgs(v.Init()) {
		next, _ = v.Update(msg)
		v = next.(uiviewer.Model)
	}
	return v
}

// shown is the screen of the viewer without its styling.
func shown(v uiviewer.Model) string {
	return ansi.Strip(v.Render() + "\n" + v.RenderFooter(testWidth))
}

// textOf loads a source and returns its text and notes.
func textOf(t *testing.T, src *DiffSource) (string, []string) {
	t.Helper()
	data, notes, err := src.LoadAnnotated()
	if err != nil {
		t.Fatalf("LoadAnnotated: %v", err)
	}
	return string(data), notes
}

// atRow puts the cursor of the Changes level on the row of an area and a path.
func atRow(t *testing.T, m Model, a area, path string) Model {
	t.Helper()
	m = onLevel(t, m, keymap.GitChanges)
	for i, row := range m.changes.Visible() {
		if row.Area == a && row.File.Path == path {
			m.changes.SetCursor(i)
			return m
		}
	}
	t.Fatalf("no %s row for %q in %v", a, path, m.changes.Visible())
	return m
}

// A commit opens as a document named after it, of the kind diff, read against its first parent.
func TestEnterOnACommitOpensItsDiffInTheViewer(t *testing.T) {
	r := newRepo(t)
	r.CommitFile("src/c.txt", "the third file\n", "adds c")
	m := opened(t, r.Root)
	if testutil.ShortcutDisabled(m.GetShortcuts(), "enter") {
		t.Fatal("enter is greyed on a commit")
	}
	m, src := commitDiffOf(t, m)
	if src.Kind() != viewer.KindDiff || src.Name() != "commit "+r.Head()[:8] {
		t.Errorf("source: kind %q name %q", src.Kind(), src.Name())
	}
	text, notes := textOf(t, src)
	if !strings.Contains(text, "b/src/c.txt") || !strings.Contains(text, "+the third file") || strings.Contains(text, "src/b.txt") {
		t.Errorf("the diff of the commit is its own changes against its first parent:\n%s", text)
	}
	if !m.resuming {
		t.Error("the view does not expect to be entered again")
	}
	if len(notes) != 1 || notes[0] != "External diff and textconv are disabled" {
		t.Errorf("notes = %q", notes)
	}
}

// A root commit is compared with nothing: every file is new.
func TestARootCommitIsADiffAgainstNothing(t *testing.T) {
	r := newRepo(t)
	m := opened(t, r.Root)
	last := len(m.graph.Visible()) - 1
	m.graph.SetCursor(last)
	_, src := commitDiffOf(t, m)
	text, _ := textOf(t, src)
	if !strings.Contains(text, "new file mode") || !strings.Contains(text, "README.md") {
		t.Errorf("root commit:\n%s", text)
	}
}

// The viewer shows it coloured and scrollable, with the note in its footer and the header saying
// what it holds.
func TestTheDiffIsColouredScrollableAndSaysWhatItIs(t *testing.T) {
	r := newRepo(t)
	r.WriteFile("README.md", strings.Repeat("a changed line of the readme\n", 200))
	m := atRow(t, opened(t, r.Root), areaUnstaged, "README.md")
	_, src := diffOf(t, m)
	v := loaded(t, src)

	screen := v.Render()
	if !strings.Contains(ansi.Strip(screen), "+a changed line of the readme") {
		t.Errorf("the diff is not on screen:\n%s", ansi.Strip(screen))
	}
	if strings.Contains(ansi.Strip(screen), "diff --git") {
		t.Errorf("the header of the only file is on screen:\n%s", ansi.Strip(screen))
	}
	var plus string
	for _, line := range strings.Split(screen, "\n") {
		if strings.Contains(ansi.Strip(line), "+a changed line") {
			plus = line
			break
		}
	}
	if plus == "" || !strings.Contains(plus, "\x1b[") {
		t.Errorf("an added line carries no colour: %q", plus)
	}
	for _, line := range strings.Split(screen, "\n") {
		if strings.Contains(ansi.Strip(line), "-# ") && line == ansi.Strip(line) {
			t.Errorf("a removed line carries no colour: %q", line)
		}
	}
	// the footer says what the diff is, and the header its format and its length
	if footer := ansi.Strip(v.RenderFooter(testWidth)); !strings.Contains(footer, "External diff and textconv are disabled") {
		t.Errorf("footer: %q", footer)
	}
	var format, lines string
	for _, h := range v.GetHeaderInfo("ctx") {
		switch h.Key {
		case "Format":
			format = h.Value
		case "Lines":
			lines = h.Value
		}
	}
	if format != "diff · whole file" || lines == "" || lines == "0" {
		t.Errorf("header: format %q lines %q", format, lines)
	}
	// scrollable: the end of the document is not the top of it
	before := ansi.Strip(v.Render())
	next, _ := v.Update(testutil.Key("end"))
	v = next.(uiviewer.Model)
	if after := ansi.Strip(v.Render()); after == before {
		t.Error("end did not scroll the diff")
	}
}

// A file changed in the index and in the work tree is two rows, and each shows its own area.
func TestAStagedAndAnUnstagedFileEachShowTheirOwnDiff(t *testing.T) {
	r := newRepo(t)
	r.WriteFile("src/a.txt", "staged change\n")
	r.Git("add", "--", "src/a.txt")
	r.WriteFile("src/a.txt", "staged change\nthen an unstaged one\n")
	m := opened(t, r.Root)

	_, staged := diffOf(t, atRow(t, m, areaStaged, "src/a.txt"))
	if staged.Name() != "src/a.txt (staged)" {
		t.Errorf("name = %q", staged.Name())
	}
	text, _ := textOf(t, staged)
	if !strings.Contains(text, "+staged change") || strings.Contains(text, "then an unstaged one") {
		t.Errorf("the staged diff is the index against HEAD:\n%s", text)
	}

	_, unstaged := diffOf(t, atRow(t, m, areaUnstaged, "src/a.txt"))
	if unstaged.Name() != "src/a.txt (working tree)" {
		t.Errorf("name = %q", unstaged.Name())
	}
	text, _ = textOf(t, unstaged)
	if !strings.Contains(text, "+then an unstaged one") || strings.Contains(text, "-a\n") {
		t.Errorf("the unstaged diff is the work tree against the index:\n%s", text)
	}
}

// A rename in the index shows both halves, whatever the names look like.
func TestAStagedRenameShowsTheRemovalAndTheAddition(t *testing.T) {
	skip.OnWindows(t, "a file name cannot start with a dash there")
	r := newRepo(t)
	r.Git("mv", "--", "README.md", "-renamed.md")
	m := opened(t, r.Root)
	_, src := diffOf(t, atRow(t, m, areaStaged, "-renamed.md"))
	text, _ := textOf(t, src)
	if !strings.Contains(text, "deleted file mode") || !strings.Contains(text, "new file mode") {
		t.Errorf("rename:\n%s", text)
	}
}

// An untracked file has nothing to compare with: the key is greyed with the reason, and nothing is
// asked of the router or of git.
func TestAnUntrackedFileHasNoDiffAndSaysWhy(t *testing.T) {
	r := newRepo(t)
	r.WriteFile("new.txt", "not tracked\n")
	m := atRow(t, opened(t, r.Root), areaUntracked, "new.txt")
	if !testutil.ShortcutDisabled(m.GetShortcuts(), "enter") {
		t.Fatal("enter is lit on an untracked file")
	}
	next, cmd := press(t, m, "enter")
	if _, asked := testutil.MsgOf[uiviewer.OpenRequestMsg](cmd); asked {
		t.Error("an untracked file opened a document")
	}
	if next.footer.Text() != reasonUntrackedNoDiff.Text || next.footer.Level() != components.LevelWarning {
		t.Errorf("footer %q (%v)", next.footer.Text(), next.footer.Level())
	}
	if next.resuming {
		t.Error("a refused key marked the view as left")
	}
}

// A conflicted file shows the diff git gives for it, from the work tree.
func TestAConflictedFileShowsItsDiff(t *testing.T) {
	r := newRepo(t)
	r.Git("switch", "--create", "side")
	r.CommitFile("README.md", "side\n", "side")
	r.Git("switch", "main")
	r.CommitFile("README.md", "main\n", "main")
	if res := r.Try("merge", "side"); res.Err == nil {
		t.Fatal("control: the merge did not conflict")
	}
	m := atRow(t, opened(t, r.Root), areaConflict, "README.md")
	_, src := diffOf(t, m)
	text, _ := textOf(t, src)
	if !strings.Contains(text, "<<<<<<<") || !strings.Contains(text, "README.md") {
		t.Errorf("conflict:\n%s", text)
	}
}

// Enter with no file under the cursor is greyed, and a level with no diff keeps its key greyed. A Changes level with no
// change still has its first row, `All changes (0)` (GG-31), which has no diff: the table's own reason says so.
func TestEnterHasNoDiffWhereThereIsNoRow(t *testing.T) {
	m := onLevel(t, opened(t, newRepo(t).Root), keymap.GitChanges)
	if !testutil.ShortcutDisabled(m.GetShortcuts(), "enter") || reasonOf(m, "enter") != keymap.GitReasonSelectFileForDiff {
		t.Errorf("enter at an empty Changes level: %q", reasonOf(m, "enter"))
	}
	for _, l := range []keymap.GitLevel{keymap.GitBranches, keymap.GitStash} {
		v := onLevel(t, opened(t, newRepo(t).Root), l)
		if _, cmd := press(t, v, "enter"); cmd == nil {
			t.Errorf("enter at %s was refused in silence", l)
		} else if _, asked := testutil.MsgOf[uiviewer.OpenRequestMsg](cmd); asked {
			t.Errorf("enter at %s opened a diff", l)
		}
	}
}

// What a file looks like (a binary one, a submodule that moved) is shown as git says it, and a diff
// over the cap is cut with its length said.
func TestBinaryFilesSubmodulesAndHugeDiffsAreShownAsSuch(t *testing.T) {
	r := gitrepo.WithSubmodule(t)
	r.CommitFile("bin.dat", "a\x00b\n", "binary")
	r.WriteFile("bin.dat", "a\x00c\n")
	r.Submodules["libs/sub"].CommitFile("lib2.txt", "x\n", "moves the submodule")
	r.WriteFile("README.md", strings.Repeat("a line of the new content of this file\n", 80000))
	m := opened(t, r.Root)

	_, src := diffOf(t, atRow(t, m, areaUnstaged, "bin.dat"))
	v := loaded(t, src)
	if !strings.Contains(shown(v), "Binary files a/bin.dat and b/bin.dat differ") {
		t.Errorf("binary:\n%s", shown(v))
	}

	_, src = diffOf(t, atRow(t, m, areaUnstaged, "libs/sub"))
	text, _ := textOf(t, src)
	if !strings.Contains(text, "Subproject commit") {
		t.Errorf("submodule:\n%s", text)
	}

	start := time.Now()
	_, src = diffOf(t, atRow(t, m, areaUnstaged, "README.md"))
	text, notes := textOf(t, src)
	lines := strings.Count(text, "\n")
	if len(text) > gitread.MaxDiffBytes || lines == 0 || len(notes) != 3 || notes[0] != "diff truncated at "+itoa(lines)+" lines" || notes[1] != noteDiffWholeCut {
		t.Errorf("a diff over the cap: %d bytes, %d lines, notes %q", len(text), lines, notes)
	}
	v = loaded(t, src)
	if !strings.Contains(shown(v), "diff truncated at "+itoa(lines)+" lines") {
		t.Errorf("the footer does not say where the diff stops: %q", ansi.Strip(v.RenderFooter(testWidth)))
	}
	t.Logf("a 3 MB diff: read and shown in %v", time.Since(start))
}

func itoa(n int) string { return strconv.Itoa(n) }

// A diff with nothing in it says so.
func TestADiffWithNothingInItSaysSo(t *testing.T) {
	r := newRepo(t)
	r.WriteFile("README.md", "# changed\n")
	m := atRow(t, opened(t, r.Root), areaUnstaged, "README.md")
	_, src := diffOf(t, m)
	r.Git("checkout", "--", "README.md") // back to what it was since the list was read
	text, notes := textOf(t, src)
	if text != "" || len(notes) != 2 || notes[0] != "No differences" {
		t.Errorf("text %q notes %q", text, notes)
	}
}

// A path that starts with a dash, a glob or a magic pathspec is a file name: only that file shows.
func TestAHostilePathIsAFileNameAndOnlyThatFileShows(t *testing.T) {
	skip.OnWindows(t, "a file name cannot hold these characters")
	r := newRepo(t)
	names := []string{"-p", "--stat", "*", ":(top)README.md", ":(glob)**", "a b", "a\x1b[31mred.txt", "tab\there"}
	for _, n := range names {
		r.CommitFile(n, "one\n", "a file called "+n)
	}
	for _, n := range names {
		r.WriteFile(n, "two\n")
	}
	m := opened(t, r.Root)
	for _, n := range names {
		_, src := diffOf(t, atRow(t, m, areaUnstaged, n))
		text, _ := textOf(t, src)
		if !strings.Contains(text, "+two") || strings.Count(text, "diff --git") != 1 {
			t.Errorf("%q: the diff of that file only was expected:\n%s", n, text)
		}
		if strings.ContainsAny(src.Name(), "\x1b\t") && strings.Contains(src.Name(), "\x1b") {
			t.Errorf("the name of the document holds an escape: %q", src.Name())
		}
		if text != strings.ToValidUTF8(text, "") || strings.Contains(text, "\x1b") {
			t.Errorf("%q: the text holds a raw escape: %q", n, text)
		}
	}
	// a long path: more than the 260 characters a Windows path allows, and the diff is right
	deep := strings.Repeat("directory-with-a-long-name/", 11) + "file.txt"
	r.CommitFile(deep, "one\n", "a deep file")
	r.WriteFile(deep, "two\n")
	m = opened(t, r.Root)
	_, src := diffOf(t, atRow(t, m, areaUnstaged, deep))
	text, _ := textOf(t, src)
	if len(deep) < 261 || !strings.Contains(text, "+two") || strings.Count(text, "diff --git") != 1 {
		t.Errorf("a path of %d characters:\n%s", len(deep), text)
	}
	if got := src.Name(); len([]rune(got)) > maxDiffNameCells || !strings.HasSuffix(got, "file.txt (working tree)") {
		t.Errorf("the name of the document is %q", got)
	}
}

// With a diff driver, a textconv and an external diff program that write a sentinel, the diff is
// the one of the raw content and nothing runs: from the Changes level and from the Graph level.
func TestNoProgramOfTheRepositoryRunsForADiff(t *testing.T) {
	for _, v := range []gitrepo.Vector{gitrepo.DiffExternal, gitrepo.Textconv, gitrepo.DiffCommand} {
		for _, via := range []struct {
			name string
			opts []gitrepo.ArmOption
		}{{"local", nil}, {"include", []gitrepo.ArmOption{gitrepo.ViaInclude()}}} {
			t.Run(string(v)+"/"+via.name, func(t *testing.T) {
				r := gitrepo.New(t)
				tr := r.Arm(v, via.opts...)
				tr.Fire()
				tr.SentinelExists(t) // the control: git does start the program for this diff
				tr.Reset()

				m := opened(t, r.Root)
				_, work := diffOf(t, atRow(t, m, areaUnstaged, "README.md"))
				text, notes := textOf(t, work)
				if !strings.Contains(text, "+changed again by the trap") {
					t.Errorf("the work tree diff is not the raw content's:\n%s", text)
				}
				if notes[len(notes)-1] != "External diff and textconv are disabled" {
					t.Errorf("notes = %q", notes)
				}
				if v := loaded(t, work); !strings.Contains(shown(v), "External diff and textconv are disabled") {
					t.Errorf("the viewer does not say it:\n%s", shown(v))
				}

				g := onLevel(t, m, keymap.GitGraph)
				_, commit := commitDiffOf(t, g)
				text, _ = textOf(t, commit)
				if !strings.Contains(text, "+changed by the trap") {
					t.Errorf("the commit diff is not the raw content's:\n%s", text)
				}
				tr.NoSentinel(t)
			})
		}
	}
}

// What a diff holds never reaches the terminal as a sequence: the escape sequences, the
// bidirectional marks, the C1 controls and the carriage returns of a file are shown as text.
func TestTheContentOfADiffIsNeutralisedBeforeItReachesTheTerminal(t *testing.T) {
	r := newRepo(t)
	r.WriteFile("README.md", "clear\x1b[2Jscreen\n"+
		"clipboard\x1b]52;c;QUFB\x07done\n"+
		"title\x1b]0;pwned\x1b\\ok\n"+
		"unterminated\x1b]52;c;QUFB\n"+
		"csi\u009b31mred\u009d0;x\u009cend\n"+
		"bidi\u202egnp.exe\u2066x\n"+
		"crlf line\r\n"+
		"bell\x07 and backspace\x08\n"+
		"bad \xff\xfe bytes\n"+
		"visible after it\n")
	m := atRow(t, opened(t, r.Root), areaUnstaged, "README.md")
	_, src := diffOf(t, m)
	v := loaded(t, src)
	raw := v.Render() + "\n" + v.RenderFooter(testWidth)

	// every escape left is one of the pane's own colours
	own := regexp.MustCompile(`\x1b\[[0-9;:]*m`)
	rest := own.ReplaceAllString(raw, "")
	for _, bad := range []rune{0x1b, 0x07, 0x08, '\r', 0x9b, 0x9d, 0x9c, 0x202e, 0x2066} {
		if strings.ContainsRune(rest, bad) {
			t.Errorf("the screen holds %U", bad)
		}
	}
	if !utf8.ValidString(rest) {
		t.Error("the screen is not UTF-8")
	}
	text := ansi.Strip(raw)
	for _, want := range []string{
		"␛[2Jscreen", "␛]52;c;QUFB␇done", "␛]0;pwned␛\\ok",
		"unterminated␛]52;c;QUFB", "<U+009B>31mred", "<U+202E>gnp.exe<U+2066>x",
		"crlf line␍", "bell␇ and backspace␈",
		"visible after it", // an unterminated sequence swallowed nothing after it
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the screen does not show %q", want)
		}
	}
}

// Reading a diff is the viewer's Cmd and never the view's: Update builds a source and reads nothing
// (Rule 110), the source reads once per load with the context it was given, and a read is one
// command of the Read profile.
func TestKeyPressReadsNothingAndALoadIsOneCommand(t *testing.T) {
	r := newRepo(t)
	r.WriteFile("README.md", "changed\n")
	isolate(t)
	var reads int
	m := sized(New(r.Root))
	m.reads.diff = func(ctx context.Context, repo string, req gitread.DiffRequest) (gitread.Diff, error) {
		reads++
		return gitread.ReadDiff(ctx, repo, req)
	}
	m = drive(t, m, m.Init())
	m = atRow(t, m, areaUnstaged, "README.md")
	m, src := diffOf(t, m)
	if reads != 0 {
		t.Fatalf("pressing enter read %d diffs", reads)
	}

	var events []gitread.Event
	stop := gitread.Observe(func(e gitread.Event) { events = append(events, e) })
	textOf(t, src)
	stop()
	if reads != 1 || gitread.ProcessCount(events) == 0 {
		t.Fatalf("a load: %d reads, %d events", reads, len(events))
	}
	commands := 0
	for _, e := range events {
		if e.Done {
			commands++
		}
	}
	if commands != 1 {
		t.Errorf("a diff started %d git commands, want 1", commands)
	}
	t.Logf("one diff: %d command, %d git processes", commands, gitread.ProcessCount(events))
}

// A failed read says why in a fixed sentence and logs git's words; a refusal to download says so.
func TestAFailedDiffSaysWhyInAFixedSentence(t *testing.T) {
	src := newDiffSource("/repo", gitread.DiffRequest{Target: gitread.DiffWorktree}, "x (working tree)",
		func(context.Context, string, gitread.DiffRequest) (gitread.Diff, error) {
			return gitread.Diff{}, gitread.ErrWouldFetch
		})
	_, _, err := src.LoadAnnotated()
	var sentence interface{ UserMessage() string }
	if !errors.As(err, &sentence) || sentence.UserMessage() != reasonDiffNeedsRemote.Text {
		t.Errorf("error %v", err)
	}
	v := loaded(t, src)
	if footer := ansi.Strip(v.RenderFooter(testWidth)); !strings.Contains(footer, reasonDiffNeedsRemote.Text) {
		t.Errorf("footer %q", footer)
	}

	other := newDiffSource("/repo", gitread.DiffRequest{Target: gitread.DiffWorktree}, "x",
		func(context.Context, string, gitread.DiffRequest) (gitread.Diff, error) {
			return gitread.Diff{}, errors.New("fatal: bad object \x1b]52;c;QUFB\x07 secret")
		})
	_, _, err = other.LoadAnnotated()
	if strings.ContainsAny(err.Error(), "\x1b\x07") || !strings.HasPrefix(err.Error(), "Cannot read this diff — ") {
		t.Errorf("the sentence is not fixed and drawable: %q", err)
	}
	var logged interface{ LogText() string }
	if !errors.As(err, &logged) || strings.Contains(logged.LogText(), "\x1b") || !strings.Contains(logged.LogText(), "secret") {
		t.Errorf("log text %v", err)
	}
}

// esc in the viewer ends a read that has not answered, and says nothing of it; the view is entered
// again on the same level and row, and reads nothing.
func TestEscInTheViewerCancelsTheReadAndTheViewComesBackAsItWas(t *testing.T) {
	r := newRepo(t)
	r.CommitFile("src/c.txt", "c\n", "adds c")
	r.CommitFile("src/d.txt", "d\n", "adds d")
	isolate(t)
	c := counting()
	m := sized(withReader(New(r.Root), c.reader))
	m = drive(t, m, m.Init())
	m = pressed(t, m, "down")
	chosen, _ := m.graph.Selected()

	started, release := make(chan struct{}), make(chan struct{})
	m.reads.diff = func(ctx context.Context, _ string, _ gitread.DiffRequest) (gitread.Diff, error) {
		close(started)
		select {
		case <-ctx.Done():
			return gitread.Diff{}, ctx.Err()
		case <-release:
			return gitread.Diff{}, nil
		}
	}
	m, src := commitDiffOf(t, m)
	defer close(release)

	v := uiviewer.NewWithSource(nil, src)
	v.OriginView = command.ViewGit
	loadDone := make(chan tea.Msg, 1)
	go func() { loadDone <- testutil.Msgs(v.Init())[0] }()
	<-started
	if !strings.Contains(ansi.Strip(v.RenderFooter(testWidth)), "Loading commit") {
		t.Errorf("the viewer does not say it is loading: %q", ansi.Strip(v.RenderFooter(testWidth)))
	}

	next, cmd := v.Update(testutil.Key("esc"))
	v = next.(uiviewer.Model)
	back, ok := testutil.MsgOf[uiviewer.BackToOriginMsg](cmd)
	if !ok || back.Origin != command.ViewGit {
		t.Fatalf("esc went to %+v", back)
	}
	select {
	case msg := <-loadDone:
		next, _ = v.Update(msg)
		v = next.(uiviewer.Model)
		if got := ansi.Strip(v.RenderFooter(testWidth)); strings.Contains(got, "Failed") || strings.Contains(got, "Loading") {
			t.Errorf("a cancelled read said %q", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("esc did not end the read")
	}

	// the router enters the view again: nothing is read, and the row is the one that was chosen
	before := c.reads.Load()
	m = drive(t, m, m.Init())
	if c.reads.Load() != before || m.reading() {
		t.Errorf("coming back read %d times", c.reads.Load()-before)
	}
	if row, _ := m.graph.Selected(); row.Commit.Hash != chosen.Commit.Hash || m.Level() != keymap.GitGraph {
		t.Errorf("back on %s at %s, want %s at Graph", row.Commit.Hash, m.Level(), chosen.Commit.Hash)
	}
	// the next entry is an ordinary one
	m = drive(t, m, m.Init())
	if c.reads.Load() == before {
		t.Error("a second entry read nothing")
	}
}

// The Changes level comes back on the file that was open, even after the list was read again.
func TestTheChangesLevelComesBackOnTheFileThatWasOpen(t *testing.T) {
	r := newRepo(t)
	r.WriteFile("README.md", "one\n")
	r.WriteFile("src/a.txt", "two\n")
	r.WriteFile("src/b.txt", "three\n")
	m := atRow(t, opened(t, r.Root), areaUnstaged, "src/a.txt")
	m, _ = diffOf(t, m)
	m = drive(t, m, m.Init())
	row, _ := m.changes.Selected()
	if m.Level() != keymap.GitChanges || row.File.Path != "src/a.txt" {
		t.Errorf("back on %s at %s", row.File.Path, m.Level())
	}
}

// Line endings (criterion 6, the half Linux can run): with core.autocrlf=true git compares the content
// with its line endings normalised, so a file the editor saved with CRLF shows only the line that
// changed; with it off, git shows every line as changed, and the view says which end each line has
// instead of hiding the carriage return. The Windows checkout and the path limit are not run here.
func TestLineEndingsAreFlaggedAndAutocrlfDoesNotChangeEveryLine(t *testing.T) {
	lf := "one\ntwo\nthree\nfour\n"
	crlf := "one\r\ntwo changed\r\nthree\r\nfour\r\n"
	for _, autocrlf := range []string{"true", "false"} {
		t.Run("autocrlf="+autocrlf, func(t *testing.T) {
			r := newRepo(t)
			r.SetConfig("core.autocrlf", autocrlf)
			r.CommitFile("notes.txt", lf, "notes")
			r.WriteFile("notes.txt", crlf)
			m := atRow(t, opened(t, r.Root), areaUnstaged, "notes.txt")
			_, src := diffOf(t, m)
			text, _ := textOf(t, src)
			changed := 0
			for _, line := range strings.Split(text, "\n") {
				if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
					changed++
				}
			}
			switch autocrlf {
			case "true":
				if changed != 1 || !strings.Contains(text, "+two changed\n") || strings.Contains(text, "␍") {
					t.Errorf("with autocrlf one line changed (%d shown):\n%s", changed, text)
				}
			default:
				if changed != 4 || strings.Count(text, "␍\n") != 4 || strings.Contains(text, "\r") {
					t.Errorf("without autocrlf every line changed and says it ends in CRLF (%d shown):\n%s", changed, text)
				}
			}
		})
	}
}

// A diff the router did not take leaves nothing behind: the first key of the view clears the mark, so
// the next entry reads as an entry.
func TestAKeyAfterARequestTheRouterDidNotTakeClearsTheMark(t *testing.T) {
	m := opened(t, newRepo(t).Root)
	m, _ = commitDiffOf(t, m)
	m, _ = press(t, m, "down")
	if m.resuming {
		t.Fatal("a key left the view marked as left")
	}
	m, _ = feed(t, m, enteredMsg{})
	if !m.reading() {
		t.Error("the next entry read nothing")
	}
}
