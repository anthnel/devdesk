package gitview

import (
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/fileinuse"
	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// GG-26c (DEVDESK-928), the proof of "in use by another process". Git for Windows says `Invalid argument` for a file
// another handle holds open (docs/measurements/2026-12-08-switch-cut-short.md, case 4), words it can say for other
// failures too, so the view says "it is in use by another process" only when a probe of the file itself proves it
// (internal/fileinuse), and the generic `Cannot update <file>` otherwise. The probe is a seam:
//
//	var fileInUse = fileinuse.InUse // func(path string) bool, in gitview (switch_cut_short.go)
//
// asked with the absolute path of the file (the root of the repository joined to the path git named, in the system's
// separators), once at most per switch, for the file the sentence is about and for no other.
//
// These tests run everywhere with the probe replaced: what a real handle does is `switch_windows_test.go`'s.

// probeLog is a probe that answers what it was told and keeps what it was asked.
type probeLog struct {
	mu    sync.Mutex
	calls []string
}

func (p *probeLog) asked() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.calls...)
}

// useFileInUse replaces the probe of the switch with one that says verdict, for the test.
func useFileInUse(t *testing.T, verdict bool) *probeLog {
	t.Helper()
	p := &probeLog{}
	old := fileInUse
	fileInUse = func(path string) bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.calls = append(p.calls, path)
		return verdict
	}
	t.Cleanup(func() { fileInUse = old })
	return p
}

// The probe the view asks in production is the one of the package that makes it (a seam is a test's door, not a
// second implementation).
func TestTheProbeOfTheSwitchIsTheFileinuseProbeInProduction(t *testing.T) {
	if reflect.ValueOf(fileInUse).Pointer() != reflect.ValueOf(fileinuse.InUse).Pointer() {
		t.Error("fileInUse is not fileinuse.InUse")
	}
}

var measuredLockedStderr = "error: unable to unlink old 'm/locked.txt': Invalid argument\nSwitched to branch 'feat'\n"

// A file git named, that is one the switch writes, with the generic class, is asked about; the proof decides the
// sentence, and git's words never do (it says the same for a permission, measured on Linux, and a handle, measured on
// Windows).
func TestAGenericFailureIsSaidInUseOnlyWhenTheProbeProvesIt(t *testing.T) {
	r := gitrepo.New(t)
	set := gitread.ChangedSet{Paths: []string{"a.txt", "m/locked.txt", "z.txt"}}
	want := filepath.Join(r.Root, "m", "locked.txt")
	exit := &gitexec.ExitError{Sub: "switch", Code: 1}
	for name, tc := range map[string]struct {
		stderr string
		err    error
	}{
		"git exited 0 and said an error": {measuredLockedStderr, nil},
		"git exited with a code":         {"error: unable to unlink old 'm/locked.txt': Invalid argument\n", exit},
		"git said a permission":          {"error: unable to unlink old 'm/locked.txt': Permission denied\nSwitched to branch 'feat'\n", nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Run("the probe proves it", func(t *testing.T) {
				probe := useFileInUse(t, true)
				got := asRefusal(t, classified(t, r, gitReads, set, gitexec.Result{Stderr: tc.stderr}, tc.err))
				if got.refusal.Code != gitgraph.CodeSwitchFileInUse || got.refusal.Text != "Cannot update m/locked.txt: it is in use by another process" {
					t.Errorf("%s %q", got.refusal.Code, got.refusal.Text)
				}
				if got.refusal.Level != components.LevelError || !got.failed || got.reread != RereadEverything {
					t.Errorf("level %v, failed %v, reread %v", got.refusal.Level, got.failed, got.reread)
				}
				if calls := probe.asked(); len(calls) != 1 || calls[0] != want {
					t.Errorf("the probe was asked %q, want exactly [%q]", calls, want)
				}
				if strings.Contains(got.refusal.Text, r.Root) || strings.Contains(got.refusal.Text, "Invalid argument") || strings.Contains(got.refusal.Text, "Permission") {
					t.Errorf("the absolute path or git's words reached the sentence: %q", got.refusal.Text)
				}
			})
			t.Run("the probe proves nothing", func(t *testing.T) {
				probe := useFileInUse(t, false)
				got := asRefusal(t, classified(t, r, gitReads, set, gitexec.Result{Stderr: tc.stderr}, tc.err))
				if got.refusal.Code != gitgraph.CodeSwitchFileFailed || got.refusal.Text != "Cannot update m/locked.txt" {
					t.Errorf("%s %q: what nothing proved is the generic sentence", got.refusal.Code, got.refusal.Text)
				}
				if !got.failed || got.reread != RereadEverything {
					t.Errorf("failed %v, reread %v", got.failed, got.reread)
				}
				if calls := probe.asked(); len(calls) != 1 || calls[0] != want {
					t.Errorf("the probe was asked %q, want exactly [%q]", calls, want)
				}
			})
		})
	}
}

