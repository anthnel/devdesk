package gitgraph

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-32 (DEVDESK-933, D242): the words and the decisions of the commit of the git view. All of it is pure. The
// answers of the user to the questions of the plan (Q1 to Q14, all "as recommended") are what these tests hold. The
// contract, for the code to be written against (internal/ui/gitgraph/commit.go, refusal.go, actions.go):
//
// The message (Q7, Q8, Q12). The field accepts what is typed or pasted; the view cleans it when `enter` is pressed:
//
//	func CleanCommitMessage(raw string) string
//	    ONE line, with no byte git or a terminal could act on:
//	    - a line break (LF, CR, CR LF, U+0085, U+2028, U+2029) or a tab, with the white space around it, is ONE space
//	      (`a\n\nb` is `a b`, `a \r\n b` is `a b`); a run of ordinary spaces with none of those is kept (`a  b`);
//	    - the other control characters are REMOVED (C0 including NUL and ESC, DEL, C1), not replaced; the bytes after an
//	      ESC stay (`a\x1b[31mb` is `a[31mb`), they are text;
//	    - the bidirectional controls (U+200E, U+200F, U+061C, U+202A to U+202E, U+2066 to U+2069) and the invisible
//	      characters of no width (U+200B, U+2060, U+FEFF) are REMOVED; the zero width joiner U+200D (emoji sequences)
//	      and U+200C are kept;
//	    - a byte that is not UTF-8 becomes U+FFFD, so the output is always valid UTF-8 (the executor refuses a message
//	      that is not);
//	    - the result is trimmed of white space at both ends; the same function applied twice gives the same text.
//
//	const MaxCommitMessageChars = 1000, SubjectCells = 72
//	const CommitMessageEmpty = "Commit message is empty"
//	func CommitMessageProblem(clean string) (string, bool)
//	    "" -> (CommitMessageEmpty, true); more than MaxCommitMessageChars runes -> `Commit message is too long: 1204
//	    characters, at most 1000`; else ("", false). It is the text of the underlined field (Rule 140), not a registry reason.
//	func SubjectHint(clean string) (string, bool)
//	    past SubjectCells CELLS: `Subject is 84 cells: 72 or fewer reads best in git log` (the number is the width in
//	    cells, which is what git log shows), an Info hint and never a refusal; at 72 or less, none.
//	func NotStagedNote(unstaged int, more bool) (string, bool)
//	    `1 change not staged stays as it is`, `2 changes not staged stay as they are`, and with the status incomplete
//	    `2 changes and more not staged stay as they are`; nothing to say with 0 and a complete status (Q11).
//
// The place (Q5, Q9, Q13). The facts of the title, the footer and the confirmation:
//
//	type CommitPlace struct{ Branch, Short string; Detached, Unborn bool; Staged, Unstaged int; More bool }
//	func CommitTitle(p CommitPlace) string
//	    `Commit to main · 3 staged files` (`1 staged file`; no count when More: it is a lower bound, or when 0),
//	    `First commit on main` for a branch with no commit, `Commit on a detached HEAD at 1a2b3c4`.
//	func IdentityLine(name, email string) string
//	    `Ada <ada@example.invalid>`: drawable, at most 60 cells, the e-mail kept whole when anything of the name can go.
//	func Committed(short string, p CommitPlace) string
//	    `Committed 1a2b3c4 on main`, `Committed 1a2b3c4 on a detached HEAD`, `Committed 1a2b3c4 — first commit on main`.
//	    A branch is drawable and at most 40 cells in the title and here.
//	const DetachedCommitTitle, DetachedCommitQuestion, DetachedCommitHint
//
// The decisions (D-f of the plan; the platform is the view's, first):
//
//	type CommitFacts struct {
//		Bare bool; Operation gitlock.Operation; Unmerged []string; UnmergedTotal int
//		StatusWhole bool; Staged int
//		Config *gitread.CommitConfig // nil: not read yet, the key is lit (Q4)
//		Hooks  gitread.CommitHooks
//	}
//	func CommitRefusal(f CommitFacts) (Refusal, bool)
//	    in this order: a bare repository, an operation in progress (Q10), unmerged entries, nothing staged (a complete
//	    status with no staged row; an incomplete one with none seen is lit and git decides), a known absent identity (Q3,
//	    Q4), signing on (Q2), a hook a commit would start (Q1). A detached HEAD and a branch with no commit grey nothing.
//
// The reasons (refusal.go), with their levels and sentences:
//
//	nothing-staged   Warn   `Nothing is staged`
//	identity-unset   Warn   `Git identity is not set (user.name, user.email)`
//	commit-hooks     Warn   a sentence that names the first hook and says to commit from a terminal for now (Q1)
//	commit-signing   (GG-34: gone from the registry, signing is no refusal any more)
//	commit-not-made  Error  `Commit did not complete — check logs`
//	bare-repository, operation-in-progress, conflicts-unresolved, lock-held, repository-changed: reused as they are

