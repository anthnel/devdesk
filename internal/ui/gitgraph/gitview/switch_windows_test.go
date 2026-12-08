//go:build windows

package gitview

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-26c (DEVDESK-928), E5: what the switch of the git view does on Windows when git cannot write a file, when a path
// is too long, and when line endings are converted. The file builds on Windows only (its tag, never a test of
// runtime.GOOS), so the job `Git (windows-latest)` (`mise run test-git`) is the one that runs it.
//
// Where the writes of the view are greyed (D211: only Linux and WSL2) the machinery is still driven: the tests make
// the view report Linux (`linux(m)`, the platform seam every test of a write uses), and nothing in production changes:
// TestOnWindowsTheSwitchKeyStaysGreyedAndTheTestsDriveTheMachineryAsLinux holds both halves. `writableHere` is
// `writable` without its skip.
//
// What was measured on this platform (git 2.56.1.windows.1, docs/measurements/2026-12-08-switch-cut-short.md, cases
// 4 and 5): a file another handle holds open (os.Open, no FILE_SHARE_DELETE) makes `git switch` print
// `error: unable to unlink old 'm/locked.txt': Invalid argument`, move HEAD and exit 0; a path of 300 characters with
// core.longpaths=false makes it stop with exit 128 on `fatal: cannot create directory at '<folder>': Filename too
// long`, HEAD where it was. "In use by another process" is said only on the proof of the probe (internal/fileinuse),
// which these tests leave in production: a real handle, a real probe, no stub.
//
// Open hypothesis, measured here before it is asserted: the raw status of the probe listed `a.txt` and `z.txt` as
// modified after the switch wrote them as CRLF (the system configuration of Git for Windows sets core.autocrlf, which
// the harness's isolated commands cut off and `gitexec.Run` does not). The tests therefore PRINT, with the prefix
// `PROBE gg-26c e5`, `core.autocrlf --show-origin` by both ways, and the status as the view reads it and as the raw
// control reads it, before they assert; the count of files not updated is what the status the view reads says, never
// a number the test supposes.

// writableHere is `writable` for a platform where the writes are greyed: it does not skip. The key stays greyed in
// production; the tests that call it open the view through openedWritableHere, which says Linux.
func writableHere(t *testing.T) { t.Helper() }

// openedWritableHere is openedWritable without the skip of writable.
func openedWritableHere(t *testing.T, repo string) Model {
	t.Helper()
	writableHere(t)
	isolate(t)
	m := linux(sized(New(repo)))
	return drive(t, m, m.Init())
}

// ---- what the test prints ----

const e5Tag = "PROBE gg-26c e5"

// e5Log collects what a test measures, logs it in one block and appends it to the job summary of a GitHub runner
// (`go test` hides the log of a test that passes unless it runs with -v). The path of the repository is <repo>.
type e5Log struct {
	t     *testing.T
	name  string
	root  string
	lines []string
}

func newE5(t *testing.T, name string, r *gitrepo.Repo) *e5Log {
	t.Helper()
	l := &e5Log{t: t, name: name, root: r.Root}
	t.Cleanup(l.flush)
	return l
}

func (l *e5Log) add(format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	text = strings.ReplaceAll(text, l.root, "<repo>")
	text = strings.ReplaceAll(text, filepath.ToSlash(l.root), "<repo>")
	l.lines = append(l.lines, fmt.Sprintf("%s case=%s %s", e5Tag, l.name, text))
}

func (l *e5Log) flush() {
	if len(l.lines) == 0 {
		return
	}
	block := strings.Join(l.lines, "\n")
	l.t.Logf("\n%s", block)
	path := os.Getenv("GITHUB_STEP_SUMMARY")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = fmt.Fprintf(f, "\n```text\n%s\n```\n", block)
}

// autocrlf prints core.autocrlf with its origin the way the switch reads the configuration (the executor: the real
// system and global files) and the way the harness's raw commands do (the machine's files cut off).
func (l *e5Log) autocrlf(r *gitrepo.Repo) {
	l.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	res, err := gitexec.Run(ctx, gitexec.Spec{Repo: r.Root, Profile: gitexec.Read, Sub: "config",
		Opts: []string{"--get", "--show-origin"}, Revs: []string{"core.autocrlf"}})
	l.add("core.autocrlf by gitexec: exit=%d stdout=%q err=%v", res.ExitCode, res.Stdout, err)
	raw := r.Try("config", "--show-origin", "--get", "core.autocrlf")
	l.add("core.autocrlf by the isolated raw command: exit=%d stdout=%q", raw.ExitCode, raw.Stdout)
}

