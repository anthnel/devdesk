package gitgraph

import (
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/charmbracelet/x/ansi"
)

// GG-28 (DEVDESK-930): the words of the creation of a branch. All of it is pure. The contract the tests hold, for the
// code to be written against:
//
//	func BranchNameProblem(name string) (sentence string, problem bool)
//	func BranchConflict(name string, branches []string) (sentence string, conflict bool)
//	const GitRefusesThisName = "Git does not accept this name"
//
//	CodeBranchExists       = "branch-exists"        Warn   "Branch %s already exists"                          BranchExists(name)
//	CodeBranchNameConflict = "branch-name-conflict" Warn   "Branch %s cannot be created: branch %s is in the way"  BranchNameConflict(name, other)
//	CodeBranchNameRefused  = "branch-name-refused"  Error  GitRefusesThisName (fixed)                          ReasonBranchNameRefused
//	CodeBranchNotCreated   = "branch-not-created"   Error  "Branch %s was not created — check logs"            BranchNotCreated(name)
//	CodeCreatedNotSwitched = "created-not-switched" Warn   "Created %s — not switched: <reason>"               CreatedNotSwitched(name, reason)
//
// BranchNameProblem is the local rule, applied while the user types: the sentence of the first class the name falls
// in, and whether there is one. problem is false (and the sentence empty) for a name the rule accepts. It is STRICTER
// than git and never looser (the fuzz target and the corpus test against a real git hold that): a name it accepts is
// one gitexec.CreatableBranch accepts. A sentence is fixed per class and never echoes the name; where it quotes, it
// quotes a character of a closed list.
//
// BranchConflict says whether the name cannot be created next to an existing branch because one would be a directory
// of the other (`a/b` against `a`, and `a` against `a/b`) or because the two names differ by case alone (git's reference
// store on a case-insensitive file system holds one of them): the sentence is BranchNameConflict(name, other).Text with
// the FIRST such branch of the list, in the order given. Case is folded for the equality and for the directory test.
// An identical name is BranchExists's, not a conflict (unspecified here: the view asks for the exact name first).

const (
	hash40       = "0123456789abcdef0123456789abcdef01234567"
	hash64       = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	hashSentence = "A branch name cannot be a full commit hash: git would read it as the commit"
)

func fits(s string, cells int) bool { return ansi.StringWidth(s) <= cells }

func TestBranchNameProblemSaysOneFixedSentencePerClass(t *testing.T) {
	for name, want := range map[string]string{
		"":                       "Enter a branch name",
		"-x":                     "Branch names cannot start with -",
		"--force":                "Branch names cannot start with -",
		"-":                      "Branch names cannot start with -",
		"a b":                    "Branch names cannot contain spaces",
		"a  ":                    "Branch names cannot contain spaces",
		"a\x01b":                 "Branch names cannot contain invisible characters",
		"a\x1bb":                 "Branch names cannot contain invisible characters",
		"a\tb":                   "Branch names cannot contain invisible characters",
		"a\nb":                   "Branch names cannot contain invisible characters",
		"a\x7fb":                 "Branch names cannot contain invisible characters",
		"a\u202eb":               "Branch names cannot contain invisible characters",
		"a\u200bb":               "Branch names cannot contain invisible characters",
		"a\u2060b":               "Branch names cannot contain invisible characters",
		"a\ufeffb":               "Branch names cannot contain invisible characters",
		"a..b":                   "Branch names cannot contain ..",
		"..":                     "Branch names cannot contain ..",
		"a~":                     "Branch names cannot contain ~",
		"a^b":                    "Branch names cannot contain ^",
		"a:b":                    "Branch names cannot contain :",
		"a?b":                    "Branch names cannot contain ?",
		"a*b":                    "Branch names cannot contain *",
		"a[b":                    "Branch names cannot contain [",
		"a\\b":                   "Branch names cannot contain \\",
		"a@{b":                   "Branch names cannot contain @{",
		"a.lock":                 "A part of a branch name cannot end in .lock",
		"a/b.lock":               "A part of a branch name cannot end in .lock",
		"a.lock/b":               "A part of a branch name cannot end in .lock",
		"HEAD":                   "HEAD is a name git keeps for itself",
		"MERGE_HEAD":             "HEAD is a name git keeps for itself",
		"FETCH_HEAD":             "HEAD is a name git keeps for itself",
		"ORIG_HEAD":              "HEAD is a name git keeps for itself",
		"CHERRY_PICK_HEAD":       "HEAD is a name git keeps for itself",
		hash40:                   hashSentence, // git reads a whole hash as the commit, not as the branch
		strings.ToUpper(hash40):  hashSentence,
		hash64:                   hashSentence,
		strings.ToUpper(hash64):  hashSentence,
		strings.Repeat("x", 256): "Branch names are at most 255 bytes",
		strings.Repeat("é", 128): "Branch names are at most 255 bytes", // 256 bytes, 128 characters
	} {
		got, problem := BranchNameProblem(name)
		if !problem || got != want {
			t.Errorf("%q: (%q, %v), want (%q, true)", name, got, problem, want)
		}
	}
}