func TestTheCommitReasonsAreInTheRegistry(t *testing.T) {
	for _, w := range []struct {
		code  Code
		id    string
		level components.Level
		text  string
		r     Refusal
	}{
		{CodeNothingStaged, "nothing-staged", components.LevelWarning, "Nothing is staged", ReasonNothingStaged},
		{CodeIdentityUnset, "identity-unset", components.LevelWarning, "Git identity is not set (user.name, user.email)", ReasonIdentityUnset},
		// GG-34: the two fixed sentences of a signature that needed a passphrase (the sentence of the story takes 83 cells)
		{CodeCommitSigningPassphrase, "commit-signing-passphrase", components.LevelError, "Signing needs a passphrase: unlock your key agent, or commit from a terminal", ReasonSigningPassphrase},
		{CodeCommitSigningPassphraseSSH, "commit-signing-passphrase-ssh", components.LevelError, "SSH signing needs a passphrase: unlock your key agent, or commit from a terminal", ReasonSigningPassphraseSSH},
		{CodeCommitNotMade, "commit-not-made", components.LevelError, "Commit did not complete — check logs", ReasonCommitNotMade},
	} {
		if string(w.code) != w.id {
			t.Errorf("code %v is %q, want %q", w.code, string(w.code), w.id)
		}
		e, ok := Lookup(w.code)
		if !ok {
			t.Errorf("%s is not in the registry", w.id)
			continue
		}
		if e.Level != w.level || !e.Fixed() || e.Sample().Text != w.text {
			t.Errorf("%s: level %v, sentence %q, want %v and %q", w.id, e.Level, e.Sample().Text, w.level, w.text)
		}
		if w.r.Code != w.code || w.r.Text != w.text || w.r.Level != w.level {
			t.Errorf("%s: the ready reason is %+v", w.id, w.r)
		}
		if again, ok := w.r.Checked(); !ok || again != w.r {
			t.Errorf("%s does not survive Checked: %+v", w.id, again)
		}
		if width := ansi.StringWidth(w.text); width > 80 {
			t.Errorf("%s: %d cells, the footer holds 80", w.id, width)
		}
	}
	// GG-33a: a hook that is there no longer refuses a commit, the code of that refusal is gone
	if e, ok := Lookup(Code("commit-hooks")); ok {
		t.Errorf("commit-hooks is still in the registry: %+v", e)
	}
}

// GG-34 (DEVDESK-936, D245): signing is no refusal of the key any more. The contract, for the code to be written:
//
//	gitread.CommitConfig gains Format and LocalProgram (commitconfig.go); CommitConfig.Signs stays (the field says
//	"Signed with your GPG key" with it, Q9)
//	func SigningProgramRefused(shape string) Refusal            // commit-signing-program, Warn, `The repository sets <shape>: refusing to run it`
//	var ReasonSigningPassphrase, ReasonSigningPassphraseSSH     // fixed: commit-signing-passphrase, commit-signing-passphrase-ssh, Error
//	func SigningFailed(reason string) Refusal                   // commit-signing-failed, Error, `Signing failed: <reason> — nothing was committed`
//	CommitRefusal: no refusal for Config.Signs; a non-empty Config.LocalProgram is SigningProgramRefused(LocalProgram),
//	after the identity and before the hooks that cannot be ruled out. A signing program of the user's own files is
//	no LocalProgram and greys nothing (criterion 4).
//	The code commit-signing leaves the registry and the const CodeCommitSigning, ReasonCommitSigning are removed.
//	The four new codes are listed by ActionRefusals(ActCommit) and by no other action.

// signingProgramShapes are the shapes gitread.CommitConfig.LocalProgram can have (the raw subsection never).
var signingProgramShapes = []string{"gpg.program", "gpg.openpgp.program", "gpg.x509.program", "gpg.ssh.program",
	"gpg.ssh.defaultKeyCommand", "gpg.<name>.program"}

func TestCommitSigningIsNoLongerARefusal(t *testing.T) {
	// the code has left the registry
	if e, ok := Lookup(Code("commit-signing")); ok {
		t.Errorf("commit-signing is still in the registry: %+v", e)
	}
	for _, e := range Entries() {
		if e.Code == Code("commit-signing") {
			t.Errorf("commit-signing is still listed by Entries")
		}
	}
	if codes, _ := ActionRefusals(keymap.ActCommit); slices.Contains(codes, Code("commit-signing")) {
		t.Error("the commit still lists commit-signing")
	}
	// the setting alone refuses nothing, whatever the format
	for _, format := range []string{"", "openpgp", "ssh", "x509"} {
		f := CommitFacts{StatusWhole: true, Staged: 1, Config: &gitread.CommitConfig{
			AuthorName: "A", AuthorEmail: "a@x", CommitterName: "A", CommitterEmail: "a@x", Signs: true, Format: format}}
		if r, refused := CommitRefusal(f); refused {
			t.Errorf("commit.gpgSign with format %q refuses: %+v", format, r)
		}
	}
}

