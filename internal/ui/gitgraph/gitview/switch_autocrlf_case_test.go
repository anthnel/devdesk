package gitview

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// GG-26c (DEVDESK-928), criteria 2 and 4: what a switch says about a tree that is clean, and about two branches whose
// names differ only by case.

// ---- criterion 2: line endings ----

// autocrlfRepo is a repository whose branches hold LF, with a file that is already CRLF in the index and in HEAD, a
// `* text=auto` attribute and `core.autocrlf=true` in its OWN configuration (the harness cuts the user's off). The
// setting is written after the commits, which store what they are given with no conversion, so main is clean and the
// switch to feat is the first thing that converts: it writes lf.txt through the smudge of autocrlf, as CRLF.
func autocrlfRepo(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := gitrepo.New(t)
	r.CommitFile(".gitattributes", "* text=auto\n", "line endings by content")
	r.CommitFile("crlf.txt", "one\r\ntwo\r\n", "a file that is CRLF in the index")
	r.CommitFile("lf.txt", "main\n", "an LF file")
	r.Git("switch", "-q", "-c", "feat")
	r.CommitFile("lf.txt", "feat\n", "the branch changes it")
	r.CommitFile("other/new.txt", "new\n", "and adds one")
	r.Git("switch", "-q", "main")
	r.SetConfig("core.autocrlf", "true")
	if out := r.Git("status", "--porcelain"); out != "" {
		t.Fatalf("the scenario starts dirty: %q", out)
	}
	return r
}

// A switch of a clean tree with `core.autocrlf=true` leaves a clean tree, and the view does not call the CRLF it
// wrote a partial switch: its count of files not updated is the status's own (what git says after its filters and
// its line endings), never a comparison of bytes. The twin repository is the control: the raw `git switch` leaves
// the same bytes and an empty status, so a "partial" here would be the view's, not git's.
//
// What this proves: on git of this machine (Linux), a conversion written by the checkout is not a file left behind,
// for `NotUpdated` and for the view. What it cannot: git for Windows, whose system configuration sets autocrlf and
// whose status was measured to list files a switch wrote (docs/measurements/2026-12-08-switch-cut-short.md, "A file
// another handle holds open"); that is the Windows job's.
func TestASwitchWithAutocrlfLeavesACleanTreeClean(t *testing.T) {
	control := autocrlfRepo(t)
	if raw := control.Try("switch", "--no-guess", "--no-overwrite-ignore", "feat"); raw.ExitCode != 0 {
		t.Fatalf("the control switch fails: %q", raw.Stderr)
	}
	if got := read(t, control, "lf.txt"); got != "feat\r\n" {
		t.Fatalf("the control did not convert (lf.txt = %q): the scenario does not exercise autocrlf", got)
	}
	if out := control.Git("status", "--porcelain"); out != "" {
		t.Fatalf("the control: git says the tree is not clean after its own switch: %q", out)
	}

	r := autocrlfRepo(t)
	mainTip := r.Git("rev-parse", "refs/heads/main")
	featTip := r.Git("rev-parse", "refs/heads/feat")
	m := openedWritable(t, r.Root)
	s := pressEnterOn(t, m, "feat")
	if s.modal != "" {
		t.Fatalf("a clean tree asked first:\n%s", s.modal)
	}
	after, res := s.finish(t)

	if res.Outcome != OutcomeDone || s.g.footer != "Switched to feat" || s.g.level != components.LevelInfo {
		t.Fatalf("outcome %v, footer %q at %v (%q)", res.Outcome, s.g.footer, s.g.level, res.LogText())
	}
	if got := read(t, r, "lf.txt"); got != "feat\r\n" {
		t.Errorf("lf.txt = %q, the twin has CRLF", got)
	}
	if got := head(r); got != "refs/heads/feat" {
		t.Errorf("HEAD = %q", got)
	}
	if out := r.Git("status", "--porcelain"); out != "" {
		t.Errorf("the isolated raw status after the view's switch: %q", out)
	}
	for _, req := range []gitread.StatusRequest{{}, {Untracked: gitread.UntrackedAll}} {
		st, err := gitReads.status(t.Context(), r.Root, req)
		if err != nil || len(st.Files) != 0 || st.Truncated {
			t.Errorf("the status the view reads (%+v) is %+v, %v: want empty", req, st, err)
		}
	}
	if n := len(after.changes.Items()); n != 0 {
		t.Errorf("the Changes level lists %d files", n)
	}
	// what the count of the failure path would be: nothing is left behind
	set, err := gitread.ReadPathsChangedBetween(t.Context(), r.Root, mainTip, featTip)
	if err != nil {
		t.Fatal(err)
	}
	st, err := gitReads.status(t.Context(), r.Root, gitread.StatusRequest{Untracked: gitread.UntrackedAll})
	if err != nil {
		t.Fatal(err)
	}
	if left, known := gitgraph.NotUpdated(st, set); !known || len(left) != 0 {
		t.Errorf("NotUpdated = %v, %v: a file written with CRLF was counted as left behind", left, known)
	}
	// and the view says nothing of a partial switch, on screen or once its message ran out
	for name, v := range map[string]Model{"on screen": after, "after the message": expired(t, after)} {
		if rows := rowsContaining(v, "Switch did not complete"); len(rows) != 0 {
			t.Errorf("%s: %q", name, rows)
		}
		if rows := footerRowsMatching(v, countClaim); len(rows) != 0 {
			t.Errorf("%s: %q", name, rows)
		}
	}
	if snapshot(t, r) != snapshot(t, control) {
		t.Errorf("the view's switch and the raw one left different repositories")
	}
}

// ---- criterion 4: branches that differ only by case ----

