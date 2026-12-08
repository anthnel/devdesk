package gitview

import (
	"github.com/anthnel/devdesk/internal/gitexec"
	"os"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-26c (DEVDESK-928), review points 2 and E: the files git said it could not write are kept to be counted again,
// and only a file git could not CREATE is expected to be present. A file the branch deletes and git could not remove
// is not behind once the user removes it, and a path the view cannot look at safely is never counted as missing.

// Only the lines about a file or a folder git could not create say the file is expected: an `unable to unlink old`
// (the branch removes it) and a `cannot stat` (git could not look at it) do not.
func TestOnlyACreationLineExpectsTheFileToBePresent(t *testing.T) {
	set := gitread.ChangedSet{Paths: []string{"a", "b", "c", "d/e"}}
	for name, tc := range map[string]struct {
		text string
		want bool
	}{
		"unable to create file":     {"error: unable to create file a: Permission denied\n", true},
		"cannot create directory":   {"fatal: cannot create directory at 'd': Filename too long\n", true},
		"unable to unlink old":      {"error: unable to unlink old 'b': Permission denied\n", false},
		"cannot stat":               {"error: cannot stat 'c': File name too long\n", false},
		"unable to create too long": {"error: unable to create file a: File name too long\n", true},
	} {
		got := failedPaths(tc.text, set)
		if len(got) != 1 || got[0].wantsPresent != tc.want {
			t.Errorf("%s: %+v, want wantsPresent %v", name, got, tc.want)
		}
	}
}

// The branch deletes a file git cannot remove (its folder is read-only): the file stays, HEAD moves, and the line
// says one file is not updated. The user then removes the file by hand, which is what the branch wanted: the line
// must go. It used to stay, since the file was missing and every named file that is missing was counted.
func TestAFileTheBranchDeletesIsNotBehindOnceTheUserRemovesIt(t *testing.T) {
	writable(t)
	if os.Geteuid() == 0 {
		t.Skip("root writes in a directory whatever its mode: the scenario needs a user that is refused")
	}
	r := gitrepo.New(t)
	r.CommitFile("d/a.txt", "main\n", "the file the branch deletes")
	r.CommitFile("d/keep.txt", "main\n", "a file it keeps")
	r.Git("switch", "-q", "-c", "feat")
	r.Git("rm", "-q", "d/a.txt")
	r.Git("commit", "-q", "-m", "the branch deletes it")
	r.Git("switch", "-q", "main")
	if err := os.Chmod(r.Path("d"), 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(r.Path("d"), 0o755) })

	// git itself only warns when it cannot remove a file the branch deletes, so the line is the one it prints when it
	// cannot replace one (measured), put on the standard error of the real switch: the file stays, as in the measurement
	afterGit(t, "error: unable to unlink old 'd/a.txt': Permission denied\nSwitched to branch 'feat'\n")
	p := switchedOn(t, r, "feat")
	if _, err := os.Lstat(r.Path("d/a.txt")); err != nil {
		t.Fatalf("the control: the file is gone (%v), the scenario is not the one it claims", err)
	}
	m := expired(t, p.after)
	if got := stateRow(t, m); got != "Switch did not complete: HEAD is on feat, 1 file not updated" {
		t.Fatalf("the control: the state is %q, the scenario is not the one it claims", got)
	}
	if err := os.Chmod(r.Path("d"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(r.Path("d/a.txt")); err != nil {
		t.Fatal(err)
	}
	m = pressed(t, m, keymap.Refresh)
	if got := stateRow(t, m); got != "" {
		t.Errorf("the file the branch deletes is gone and the state still says %q", got)
	}
}

// A file git could not create stays behind while it is missing and goes when the user creates it by hand.
func TestAFileGitCouldNotCreateIsBehindUntilTheUserCreatesIt(t *testing.T) {
	writable(t)
	if os.Geteuid() == 0 {
		t.Skip("root writes in a directory whatever its mode: the scenario needs a user that is refused")
	}
	r := gitrepo.New(t)
	r.CommitFile("d/old.txt", "main\n", "d exists")
	r.Git("switch", "-q", "-c", "feat")
	r.CommitFile("d/new.txt", "feat\n", "the branch adds a file")
	r.Git("switch", "-q", "main")
	if err := os.Chmod(r.Path("d"), 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(r.Path("d"), 0o755) })

	p := switchedOn(t, r, "feat")
	m := expired(t, p.after)
	if got := stateRow(t, m); got != "Switch did not complete: HEAD is on feat, 1 file not updated" {
		t.Fatalf("the control: the state is %q (the file git could not create must be counted although the status cannot see it)", got)
	}
	m = pressed(t, m, keymap.Refresh)
	if got := stateRow(t, m); !strings.HasSuffix(got, "1 file not updated") {
		t.Errorf("a read with the file still missing says %q", got)
	}
	written(t, r, "d/new.txt")
	m = pressed(t, m, keymap.Refresh)
	if got := stateRow(t, m); got != "" {
		t.Errorf("the file was created by hand and the state still says %q", got)
	}
}

// The names Windows reserves for devices (any case, with or without an extension, in any component) and a
// component that ends with a dot or a space (which Windows drops, so it names another file) are not paths of the
// work tree the view may look at. The colon and backslash forms were already refused.
func TestInWorkTreeRefusesWhatWindowsReadsAsSomethingElse(t *testing.T) {
	for _, bad := range []string{
		"CON", "con", "Con", "PRN", "AUX", "NUL", "nul", "COM1", "com9", "LPT1", "lpt9", "COM¹", "LPT².x",
		"d/CON", "CON/f", "nul.txt", "NUL.tar.gz", "d/aux.c", "com1.log", "CON .txt", "x/CON.d/y.txt", "CONIN$", "CONOUT$",
		"dots.", "d/space ", "con ", "d/ends.", "a./b", "a /b", "..x.", " ", "d/LPT3.",
	} {
		if inWorkTree(bad) {
			t.Errorf("%q was accepted", bad)
		}
	}
	for _, good := range []string{
		"console.txt", "COM", "COM10", "COM0", "LPT", "LPT0", "nullable", "d/auxiliary", "prn_x", "com1x", "a.b", ".gitignore",
		"d/.hidden", "a b/c", "d/f", "CONFIG", "x/NULL.txt",
	} {
		if !inWorkTree(good) {
			t.Errorf("%q was refused", good)
		}
	}
}

// A named path the view refuses to look at is unknown: never missing, so it is never counted as behind on a guess,
// and a state that has nothing but unknown files is kept as it was.
func TestAPathTheViewWillNotLookAtIsUnknownAndNeverMissing(t *testing.T) {
	isolate(t)
	r := gitrepo.New(t)
	r.CommitFile("f", "x\n", "a commit")
	named := []failedPath{
		{path: "gone.txt", wantsPresent: true},
		{path: "nul.txt", wantsPresent: true},
		{path: "dots.", wantsPresent: true},
		{path: "../escape", wantsPresent: true},
		{path: "deleted.txt", wantsPresent: false},
	}
	msg, ok := readLeftCmd(t.Context(), 1, r.Root, gitReads, named)().(SwitchLeftReadMsg)
	if !ok {
		t.Fatal("no SwitchLeftReadMsg")
	}
	if len(msg.Read.missing) != 1 || msg.Read.missing[0].path != "gone.txt" {
		t.Errorf("missing = %+v, want gone.txt alone", msg.Read.missing)
	}
	if msg.Read.unknown != 3 {
		t.Errorf("unknown = %d, want the three paths the view will not look at", msg.Read.unknown)
	}

	// a state whose every named file is unknown cannot be recounted: it is kept, not dropped
	left := &switchLeft{
		state: gitgraph.SwitchPartial("main", 1), target: "main", from: "main", set: gitread.ChangedSet{Paths: []string{"nul.txt"}},
		named: []failedPath{{path: "nul.txt", wantsPresent: true}},
	}
	read := leftRead{unknown: 1}
	read.head = gitread.HeadInfo{Branch: "main"}
	if _, verdict := left.recount(read); verdict != recountKeep {
		t.Errorf("verdict %v, want recountKeep", verdict)
	}
}

// A later switch that git never got to run (it met a lock before it touched anything) says nothing about the state
// the earlier one left: the line stays. One that ran and ended replaces it, as it always did.
func TestASwitchThatNeverRanLeavesThePreviousStateAlone(t *testing.T) {
	p := cutShort(t, "feat", "d/a.txt")
	const want = "Switch did not complete: HEAD is on feat, 1 file not updated"
	m := expired(t, p.after)
	if got := stateRow(t, m); got != want {
		t.Fatalf("the control: %q", got)
	}
	p.r.Git("branch", "other", "feat") // no file differs from feat: the local change goes along, after a confirmation
	m = pressed(t, m, keymap.Refresh)

	stubSwitch(t, gitexec.Result{Stderr: "fatal: Unable to create '" + p.r.GitDir + "/index.lock': File exists.\n"}, &gitexec.ExitError{Sub: "switch", Code: 128})
	s := pressEnterOn(t, m, "other").confirm(t)
	after, res := s.finish(t)
	if res.Outcome != OutcomeFailed || !strings.HasPrefix(s.g.footer, "Another git process is running in this repository") {
		t.Fatalf("the scenario is not a lock met by git: outcome %v, footer %q", res.Outcome, s.g.footer)
	}
	after = expired(t, after)
	if got := stateRow(t, after); got != want {
		t.Errorf("a switch that never ran replaced the state of the earlier one: %q", got)
	}
}
