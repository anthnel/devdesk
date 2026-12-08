package gitgraph

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-26c (DEVDESK-928): what the registry says about a switch git began and did not finish, and the one pure
// decision of the view behind it, which of the files the switch should have written are still not in the work
// tree. Nothing here is a text git printed on Windows: none was measured, and the registry names no cause it could
// not prove ("in use by another process" is a sentence for a proof the view does not have yet).

// name22 is a file name that is exactly 22 cells wide: the longest the sentences below must show whole in 80 cells.
const name22 = "internal/ui/gitview.go"

func TestTheCutShortSentencesTheStoryFixes(t *testing.T) {
	for name, tt := range map[string]struct{ got, want string }{
		"in use":            {SwitchFileInUse("a.txt").Text, "Cannot update a.txt: it is in use by another process"},
		"in use, no file":   {SwitchFileInUse("").Text, "Cannot update a file: it is in use by another process"},
		"too long":          {SwitchPathTooLong("deep/x.txt").Text, "Cannot update deep/x.txt: its path is too long for this system"},
		"too long, no file": {SwitchPathTooLong("").Text, "Cannot update a file: its path is too long for this system"},
		"generic":           {SwitchFileFailed("a.txt").Text, "Cannot update a.txt"},
		"generic, no file":  {SwitchFileFailed("").Text, "Cannot update a file"},
		"one file":          {SwitchPartial("feat", 1).Text, "Switch did not complete: HEAD is on feat, 1 file not updated"},
		"two files":         {SwitchPartial("feat", 2).Text, "Switch did not complete: HEAD is on feat, 2 files not updated"},
		"many files":        {SwitchPartial("feat", 5000).Text, "Switch did not complete: HEAD is on feat, 5000 files not updated"},
		"detached":          {SwitchPartial(HeadDetachedCommit, 3).Text, "Switch did not complete: HEAD is on a detached commit, 3 files not updated"},
		"nothing changed":   {SwitchUnchanged("main").Text, "Switch did not complete: HEAD is on main, no file was changed"},
	} {
		if tt.got != tt.want {
			t.Errorf("%s: %q, want %q", name, tt.got, tt.want)
		}
	}
}

// A count of files is never guessed: a sentence with no file not updated is SwitchUnchanged, and one with an
// unknown count is SwitchIncomplete, so SwitchPartial refuses a count below one rather than say "0 files".
func TestAPartialSwitchWithNoCountIsRefusedByTheConstructor(t *testing.T) {
	for _, n := range []int{0, -1} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("SwitchPartial(main, %d) did not panic", n)
				}
			}()
			_ = SwitchPartial("main", n)
		}()
	}
}

// The levels are the tests' own table (expectedLevel); the registry holds each new reason once, with the words
// the story fixes in them, and the switch lists every one it can meet.
func TestTheCutShortReasonsAreInTheRegistryAndListedBySwitch(t *testing.T) {
	want := map[Code]string{
		CodeSwitchFileInUse:   "switch-file-in-use",
		CodeSwitchPathTooLong: "switch-path-too-long",
		CodeSwitchFileFailed:  "switch-file-failed",
		CodeSwitchPartial:     "switch-partial",
		CodeSwitchUnchanged:   "switch-unchanged",
	}
	listed, ok := ActionRefusals(keymap.ActSwitchBranch)
	if !ok {
		t.Fatal("the switch has no declaration")
	}
	for code, id := range want {
		if string(code) != id {
			t.Errorf("code %q, want %q", code, id)
		}
		e, found := Lookup(code)
		if !found {
			t.Errorf("%s is not in the registry", id)
			continue
		}
		if e.Level != components.LevelError {
			t.Errorf("%s is at level %v: a switch git began and did not finish is a failure", id, e.Level)
		}
		if !slices.Contains(listed, code) {
			t.Errorf("ActionRefusals(switch) does not list %s", id)
		}
	}
}

// 1 file, 2 files: the grammar agrees with the count, never "file(s)".
func TestTheCountOfFilesAgreesWithItsNumber(t *testing.T) {
	for n, want := range map[int]string{1: "1 file", 2: "2 files", 3: "3 files", 12: "12 files", 5000: "5000 files"} {
		text := SwitchPartial("main", n).Text
		if !strings.HasSuffix(text, ", "+want+" not updated") {
			t.Errorf("%d: %q", n, text)
		}
		if strings.Contains(text, "(s)") || strings.Contains(text, "1 files") {
			t.Errorf("%d: %q", n, text)
		}
	}
}

