package gitview

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	uiviewer "github.com/anthnel/devdesk/internal/ui/viewer"
)

// GG-42: the diff of one file shows every line of the file, the unchanged ones among the changed ones; the
// diff of a commit or of all its files keeps the changed lines; the viewer's key goes either way.

// A file of sixty lines that changes at its fortieth: in whole-file mode the lines around the change are
// the file's own, in the other mode only three of them are there.
func sixtyLines(changed string) string {
	var b strings.Builder
	for i := 1; i <= 60; i++ {
		if i == 40 {
			b.WriteString(changed)
			continue
		}
		b.WriteString("unchanged line ")
		b.WriteString(strings.Repeat("x", i%5))
		b.WriteString(string(rune('a' + i%26)))
		b.WriteString("\n")
	}
	return b.String()
}

func TestADiffOfOneFileOpensWholeAndACommitOpensChangedLines(t *testing.T) {
	r := newRepo(t)
	r.CommitFile("src/c.txt", sixtyLines("old\n"), "adds c")
	r.CommitFile("src/d.txt", sixtyLines("d old\n"), "adds d")
	r.CommitFile("src/d.txt", sixtyLines("d new\n"), "changes d")
	r.WriteFile("src/c.txt", sixtyLines("new\n"))
	r.WriteFile("src/a.txt", "staged\n")
	r.Git("add", "--", "src/a.txt")
	m := opened(t, r.Root)

	// a file of the Changes level, in either area
	for _, tc := range []struct {
		a    area
		path string
	}{{areaUnstaged, "src/c.txt"}, {areaStaged, "src/a.txt"}} {
		if _, src := diffOf(t, atRow(t, m, tc.a, tc.path)); !src.WholeFile() {
			t.Errorf("%s %s opens on the changed lines", tc.a, tc.path)
		}
	}

	// a commit, then "All files" and a file of it
	listed := listed(t, onLevel(t, m, keymap.GitGraph))
	if _, src := diffOf(t, listed); src.WholeFile() {
		t.Error("All files opens whole: every file of a commit would be most of the cap")
	}
	_, src := diffOf(t, onFile(t, listed, "src/d.txt"))
	if !src.WholeFile() {
		t.Error("a file of a commit opens on the changed lines")
	}
	text, _ := textOf(t, src)
	if strings.Count(text, "\n unchanged line") != 59 || !strings.Contains(text, "@@ -1,60 +1,60 @@") || !strings.Contains(text, "-d old") || !strings.Contains(text, "+d new") {
		t.Errorf("the whole file of the commit:\n%s", text)
	}
}

func TestTheOtherReadingIsAnotherSourceAndTheFirstStillReads(t *testing.T) {
	r := newRepo(t)
	r.CommitFile("src/c.txt", sixtyLines("old\n"), "adds c")
	r.WriteFile("src/c.txt", sixtyLines("new\n"))
	_, src := diffOf(t, atRow(t, opened(t, r.Root), areaUnstaged, "src/c.txt"))

	other, ok := src.WithWholeFile(false).(*DiffSource)
	if !ok || other == src || other.WholeFile() || !src.WholeFile() {
		t.Fatalf("WithWholeFile(false) = %T, whole %v, the first whole %v", other, ok && other.WholeFile(), src.WholeFile())
	}
	if other.Name() != src.Name() || other.Kind() != src.Kind() {
		t.Errorf("the other reading is another document: %q", other.Name())
	}
	hunks, _ := textOf(t, other)
	if got := strings.Count(hunks, "\n unchanged line"); got != 6 {
		t.Errorf("the changed lines carry %d unchanged ones, want git's three on each side", got)
	}
	// the first source is untouched: the viewer keeps it until the other one has read
	if text, _ := textOf(t, src); !strings.Contains(text, "@@ -1,60 +1,60 @@") {
		t.Errorf("the first source reads another text:\n%s", text)
	}
	// and the other one reads
	if again, _ := textOf(t, other); again != hunks {
		t.Error("the other source reads another text the second time")
	}
}