// What the rule accepts: the names of the repositories people have, in any script.
func TestBranchNameProblemAcceptsGoodNames(t *testing.T) {
	for _, name := range []string{"main", "feature/x", "feat/GG-28", "v1.2", "release-1.0.x", "fonctionnalité", "日本語", "a@b", "a-b", "x-", "Main",
		"user/name/topic", "a_b", "a+b", "a=b", "a,b", "a#b", "a%b", "a!b", "a(b)", strings.Repeat("x", 255), strings.Repeat("é", 127),
		// what git does not mask: a part of a path, 39 or 41 digits, a word that is not a whole hash
		"a/" + hash40, hash40 + "/b", hash40[:39], hash40 + "0", "g" + hash40[1:], hash64[:63], hash64 + "0"} {
		if got, problem := BranchNameProblem(name); problem || got != "" {
			t.Errorf("%q: (%q, %v), want it accepted", name, got, problem)
		}
	}
}

// The classes the story names without fixing their words each have one: a sentence, one line, in the footer's
// width, that says nothing of the name.
func TestEveryOtherClassOfAnUnusableNameHasAFixedSentence(t *testing.T) {
	const marker = "secret-marker"
	for class, name := range map[string]string{
		"an empty part":              marker + "//x",
		"a leading slash":            "/" + marker,
		"a trailing slash":           marker + "/",
		"a part starting with a dot": marker + "/.x",
		"a leading dot":              "." + marker,
		"a trailing dot":             marker + ".",
		"the lone @":                 "@",
		"a refs/ prefix":             "refs/heads/" + marker,
		"a refs/ prefix, a tag":      "refs/tags/" + marker,
		"not UTF-8":                  marker + "\xff",
		"a no-break space":           marker + "\u00a0x",
		"a NUL":                      marker + "\x00x",
	} {
		got, problem := BranchNameProblem(name)
		if !problem || got == "" {
			t.Errorf("%s (%q): (%q, %v), want a sentence", class, name, got, problem)
			continue
		}
		if strings.Contains(got, marker) {
			t.Errorf("%s: the sentence echoes the name: %q", class, got)
		}
		if !fits(got, 80) || strings.ContainsAny(got, "\n\r\t\x1b") || !utf8.ValidString(got) {
			t.Errorf("%s: %q is not one clean line of at most 80 cells", class, got)
		}
		for _, r := range got {
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
				t.Errorf("%s: U+%04X in %q", class, r, got)
			}
		}
	}
}

// A name made to be echoed, in any class, never reaches the sentence: whatever the class, only the closed words do.
func TestTheSentenceOfAProblemNeverEchoesTheName(t *testing.T) {
	const marker = "secret-marker"
	for _, name := range []string{marker + "~", marker + " x", marker + "..x", marker + ".lock", "-" + marker, marker + "\x1b[31m", marker + "@{",
		"https://user:hunter2@example.com/" + marker + "~", strings.Repeat(marker, 30)} {
		got, problem := BranchNameProblem(name)
		if !problem {
			t.Errorf("%q is accepted", name)
			continue
		}
		if strings.Contains(got, marker) || strings.Contains(got, "hunter2") || strings.ContainsRune(got, '\x1b') {
			t.Errorf("%q: the sentence holds the name: %q", name, got)
		}
	}
}