// A file name or a branch name is the repository's own text: made drawable, its credentials masked, then cut, in
// that order, so an escape sequence cannot hide a password; and every sentence is the registry's own after it
// crossed a goroutine (Checked).
func TestTheCutShortSentencesAreDrawableMaskedBoundedAndChecked(t *testing.T) {
	hostile := "evil\x1b[31m\x1b]0;t\x07 \u202e\nhttps://user:secret@example.com/x\u200b" + strings.Repeat("y", 400)
	for _, r := range []Refusal{
		SwitchFileInUse(hostile), SwitchPathTooLong(hostile), SwitchFileFailed(hostile),
		SwitchPartial(hostile, 7), SwitchPartial(hostile, 5000), SwitchUnchanged(hostile),
	} {
		for _, c := range r.Text {
			if c < 0x20 || c == 0x7f || c == 0x202e || c == 0x200b {
				t.Errorf("%s: control or invisible character %U in %q", r.Code, c, r.Text)
			}
		}
		if strings.Contains(r.Text, "secret") || strings.Contains(r.Text, "\x1b") {
			t.Errorf("%s: %q", r.Code, r.Text)
		}
		if w := ansi.StringWidth(r.Text); w > 80 {
			t.Errorf("%s is %d cells wide: %q", r.Code, w, r.Text)
		}
		if got, ok := r.Checked(); !ok || got.Text != r.Text || got.Level != r.Level {
			t.Errorf("%s: Checked = %q, %v for %q", r.Code, got.Text, ok, r.Text)
		}
	}
}

// A short hostile name keeps nothing a terminal would act on, and a password in what reads as a URL is masked.
func TestAShortHostileFileNameIsDrawableAndMasked(t *testing.T) {
	name := "a\x1b[31m\x1b]0;title\x07b https://user:secret@example.com/x"
	for _, r := range []Refusal{SwitchFileInUse(name), SwitchPathTooLong(name), SwitchFileFailed(name), SwitchPartial(name, 2), SwitchUnchanged(name)} {
		if strings.ContainsAny(r.Text, "\x1b\x07") || strings.Contains(r.Text, "secret") || strings.Contains(r.Text, "title") {
			t.Errorf("%s: %q", r.Code, r.Text)
		}
		if got, ok := r.Checked(); !ok || got.Text != r.Text {
			t.Errorf("%s: Checked = %q, %v", r.Code, got.Text, ok)
		}
	}
}

// A file name is the repository's own text, so one that holds the separator of the sentences imitates the proof
// they end in (`a: it is in use by another process`). Such a name is never put in a sentence: the sentence says
// `a file`, for the three codes, and what it says is still the registry's own (Checked).
func TestAFileNameThatImitatesTheSentenceIsNeverShown(t *testing.T) {
	for _, name := range []string{
		"a: it is in use by another process",
		"deep/x: its path is too long for this system",
		"dir/a: b",
		"x: ",
	} {
		for _, r := range []Refusal{SwitchFileInUse(name), SwitchPathTooLong(name), SwitchFileFailed(name)} {
			if strings.Contains(r.Text, "a: it") || strings.Contains(r.Text, "x: ") || strings.Contains(r.Text, "dir/a") || strings.Contains(r.Text, "deep/x") {
				t.Errorf("%s: the name reached the sentence: %q", r.Code, r.Text)
			}
			if strings.Count(r.Text, ": ") > 1 {
				t.Errorf("%s: %q holds more separators than the sentence", r.Code, r.Text)
			}
			if !strings.HasPrefix(r.Text, "Cannot update a file") {
				t.Errorf("%s: %q does not say `a file`", r.Code, r.Text)
			}
			if got, ok := r.Checked(); !ok || got.Text != r.Text {
				t.Errorf("%s: Checked = %q, %v for %q", r.Code, got.Text, ok, r.Text)
			}
		}
	}
	// a name with a colon that is no separator is a name
	if got := SwitchFileFailed("a:b.txt").Text; got != "Cannot update a:b.txt" {
		t.Errorf("%q", got)
	}
}