// Q8b: the press already reads the configuration, so a program the repository names greys N with the same sentence
// the check before git gives (Rule 130: one computation).
func TestNIsGreyedByALocalSigningProgramWithItsSentence(t *testing.T) {
	for _, shape := range signingProgramShapes {
		t.Run(shape, func(t *testing.T) {
			f := CommitFacts{StatusWhole: true, Staged: 1, Config: &gitread.CommitConfig{
				AuthorName: "A", AuthorEmail: "a@x", CommitterName: "A", CommitterEmail: "a@x", Signs: true, Format: "ssh", LocalProgram: shape}}
			r, refused := CommitRefusal(f)
			want := "The repository sets " + shape + ": refusing to run it"
			if !refused || r.Code != CodeCommitSigningProgram || r.Level != components.LevelWarning || r.Text != want {
				t.Fatalf("CommitRefusal = %+v, %v, want %s at Warn saying %q", r, refused, CodeCommitSigningProgram, want)
			}
			if a := r.Availability(); a.Enabled() || a.Reason != want {
				t.Errorf("the key is not greyed with the sentence: %+v", a)
			}
			if r != SigningProgramRefused(shape) {
				t.Errorf("CommitRefusal and SigningProgramRefused disagree: %+v and %+v", r, SigningProgramRefused(shape))
			}
			if again, ok := r.Checked(); !ok || again != r {
				t.Errorf("the refusal does not survive Checked: %+v, %v", again, ok)
			}
			if w := ansi.StringWidth(r.Text); w > 80 {
				t.Errorf("%d cells: %q", w, r.Text)
			}
		})
	}
	// a shape that is not one of the closed ones is no refusal of the registry (the subsection is the repository's text)
	for _, text := range []string{
		"The repository sets \x1b[31mevil: refusing to run it", "The repository sets gpg.evil.program: refusing to run it",
		"The repository sets : refusing to run it", "The repository sets gpg.ssh.program: refusing to run it, really",
	} {
		if r, ok := (Refusal{Code: CodeCommitSigningProgram, Level: components.LevelWarning, Text: text}).Checked(); ok {
			t.Errorf("%q passes Checked as %+v", text, r)
		}
	}
	// the identity still comes first, the hooks that cannot be ruled out come after
	noIdentity := CommitFacts{Config: &gitread.CommitConfig{LocalProgram: "gpg.program"}}
	if r, _ := CommitRefusal(noIdentity); r.Code != CodeIdentityUnset {
		t.Errorf("an unset identity and a program say %s, want identity-unset", r.Code)
	}
	both := CommitFacts{StatusWhole: true, Staged: 1, Hooks: gitread.CommitHooks{Unknown: true}, Config: &gitread.CommitConfig{
		AuthorName: "A", AuthorEmail: "a@x", CommitterName: "A", CommitterEmail: "a@x", LocalProgram: "gpg.program"}}
	if r, _ := CommitRefusal(both); r.Code != CodeCommitSigningProgram {
		t.Errorf("a program and hooks that cannot be ruled out say %s, want commit-signing-program", r.Code)
	}
}

// Criterion 4: a program of the user's own files (1Password's op-ssh-sign, a gpg wrapper) is allowed, so it is no
// LocalProgram and the key stays lit, however the format is set.
func TestAGlobalSigningProgramGreysNothing(t *testing.T) {
	f := CommitFacts{StatusWhole: true, Staged: 2, Config: &gitread.CommitConfig{
		AuthorName: "A", AuthorEmail: "a@x", CommitterName: "A", CommitterEmail: "a@x", Signs: true, Format: "ssh", LocalProgram: ""}}
	if r, refused := CommitRefusal(f); refused {
		t.Errorf("a configuration with no local program refuses: %+v", r)
	}
}

// Signing needs a closed vocabulary: the passphrase sentences are the two of the plan, widths included (the story's
// sentence takes 83 cells and the footer is cut from its end).
func TestTheSigningSentencesFitEightyColumns(t *testing.T) {
	for _, c := range []struct {
		code  Code
		cells int // 0: only "at most 80"
	}{{CodeCommitSigningPassphrase, 76}, {CodeCommitSigningPassphraseSSH, 80}, {CodeCommitSigningProgram, 0}, {CodeCommitSigningFailed, 0}} {
		e, ok := Lookup(c.code)
		if !ok {
			t.Errorf("%s is not in the registry", c.code)
			continue
		}
		if e.Level != components.LevelError && c.code != CodeCommitSigningProgram {
			t.Errorf("%s is at %v, want Error", c.code, e.Level)
		}
		if c.code == CodeCommitSigningProgram && e.Level != components.LevelWarning {
			t.Errorf("%s is at %v, want Warn", c.code, e.Level)
		}
		text := e.Sample().Text
		if w := ansi.StringWidth(text); w > 80 || (c.cells != 0 && w != c.cells) {
			t.Errorf("%s: %d cells, want %d (at most 80): %q", c.code, w, c.cells, text)
		}
		// a sentence with a subject must still fit with the longest one: a reason of 40 cells, a shape of 25
		if !e.Fixed() {
			long := strings.Repeat("x", 40)
			if w := ansi.StringWidth(fmt.Sprintf(e.Format, long)); w > 80 {
				t.Errorf("%s: %d cells with a 40-cell subject: %q", c.code, w, fmt.Sprintf(e.Format, long))
			}
		}
	}
	for _, r := range []Refusal{ReasonSigningPassphrase, ReasonSigningPassphraseSSH} {
		if w := ansi.StringWidth(r.Text); r.Text == "" || w > 80 {
			t.Errorf("%d cells: %q", w, r.Text)
		}
	}
	// the sentence of a failure says nothing was committed, and its reason is a subject of the sentence
	e, _ := Lookup(CodeCommitSigningFailed)
	if e.Format != "Signing failed: %s — nothing was committed" {
		t.Errorf("the format of commit-signing-failed is %q", e.Format)
	}
	if e.Fixed() || len(e.samples) != 1 {
		t.Fatalf("commit-signing-failed has ONE subject and a sample for it, got %+v", e)
	}
	r := e.Sample()
	if again, ok := r.Checked(); !ok || again != r {
		t.Errorf("the sample does not survive Checked: %+v, %v", again, ok)
	}
	if built := SigningFailed(e.samples[0]); built != r {
		t.Errorf("SigningFailed does not build the sample of its entry: %+v and %+v", built, r)
	}
}

