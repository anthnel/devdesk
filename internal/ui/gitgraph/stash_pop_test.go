package gitgraph

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-36b (DEVDESK-937, D248): `enter` at the Stash level applies an entry DevDesk made and drops it only when the apply
// exited 0. What is decided without a repository lives here: the sentences, the paths that are in the way, and what the
// action declares it runs and can meet. The codes are written as strings, as in stash_test.go.

var popOutcomeCodes = []Code{
	"stash-apply-conflict", "stash-apply-failed-unchanged", "stash-apply-failed-changed",
	"stash-applied-not-dropped", "stash-applied-dropped-other", "stash-applied-entry-gone",
}

var popCodes = append([]Code{"stash-local-changes", "stash-ignored-in-way"}, popOutcomeCodes...)

func TestTheFixedSentencesOfAPop(t *testing.T) {
	for _, tc := range []struct {
		name  string
		got   Refusal
		code  Code
		level components.Level
		text  string
	}{
		{"local changes", ReasonStashLocalChanges, "stash-local-changes", components.LevelWarning,
			"Working tree has local changes: commit or stash them first"},
		{"failed, unchanged", ReasonStashApplyFailedUnchanged, "stash-apply-failed-unchanged", components.LevelError,
			"Stash was not applied — your files are unchanged; the entry was kept"},
		{"failed, changed", ReasonStashApplyFailedChanged, "stash-apply-failed-changed", components.LevelError,
			"Stash did not apply completely — check your files; the entry was kept"},
		{"applied, not dropped", ReasonStashAppliedNotDropped, "stash-applied-not-dropped", components.LevelError,
			"Stash applied, but its entry was not dropped — check the stash list"},
		{"applied, entry gone", ReasonStashAppliedEntryGone, "stash-applied-entry-gone", components.LevelWarning,
			"Stash applied; its entry had already left the stash list"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := Refusal{Code: tc.code, Level: tc.level, Text: tc.text}
			if tc.got != want {
				t.Errorf("got %+v, want %+v", tc.got, want)
			}
			if w := ansi.StringWidth(tc.got.Text); w > 80 {
				t.Errorf("%d cells wide, more than 80", w)
			}
			if got, ok := tc.got.Checked(); !ok || got != tc.got {
				t.Errorf("Checked = %+v, %v; want the same refusal back", got, ok)
			}
		})
	}
}

// The two sentences that name files: three at most, the count of the rest, each name drawable and cut from its front.
func TestTheSentencesOfAPopThatNameFiles(t *testing.T) {
	long := "some/very/long/folder/of/a/project/settings.local.yaml"
	for _, tc := range []struct {
		name           string
		mk             func([]string, int) Refusal
		code           Code
		level          components.Level
		prefix, suffix string
	}{
		{"ignored in the way", StashIgnoredInWay, "stash-ignored-in-way", components.LevelWarning,
			"Ignored files are in the way of this entry: ", " — move them first"},
		{"conflict", StashApplyConflict, "stash-apply-conflict", components.LevelError,
			"Stash applied with conflicts: ", "; the entry was kept"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := tc.mk([]string{".env", "d/x"}, 2)
			want := Refusal{Code: tc.code, Level: tc.level, Text: tc.prefix + ".env, d/x" + tc.suffix}
			if r != want {
				t.Errorf("got %+v, want %+v", r, want)
			}
			if got, ok := r.Checked(); !ok || got != r {
				t.Errorf("Checked = %+v, %v", got, ok)
			}

			r = tc.mk([]string{"a", "b", "c", "d", "e"}, 5)
			if want := tc.prefix + "a, b, c and 2 more" + tc.suffix; r.Text != want {
				t.Errorf("five files: %q, want %q", r.Text, want)
			}

			r = tc.mk([]string{"bad\x1b[31m\nname", long, "\u202eexe.txt"}, 9)
			if strings.ContainsAny(r.Text, "\n\r\t\x1b\u202e") || r.Text != ansi.Strip(r.Text) {
				t.Errorf("a name was not made drawable: %q", r.Text)
			}
			if strings.Contains(r.Text, long) || !strings.Contains(r.Text, "local.yaml") {
				t.Errorf("a long name is shown by its end: %q", r.Text)
			}
			list := strings.TrimSuffix(strings.TrimPrefix(r.Text, tc.prefix), tc.suffix)
			if w := ansi.StringWidth(list); w > 80 {
				t.Errorf("the list of files is %d cells wide, more than 80", w)
			}
			if !strings.HasSuffix(r.Text, "and 6 more"+tc.suffix) {
				t.Errorf("the count of the rest is lost: %q", r.Text)
			}
			if got, ok := r.Checked(); !ok || got != r {
				t.Errorf("hostile names: Checked = %+v, %v", got, ok)
			}
		})
	}
}