// The viewer's key reads again, in one command of the Read profile, and `esc` ends that read.
func TestAInTheViewerReadsTheOtherWayInOneCommand(t *testing.T) {
	r := newRepo(t)
	r.CommitFile("src/c.txt", sixtyLines("old\n"), "adds c")
	r.WriteFile("src/c.txt", sixtyLines("new\n"))
	isolate(t)
	var reqs []gitread.DiffRequest
	m := sized(New(r.Root))
	m.reads.diff = func(ctx context.Context, repo string, req gitread.DiffRequest) (gitread.Diff, error) {
		reqs = append(reqs, req)
		return gitread.ReadDiff(ctx, repo, req)
	}
	m = drive(t, m, m.Init())
	_, src := diffOf(t, atRow(t, m, areaUnstaged, "src/c.txt"))

	v := loaded(t, src)
	if !strings.Contains(shown(v), "unchanged line") || len(reqs) != 1 || !reqs[0].WholeFile {
		t.Fatalf("whole file: %+v\n%s", reqs, shown(v))
	}
	if !testutil.ShortcutEnabled(v.GetShortcuts(), "a") {
		t.Fatal("a is not offered on the diff of a file")
	}
	next, cmd := v.Update(testutil.Key("a"))
	v = next.(uiviewer.Model)
	if len(reqs) != 1 {
		t.Fatalf("pressing a read %d diffs: the key reads in a Cmd, never in Update", len(reqs)-1)
	}
	for _, msg := range testutil.Msgs(cmd) {
		next, _ = v.Update(msg)
		v = next.(uiviewer.Model)
	}
	if len(reqs) != 2 || reqs[1].WholeFile || reqs[1].Path != "src/c.txt" || reqs[1].Target != gitread.DiffWorktree {
		t.Errorf("the second read: %+v", reqs)
	}
	if got := shown(v); strings.Count(got, "unchanged line") > 8 || !strings.Contains(got, "+new") {
		t.Errorf("the changed lines:\n%s", got)
	}
}

// What a file holds is shown whole now, so its unchanged lines are the new surface: they reach the
// terminal as text, like the changed ones, from the work tree, the index and a commit.
func TestTheUnchangedLinesOfAWholeFileAreNeutralisedToo(t *testing.T) {
	r := newRepo(t)
	hostile := "clear\x1b[2Jscreen\n" +
		"clipboard\x1b]52;c;QUFB\x07done\n" +
		"title\x1b]0;pwned\x1b\\ok\n" +
		"csi\u009b31mred\u009d0;x\u009cend\n" +
		"bidi\u202egnp.exe\u2066x\n" +
		"crlf line\r\n" +
		"bell\x07 and backspace\x08\n" +
		"bad \xff\xfe bytes\n"
	r.CommitFile("src/h.txt", hostile+"the line that changes\n"+hostile, "a hostile file")
	r.WriteFile("src/h.txt", hostile+"the line that changed\n"+hostile)
	m := opened(t, r.Root)
	own := regexp.MustCompile(`\x1b\[[0-9;:]*m`)

	check := func(name string, src *DiffSource) {
		t.Helper()
		if !src.WholeFile() {
			t.Fatalf("%s: not whole", name)
		}
		v := loaded(t, src)
		raw := v.Render() + "\n" + v.RenderFooter(testWidth)
		rest := own.ReplaceAllString(raw, "")
		for _, bad := range []rune{0x1b, 0x07, 0x08, '\r', 0x9b, 0x9d, 0x9c, 0x202e, 0x2066} {
			if strings.ContainsRune(rest, bad) {
				t.Errorf("%s: the screen holds %U", name, bad)
			}
		}
		text := ansi.Strip(raw)
		for _, want := range []string{"␛[2Jscreen", "␛]52;c;QUFB␇done", "<U+009B>31mred", "<U+202E>gnp.exe<U+2066>x", "crlf line␍"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s: the screen does not show %q", name, want)
			}
		}
	}
	_, work := diffOf(t, atRow(t, m, areaUnstaged, "src/h.txt"))
	check("work tree", work)

	r.Git("add", "--", "src/h.txt")
	m = opened(t, r.Root)
	_, staged := diffOf(t, atRow(t, m, areaStaged, "src/h.txt"))
	check("index", staged)

	r.CommitFile("src/h.txt", hostile+"the line that changed again\n"+hostile, "changes it")
	l := listed(t, onLevel(t, opened(t, r.Root), keymap.GitGraph))
	_, committed := diffOf(t, onFile(t, l, "src/h.txt"))
	check("commit", committed)
}