func TestCleanCommitMessage(t *testing.T) {
	for name, tc := range map[string]struct{ raw, want string }{
		"plain":                                      {"fix the thing", "fix the thing"},
		"a line feed":                                {"a\nb", "a b"},
		"a CR LF":                                    {"a\r\nb", "a b"},
		"a lone CR":                                  {"a\rb", "a b"},
		"a tab":                                      {"a\tb", "a b"},
		"blank lines make one space":                 {"a\n\n\nb", "a b"},
		"white space around a break":                 {"a \r\n  b", "a b"},
		"a pasted body":                              {"subject\n\nbody line one\nbody line two\n", "subject body line one body line two"},
		"ordinary spaces are kept":                   {"a  b", "a  b"},
		"trimmed":                                    {"  x  ", "x"},
		"trimmed of breaks":                          {"\n\n x \t\n", "x"},
		"white space only":                           {" \t\r\n ", ""},
		"empty":                                      {"", ""},
		"NEL is a line break":                        {"a\u0085b", "a b"},
		"LS is a line break":                         {"a\u2028b", "a b"},
		"PS is a line break":                         {"a\u2029b", "a b"},
		"ESC is removed":                             {"a\x1bb", "ab"},
		"an escape sequence stays as text":           {"a\x1b[31mb", "a[31mb"},
		"NUL is removed":                             {"a\x00b", "ab"},
		"DEL is removed":                             {"a\x7fb", "ab"},
		"BEL and BS are removed":                     {"a\x07\x08b", "ab"},
		"a C1 control is removed":                    {"a\u009bb\u0090c", "abc"},
		"a right-to-left override":                   {"a\u202eb", "ab"},
		"every bidirectional control":                {"\u200ea\u200fb\u061cc\u202ad\u202be\u202cf\u202dg\u202eh\u2066i\u2067j\u2068k\u2069l", "abcdefghijkl"},
		"a zero width space":                         {"a\u200bb", "ab"},
		"a word joiner":                              {"a\u2060b", "ab"},
		"a byte order mark":                          {"\ufeffa", "a"},
		"the zero width joiner stays":                {"👩\u200d💻 fix", "👩\u200d💻 fix"},
		"the zero width non-joiner stays":            {"a\u200cb", "a\u200cb"},
		"an invisible next to a break is no gap":     {"a \u200b\n b", "a b"},
		"a control between words does not join them": {"a \x00 b", "a  b"},
		"text that is not UTF-8":                     {"a\xffb", "a�b"},
		"a message that starts with a dash":          {"--amend", "--amend"},
		"a comment character":                        {"#123 fix", "#123 fix"},
		"wide text":                                  {"日本語のメッセージ", "日本語のメッセージ"},
	} {
		t.Run(name, func(t *testing.T) {
			got := CleanCommitMessage(tc.raw)
			if got != tc.want {
				t.Errorf("CleanCommitMessage(%q) = %q, want %q", tc.raw, got, tc.want)
			}
			if again := CleanCommitMessage(got); again != got {
				t.Errorf("not idempotent: %q then %q", got, again)
			}
		})
	}
}

func FuzzCleanCommitMessage(f *testing.F) {
	for _, s := range []string{"a\nb", "a\r\nb", "\x1b[31m", "a\u202eb", "👩\u200d💻", "  x  ", "\xff\xfe", "a\u0085b\u2028c", "\x00", "a \t \n b", "\ufeff\u200b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		got := CleanCommitMessage(raw)
		if !utf8.ValidString(got) {
			t.Fatalf("not UTF-8: %q", got)
		}
		if got != strings.TrimSpace(got) {
			t.Fatalf("not trimmed: %q", got)
		}
		for _, r := range got {
			switch {
			case unicode.IsControl(r):
				t.Fatalf("a control character %U in %q", r, got)
			case r == '\u2028' || r == '\u2029' || r == '\u0085':
				t.Fatalf("a line break %U in %q", r, got)
			case r == '\u200e' || r == '\u200f' || r == '\u061c' || (r >= '\u202a' && r <= '\u202e') || (r >= '\u2066' && r <= '\u2069'):
				t.Fatalf("a bidirectional control %U in %q", r, got)
			case r == '\u200b' || r == '\u2060' || r == '\ufeff':
				t.Fatalf("an invisible character %U in %q", r, got)
			}
		}
		if again := CleanCommitMessage(got); again != got {
			t.Fatalf("not idempotent: %q then %q", got, again)
		}
	})
}