func TestTheSentenceOfAPopThatDroppedAnotherEntry(t *testing.T) {
	for name, sha := range map[string]string{"SHA-1": shaOf('a'), "SHA-256": strings.Repeat("e", 64)} {
		t.Run(name, func(t *testing.T) {
			r := StashAppliedDroppedOther(sha)
			want := Refusal{Code: "stash-applied-dropped-other", Level: components.LevelError,
				Text: "Stash applied, but another stash entry was dropped (" + sha + ") — the entry was kept"}
			if r != want {
				t.Errorf("got %+v, want %+v (the SHA is never cut)", r, want)
			}
			if got, ok := r.Checked(); !ok || got != r {
				t.Errorf("Checked = %+v, %v", got, ok)
			}
		})
	}
	for _, bad := range []string{"", "main", "abc1234", strings.ToUpper(shaOf('a')), shaOf('a') + "\n", "\x1b[31m" + shaOf('a')} {
		r := StashAppliedDroppedOther(bad)
		if bad != "" && strings.Contains(r.Text, bad) {
			t.Errorf("%q is carried by %q", bad, r.Text)
		}
		if r.Level != components.LevelError || !strings.HasPrefix(r.Text, "Stash applied, but another stash entry was dropped") ||
			strings.ContainsAny(r.Text, "\n\x1b") {
			t.Errorf("%q: got %+v", bad, r)
		}
		if got, ok := r.Checked(); !ok || got != r {
			t.Errorf("%q: Checked = %+v, %v", bad, got, ok)
		}
	}
}

func TestAppliedSentenceNamesSevenDigits(t *testing.T) {
	for _, sha := range []string{"1234567" + strings.Repeat("a", 33), "1234567" + strings.Repeat("e", 57)} {
		if got, want := AppliedSentence(sha), "Applied and dropped stash entry 1234567"; got != want {
			t.Errorf("AppliedSentence = %q, want %q", got, want)
		}
	}
	for _, bad := range []string{"", "abc", "\x1b[31m" + shaOf('a'), "refs/stash@{0}"} {
		got := AppliedSentence(bad)
		if got == "" || (bad != "" && strings.Contains(got, bad)) || got != ansi.Strip(got) || ansi.StringWidth(got) > 80 {
			t.Errorf("AppliedSentence(%q) = %q: one plain line with no trace of the value", bad, got)
		}
	}
}

// fakeTree answers lstat from a map of the paths that exist; a path under a file answers ENOTDIR, as the system does.
func fakeTree(files map[string]fs.FileMode) func(string) (fs.FileMode, error) {
	return func(rel string) (fs.FileMode, error) {
		if m, ok := files[rel]; ok {
			return m, nil
		}
		for i := range rel {
			if rel[i] == '/' {
				if m, ok := files[rel[:i]]; ok && !m.IsDir() {
					return 0, &fs.PathError{Op: "lstat", Path: rel, Err: syscall.ENOTDIR}
				}
			}
		}
		return 0, &fs.PathError{Op: "lstat", Path: rel, Err: fs.ErrNotExist}
	}
}

func fakeFiles(tree map[string]fs.FileMode) func(string, func(string) bool) error {
	return func(dir string, file func(string) bool) error {
		for rel, m := range tree {
			if !m.IsDir() && strings.HasPrefix(rel, dir+"/") && !file(rel) {
				break
			}
		}
		return nil
	}
}