// statuses prints the status the view reads and the raw control's, and returns the files the view says are left.
func (l *e5Log) statuses(r *gitrepo.Repo, label string, set gitread.ChangedSet) (left []string, known bool, st gitread.Status) {
	l.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	st, err := gitReads.status(ctx, r.Root, gitread.StatusRequest{Untracked: gitread.UntrackedAll})
	var files []string
	for _, f := range st.Files {
		files = append(files, fmt.Sprintf("%c%c %s", orDot(f.Index), orDot(f.Worktree), f.Path))
	}
	l.add("%s: the status the view reads: %q err=%v truncated=%v", label, files, err, st.Truncated)
	raw := r.Try("status", "--porcelain")
	l.add("%s: the isolated raw status: exit=%d stdout=%q stderr=%q", label, raw.ExitCode, raw.Stdout, raw.Stderr)
	if err != nil {
		l.t.Fatalf("%s: the view's status cannot be read: %v", label, err)
	}
	left, known = gitgraph.NotUpdated(st, set)
	l.add("%s: NotUpdated = %q known=%v", label, left, known)
	return left, known, st
}

func orDot(b byte) byte {
	if b == 0 {
		return '.'
	}
	return b
}

// ---- the two ways to hold or probe ----

// holdOpen holds the file the way Go does: os.Open opens without FILE_SHARE_DELETE, so git can neither delete nor
// rename it. The returned function lets go (once).
func holdOpen(t *testing.T, path string) (release func()) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("the file cannot be held: %v", err)
	}
	var once sync.Once
	release = func() { once.Do(func() { _ = f.Close() }) }
	t.Cleanup(release)
	return release
}

// recordingProbe wraps the production probe: it answers what the real one answers and keeps what it was asked and
// what it said. The proof stays the real one.
func recordingProbe(t *testing.T) func() (paths []string, verdicts []bool) {
	t.Helper()
	var mu sync.Mutex
	var paths []string
	var verdicts []bool
	old := fileInUse
	fileInUse = func(path string) bool {
		v := old(path)
		mu.Lock()
		paths, verdicts = append(paths, path), append(verdicts, v)
		mu.Unlock()
		return v
	}
	t.Cleanup(func() { fileInUse = old })
	return func() ([]string, []bool) {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(paths), slices.Clone(verdicts)
	}
}

func pluralFiles(n int) string {
	if n == 1 {
		return "1 file"
	}
	return fmt.Sprintf("%d files", n)
}

// ---- the platform ----

// The writes stay greyed in production on Windows (D211); only the tests make the view say Linux.
func TestOnWindowsTheSwitchKeyStaysGreyedAndTheTestsDriveTheMachineryAsLinux(t *testing.T) {
	r := gitrepo.New(t)
	r.Git("branch", "other")
	isolate(t)
	prod := sized(New(r.Root))
	prod = drive(t, prod, prod.Init())
	if prod.facts.GOOS != "windows" {
		t.Fatalf("the view reports %q on this machine, want windows: the platform seam is not the production one", prod.facts.GOOS)
	}
	s := pressEnterOn(t, prod, "other")
	s.refused(t, gitgraph.ReasonWritesNeedLinux.Text, components.LevelWarning)

	m := openedWritableHere(t, r.Root)
	if m.facts.GOOS != "linux" {
		t.Errorf("the machinery is driven as %q, want linux", m.facts.GOOS)
	}
}

// ---- case 4: a file another handle holds open ----

func lockedFileRepo(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := gitrepo.New(t)
	files := []string{"a.txt", "m/locked.txt", "z.txt"}
	for _, f := range files {
		r.CommitFile(f, "main\n", "main: "+f)
	}
	r.Git("switch", "-q", "-c", "feat")
	for _, f := range files {
		r.CommitFile(f, "feat\n", "feat: "+f)
	}
	r.Git("switch", "-q", "main")
	return r
}