func TestCommitMessageProblem(t *testing.T) {
	if MaxCommitMessageChars != 1000 || SubjectCells != 72 {
		t.Fatalf("the limits are %d and %d, want 1000 and 72", MaxCommitMessageChars, SubjectCells)
	}
	if CommitMessageEmpty != "Commit message is empty" {
		t.Errorf("CommitMessageEmpty = %q", CommitMessageEmpty)
	}
	if text, bad := CommitMessageProblem(""); !bad || text != CommitMessageEmpty {
		t.Errorf("empty: %q, %v", text, bad)
	}
	if text, bad := CommitMessageProblem("fix"); bad || text != "" {
		t.Errorf("a message: %q, %v", text, bad)
	}
	exactly := strings.Repeat("a", MaxCommitMessageChars)
	if text, bad := CommitMessageProblem(exactly); bad {
		t.Errorf("1000 characters is allowed: %q", text)
	}
	if text, bad := CommitMessageProblem(exactly + "a"); !bad || text != "Commit message is too long: 1001 characters, at most 1000" {
		t.Errorf("1001 characters: %q, %v", text, bad)
	}
	if text, bad := CommitMessageProblem(strings.Repeat("é", 1204)); !bad || text != "Commit message is too long: 1204 characters, at most 1000" {
		t.Errorf("1204 two-byte characters (the count is characters, not bytes): %q, %v", text, bad)
	}
	if text, bad := CommitMessageProblem(strings.Repeat("é", 1000)); bad {
		t.Errorf("1000 two-byte characters is allowed: %q", text)
	}
	for _, text := range []string{CommitMessageEmpty, "Commit message is too long: 1204 characters, at most 1000"} {
		if ansi.StringWidth(text) > 80 {
			t.Errorf("%q is wider than the footer", text)
		}
	}
}

func TestSubjectHint(t *testing.T) {
	if _, ok := SubjectHint(""); ok {
		t.Error("a hint for nothing")
	}
	if _, ok := SubjectHint(strings.Repeat("a", 72)); ok {
		t.Error("a hint at exactly 72 cells")
	}
	if text, ok := SubjectHint(strings.Repeat("a", 73)); !ok || text != "Subject is 73 cells: 72 or fewer reads best in git log" {
		t.Errorf("73: %q, %v", text, ok)
	}
	if text, ok := SubjectHint(strings.Repeat("a", 84)); !ok || text != "Subject is 84 cells: 72 or fewer reads best in git log" {
		t.Errorf("84: %q, %v", text, ok)
	}
	// the width git log shows is in cells: 40 wide characters are 80 of them
	if text, ok := SubjectHint(strings.Repeat("日", 40)); !ok || text != "Subject is 80 cells: 72 or fewer reads best in git log" {
		t.Errorf("40 wide characters: %q, %v", text, ok)
	}
	if text, _ := SubjectHint(strings.Repeat("a", 5000)); ansi.StringWidth(text) > 80 {
		t.Errorf("the hint is wider than the footer: %q", text)
	}
}

func TestNotStagedNote(t *testing.T) {
	for _, tc := range []struct {
		n    int
		more bool
		want string
		ok   bool
	}{
		{0, false, "", false},
		{1, false, "1 change not staged stays as it is", true},
		{2, false, "2 changes not staged stay as they are", true},
		{2, true, "2 changes and more not staged stay as they are", true},
		{0, true, "Changes not staged stay as they are", true},
		{1204, false, "1204 changes not staged stay as they are", true},
	} {
		got, ok := NotStagedNote(tc.n, tc.more)
		if ok != tc.ok || got != tc.want {
			t.Errorf("NotStagedNote(%d, %v) = %q, %v, want %q, %v", tc.n, tc.more, got, ok, tc.want, tc.ok)
		}
		if ansi.StringWidth(got) > 80 {
			t.Errorf("%q is wider than the footer", got)
		}
	}
}