// The first class wins, in the order a person reads them: empty, a leading dash, then the characters.
func TestBranchNameProblemReadsTheClassesInOrder(t *testing.T) {
	for name, want := range map[string]string{
		"-a b":   "Branch names cannot start with -",
		"-a..b":  "Branch names cannot start with -",
		"-.lock": "Branch names cannot start with -",
	} {
		if got, _ := BranchNameProblem(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}

// The local rule is the executor's, with more: a name it accepts passes gitexec.CreatableBranch, so a name the view lets
// through is never one the safety net of the executor refuses. (A real git is asked in internal/gitread's
// TestTheLocalRuleNeverAcceptsWhatGitRefuses.)
func FuzzBranchNameProblemAgreesWithTheExecutor(f *testing.F) {
	for _, s := range []string{"main", "feature/x", "-x", "HEAD", "@", "FETCH_HEAD", "MERGE_HEAD", "refs/heads/x", "refs/x", "a b", "a..b",
		"a.lock", "a\x00b", "", "a//b", "\u202e", "fonctionnalité", "x_HEAD", "a@{b", "a/.b", "/a", "a/", ".a", "a.", "a~", "a^", "a:b", "a?b", "a*b", "a[b",
		"a\\b", "a\xffb", "a\u00a0b", strings.Repeat("x", 255), strings.Repeat("x", 256), hash40, strings.ToUpper(hash64), "a/" + hash40} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		sentence, problem := BranchNameProblem(name)
		if problem == (sentence == "") {
			t.Fatalf("%q: problem %v with the sentence %q", name, problem, sentence)
		}
		if problem {
			if !fits(sentence, 80) || strings.ContainsAny(sentence, "\n\r\x1b") {
				t.Fatalf("%q: the sentence %q is not one clean line", name, sentence)
			}
			return
		}
		if !gitexec.CreatableBranch(name) {
			t.Fatalf("the rule of the view accepts %q and the executor refuses it", name)
		}
		if name == "" || strings.HasPrefix(name, "-") || strings.ContainsRune(name, 0) || len(name) > 255 {
			t.Fatalf("the rule accepts %q", name)
		}
	})
}

func TestBranchConflict(t *testing.T) {
	existing := []string{"main", "a", "feat/x", "feat/y/z", "Release", "école", "other"}
	for _, tc := range []struct {
		name  string
		other string // "" means no conflict
	}{
		{"a/b", "a"},
		{"a/b/c", "a"},
		{"feat", "feat/x"},
		{"feat/y", "feat/y/z"},
		{"feat/x/deep", "feat/x"},
		{"Main", "main"},
		{"MAIN", "main"},
		{"release", "Release"},
		{"École", "école"},
		{"A/b", "a"},
		{"Feat", "feat/x"},
		{"ab", ""},
		{"a-b", ""},
		{"a.b", ""},
		{"feature", ""},
		{"feat/z", ""},
		{"feat/xy", ""},
		{"fe", ""},
		{"mainline", ""},
		{"x/main", ""},
		{"brand-new", ""},
	} {
		got, conflict := BranchConflict(tc.name, existing)
		if tc.other == "" {
			if conflict || got != "" {
				t.Errorf("%q: (%q, %v), want no conflict", tc.name, got, conflict)
			}
			continue
		}
		want := BranchNameConflict(tc.name, tc.other).Text
		if !conflict || got != want {
			t.Errorf("%q: (%q, %v), want (%q, true)", tc.name, got, conflict, want)
		}
	}
	if got, conflict := BranchConflict("a/b", nil); conflict || got != "" {
		t.Errorf("no branch at all: (%q, %v)", got, conflict)
	}
}

