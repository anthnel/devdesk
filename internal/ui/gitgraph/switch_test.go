package gitgraph

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/gitread"
)

func files(paths ...string) []gitread.StatusFile {
	var out []gitread.StatusFile
	for _, p := range paths {
		kind := gitread.FileOrdinary
		if strings.HasSuffix(p, "?") {
			p, kind = strings.TrimSuffix(p, "?"), gitread.FileUntracked
		}
		out = append(out, gitread.StatusFile{Kind: kind, Path: p, Worktree: 'M', Index: '.'})
	}
	return out
}

func TestWhichChangedFilesASwitchCouldOverwrite(t *testing.T) {
	for name, tt := range map[string]struct {
		changed   []gitread.StatusFile
		differing []string
		want      []string
	}{
		"the same path":                {files("a.go"), []string{"a.go", "b.go"}, []string{"a.go"}},
		"a path the branches agree on": {files("a.go"), []string{"b.go"}, nil},
		"nothing differs":              {files("a.go"), nil, nil},
		"nothing changed":              {nil, []string{"a.go"}, nil},
		"an untracked directory with a file the target has under it": {files("dir/?"), []string{"dir/x.go"}, []string{"dir/"}},
		"an untracked directory the target has nothing under":        {files("dir/?"), []string{"other/x.go"}, nil},
		"a file here and a directory there":                          {files("a"), []string{"a/b"}, []string{"a"}},
		"a directory here and a file there":                          {files("a/b"), []string{"a"}, []string{"a/b"}},
		"a deeper directory":                                         {files("a/b/c"), []string{"a"}, []string{"a/b/c"}},
		"a name that only starts the same":                           {files("ab"), []string{"a/b", "abc"}, nil},
		"a sibling":                                                  {files("src/a"), []string{"src/b"}, nil},
		"the order of the status, once each":                         {append(files("b", "a", "b"), files("c")...), []string{"a", "b", "c"}, []string{"b", "a", "c"}},
		"a path with a space and a dash":                             {files("-x y/z"), []string{"-x y/z"}, []string{"-x y/z"}},
	} {
		t.Run(name, func(t *testing.T) {
			got := SwitchOverlap(tt.changed, tt.differing)
			if !slices.Equal(got, tt.want) {
				t.Errorf("SwitchOverlap = %q, want %q", got, tt.want)
			}
		})
	}
}

// A file renamed here overlaps by its old name too: the branches may differ on the name it had.
func TestARenamedFileOverlapsByItsOldName(t *testing.T) {
	changed := []gitread.StatusFile{{Kind: gitread.FileRenamed, Path: "new.go", From: "old.go", Index: 'R'}}
	if got := SwitchOverlap(changed, []string{"old.go"}); !slices.Equal(got, []string{"new.go"}) {
		t.Errorf("by the old name: %q", got)
	}
	if got := SwitchOverlap(changed, []string{"new.go"}); !slices.Equal(got, []string{"new.go"}) {
		t.Errorf("by the new name: %q", got)
	}
	if got := SwitchOverlap(changed, []string{"other.go"}); len(got) != 0 {
		t.Errorf("by none: %q", got)
	}
}

// The overlap is a decision about bytes: a path is never read as a pattern, a directory is its prefix
// followed by a slash, and a conflict, a submodule and a rename are the same sort of path.
func TestTheOverlapReadsNoPattern(t *testing.T) {
	if got := SwitchOverlap(files("*.go", "a?b", "[x]"), []string{"a.go", "axb", "x"}); len(got) != 0 {
		t.Errorf("a path was read as a pattern: %q", got)
	}
	if got := SwitchOverlap(files(".."), []string{"x"}); len(got) != 0 {
		t.Errorf("%q", got)
	}
}

func FuzzSwitchOverlap(f *testing.F) {
	f.Add("a/b", "a", "c")
	f.Add("dir/", "dir/x", "")
	f.Add("a", "a/b/c", "a/b")
	f.Fuzz(func(t *testing.T, changed, d1, d2 string) {
		got := SwitchOverlap([]gitread.StatusFile{{Kind: gitread.FileOrdinary, Path: changed}}, []string{d1, d2})
		if len(got) > 1 || (len(got) == 1 && got[0] != changed) {
			t.Fatalf("the answer is not a part of the status: %q for %q", got, changed)
		}
		// the same path always overlaps itself, and a path an unrelated name cannot be a prefix of is left alone
		p := strings.TrimSuffix(changed, "/")
		if p != "" && p == strings.TrimSuffix(d1, "/") && len(got) != 1 {
			t.Fatalf("%q does not overlap itself", changed)
		}
		if p != "" && !strings.ContainsRune(changed, '/') && !strings.HasPrefix(d1, changed) && !strings.HasPrefix(d2, changed) && len(got) != 0 {
			t.Fatalf("%q overlaps %q and %q", changed, d1, d2)
		}
	})
}