func TestCommitTitleOfEveryPlace(t *testing.T) {
	for name, tc := range map[string]struct {
		p    CommitPlace
		want string
	}{
		"a branch":                {CommitPlace{Branch: "main", Staged: 3}, "Commit to main · 3 staged files"},
		"one staged file":         {CommitPlace{Branch: "main", Staged: 1}, "Commit to main · 1 staged file"},
		"a status that was cut":   {CommitPlace{Branch: "main", Staged: 5000, More: true}, "Commit to main"},
		"nothing counted":         {CommitPlace{Branch: "main"}, "Commit to main"},
		"a branch with no commit": {CommitPlace{Branch: "main", Unborn: true, Staged: 2}, "First commit on main"},
		"a detached HEAD":         {CommitPlace{Detached: true, Short: "1a2b3c4", Staged: 2}, "Commit on a detached HEAD at 1a2b3c4"},
		"a path of a branch":      {CommitPlace{Branch: "feature/x", Staged: 2}, "Commit to feature/x · 2 staged files"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := CommitTitle(tc.p); got != tc.want {
				t.Errorf("CommitTitle = %q, want %q", got, tc.want)
			}
		})
	}
	// a branch name is the repository's own text: drawable, and cut so the line fits the footer and the field
	long := strings.Repeat("branch/", 9) + "end" // 66 cells
	hostile := "feat\x1b[2J\x07\u202e\nx"
	for _, p := range []CommitPlace{{Branch: long, Staged: 3}, {Branch: hostile, Staged: 3}, {Branch: long, Unborn: true}, {Branch: strings.Repeat("日本", 40), Staged: 99999}} {
		got := CommitTitle(p)
		if w := ansi.StringWidth(got); w > 80 {
			t.Errorf("the title of %q is %d cells: %q", p.Branch, w, got)
		}
		if strings.ContainsAny(got, "\x1b\x07\u202e\n") {
			t.Errorf("a control or bidirectional character reached the title: %q", got)
		}
		if strings.Contains(got, long) {
			t.Errorf("the whole branch of 66 cells is in the title: %q", got)
		}
	}
}

func TestCommittedSaysTheShortHashAndTheBranch(t *testing.T) {
	for name, tc := range map[string]struct {
		short string
		p     CommitPlace
		want  string
	}{
		"a branch":           {"1a2b3c4", CommitPlace{Branch: "main"}, "Committed 1a2b3c4 on main"},
		"a detached HEAD":    {"1a2b3c4", CommitPlace{Detached: true}, "Committed 1a2b3c4 on a detached HEAD"},
		"the first commit":   {"1a2b3c4", CommitPlace{Branch: "main", Unborn: true}, "Committed 1a2b3c4 — first commit on main"},
		"a path of a branch": {"abcdef0", CommitPlace{Branch: "feature/x"}, "Committed abcdef0 on feature/x"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := Committed(tc.short, tc.p); got != tc.want {
				t.Errorf("Committed = %q, want %q", got, tc.want)
			}
		})
	}
	long := strings.Repeat("branch/", 9) + "end"
	for _, p := range []CommitPlace{{Branch: long}, {Branch: long, Unborn: true}, {Branch: "a\x1b[2J\u202eb"}, {Branch: strings.Repeat("日本", 40)}} {
		got := Committed("1a2b3c4", p)
		if ansi.StringWidth(got) > 80 || strings.ContainsAny(got, "\x1b\u202e") {
			t.Errorf("Committed(%q) = %q", p.Branch, got)
		}
		if strings.Contains(got, long) {
			t.Errorf("the whole branch is in %q: it is cut at 40 cells", got)
		}
	}
}

func TestIdentityLine(t *testing.T) {
	if got := IdentityLine("Ada Lovelace", "ada@example.invalid"); got != "Ada Lovelace <ada@example.invalid>" {
		t.Errorf("IdentityLine = %q", got)
	}
	for _, c := range []struct{ name, email string }{
		{strings.Repeat("N", 100), "ada@example.invalid"},
		{"Ada", strings.Repeat("e", 100) + "@example.invalid"},
		{strings.Repeat("日本語", 30), "a@b.c"},
		{"A\x1b[2J\u202eda\n", "ada@example.invalid\x07"},
	} {
		got := IdentityLine(c.name, c.email)
		if w := ansi.StringWidth(got); w > 60 {
			t.Errorf("IdentityLine(%q, %q) is %d cells, want at most 60: %q", c.name, c.email, w, got)
		}
		if strings.ContainsAny(got, "\x1b\x07\u202e\n") {
			t.Errorf("a control or bidirectional character reached %q", got)
		}
	}
	// the e-mail says which Ada: it is what stays when the name has to go
	if got := IdentityLine(strings.Repeat("N", 100), "ada@example.invalid"); !strings.HasSuffix(got, "<ada@example.invalid>") {
		t.Errorf("the e-mail was cut with the name: %q", got)
	}
}

func TestTheDetachedHeadQuestion(t *testing.T) {
	if DetachedCommitQuestion != "You are on a detached HEAD: this commit will belong to no branch" {
		t.Errorf("DetachedCommitQuestion = %q", DetachedCommitQuestion)
	}
	if DetachedCommitTitle != "Commit on a detached HEAD?" {
		t.Errorf("DetachedCommitTitle = %q", DetachedCommitTitle)
	}
	if DetachedCommitHint != "To keep it, create a branch from the Graph level with N afterwards." {
		t.Errorf("DetachedCommitHint = %q", DetachedCommitHint)
	}
	for _, s := range []string{DetachedCommitQuestion, DetachedCommitHint, DetachedCommitTitle} {
		if ansi.StringWidth(s) > 78 {
			t.Errorf("%q does not fit the modal at 80 columns", s)
		}
	}
}