func TestBranchConflictSentenceIsTheOneOfTheCriterion(t *testing.T) {
	got, conflict := BranchConflict("a/b", []string{"a"})
	if want := "Branch a/b cannot be created: branch a is in the way"; !conflict || got != want {
		t.Errorf("(%q, %v), want %q", got, conflict, want)
	}
	got, _ = BranchConflict("Main", []string{"main"})
	if want := "Branch Main cannot be created: branch main is in the way"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// With several in the way the first of the list is named, so the sentence does not change between two reads of the
// same list.
func TestBranchConflictNamesTheFirstBranchInTheWay(t *testing.T) {
	got, conflict := BranchConflict("a/b", []string{"x", "a", "A"})
	if want := BranchNameConflict("a/b", "a").Text; !conflict || got != want {
		t.Errorf("(%q, %v), want %q", got, conflict, want)
	}
	got, _ = BranchConflict("a/b", []string{"A", "a"})
	if want := BranchNameConflict("a/b", "A").Text; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// Both names are the repository's own text (the other is read from its references): drawable, masked, bounded.
func TestBranchConflictIsDrawableAndMasked(t *testing.T) {
	got, conflict := BranchConflict("a/b", []string{"a\x1b[2J"})
	if conflict {
		t.Fatalf("a different name is no conflict: %q", got) // "a\x1b[2J" is not "a": the other holds an escape
	}
	hostile := "x\x1b[31m\u202e https://user:hunter2@example.com/p"
	got, conflict = BranchConflict(hostile+"/y", []string{hostile})
	if !conflict {
		t.Fatal("a directory of the other name is a conflict whatever the characters")
	}
	for _, r := range got {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			t.Errorf("U+%04X reaches the screen in %q", r, got)
		}
	}
	if strings.Contains(got, "hunter2") {
		t.Errorf("a password leaks in %q", got)
	}
	long := strings.Repeat("l", 300)
	got, _ = BranchConflict(long+"/y", []string{long})
	if ansi.StringWidth(got) > 200 {
		t.Errorf("a name of 300 cells is not cut: %d cells", ansi.StringWidth(got))
	}
}

// The reasons of the registry, with the level and the words the story fixes.
func TestTheCreationReasonsAreInTheRegistry(t *testing.T) {
	want := map[Code]struct {
		id    string
		level components.Level
	}{
		CodeBranchExists:       {"branch-exists", components.LevelWarning},
		CodeBranchNameConflict: {"branch-name-conflict", components.LevelWarning},
		CodeBranchNameRefused:  {"branch-name-refused", components.LevelError},
		CodeBranchNotCreated:   {"branch-not-created", components.LevelError},
		CodeCreatedNotSwitched: {"created-not-switched", components.LevelWarning},
	}
	listed, ok := ActionRefusals(keymap.ActCreateBranch)
	if !ok {
		t.Fatal("the creation of a branch has no declaration")
	}
	for code, w := range want {
		if string(code) != w.id {
			t.Errorf("code %q, want %q", code, w.id)
		}
		e, found := Lookup(code)
		if !found {
			t.Errorf("%s is not in the registry", w.id)
			continue
		}
		if e.Level != w.level {
			t.Errorf("%s is at level %v, want %v", w.id, e.Level, w.level)
		}
		if !slices.Contains(listed, code) {
			t.Errorf("ActionRefusals(create branch) does not list %s", w.id)
		}
		if s := e.Sample(); s.Text == "" || s.Code != code {
			t.Errorf("%s: sample %+v", w.id, s)
		}
	}
	if s := e(t, CodeBranchNameRefused).Sample().Text; s != GitRefusesThisName || GitRefusesThisName != "Git does not accept this name" {
		t.Errorf("branch-name-refused says %q, the constant %q", s, GitRefusesThisName)
	}
	if ReasonBranchNameRefused.Text != GitRefusesThisName || ReasonBranchNameRefused.Code != CodeBranchNameRefused || ReasonBranchNameRefused.Level != components.LevelError {
		t.Errorf("ReasonBranchNameRefused = %+v", ReasonBranchNameRefused)
	}
}

func e(t *testing.T, c Code) Entry {
	t.Helper()
	en, ok := Lookup(c)
	if !ok {
		t.Fatalf("%s is not in the registry", c)
	}
	return en
}

// The creation can meet every reason of a switch (it may switch to what it made), the reason of a repository with no
// commit, a bare one and LFS, and the five of its own.
func TestTheCreationListsTheReasonsOfTheSwitchAndItsOwn(t *testing.T) {
	create, ok := ActionRefusals(keymap.ActCreateBranch)
	if !ok {
		t.Fatal("no declaration")
	}
	sw, _ := ActionRefusals(keymap.ActSwitchBranch)
	for _, code := range sw {
		if !slices.Contains(create, code) {
			t.Errorf("the switch can meet %s and the creation, which may switch, does not list it", code)
		}
	}
	for _, code := range []Code{CodeNoCommit, CodeBareRepository, CodeLFSNotInstalled, CodeBranchExists, CodeBranchNameConflict,
		CodeBranchNameRefused, CodeBranchNotCreated, CodeCreatedNotSwitched} {
		if !slices.Contains(create, code) {
			t.Errorf("the creation does not list %s", code)
		}
	}
	for _, code := range writeRefusals {
		if !slices.Contains(create, code) {
			t.Errorf("a write meets %s and the creation does not list it", code)
		}
	}
	// and the others of the family are not listed by anything else
	for _, a := range DeclaredActions() {
		if a == keymap.ActCreateBranch {
			continue
		}
		others, _ := ActionRefusals(a)
		for _, code := range []Code{CodeBranchExists, CodeBranchNameConflict, CodeBranchNameRefused, CodeBranchNotCreated, CodeCreatedNotSwitched} {
			// GG-30: tracking a remote branch makes the branch with the same command and ends with the same switch, so it
			// meets the same conflicts and failures; what it lists is held to an exact set by its own test
			// (TestTheTrackingListsTheReasonsOfTheSwitchAndExactlyTheseOfItsOwn), not by a skip here
			if a == keymap.ActTrackBranch {
				continue
			}
			if slices.Contains(others, code) {
				t.Errorf("%q lists %s, which is the creation's", a, code)
			}
		}
	}
}

// What the creation starts, in order: the branch, then (with "create and switch") the switch.
func TestTheCreationDeclaresTheBranchAndThenTheSwitch(t *testing.T) {
	runs, ok := ActionRuns(keymap.ActCreateBranch)
	want := []Run{{gitexec.WriteLocal, "branch"}, {gitexec.WriteLocal, "switch"}}
	if !ok || !slices.Equal(runs, want) {
		t.Errorf("ActionRuns(create branch) = %v, %v, want %v", runs, ok, want)
	}
	for _, r := range runs {
		if !gitexec.Allows(r.Profile, r.Sub) {
			t.Errorf("the %s profile does not list %q", r.Profile, r.Sub)
		}
	}
}

func TestTheCreationSentencesTheStoryFixes(t *testing.T) {
	for _, tc := range []struct{ got, want string }{
		{BranchExists("feat").Text, "Branch feat already exists"},
		{BranchNameConflict("a/b", "a").Text, "Branch a/b cannot be created: branch a is in the way"},
		{BranchNotCreated("feat").Text, "Branch feat was not created — check logs"},
		{ReasonBranchNameRefused.Text, "Git does not accept this name"},
		{CreatedNotSwitched("feat", "Already on feat").Text, "Created feat — not switched: Already on feat"},
	} {
		if tc.got != tc.want {
			t.Errorf("got %q, want %q", tc.got, tc.want)
		}
	}
	for code, r := range map[Code]Refusal{
		CodeBranchExists: BranchExists("x"), CodeBranchNameConflict: BranchNameConflict("a/b", "a"),
		CodeBranchNotCreated: BranchNotCreated("x"), CodeCreatedNotSwitched: CreatedNotSwitched("x", "why"),
	} {
		if r.Code != code {
			t.Errorf("%s: the refusal carries %s", code, r.Code)
		}
		if en, _ := Lookup(code); r.Level != en.Level {
			t.Errorf("%s: level %v, the entry's %v", code, r.Level, en.Level)
		}
	}
}

// A name is the repository's, or the user's: the sentences draw it safely and mask what a URL holds.
func TestTheCreationSentencesDrawAHostileNameSafely(t *testing.T) {
	hostile := "feat\x1b[31m\u202e https://user:hunter2@example.com/p"
	for name, r := range map[string]Refusal{
		"exists":    BranchExists(hostile),
		"conflict":  BranchNameConflict(hostile, hostile+"/x"),
		"not made":  BranchNotCreated(hostile),
		"not moved": CreatedNotSwitched(hostile, hostile),
	} {
		for _, c := range r.Text {
			if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) {
				t.Errorf("%s: U+%04X reaches the screen in %q", name, c, r.Text)
			}
		}
		if strings.Contains(r.Text, "hunter2") {
			t.Errorf("%s: a password leaks in %q", name, r.Text)
		}
		// what crossed a goroutine is rebuilt by the registry, and comes out as it went in
		got, ok := r.Checked()
		if !ok || got.Text != r.Text || got.Code != r.Code || got.Level != r.Level {
			t.Errorf("%s: Checked() = %+v, %v, want the refusal back", name, got, ok)
		}
	}
}