// caseInsensitive probes the file system the test repositories live on: a name written in one case is found in
// another. It is the probe, not the platform, that decides: a case-insensitive volume exists on Linux and a
// case-sensitive one on macOS.
func caseInsensitive(t *testing.T) bool {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "CaseProbe"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := os.Lstat(filepath.Join(dir, "caseprobe"))
	return err == nil
}

// twoNames builds a repository with main and two branches whose names differ only by case, each with a file of its
// own, and puts HEAD on main.
func twoNames(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := gitrepo.New(t)
	r.Git("switch", "-q", "-c", "Feature")
	r.CommitFile("upper.txt", "upper\n", "the capitalized branch")
	r.Git("switch", "-q", "main")
	r.Git("switch", "-q", "-c", "feature")
	r.CommitFile("lower.txt", "lower\n", "the other one")
	r.Git("switch", "-q", "main")
	return r
}

// On a case-sensitive file system the two names are two branches: the Branches level lists both, a switch to one
// lands on that one (HEAD, its file) and leaves the other where it was, and the view leaves exactly what the raw
// `git switch` of the twin leaves.
//
// What this proves: with two distinct loose references, the view's tip read, the switch and the re-reads resolve the
// name asked for and not its case-twin, and the view agrees with git. What it cannot prove without a case-insensitive
// volume (macOS, the Windows job's own file system is case-insensitive too): how the pair behaves when git keeps
// one of them in packed-refs and the other as a loose file, which `Feature`/`feature` can not be on this file system;
// that is the next subtest, skipped here with its reason, and its first run on macOS decides what is frozen.
func TestBranchesThatDifferOnlyByCaseBehaveAsGitDoes(t *testing.T) {
	t.Run("two distinct references", func(t *testing.T) {
		writable(t)
		if caseInsensitive(t) {
			t.Skip("needs a case-sensitive file system: on this one `Feature` and `feature` are one loose file")
		}
		control := twoNames(t)
		if raw := control.Try("switch", "--no-guess", "--no-overwrite-ignore", "Feature"); raw.ExitCode != 0 || head(control) != "refs/heads/Feature" {
			t.Fatalf("the control: exit %d, HEAD %q, stderr %q", raw.ExitCode, head(control), raw.Stderr)
		}

		r := twoNames(t)
		lowerTip := r.Git("rev-parse", "refs/heads/feature")
		m := openedWritable(t, r.Root)
		var names []string
		for _, row := range m.branches.Items() {
			names = append(names, row.Ref.Name)
		}
		if !strings.Contains(strings.Join(names, " "), "Feature") || !strings.Contains(strings.Join(names, " "), "feature") {
			t.Fatalf("the Branches level lists %q, want both names", names)
		}

		s := pressEnterOn(t, m, "Feature")
		after, res := s.finish(t)
		if res.Outcome != OutcomeDone || s.g.footer != "Switched to Feature" {
			t.Fatalf("outcome %v, footer %q (%q)", res.Outcome, s.g.footer, res.LogText())
		}
		if got := head(r); got != "refs/heads/Feature" {
			t.Errorf("HEAD = %q, git lands on refs/heads/Feature", got)
		}
		if read(t, r, "upper.txt") != "upper\n" || fileExists(r.Path("lower.txt")) {
			t.Error("the work tree is not the one of the capitalized branch")
		}
		if got := r.Git("rev-parse", "refs/heads/feature"); got != lowerTip {
			t.Errorf("the other branch moved: %s -> %s", lowerTip, got)
		}
		if after.facts.Head.Branch != "Feature" {
			t.Errorf("the view shows %q as the branch", after.facts.Head.Branch)
		}
		if got, want := snapshot(t, r), snapshot(t, control); got != want {
			t.Errorf("the view's switch and git's left different repositories:\n%s\n---\n%s", got, want)
		}
	})

	t.Run("one packed, one loose", func(t *testing.T) {
		writable(t)
		if !caseInsensitive(t) {
			t.Skip("needs a case-insensitive file system: the probe found this one case-sensitive, where the two names are never one file")
		}
		build := func(t *testing.T) (*gitrepo.Repo, bool) {
			t.Helper()
			r := gitrepo.New(t)
			r.Git("switch", "-q", "-c", "Feature")
			r.CommitFile("upper.txt", "upper\n", "the capitalized branch")
			r.Git("switch", "-q", "main")
			r.Git("pack-refs", "--all", "--prune")
			made := r.Try("branch", "feature", "main")
			return r, made.ExitCode == 0
		}
		control, ok := build(t)
		if !ok {
			t.Skip("git refuses to make the second name on this file system: there is no pair to switch between")
		}
		before := snapshot(t, control)
		raw := control.Try("switch", "--no-guess", "--no-overwrite-ignore", "Feature")
		gitSwitched := raw.ExitCode == 0
		gitState, gitHead := snapshot(t, control), head(control)

		r, _ := build(t)
		start := snapshot(t, r)
		m := openedWritable(t, r.Root)
		s := pressEnterOn(t, m, "Feature")
		var done bool
		if s.f != nil {
			_, res := s.finish(t)
			done = res.Outcome == OutcomeDone
		}
		switch {
		case done && gitSwitched:
			if head(r) != gitHead || snapshot(t, r) != gitState {
				t.Errorf("the view switched to %q and git to %q: not the same", head(r), gitHead)
			}
		case done:
			t.Errorf("the view says it switched (HEAD %q) where git refused (%q)", head(r), raw.Stderr)
		default:
			// a refusal or a failure of the view: nothing may have moved
			if snapshot(t, r) != start || snapshot(t, r) != before {
				t.Errorf("the view did not switch and left the repository changed")
			}
		}
	})
}