// No program of the repository runs for a whole-file diff either: the same sentinels as the changed lines.
func TestNoProgramOfTheRepositoryRunsForAWholeFileDiff(t *testing.T) {
	for _, v := range []gitrepo.Vector{gitrepo.DiffExternal, gitrepo.Textconv, gitrepo.DiffCommand} {
		t.Run(string(v), func(t *testing.T) {
			r := gitrepo.New(t)
			tr := r.Arm(v)
			tr.Fire()
			tr.SentinelExists(t)
			tr.Reset()

			m := opened(t, r.Root)
			_, work := diffOf(t, atRow(t, m, areaUnstaged, "README.md"))
			if !work.WholeFile() {
				t.Fatal("not a whole-file read")
			}
			text, _ := textOf(t, work)
			if !strings.Contains(text, "+changed again by the trap") {
				t.Errorf("the whole-file diff is not the raw content's:\n%s", text)
			}
			tr.NoSentinel(t)
		})
	}
}

// A file longer than the cap says where it stops and that the change may be past it, the diff of a binary
// file says it is binary, a submodule shows its commit, and nothing waits for any of them.
func TestWholeFileSaysWhatIsTrueOfALongFileABinaryAndASubmodule(t *testing.T) {
	r := gitrepo.WithSubmodule(t)
	r.CommitFile("big.txt", strings.Repeat("a line that stays\n", 30000), "big")
	r.WriteFile("big.txt", strings.Repeat("a line that stays\n", 29999)+"changed\n")
	r.CommitFile("bin.dat", "a\x00b\n", "binary")
	r.WriteFile("bin.dat", "a\x00c\n")
	r.Submodules["libs/sub"].CommitFile("lib2.txt", "x\n", "moves the submodule")
	m := opened(t, r.Root)

	_, src := diffOf(t, atRow(t, m, areaUnstaged, "big.txt"))
	text, notes := textOf(t, src)
	if strings.Contains(text, "+changed") || len(notes) != 3 || notes[0] != "diff truncated at 20000 lines" || notes[1] != noteDiffWholeCut {
		t.Errorf("notes %q", notes)
	}
	v := loaded(t, src)
	if footer := ansi.Strip(v.RenderFooter(testWidth)); !strings.Contains(footer, "diff truncated at 20000 lines") {
		t.Errorf("footer %q", footer)
	}
	// the other reading shows the change that was below the cut
	other := src.WithWholeFile(false).(*DiffSource)
	if text, notes := textOf(t, other); !strings.Contains(text, "+changed") || len(notes) != 1 {
		t.Errorf("the changed lines: notes %q", notes)
	}

	_, bin := diffOf(t, atRow(t, m, areaUnstaged, "bin.dat"))
	if v := loaded(t, bin); !strings.Contains(shown(v), "Binary files a/bin.dat and b/bin.dat differ") {
		t.Errorf("binary:\n%s", shown(v))
	}
	_, sub := diffOf(t, atRow(t, m, areaUnstaged, "libs/sub"))
	if text, _ := textOf(t, sub); !strings.Contains(text, "Subproject commit") {
		t.Errorf("submodule:\n%s", text)
	}
}

// A conflicted file opens on the changed lines: git's combined diff of it (`@@@`) is not a hunk the
// viewer lays out, and with the whole file its markers would be screens below the top. `a` still offers
// the other reading.
func TestAConflictedFileOpensOnTheChangedLines(t *testing.T) {
	r := newRepo(t)
	r.CommitFile("src/c.txt", sixtyLines("base\n"), "adds c")
	r.Git("switch", "--create", "side")
	r.CommitFile("src/c.txt", sixtyLines("side\n"), "side")
	r.Git("switch", "main")
	r.CommitFile("src/c.txt", sixtyLines("main\n"), "main")
	if res := r.Try("merge", "side"); res.Err == nil {
		t.Fatal("control: the merge did not conflict")
	}
	m := opened(t, r.Root)

	_, src := diffOf(t, atRow(t, m, areaConflict, "src/c.txt"))
	if src.WholeFile() {
		t.Fatal("a conflicted file opens whole")
	}
	text, _ := textOf(t, src)
	if !strings.Contains(text, "@@@") || !strings.Contains(text, "<<<<<<<") {
		t.Fatalf("the combined diff of the conflict:\n%s", text)
	}
	v := loaded(t, src)
	if got := shown(v); !strings.Contains(got, "<<<<<<<") || !strings.Contains(got, ">>>>>>>") {
		t.Errorf("the markers of the conflict are not on screen:\n%s", got)
	}
	if !testutil.ShortcutEnabled(v.GetShortcuts(), "a") {
		t.Error("a is not offered on a conflicted file")
	}
}