// Checked keeps only the entry's own sentence with its subjects.
func TestCheckedKeepsOnlyTheSentencesOfTheCreation(t *testing.T) {
	for name, r := range map[string]Refusal{
		"exists":   BranchExists("feat"),
		"conflict": BranchNameConflict("a/b", "a"),
		"not made": BranchNotCreated("feat"),
		"switched": CreatedNotSwitched("feat", "Already on feat"),
		"refused":  ReasonBranchNameRefused,
	} {
		if got, ok := r.Checked(); !ok || got != r {
			t.Errorf("%s: %+v, %v", name, got, ok)
		}
		forged := r
		forged.Text = "Everything is fine"
		if _, ok := forged.Checked(); ok && name != "refused" {
			t.Errorf("%s: a forged sentence was accepted", name)
		}
		if got, ok := forged.Checked(); name == "refused" && (!ok || got.Text != GitRefusesThisName) {
			t.Errorf("a fixed sentence is the registry's: %+v, %v", got, ok)
		}
		wrongLevel := r
		wrongLevel.Level = components.LevelInfo
		if _, ok := wrongLevel.Checked(); ok {
			t.Errorf("%s: a level that is not the entry's was accepted", name)
		}
	}
	extended := BranchExists("feat")
	extended.Text += "; run rm -rf"
	if got, ok := extended.Checked(); ok && !strings.HasSuffix(got.Text, "already exists") {
		t.Errorf("a sentence that extends was kept as it was: %q", got.Text)
	}
}