// The probe is never asked about what the sentence does not name: a path git names that the switch does not write, a
// name too long (no lock is in play, and the sentence of its class says what is wrong), a folder (the probe judges
// files, and a folder is no path of the set), and a line that is not one of the measured shapes.
func TestTheProbeIsNeverAskedAboutWhatTheSwitchDoesNotWrite(t *testing.T) {
	r := gitrepo.New(t)
	long := x300()
	dir := "deep/" + d40
	set := gitread.ChangedSet{Paths: []string{"d/f", "d/" + long, dir + "/file.txt"}}
	exit := &gitexec.ExitError{Sub: "switch", Code: 1}
	for name, tc := range map[string]struct {
		stderr string
		err    error
		code   gitgraph.Code
	}{
		"a path the switch does not write":    {"error: unable to unlink old 'secret/other': Invalid argument\n", exit, gitgraph.CodeSwitchIncomplete},
		"a prefix of a path of the set":       {"error: unable to unlink old 'd/': Invalid argument\n", exit, gitgraph.CodeSwitchIncomplete},
		"a file name too long, git on Linux":  {"error: unable to create file d/" + long + ": File name too long\nSwitched to branch 'feat'\n", nil, gitgraph.CodeSwitchPathTooLong},
		"a name too long, git on Windows":     {"error: unable to create file d/" + long + ": Filename too long\nSwitched to branch 'feat'\n", nil, gitgraph.CodeSwitchPathTooLong},
		"a folder git could not create":       {"fatal: cannot create directory at '" + dir + "': Filename too long\n", exit, gitgraph.CodeSwitchPathTooLong},
		"a folder, with another reason":       {"fatal: cannot create directory at '" + dir + "': Permission denied\n", exit, gitgraph.CodeSwitchFileFailed},
		"a line that is not a measured shape": {"error: could not write d/f: Invalid argument\n", exit, gitgraph.CodeSwitchIncomplete},
		"a warning, not an error":             {"warning: unable to unlink old 'd/f': Invalid argument\n", exit, gitgraph.CodeSwitchIncomplete},
	} {
		t.Run(name, func(t *testing.T) {
			probe := useFileInUse(t, true)
			got := classified(t, r, gitReads, set, gitexec.Result{Stderr: tc.stderr}, tc.err)
			if tc.err == nil && got == nil {
				// git exited 0 and the status shows nothing left behind: a success, and no probe either
			} else if refusal := asRefusal(t, got); refusal.refusal.Code != tc.code {
				t.Errorf("code %s (%q), want %s", refusal.refusal.Code, refusal.refusal.Text, tc.code)
			}
			if calls := probe.asked(); len(calls) != 0 {
				t.Errorf("the probe was asked about %q", calls)
			}
		})
	}
}

// A path that could leave the work tree is never given to the probe, even when it is one of the set (it cannot be
// from git, but the check is the view's: the probe opens a file by the path it is given). The sentence is the generic
// one: nothing was proven.
func TestTheProbeIsNeverAskedAboutAPathThatLeavesTheWorkTree(t *testing.T) {
	r := gitrepo.New(t)
	for name, hostile := range map[string]string{
		"a parent":                    "../escape.txt",
		"a parent in the middle":      "a/../../b.txt",
		"a parent that comes back":    "a/../b.txt",
		"a parent at the end":         "a/..",
		"an absolute path":            "/etc/passwd",
		"an absolute path, Windows":   "C:/Windows/win.ini",
		"a volume with no slash":      "C:win.ini",
		"a root with a backslash":     `\\server\share\x.txt`,
		"a parent with a backslash":   `a\..\b.txt`,
		"a parent, backslash, at top": `..\b.txt`,
		"an empty component":          "a//b.txt",
	} {
		t.Run(name, func(t *testing.T) {
			set := gitread.ChangedSet{Paths: []string{hostile}}
			probe := useFileInUse(t, true)
			stderr := "error: unable to unlink old '" + hostile + "': Invalid argument\nSwitched to branch 'feat'\n"
			got := asRefusal(t, classified(t, r, gitReads, set, gitexec.Result{Stderr: stderr}, nil))
			if got.refusal.Code == gitgraph.CodeSwitchFileInUse {
				t.Errorf("a path that leaves the work tree was said in use: %q", got.refusal.Text)
			}
			if calls := probe.asked(); len(calls) != 0 {
				t.Errorf("the probe was asked about %q", calls)
			}
		})
	}
}