// A file another program holds open makes git exit 0 with `Invalid argument` and HEAD moved: the view says the file,
// says it is in use because the probe PROVED it (a real handle, the real probe), keeps the state on a line of its
// own with the count the status it reads gives, and recounts it at every reading.
func TestAFileAnotherProgramHoldsOpenIsSaidInUseAndTheStateIsCounted(t *testing.T) {
	writableHere(t)
	r := lockedFileRepo(t)
	lg := newE5(t, "locked-file", r)
	locked := filepath.Join(r.Root, "m", "locked.txt")
	mainTip, featTip := r.Git("rev-parse", "refs/heads/main"), r.Git("rev-parse", "refs/heads/feat")
	set, err := gitread.ReadPathsChangedBetween(t.Context(), r.Root, mainTip, featTip)
	if err != nil {
		t.Fatal(err)
	}
	lg.add("the paths the switch writes: %q", set.Paths)
	lg.autocrlf(r)

	release := holdOpen(t, r.Path("m", "locked.txt"))
	asked := recordingProbe(t)
	m := openedWritableHere(t, r.Root)
	s := pressEnterOn(t, m, "feat")
	if s.f == nil {
		t.Fatalf("nothing started (footer %q at %v)", s.after, s.level)
	}
	after, res := s.finish(t)

	lg.add("outcome=%v footer=%q level=%v reread=%v", res.Outcome, s.g.footer, s.g.level, res.Snapshot.Reread)
	lg.add("git said (the log): %q", res.LogText())
	lg.add("HEAD after: %q", head(r))
	paths, verdicts := asked()
	lg.add("the probe was asked %q and said %v", paths, verdicts)
	for _, f := range set.Paths {
		raw, rerr := os.ReadFile(r.Path(filepath.FromSlash(f)))
		lg.add("on disk, handle open: %s = %q (%v)", f, string(raw), rerr)
	}
	left, known, _ := lg.statuses(r, "handle open", set)

	if got := head(r); got != "refs/heads/feat" {
		t.Fatalf("HEAD = %q: git did not move it, so the scenario is not the measured one", got)
	}
	if res.Outcome != OutcomeFailed || s.g.level != components.LevelError {
		t.Fatalf("outcome %v, footer %q at %v: a switch that left a file behind is a failure", res.Outcome, s.g.footer, s.g.level)
	}
	const cause = "Cannot update m/locked.txt: it is in use by another process"
	if s.g.footer != cause {
		t.Errorf("the message is %q, want %q", s.g.footer, cause)
	}
	if strings.Contains(s.g.footer, "Invalid argument") || strings.Contains(s.g.footer, r.Root) {
		t.Errorf("git's words or the absolute path reached the footer: %q", s.g.footer)
	}
	if w := ansi.StringWidth(s.g.footer); w > 80 {
		t.Errorf("the message is %d cells wide", w)
	}
	if !strings.Contains(res.LogText(), "Invalid argument") {
		t.Errorf("git's words are not in the log: %q", res.LogText())
	}
	if res.Snapshot.Reread != RereadEverything {
		t.Errorf("the repository was not read again: %v", res.Snapshot.Reread)
	}
	if len(paths) != 1 || paths[0] != locked || !verdicts[0] {
		t.Errorf("the probe was asked %q and said %v, want one question about %q answered true", paths, verdicts, locked)
	}

	// the count is the status the view reads, and the locked file is in it
	if !known {
		t.Fatal("the view cannot count: its status is not whole")
	}
	if !slices.Contains(left, "m/locked.txt") {
		t.Errorf("the file git could not write is not among the files the status says are left: %q", left)
	}
	wantState := fmt.Sprintf("Switch did not complete: HEAD is on feat, %s not updated", pluralFiles(len(left)))
	if got := stateRow(t, after); got != wantState {
		t.Errorf("the state row is %q, want %q (n = %d, the files of the switch that the status the view reads reports)", got, wantState, len(left))
	}
	if got := stateRow(t, expired(t, after)); got != wantState {
		t.Errorf("once the message ran out the state row is %q, want %q", got, wantState)
	}

	// the handle is let go and the view reads again: git did not write the file in the meantime, so it is still
	// behind and the line stays (it goes only when the file is written)
	release()
	if raw, err := os.ReadFile(r.Path("m", "locked.txt")); err != nil || string(raw) != "main\n" && string(raw) != "main\r\n" {
		t.Fatalf("the locked file reads %q (%v) after the handle was released: git rewrote it, which it did not do on the probe", raw, err)
	}
	m2 := pressed(t, expired(t, after), keymap.Refresh)
	left2, known2, _ := lg.statuses(r, "handle released", set)
	if !known2 || !slices.Contains(left2, "m/locked.txt") {
		t.Fatalf("after the release the status says %q (known %v): the file git could not write is no longer behind", left2, known2)
	}
	want2 := fmt.Sprintf("Switch did not complete: HEAD is on feat, %s not updated", pluralFiles(len(left2)))
	if got := stateRow(t, m2); got != want2 {
		t.Errorf("after release and ctrl+r the state row is %q, want %q: the line stays until the file is written", got, want2)
	}
	lg.add("after the release git has not rewritten the file, so the line stays: %q", stateRow(t, m2))

	// the user writes the file: the line goes, unless a file of the switch is still reported
	if err := os.WriteFile(r.Path("m", "locked.txt"), []byte("feat\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m3 := pressed(t, m2, keymap.Refresh)
	left3, known3, _ := lg.statuses(r, "file written by hand", set)
	if !known3 || slices.Contains(left3, "m/locked.txt") {
		t.Fatalf("after the file was written the status still says %q (known %v)", left3, known3)
	}
	want3 := ""
	if len(left3) > 0 {
		want3 = fmt.Sprintf("Switch did not complete: HEAD is on feat, %s not updated", pluralFiles(len(left3)))
		lg.add("files other than the locked one are still reported after it was written: %q", left3)
	}
	if got := stateRow(t, m3); got != want3 {
		t.Errorf("after the file was written and ctrl+r the state row is %q, want %q", got, want3)
	}
}

// With no handle held there is no switch to cut short: the probe is not asked, and the view says it switched.
func TestTheSwitchOfTheSameRepositoryWithNoHandleHeldSucceeds(t *testing.T) {
	writableHere(t)
	r := lockedFileRepo(t)
	lg := newE5(t, "no-handle", r)
	asked := recordingProbe(t)
	m := openedWritableHere(t, r.Root)
	s := pressEnterOn(t, m, "feat")
	after, res := s.finish(t)
	lg.add("outcome=%v footer=%q", res.Outcome, s.g.footer)
	if res.Outcome != OutcomeDone || s.g.footer != "Switched to feat" {
		t.Fatalf("outcome %v, footer %q (%q)", res.Outcome, s.g.footer, res.LogText())
	}
	if paths, _ := asked(); len(paths) != 0 {
		t.Errorf("the probe was asked about %q for a switch that said nothing wrong", paths)
	}
	if row := stateRow(t, after); row != "" {
		t.Errorf("a successful switch says %q", row)
	}
	if rows := rowsContaining(after, "not updated"); len(rows) != 0 {
		t.Errorf("%q", rows)
	}
}

// ---- case 5: a path over 260 characters, core.longpaths=false ----

// git refuses before it moves HEAD: the message is the sentence of a path that is too long, about the FOLDER git named
// (it is the one thing git printed, and it is verified to be a folder of a path the switch writes), the state line
// says no file was changed, HEAD stays on main, and the probe of a lock is never asked: nothing is held.
func TestAPathOverTheLimitIsSaidTooLongAndNothingChanges(t *testing.T) {
	writableHere(t)
	r := gitrepo.New(t)
	r.SetConfig("core.longpaths", "false")
	rel := longFile()
	if len(rel) <= 260 {
		t.Fatalf("the path is %d characters, not more than 260: the scenario is not the measured one", len(rel))
	}
	branchAddingPath(t, r, "feat", "README.md", rel)
	lg := newE5(t, "long-path", r)
	lg.add("relative path length: %d", len(rel))
	lg.autocrlf(r)
	before := snapshot(t, r)
	asked := recordingProbe(t)

	m := openedWritableHere(t, r.Root)
	s := pressEnterOn(t, m, "feat")
	if s.f == nil {
		t.Fatalf("nothing started (footer %q at %v)", s.after, s.level)
	}
	after, res := s.finish(t)
	lg.add("outcome=%v footer=%q level=%v", res.Outcome, s.g.footer, s.g.level)
	lg.add("git said (the log): %q", res.LogText())
	lg.add("HEAD after: %q", head(r))
	_, statErr := os.Stat(r.Path(filepath.FromSlash(rel)))
	lg.add("the file exists on disk: %t", statErr == nil)

	text := s.g.footer
	if res.Outcome != OutcomeFailed || s.g.level != components.LevelError {
		t.Fatalf("outcome %v, footer %q at %v", res.Outcome, text, s.g.level)
	}
	if !strings.HasPrefix(text, "Cannot update ") || !strings.HasSuffix(text, ": its path is too long for this system") {
		t.Errorf("the message is %q, want `Cannot update <folder or file>: its path is too long for this system`", text)
	}
	if !strings.Contains(text, strings.Repeat("d", 20)) {
		t.Errorf("the message names none of the folders git named: %q", text)
	}
	if w := ansi.StringWidth(text); w > 80 {
		t.Errorf("the message is %d cells wide", w)
	}
	if strings.Contains(text, "Filename too long") || strings.Contains(text, "fatal:") || strings.Contains(text, r.Root) {
		t.Errorf("git's words or the absolute path reached the footer: %q", text)
	}
	if !strings.Contains(res.LogText(), "Filename too long") {
		t.Errorf("git's words are not in the log: %q", res.LogText())
	}
	if got := head(r); got != "refs/heads/main" {
		t.Errorf("HEAD = %q: git stops before it moves it", got)
	}
	if now := snapshot(t, r); now != before {
		t.Errorf("the repository changed:\n%s\n---\n%s", before, now)
	}
	if got, want := stateRow(t, after), "Switch did not complete: HEAD is on main, no file was changed"; got != want {
		t.Errorf("the state row is %q, want %q", got, want)
	}
	if res.Snapshot.Reread != RereadEverything {
		t.Errorf("the repository was not read again: %v", res.Snapshot.Reread)
	}
	if paths, _ := asked(); len(paths) != 0 {
		t.Errorf("the probe of a lock was asked about %q for a path that is too long", paths)
	}
}

// ---- criterion 2: line endings ----

// A switch of a clean tree with `core.autocrlf=true` leaves a clean tree on Windows too, where the SYSTEM
// configuration of Git for Windows sets the same setting, and the view says nothing of a partial switch: the status
// the view reads (through the executor, the system configuration in force) is empty, and so is the isolated raw
// status of the control. The twin repository, switched by the raw command, shows what git does by itself.
func TestASwitchWithAutocrlfLeavesACleanTreeCleanOnWindows(t *testing.T) {
	writableHere(t)
	control := autocrlfRepo(t)
	cl := newE5(t, "autocrlf-control", control)
	cl.autocrlf(control)
	if raw := control.Try("switch", "--no-guess", "--no-overwrite-ignore", "feat"); raw.ExitCode != 0 {
		t.Fatalf("the control switch fails: %q", raw.Stderr)
	}
	cl.add("the control: lf.txt = %q, status = %q", read(t, control, "lf.txt"), control.Git("status", "--porcelain"))

	r := autocrlfRepo(t)
	lg := newE5(t, "autocrlf", r)
	lg.autocrlf(r)
	mainTip, featTip := r.Git("rev-parse", "refs/heads/main"), r.Git("rev-parse", "refs/heads/feat")
	m := openedWritableHere(t, r.Root)
	s := pressEnterOn(t, m, "feat")
	if s.modal != "" {
		t.Fatalf("a clean tree asked first:\n%s", s.modal)
	}
	if s.f == nil {
		t.Fatalf("nothing started (footer %q at %v)", s.after, s.level)
	}
	after, res := s.finish(t)
	lg.add("outcome=%v footer=%q level=%v", res.Outcome, s.g.footer, s.g.level)
	lg.add("lf.txt = %q, crlf.txt = %q", read(t, r, "lf.txt"), read(t, r, "crlf.txt"))
	set, err := gitread.ReadPathsChangedBetween(t.Context(), r.Root, mainTip, featTip)
	if err != nil {
		t.Fatal(err)
	}
	left, known, st := lg.statuses(r, "after the view's switch", set)

	if res.Outcome != OutcomeDone || s.g.footer != "Switched to feat" || s.g.level != components.LevelInfo {
		t.Fatalf("outcome %v, footer %q at %v (%q)", res.Outcome, s.g.footer, s.g.level, res.LogText())
	}
	if got := head(r); got != "refs/heads/feat" {
		t.Errorf("HEAD = %q", got)
	}
	if len(st.Files) != 0 || st.Truncated {
		t.Errorf("the status the view reads is not empty: %+v", st.Files)
	}
	if out := r.Git("status", "--porcelain"); out != "" {
		t.Errorf("the isolated raw status after the view's switch: %q", out)
	}
	if !known || len(left) != 0 {
		t.Errorf("NotUpdated = %q, %v: a file written with CRLF was counted as left behind", left, known)
	}
	if n := len(after.changes.Items()); n != 0 {
		t.Errorf("the Changes level lists %d files", n)
	}
	for name, v := range map[string]Model{"on screen": after, "after the message": expired(t, after)} {
		if rows := rowsContaining(v, "Switch did not complete"); len(rows) != 0 {
			t.Errorf("%s: %q", name, rows)
		}
		if rows := footerRowsMatching(v, countClaim); len(rows) != 0 {
			t.Errorf("%s: %q", name, rows)
		}
	}
}