// created-not-switched says first that the branch exists, then why the switch did not happen, in the width of the
// footer whatever the two texts are, and a text that was cut is still a sentence the registry accepts.
func TestCreatedNotSwitchedFitsTheFooterAndIsStable(t *testing.T) {
	longReason := "Your local changes would be overwritten by switching to feat: " + strings.Repeat("src/very/long/path/", 10) + "file.go and 12 more"
	for name, tc := range map[string]struct{ branch, reason string }{
		"short":              {"feat", "Already on feat"},
		"a long reason":      {"feat/x", longReason},
		"a long name":        {strings.Repeat("n", 300), "Already on feat"},
		"both long":          {strings.Repeat("n", 300), longReason},
		"wide characters":    {strings.Repeat("日本語", 40), strings.Repeat("日本語", 40)},
		"an escape sequence": {"a\x1b[2Jb", "x\x1b]0;title\x07y"},
	} {
		r := CreatedNotSwitched(tc.branch, tc.reason)
		if w := ansi.StringWidth(r.Text); w > 80 {
			t.Errorf("%s: %d cells, at most 80: %q", name, w, r.Text)
		}
		if !strings.HasPrefix(r.Text, "Created ") || !strings.Contains(r.Text, " — not switched: ") {
			t.Errorf("%s: %q lost its shape", name, r.Text)
		}
		got, ok := r.Checked()
		if !ok || got.Text != r.Text {
			t.Errorf("%s: Checked() = %q, %v, want it back: %q", name, got.Text, ok, r.Text)
		}
		if strings.ContainsAny(r.Text, "\n\x1b") {
			t.Errorf("%s: %q is not drawable", name, r.Text)
		}
	}
	// the name is whole while the reason gives way
	r := CreatedNotSwitched("feature/x", longReason)
	if !strings.HasPrefix(r.Text, "Created feature/x — not switched: Your local changes") || !strings.HasSuffix(r.Text, "…") {
		t.Errorf("the reason was not the one to give way: %q", r.Text)
	}
	// a text that fits is kept as it is
	if r := CreatedNotSwitched("feat", "Your local changes would be overwritten"); r.Text != "Created feat — not switched: Your local changes would be overwritten" {
		t.Errorf("a text that fits was changed: %q", r.Text)
	}
	// credentials of a URL in the reason are masked
	if r := CreatedNotSwitched("feat", "see https://user:hunter2@example.com/x"); strings.Contains(r.Text, "hunter2") {
		t.Errorf("a password leaks: %q", r.Text)
	}
}