// The sentence is cut where it is the name that is long: the end of a path is what tells two files apart, so it
// stays, and the fact the sentence states stays whole (the footer is cut from its end).
func TestALongFileNameIsCutFromItsFrontAndTheCauseSurvives(t *testing.T) {
	long := strings.Repeat("dir/", 40) + "file-name.txt"
	for _, tc := range []struct {
		r      Refusal
		suffix string
	}{
		{SwitchFileInUse(long), ": it is in use by another process"},
		{SwitchPathTooLong(long), ": its path is too long for this system"},
	} {
		if !strings.HasSuffix(tc.r.Text, "file-name.txt"+tc.suffix) || !strings.Contains(tc.r.Text, "…") || !strings.HasPrefix(tc.r.Text, "Cannot update ") {
			t.Errorf("%q", tc.r.Text)
		}
	}
	if got := SwitchFileFailed(long).Text; !strings.HasSuffix(got, "file-name.txt") || !strings.Contains(got, "…") {
		t.Errorf("%q", got)
	}
	// a name of 22 cells is whole in every one of them, in 80 cells
	if ansi.StringWidth(name22) != 22 {
		t.Fatalf("the fixture is %d cells", ansi.StringWidth(name22))
	}
	for _, r := range []Refusal{SwitchFileInUse(name22), SwitchPathTooLong(name22), SwitchFileFailed(name22)} {
		if !strings.Contains(r.Text, name22) || ansi.StringWidth(r.Text) > 80 {
			t.Errorf("%s: %d cells: %q", r.Code, ansi.StringWidth(r.Text), r.Text)
		}
	}
	// the branch of the state sentence is cut from its end, and the count and the words after it are kept
	got := SwitchPartial(strings.Repeat("branch-", 20), 5000).Text
	if !strings.HasSuffix(got, ", 5000 files not updated") || ansi.StringWidth(got) > 80 || !strings.Contains(got, "…") {
		t.Errorf("%d cells: %q", ansi.StringWidth(got), got)
	}
	if got := SwitchPartial(name22, 12).Text; !strings.Contains(got, name22) || ansi.StringWidth(got) > 80 {
		t.Errorf("a 22-cell branch and a 2-digit count: %d cells: %q", ansi.StringWidth(got), got)
	}
	if got := SwitchUnchanged(strings.Repeat("branch-", 20)).Text; !strings.HasSuffix(got, ", no file was changed") || ansi.StringWidth(got) > 80 {
		t.Errorf("%d cells: %q", ansi.StringWidth(got), got)
	}
}

// A branch called like the words around it, or like a count, does not move the subjects: Checked reads the count
// from the end of the sentence, and a text that is not the registry's grammar is no refusal at all.
func TestCheckedReadsTheCountOfAPartialSwitchFromTheEnd(t *testing.T) {
	for _, head := range []string{"a, 5 files", "x, 1 file not updated, y", "feat"} {
		r := SwitchPartial(head, 2)
		if got, ok := r.Checked(); !ok || got.Text != r.Text {
			t.Errorf("head %q: Checked = %q, %v for %q", head, got.Text, ok, r.Text)
		}
	}
	for name, text := range map[string]string{
		"no number":           "Switch did not complete: HEAD is on main, many files not updated",
		"zero":                "Switch did not complete: HEAD is on main, 0 files not updated",
		"one, plural":         "Switch did not complete: HEAD is on main, 1 files not updated",
		"two, singular":       "Switch did not complete: HEAD is on main, 2 file not updated",
		"negative":            "Switch did not complete: HEAD is on main, -3 files not updated",
		"a sign":              "Switch did not complete: HEAD is on main, +3 files not updated",
		"a number with words": "Switch did not complete: HEAD is on main, 3 files and 2 more not updated",
		"another tail":        "Switch did not complete: HEAD is on main, 3 files updated",
	} {
		if got, ok := (Refusal{Code: CodeSwitchPartial, Level: components.LevelError, Text: text}).Checked(); ok {
			t.Errorf("%s: %q was taken for the registry's sentence (%q)", name, text, got.Text)
		}
	}
	// the other codes check their own sentences too
	for _, r := range []Refusal{
		{Code: CodeSwitchFileInUse, Level: components.LevelError, Text: "Cannot update a.txt: it is in use by another process"},
		{Code: CodeSwitchPathTooLong, Level: components.LevelError, Text: "Cannot update a.txt: its path is too long for this system"},
		{Code: CodeSwitchFileFailed, Level: components.LevelError, Text: "Cannot update a.txt"},
		{Code: CodeSwitchUnchanged, Level: components.LevelError, Text: "Switch did not complete: HEAD is on main, no file was changed"},
	} {
		if got, ok := r.Checked(); !ok || got.Text != r.Text {
			t.Errorf("%s: %q, %v", r.Code, got.Text, ok)
		}
		if _, ok := (Refusal{Code: r.Code, Level: components.LevelWarning, Text: r.Text}).Checked(); ok {
			t.Errorf("%s: another level was taken", r.Code)
		}
		// "Cannot update <file>" ends on the file name, which is the repository's own text and may hold spaces, so a
		// longer text is a legitimate name there; only the codes whose sentence ends on fixed words reject a suffix.
		if r.Code == CodeSwitchFileFailed {
			continue
		}
		if _, ok := (Refusal{Code: r.Code, Level: r.Level, Text: r.Text + " and a secret"}).Checked(); ok {
			t.Errorf("%s: a sentence with more words was taken", r.Code)
		}
	}
}