func TestInTheWay(t *testing.T) {
	const file, dir, link = fs.FileMode(0o644), fs.ModeDir | 0o755, fs.ModeSymlink | 0o777
	for _, tc := range []struct {
		name  string
		tree  map[string]fs.FileMode
		paths []string
		want  []string
		// removed are the paths the entry deletes
		removed []string
	}{
		{"nothing to look at", nil, nil, nil, nil},
		{"absent", nil, []string{"a", "d/x", "a/b/c"}, nil, nil},
		{"the file exists", map[string]fs.FileMode{".env": file}, []string{".env"}, []string{".env"}, nil},
		{"a folder stands at the path", map[string]fs.FileMode{"a": dir}, []string{"a"}, []string{"a"}, nil},
		{"a link stands at the path", map[string]fs.FileMode{"a": link}, []string{"a"}, []string{"a"}, nil},
		{"an ignored folder exists, the file does not", map[string]fs.FileMode{"d": dir}, []string{"d/x"}, nil, nil},
		{"a parent is a file", map[string]fs.FileMode{"d": file}, []string{"d/x"}, []string{"d/x"}, nil},
		{"a parent further up is a file", map[string]fs.FileMode{"a": dir, "a/b": file}, []string{"a/b/c/d"}, []string{"a/b/c/d"}, nil},
		{"a parent is a link", map[string]fs.FileMode{"d": link}, []string{"d/x"}, []string{"d/x"}, nil},
		{"a parent is a link and the path resolves through it", map[string]fs.FileMode{"d": link, "d/x": file}, []string{"d/x"}, []string{"d/x"}, nil},
		{"only those in the way, in order", map[string]fs.FileMode{"c": file, "a": file}, []string{"c", "b", "a"}, []string{"c", "a"}, nil},
		{"a parent the entry removes", map[string]fs.FileMode{"a": file}, []string{"a/b"}, nil, []string{"a"}},
		{"a parent the entry does not remove", map[string]fs.FileMode{"a": file}, []string{"a/b"}, []string{"a/b"}, []string{"c"}},
		{"a file the entry removes and holds as untracked", map[string]fs.FileMode{"a": file}, []string{"a"}, []string{"a"}, []string{"a"}},
		{"a folder of files the entry removes", map[string]fs.FileMode{"d": dir, "d/x": file, "d/s": dir, "d/s/y": link},
			[]string{"d"}, nil, []string{"d/x", "d/s/y"}},
		{"a folder with one file left", map[string]fs.FileMode{"d": dir, "d/x": file, "d/y": file}, []string{"d"}, []string{"d"}, []string{"d/x"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := InTheWay(tc.paths, tc.removed, fakeTree(tc.tree), fakeFiles(tc.tree))
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCopiesInTheWay(t *testing.T) {
	stands := map[string]error{
		"a~Updated upstream": nil, "d/b~Stashed changes_0": nil, "f/c~Updated upstream": syscall.ENOTDIR,
	}
	lstat := func(rel string) (fs.FileMode, error) {
		if err, ok := stands[rel]; ok {
			return 0, err
		}
		return 0, fs.ErrNotExist
	}
	got, err := CopiesInTheWay([]string{"a", "d/b", "f/c"}, lstat)
	if want := []string{"a~Updated upstream", "d/b~Stashed changes_0"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("CopiesInTheWay = %q, %v; want %q", got, err, want)
	}
	broken := errors.New("broken")
	for _, path := range []string{"a", "../a"} {
		if _, err := CopiesInTheWay([]string{path}, func(string) (fs.FileMode, error) { return 0, broken }); err == nil {
			t.Errorf("CopiesInTheWay(%q) did not fail", path)
		}
	}
}

func TestInTheWayFailsRatherThanGuess(t *testing.T) {
	broken := errors.New("input/output error")
	for _, failing := range []string{"d", "d/x"} {
		lstat := func(rel string) (fs.FileMode, error) {
			if rel == failing {
				return 0, broken
			}
			if rel == "d" {
				return fs.ModeDir, nil
			}
			return 0, fs.ErrNotExist
		}
		if _, err := InTheWay([]string{"d/x"}, nil, lstat, fakeFiles(nil)); !errors.Is(err, broken) {
			t.Errorf("lstat of %q fails: err = %v, want it returned", failing, err)
		}
	}
	for _, path := range []string{"../x", "a/../../x", "/etc/passwd", ""} {
		asked := []string{}
		_, err := InTheWay([]string{path}, nil, func(rel string) (fs.FileMode, error) {
			asked = append(asked, rel)
			return 0, fs.ErrNotExist
		}, fakeFiles(nil))
		if err == nil {
			t.Errorf("%q: no error for a path that is not local", path)
		}
		if len(asked) != 0 {
			t.Errorf("%q: lstat was asked about %q", path, asked)
		}
	}
}

func TestAPopRunsAnApplyThenADrop(t *testing.T) {
	runs, ok := ActionRuns(keymap.ActPop)
	want := []Run{{gitexec.WriteLocal, "stash apply"}, {gitexec.WriteLocal, "stash drop"}}
	if !ok || !slices.Equal(runs, want) {
		t.Errorf("ActionRuns(ActPop) = %v (%v), want %v", runs, ok, want)
	}
	for _, r := range runs {
		if !gitexec.Allows(r.Profile, r.Sub) {
			t.Errorf("%s does not allow %q", r.Profile, r.Sub)
		}
	}
	if !TouchesFiles(keymap.ActPop) {
		t.Error("a pop writes files: the LFS gate applies")
	}
}

func TestStashPopDeclaresWhatItCanMeet(t *testing.T) {
	codes, ok := ActionRefusals(keymap.ActPop)
	if !ok {
		t.Fatal("ActPop is not declared")
	}
	want := append(slices.Clone(writeRefusals), CodeLFSNotInstalled, CodeBareRepository, CodeNoCommit,
		CodeOperationInProgress, CodeStashGone, CodeStashMemoryUnread, CodeStashRecordNotUpdated)
	for _, w := range append(want, popCodes...) {
		if !slices.Contains(codes, w) {
			t.Errorf("ActPop does not declare %q (has %v)", w, codes)
		}
	}
	for _, a := range DeclaredActions() {
		if a == keymap.ActPop {
			continue
		}
		others, _ := ActionRefusals(a)
		for _, c := range popCodes {
			if slices.Contains(others, c) {
				t.Errorf("%q lists %s, a reason of the pop", a, c)
			}
		}
	}
}