// The footer is cut from its end, so what a sentence states must come whole and the name is what gives way: a name of
// the longest width the registry shows (60 cells) or longer, narrow or wide, leaves every sentence of the creation in
// 80 cells with its fact and its end. (CreatedNotSwitched has its own test above.)
func TestTheSentencesOfACreationKeepTheirEndWithALongName(t *testing.T) {
	names := map[string]string{
		"60 cells":        strings.Repeat("n", 60),
		"300 cells":       strings.Repeat("n", 300),
		"wide characters": strings.Repeat("日本語", 40),
		"a path":          "feature/" + strings.Repeat("deeply/nested/", 8) + "name",
	}
	const short = "1a2b3c4d"
	for label, name := range names {
		for what, tc := range map[string]struct {
			text  string
			start string
			end   string
		}{
			"exists":            {BranchExists(name).Text, "Branch n", "already exists"},
			"not created":       {BranchNotCreated(name).Text, "Branch n", "— check logs"},
			"conflict":          {BranchNameConflict(name, name+"/x").Text, "Branch n", "is in the way"},
			"created":           {BranchCreatedAt(name, short, false), "Created n", " at " + short},
			"created detached":  {BranchCreatedAt(name, short, true), "Created n", "at " + short + " — HEAD is still detached"},
			"created, switched": {BranchCreatedAndSwitched(name), "Created n", "and switched to it"},
		} {
			if label == "wide characters" {
				tc.start = tc.start[:strings.LastIndex(tc.start, " ")+1] + "日"
			}
			if label == "a path" {
				tc.start = tc.start[:strings.LastIndex(tc.start, " ")+1] + "feature/"
			}
			if w := ansi.StringWidth(tc.text); w > 80 {
				t.Errorf("%s, %s: %d cells: %q", label, what, w, tc.text)
			}
			if !strings.HasPrefix(tc.text, tc.start) || !strings.HasSuffix(tc.text, tc.end) {
				t.Errorf("%s, %s: %q does not start with %q and end with %q", label, what, tc.text, tc.start, tc.end)
			}
		}
		// still sentences the registry rebuilds
		for _, r := range []Refusal{BranchExists(name), BranchNotCreated(name), BranchNameConflict(name, name+"/x")} {
			if got, ok := r.Checked(); !ok || got.Text != r.Text {
				t.Errorf("%s: %q is not rebuilt by the registry (%q, %v)", label, r.Text, got.Text, ok)
			}
		}
	}
	// a short name is untouched
	if got := BranchCreatedAt("feat", short, true); got != "Created feat at 1a2b3c4d — HEAD is still detached" {
		t.Errorf("%q", got)
	}
	if got := BranchCreatedAndSwitched("feat"); got != "Created feat and switched to it" {
		t.Errorf("%q", got)
	}
	// the two names of a conflict share what is left: a short one is kept whole
	if got := BranchNameConflict(strings.Repeat("n", 100), "a").Text; !strings.HasSuffix(got, "branch a is in the way") || ansi.StringWidth(got) > 80 {
		t.Errorf("%q", got)
	}
}

// GG-30: what tracking a remote branch lists is the reasons of a switch, which it ends with, plus an EXACT set of its own:
// the three words of the tracking, and the four the creation's command and the switch that follows it can meet. The
// creation's "a branch of that name exists" is not among them (the tracking words it as local-branch-exists). The set is
// compared, so a code added to either side fails here and has to be argued.
func TestTheTrackingListsTheReasonsOfTheSwitchAndExactlyTheseOfItsOwn(t *testing.T) {
	track, ok := ActionRefusals(keymap.ActTrackBranch)
	if !ok {
		t.Fatal("no declaration")
	}
	sw, _ := ActionRefusals(keymap.ActSwitchBranch)
	for _, code := range sw {
		if !slices.Contains(track, code) {
			t.Errorf("the switch can meet %s and the tracking, which ends with one, does not list it", code)
		}
	}
	for _, code := range writeRefusals {
		if !slices.Contains(track, code) {
			t.Errorf("a write meets %s and the tracking does not list it", code)
		}
	}
	var own []Code
	for _, code := range track {
		if !slices.Contains(sw, code) && !slices.Contains(writeRefusals, code) {
			own = append(own, code)
		}
	}
	want := []Code{CodeLocalBranchExists, CodeRemoteNotTrackable, CodeCreatedNotTracked,
		CodeBranchNameConflict, CodeBranchNameRefused, CodeBranchNotCreated, CodeCreatedNotSwitched}
	slices.Sort(own)
	slices.Sort(want)
	if !slices.Equal(own, want) {
		t.Errorf("the tracking lists %v beyond the switch and the writes, want exactly %v", own, want)
	}
	if slices.Contains(track, CodeBranchExists) {
		t.Errorf("the tracking lists %s, which is the creation's alone", CodeBranchExists)
	}
}