// ---- NotUpdated ----

func status(files ...gitread.StatusFile) gitread.Status {
	return gitread.Status{Files: files, Total: len(files)}
}

func modified(path string) gitread.StatusFile {
	return gitread.StatusFile{Kind: gitread.FileOrdinary, Path: path, Index: '.', Worktree: 'M'}
}

func untracked(path string) gitread.StatusFile {
	return gitread.StatusFile{Kind: gitread.FileUntracked, Path: path}
}

func TestWhichFilesASwitchLeftNotUpdated(t *testing.T) {
	submodule := gitread.StatusFile{Kind: gitread.FileOrdinary, Path: "libs/sub", Index: '.', Worktree: 'M',
		Submodule: gitread.Submodule{Is: true, CommitChanged: true}}
	renamed := gitread.StatusFile{Kind: gitread.FileRenamed, Path: "new.go", From: "old.go", Index: 'R', Worktree: '.'}
	for name, tt := range map[string]struct {
		status gitread.Status
		set    gitread.ChangedSet
		want   []string
	}{
		"the file is modified":                     {status(modified("d/f")), gitread.ChangedSet{Paths: []string{"d/f"}}, []string{"d/f"}},
		"nothing is modified":                      {status(), gitread.ChangedSet{Paths: []string{"d/f"}}, nil},
		"a clean tree, nothing differed":           {status(), gitread.ChangedSet{}, nil},
		"a modified file the branches agree on":    {status(modified("mine.txt")), gitread.ChangedSet{Paths: []string{"d/f"}}, nil},
		"a file that is untracked":                 {status(untracked("new.txt")), gitread.ChangedSet{Paths: []string{"new.txt"}}, []string{"new.txt"}},
		"under an untracked directory":             {status(untracked("d/")), gitread.ChangedSet{Paths: []string{"d/f", "d/e/g"}}, []string{"d/f", "d/e/g"}},
		"a directory that only starts the same":    {status(untracked("d/")), gitread.ChangedSet{Paths: []string{"dx/f", "d"}}, nil},
		"an untracked directory the branch spares": {status(untracked("mine/")), gitread.ChangedSet{Paths: []string{"d/f"}}, nil},
		"the order of the set, once each":          {status(modified("b"), modified("a"), modified("b")), gitread.ChangedSet{Paths: []string{"a", "b", "c"}}, []string{"a", "b"}},
		"a path twice in the set":                  {status(modified("a")), gitread.ChangedSet{Paths: []string{"a", "a"}}, []string{"a"}},
		"a gitlink is not counted":                 {status(modified("sub")), gitread.ChangedSet{Paths: []string{"sub", "f"}, Gitlinks: []string{"sub"}}, nil},
		"a gitlink and a file":                     {status(modified("sub"), modified("f")), gitread.ChangedSet{Paths: []string{"sub", "f"}, Gitlinks: []string{"sub"}}, []string{"f"}},
		"a submodule that stays one is by design":  {status(submodule), gitread.ChangedSet{Paths: []string{"libs/sub"}}, nil},
		"a rename counts at its new name":          {status(renamed), gitread.ChangedSet{Paths: []string{"new.go"}}, []string{"new.go"}},
		"a rename counts at its old name":          {status(renamed), gitread.ChangedSet{Paths: []string{"old.go"}}, []string{"old.go"}},
		"a path read as a pattern":                 {status(modified("*.go")), gitread.ChangedSet{Paths: []string{"a.go"}}, nil},
		"a path with a space and a dash":           {status(modified("-x y/z")), gitread.ChangedSet{Paths: []string{"-x y/z"}}, []string{"-x y/z"}},
	} {
		t.Run(name, func(t *testing.T) {
			got, known := NotUpdated(tt.status, tt.set)
			if !known {
				t.Fatal("the answer is unknown for a status and a set that were read whole")
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("NotUpdated = %q, want %q", got, tt.want)
			}
		})
	}
}