// Several files named: the sentence is about the first one git said, and the probe is asked about that one only, never
// about a file the sentence does not name (a probe is a handle opened on the user's file).
func TestTheProbeIsAskedAboutTheFileTheSentenceNamesOnly(t *testing.T) {
	r := gitrepo.New(t)
	set := gitread.ChangedSet{Paths: []string{"a.txt", "b.txt", "c" + strings.Repeat("c", 300)}}
	exit := &gitexec.ExitError{Sub: "switch", Code: 1}

	t.Run("two generic failures", func(t *testing.T) {
		probe := useFileInUse(t, true)
		stderr := "error: unable to unlink old 'b.txt': Invalid argument\nerror: unable to unlink old 'a.txt': Invalid argument\n"
		got := asRefusal(t, classified(t, r, gitReads, set, gitexec.Result{Stderr: stderr}, exit))
		if got.refusal.Text != "Cannot update b.txt: it is in use by another process" {
			t.Errorf("%q", got.refusal.Text)
		}
		for _, c := range probe.asked() {
			if c != filepath.Join(r.Root, "b.txt") {
				t.Errorf("the probe was asked about %q, a file the sentence does not name", c)
			}
		}
	})
	t.Run("a name too long first", func(t *testing.T) {
		probe := useFileInUse(t, true)
		stderr := "error: unable to create file " + set.Paths[2] + ": File name too long\nerror: unable to unlink old 'a.txt': Invalid argument\n"
		got := asRefusal(t, classified(t, r, gitReads, set, gitexec.Result{Stderr: stderr}, exit))
		if got.refusal.Code != gitgraph.CodeSwitchPathTooLong {
			t.Errorf("%s %q", got.refusal.Code, got.refusal.Text)
		}
		if calls := probe.asked(); len(calls) != 0 {
			t.Errorf("the probe was asked about %q for a sentence about a name that is too long", calls)
		}
	})
}

// A probe that says "in use" for a file git never named changes nothing: the sentence is built from what git said and
// the set confirmed, and the probe only picks the wording.
func TestAProbeThatSaysInUseDoesNotMakeAFailureOfASuccess(t *testing.T) {
	r := gitrepo.New(t)
	probe := useFileInUse(t, true)
	set := gitread.ChangedSet{Paths: []string{"a.txt"}}
	if err := classified(t, r, gitReads, set, gitexec.Result{Stderr: "Switched to branch 'feat'\n"}, nil); err != nil {
		t.Errorf("a switch that said nothing wrong is %v", err)
	}
	if calls := probe.asked(); len(calls) != 0 {
		t.Errorf("the probe was asked about %q for a switch that said nothing", calls)
	}
}

// On a real git: the file git could not remove is named by the proof of the probe, not by git's words. The directory
// of the stand-in makes git say `Permission denied` and exit 0 (the Linux case of the measurement); a probe that proves
// the file in use changes the sentence and nothing else, and it is asked with the path of the file in the work tree.
func TestTheSentenceOfARealSwitchFollowsTheProbeNotGitsWords(t *testing.T) {
	r := readOnlyDirectory(t)
	probe := useFileInUse(t, true)
	m := openedWritable(t, r.Root)
	s := pressEnterOn(t, m, "feat")
	_, res := s.finish(t)

	if res.Outcome != OutcomeFailed || s.g.footer != "Cannot update d/f: it is in use by another process" || s.g.level != components.LevelError {
		t.Fatalf("outcome %v, footer %q at %v", res.Outcome, s.g.footer, s.g.level)
	}
	if calls := probe.asked(); len(calls) == 0 || calls[0] != r.Path("d", "f") {
		t.Errorf("the probe was asked %q, want the file in the work tree %q", calls, r.Path("d", "f"))
	}
	if !strings.Contains(res.LogText(), "Permission denied") {
		t.Errorf("git's words are not in the log: %q", res.LogText())
	}
	if strings.Contains(s.g.footer, r.Root) {
		t.Errorf("the absolute path reached the footer: %q", s.g.footer)
	}
}

// The probe opens a file of the work tree, which can be on a share that does not answer: the switch does not wait
// for it. A probe that does not answer within the bound proves nothing, and the sentence is the generic one.
func TestAProbeThatDoesNotAnswerIsBoundedAndProvesNothing(t *testing.T) {
	release := make(chan struct{})
	old, oldBound := fileInUse, inUseProbeTimeout
	fileInUse = func(string) bool { <-release; return true }
	inUseProbeTimeout = 50 * time.Millisecond
	t.Cleanup(func() { close(release); fileInUse, inUseProbeTimeout = old, oldBound })

	r := gitrepo.New(t)
	set := gitread.ChangedSet{Paths: []string{"m/locked.txt"}}
	start := time.Now()
	got := asRefusal(t, classified(t, r, gitReads, set, gitexec.Result{Stderr: measuredLockedStderr}, nil))
	if got.refusal.Code != gitgraph.CodeSwitchFileFailed {
		t.Errorf("a probe that never answered said %q", got.refusal.Text)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("the switch waited %v for the probe", took)
	}
}

// The bound is two seconds in production: long enough for a local open, short enough for a footer that waits for it.
func TestTheProbeIsBoundedByTwoSecondsInProduction(t *testing.T) {
	if inUseProbeTimeout != 2*time.Second {
		t.Errorf("the bound is %v", inUseProbeTimeout)
	}
}