func TestCommitRefusalIsDecidedInOrder(t *testing.T) {
	// signing alone is no refusal since GG-34: only a program the repository names is, so every config signs
	cfg := func(identity bool, program string) *gitread.CommitConfig {
		c := gitread.CommitConfig{Signs: true, LocalProgram: program}
		if identity {
			c.AuthorName, c.AuthorEmail, c.CommitterName, c.CommitterEmail = "A", "a@x", "A", "a@x"
		}
		return &c
	}
	everythingWrong := CommitFacts{
		Bare: true, Operation: gitlock.OpMerge, Unmerged: []string{"a.go"}, UnmergedTotal: 1, StatusWhole: true, Staged: 0,
		Config: cfg(false, "gpg.ssh.program"), Hooks: gitread.CommitHooks{Unknown: true},
	}
	steps := []struct {
		name  string
		code  Code
		clear func(f *CommitFacts)
	}{
		{"a bare repository", CodeBareRepository, func(f *CommitFacts) { f.Bare = false }},
		{"an operation in progress", CodeOperationInProgress, func(f *CommitFacts) { f.Operation = gitlock.OpNone }},
		{"unmerged entries", CodeCommitUnmerged, func(f *CommitFacts) { f.Unmerged, f.UnmergedTotal = nil, 0 }},
		{"nothing staged", CodeNothingStaged, func(f *CommitFacts) { f.Staged = 3 }},
		{"no identity", CodeIdentityUnset, func(f *CommitFacts) { f.Config = cfg(true, "gpg.ssh.program") }},
		{"a signing program of the repository", CodeCommitSigningProgram, func(f *CommitFacts) { f.Config = cfg(true, "") }},
		{"hooks that cannot be ruled out", CodeCommitHooksUnknown, func(f *CommitFacts) { f.Hooks = gitread.CommitHooks{} }},
	}
	f := everythingWrong
	for _, s := range steps {
		r, refused := CommitRefusal(f)
		if !refused || r.Code != s.code {
			t.Fatalf("with %s still there: %+v, %v, want %s", s.name, r, refused, s.code)
		}
		if again, ok := r.Checked(); !ok || again != r {
			t.Errorf("%s does not survive Checked: %+v", s.code, again)
		}
		s.clear(&f)
	}
	if r, refused := CommitRefusal(f); refused {
		t.Errorf("with nothing in the way: %+v", r)
	}
}

func TestCommitRefusalOfEachCase(t *testing.T) {
	ok := CommitFacts{StatusWhole: true, Staged: 2, Config: &gitread.CommitConfig{AuthorName: "A", AuthorEmail: "a@x", CommitterName: "A", CommitterEmail: "a@x"}}
	if r, refused := CommitRefusal(ok); refused {
		t.Fatalf("an ordinary commit is refused: %+v", r)
	}
	with := func(f func(*CommitFacts)) CommitFacts {
		c := ok
		cfg := *ok.Config // a case that edits the configuration edits its own copy
		c.Config = &cfg
		f(&c)
		return c
	}
	for name, tc := range map[string]struct {
		f    CommitFacts
		want Code // "" for lit
	}{
		// Q4: the identity is read on the press, so until then the key is lit
		"the identity is not read yet":                                      {with(func(f *CommitFacts) { f.Config = nil }), ""},
		"an incomplete status that shows no staged row is lit: git decides": {with(func(f *CommitFacts) { f.StatusWhole, f.Staged = false, 0 }), ""},
		"a complete status with no staged row":                              {with(func(f *CommitFacts) { f.Staged = 0 }), CodeNothingStaged},
		"an empty name":                                                     {with(func(f *CommitFacts) { f.Config.AuthorName = "" }), CodeIdentityUnset},
		"an empty committer e-mail":                                         {with(func(f *CommitFacts) { f.Config.CommitterEmail = "" }), CodeIdentityUnset},
		"signing on (GG-34: no refusal, the commit signs)":                  {with(func(f *CommitFacts) { f.Config.Signs = true }), ""},
		"a signing program of the repository":                               {with(func(f *CommitFacts) { f.Config.LocalProgram = "gpg.program" }), CodeCommitSigningProgram},
		"a post-commit hook (GG-33a: it runs, the field names it)":          {with(func(f *CommitFacts) { f.Hooks.PostCommit = true }), ""},
		"a hook of the configuration":                                       {with(func(f *CommitFacts) { f.Hooks.Configured, f.Hooks.FirstConfigured = 1, "mine" }), ""},
		"hooks the probe could not see":                                     {with(func(f *CommitFacts) { f.Hooks.Unknown = true }), CodeCommitHooksUnknown},
		"a rebase":                                                          {with(func(f *CommitFacts) { f.Operation = gitlock.OpRebase }), CodeOperationInProgress},
		"a cherry-pick":                                                     {with(func(f *CommitFacts) { f.Operation = gitlock.OpCherryPick }), CodeOperationInProgress},
		"a revert":                                                          {with(func(f *CommitFacts) { f.Operation = gitlock.OpRevert }), CodeOperationInProgress},
		"an am session":                                                     {with(func(f *CommitFacts) { f.Operation = gitlock.OpAm }), CodeOperationInProgress},
		"a sequence":                                                        {with(func(f *CommitFacts) { f.Operation = gitlock.OpSequence }), CodeOperationInProgress},
		"a bare repository":                                                 {with(func(f *CommitFacts) { f.Bare = true }), CodeBareRepository},
		"conflicts":                                                         {with(func(f *CommitFacts) { f.Unmerged, f.UnmergedTotal = []string{"a.go", "b.go"}, 5 }), CodeCommitUnmerged},
	} {
		t.Run(name, func(t *testing.T) {
			r, refused := CommitRefusal(tc.f)
			switch {
			case tc.want == "" && refused:
				t.Errorf("refused: %+v", r)
			case tc.want != "" && (!refused || r.Code != tc.want):
				t.Errorf("%+v, %v, want %s", r, refused, tc.want)
			}
			if refused && ansi.StringWidth(r.Text) > 80 {
				t.Errorf("%q is wider than the footer", r.Text)
			}
		})
	}
}