// A count is never guessed: an input that is cut at its cap, or has records left out, is "unknown" and carries no
// path, so the caller says nothing of a count.
func TestNotUpdatedIsUnknownWhenTheInputIsNotWhole(t *testing.T) {
	whole := status(modified("d/f"))
	set := gitread.ChangedSet{Paths: []string{"d/f"}}
	for name, tt := range map[string]struct {
		status gitread.Status
		set    gitread.ChangedSet
	}{
		"a status cut at its cap":    {gitread.Status{Files: whole.Files, Total: 1, Truncated: true}, set},
		"a status with records left": {gitread.Status{Files: whole.Files, Total: 1, Skipped: 1}, set},
		"a status shown in part":     {gitread.Status{Files: whole.Files, Total: 9}, set},
		"a set cut at its cap":       {whole, gitread.ChangedSet{Paths: []string{"d/f"}, Truncated: true}},
		"both":                       {gitread.Status{Truncated: true}, gitread.ChangedSet{Truncated: true}},
	} {
		got, known := NotUpdated(tt.status, tt.set)
		if known || len(got) != 0 {
			t.Errorf("%s: NotUpdated = %q, %v; want no paths and unknown", name, got, known)
		}
	}
}

func FuzzNotUpdated(f *testing.F) {
	f.Add("d/f", "d/f", "", false, false)
	f.Add("d/", "d/f", "d/g", true, false)
	f.Add("a", "a", "a", false, true)
	f.Add("", "", "", true, true)
	f.Add("a/b", "a", "a/b/c", false, false)
	f.Add("sub", "sub", "x", false, false)
	f.Fuzz(func(t *testing.T, statusPath, p1, p2 string, isUntracked, truncated bool) {
		file := modified(statusPath)
		if isUntracked {
			file = untracked(statusPath)
		}
		s := gitread.Status{Files: []gitread.StatusFile{file}, Total: 1, Truncated: truncated}
		set := gitread.ChangedSet{Paths: []string{p1, p2}, Gitlinks: []string{p2}}
		got, known := NotUpdated(s, set)
		if truncated {
			if known || len(got) != 0 {
				t.Fatalf("a truncated status gave %q, %v", got, known)
			}
			return
		}
		seen := map[string]bool{}
		for _, p := range got {
			if p != p1 && p != p2 {
				t.Fatalf("%q is not a path of the set (%q, %q)", p, p1, p2)
			}
			if seen[p] {
				t.Fatalf("%q twice", p)
			}
			seen[p] = true
			if p == p2 && p != p1 {
				t.Fatalf("the gitlink %q was counted", p)
			}
			under := isUntracked && strings.HasSuffix(statusPath, "/") && strings.HasPrefix(p, statusPath)
			if p != statusPath && !under {
				t.Fatalf("%q is neither the status path %q nor under it", p, statusPath)
			}
		}
		if !known {
			t.Fatal("a whole status gave an unknown answer")
		}
		// the same path in the set and the status is counted unless it is the gitlink
		if p1 != "" && p1 == statusPath && p1 != p2 && !seen[p1] {
			t.Fatalf("%q is modified and in the set and was not counted", p1)
		}
	})
}