func TestTheSwitchSentencesTheStoryFixes(t *testing.T) {
	for name, tt := range map[string]struct{ got, want string }{
		"already on":    {AlreadyOn("main").Text, "Already on main"},
		"not found":     {ReasonBranchNotFound.Text, "Branch not found"},
		"overwritten":   {SwitchOverwrite("feat", []string{"a.go", "b/c.go"}, 2).Text, "Local changes would be overwritten by switching to feat: a.go, b/c.go"},
		"overwritten 5": {SwitchOverwrite("feat", []string{"a.go", "b/c.go", "d", "e", "f"}, 5).Text, "Local changes would be overwritten by switching to feat: a.go, b/c.go, d and 2 more"},
		"elsewhere":     {BranchElsewhere("feat", "/srv/wt/feat").Text, "feat is checked out at /srv/wt/feat"},
		"unchecked":     {SwitchUnchecked("feat").Text, "Too many files to check before switching to feat: switch in a terminal"},
		"incomplete":    {SwitchIncomplete("main").Text, "Switch did not complete: HEAD is on main — check logs"},
		"conflicts":     {ConflictsUnresolved([]string{"a.go"}, 1).Text, "Resolve the conflicts before switching: a.go"},
		"operation":     {OperationInProgress(gitlock.OpRebase).Text, "A rebase is in progress: finish or abort it in a terminal"},
		"am":            {OperationInProgress(gitlock.OpAm).Text, "An am session is in progress: finish or abort it in a terminal"},
	} {
		if tt.got != tt.want {
			t.Errorf("%s: %q, want %q", name, tt.got, tt.want)
		}
	}
}

func TestEveryOperationGitlockDetectsHasASentence(t *testing.T) {
	for _, op := range gitlock.Operations() {
		r := OperationInProgress(op)
		if _, ok := r.Checked(); !ok {
			t.Errorf("%q: the sentence %q is not the registry's", op, r.Text)
		}
	}
	if len(operationPhrases) != len(gitlock.Operations()) {
		t.Errorf("%d phrases for %d operations", len(operationPhrases), len(gitlock.Operations()))
	}
}

// A name and a path from a repository are drawable and short whatever they hold, and each switch sentence
// round-trips through Checked.
func TestTheSwitchSentencesAreDrawableBoundedAndChecked(t *testing.T) {
	hostile := "evil\x1b[31m\x1b]0;t\x07 \u202e\nname" + strings.Repeat("x", 400)
	for _, r := range []Refusal{
		AlreadyOn(hostile), SwitchOverwrite(hostile, []string{hostile, hostile}, 400), SwitchUnchecked(hostile),
		SwitchIncomplete(hostile), BranchElsewhere(hostile, hostile), ConflictsUnresolved([]string{hostile}, 9),
	} {
		for _, c := range r.Text {
			if c < 0x20 || c == 0x7f || c == 0x202e {
				t.Errorf("%s: control or bidi character %U in %q", r.Code, c, r.Text)
			}
		}
		if got, ok := r.Checked(); !ok || got.Text != r.Text {
			t.Errorf("%s: Checked = %q, %v for %q", r.Code, got.Text, ok, r.Text)
		}
		if len([]rune(r.Text)) > 220 {
			t.Errorf("%s is %d characters", r.Code, len([]rune(r.Text)))
		}
	}
}

func TestAWorktreePathIsFoldedToTheHomeAndCutFromItsFront(t *testing.T) {
	old := homeDir
	homeDir = func() string { return "/home/me" }
	t.Cleanup(func() { homeDir = old })
	if got := BranchElsewhere("b", "/home/me/work/b").Text; got != "b is checked out at ~/work/b" {
		t.Errorf("%q", got)
	}
	if got := BranchElsewhere("b", "/home/mex/work/b").Text; got != "b is checked out at /home/mex/work/b" {
		t.Errorf("a sibling of the home was folded: %q", got)
	}
	long := "/srv/" + strings.Repeat("d/", 60) + "end"
	got := BranchElsewhere("b", long).Text
	if !strings.HasSuffix(got, "/end") || !strings.Contains(got, "…") {
		t.Errorf("not cut from its front: %q", got)
	}
	if w := ansi.StringWidth(strings.TrimPrefix(got, "b is checked out at ")); w > 40 {
		t.Errorf("the path is %d cells", w)
	}
}

// The sentence about a branch another work tree has is whole on an 80-column footer, which is cut from its end:
// the name of the branch is cut so that the place survives.
func TestTheSentenceOfABranchElsewhereFitsEightyColumns(t *testing.T) {
	old := homeDir
	homeDir = func() string { return "/home/me" }
	t.Cleanup(func() { homeDir = old })
	long := strings.Repeat("branch-", 20)
	path := "/home/me/" + strings.Repeat("work/", 20) + "tree"
	got := BranchElsewhere(long, path).Text
	if w := ansi.StringWidth(got); w > 78 {
		t.Errorf("%d cells: %q", w, got)
	}
	if !strings.HasSuffix(got, "work/tree") {
		t.Errorf("the end of the path was cut: %q", got)
	}
	if r, ok := BranchElsewhere(long, path).Checked(); !ok || r.Text != got {
		t.Errorf("Checked = %q, %v", r.Text, ok)
	}
}

func TestTheSubmoduleAndLFSSentences(t *testing.T) {
	if got := SwitchSubmodule("feat", []string{"libs/sub", "b/c"}, 2).Text; got != "Switching to feat would delete the files of a submodule: libs/sub, b/c — switch in a terminal" {
		t.Error(got)
	}
	if got := SwitchLFSConfig("feat").Text; got != "Switching to feat changes .gitattributes or .lfsconfig and Git LFS is set up: switch in a terminal" {
		t.Error(got)
	}
	if got := OperationInProgress(gitlock.OpSequence).Text; got != "A cherry-pick or revert is in progress: finish or abort it in a terminal" {
		t.Error(got)
	}
}