// A detached HEAD and a branch with no commit are not reasons to grey the key: the first asks after `enter`, the second
// is the first commit (Q5, Q13). CommitFacts has no field for either, which is what this holds.
func TestADetachedOrUnbornHeadGreysNothing(t *testing.T) {
	f := CommitFacts{StatusWhole: true, Staged: 1, Config: &gitread.CommitConfig{AuthorName: "A", AuthorEmail: "a@x", CommitterName: "A", CommitterEmail: "a@x"}}
	if r, refused := CommitRefusal(f); refused {
		t.Errorf("%+v", r)
	}
}

func TestTheCommitSentencesFitEightyColumns(t *testing.T) {
	long := strings.Repeat("a/", 40) + "branch"
	var all []string
	for _, p := range []CommitPlace{{Branch: long, Staged: 123456}, {Branch: long, Unborn: true}, {Detached: true, Short: "1a2b3c4", Staged: 9}} {
		all = append(all, CommitTitle(p), Committed("1a2b3c4", p))
	}
	for _, c := range []Code{CodeNothingStaged, CodeIdentityUnset, CodeCommitNotMade} {
		e, ok := Lookup(c)
		if !ok {
			t.Fatalf("%s is not in the registry", c)
		}
		all = append(all, e.Sample().Text)
	}
	if e, ok := Lookup(CodeCommitHooksUnknown); ok {
		all = append(all, e.Sample().Text)
	}
	all = append(all, DetachedCommitQuestion, DetachedCommitHint, DetachedCommitTitle, "Commit message is too long: 100000 characters, at most 1000")
	for _, s := range all {
		if w := ansi.StringWidth(s); w > 80 {
			t.Errorf("%d cells: %q", w, s)
		}
	}
}

func TestEveryCommitRefusalIsDeclared(t *testing.T) {
	codes, ok := ActionRefusals(keymap.ActCommit)
	if !ok {
		t.Fatal("the commit declares no refusal")
	}
	for _, w := range append(slices.Clone(writeRefusals), CodeBareRepository, CodeOperationInProgress, CodeCommitUnmerged,
		CodeNothingStaged, CodeIdentityUnset, CodeCommitHooksUnknown, CodeCommitNotMade,
		// GG-34: a program the repository names, a signature that needed a passphrase, and one that failed otherwise
		CodeCommitSigningProgram, CodeCommitSigningPassphrase, CodeCommitSigningPassphraseSSH, CodeCommitSigningFailed,
		// GG-33a: what a commit whose hooks run can end in (the list of commit_hooks_test.go holds the sentences)
		CodeCommitHookFailed, CodeCommitHookSignal, CodeCommitHookNotStarted, CodeCommitHookFailedUnnamed,
		CodeCommittedHookFailed, CodeCommitHeadUnexpected, CodeCommitHookIndexChanged,
		CodeCommitHookModifiedFiles, CodeCommitHookSkipped, CodeCommitHookAddedFiles) {
		if !slices.Contains(codes, w) {
			t.Errorf("the commit does not list %s", w)
		}
	}
	// what belongs to another action is not claimed by the commit
	for _, no := range []Code{CodeHeadDetached, CodeNoCommit, CodeStageCleanFilter, CodeNothingToStage, CodeLFSNotInstalled, CodeSwitchOverwrite} {
		if slices.Contains(codes, no) {
			t.Errorf("the commit lists %s, which it never meets: a detached HEAD and a first commit are no refusal of it", no)
		}
	}
	// the new reasons are met by the commit alone
	for _, c := range []Code{CodeNothingStaged, CodeIdentityUnset, CodeCommitHooksUnknown, CodeCommitNotMade,
		CodeCommitSigningProgram, CodeCommitSigningPassphrase, CodeCommitSigningPassphraseSSH, CodeCommitSigningFailed} {
		for _, a := range DeclaredActions() {
			if a == keymap.ActCommit {
				continue
			}
			if others, _ := ActionRefusals(a); slices.Contains(others, c) {
				t.Errorf("%q lists %s, a reason of the commit", a, c)
			}
		}
	}
	runs, ok := ActionRuns(keymap.ActCommit)
	if !ok || len(runs) != 1 || runs[0].Profile != gitexec.Commit || runs[0].Sub != "commit" || !gitexec.Allows(runs[0].Profile, runs[0].Sub) {
		t.Errorf("the commit starts %+v, want the one command `commit` of the Commit profile", runs)
	}
}
