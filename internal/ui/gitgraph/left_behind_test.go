package gitgraph

import (
	"regexp"
	"strings"
	"testing"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// GG-27: what the confirmation of a switch from a detached HEAD says about the commits no reference
// carries. Three pure functions, no registry code (it is a question, not a refusal):
//
//	func LeftBehind(count int, capped bool, short, subject string) string
//	func LeftBehindUnknown(short string) string
//	func KeepThemHint(short string) string
//
// `short` is the abbreviated hash of the commit HEAD is on, `subject` its subject as git printed it (raw:
// the function makes it drawable, masks the credentials of a URL and cuts it, as the registry's subject
// does). The main line is exactly the sentence of the criterion.

func TestLeftBehindSaysWhatTheCriterionSays(t *testing.T) {
	for name, tc := range map[string]struct {
		count  int
		capped bool
		want   string
	}{
		"one commit":      {1, false, "1 commit is on no branch and will be left behind: abc1234 fix the thing"},
		"two commits":     {2, false, "2 commits are on no branch and will be left behind: abc1234 fix the thing"},
		"many":            {137, false, "137 commits are on no branch and will be left behind: abc1234 fix the thing"},
		"the cap itself":  {1000, false, "1000 commits are on no branch and will be left behind: abc1234 fix the thing"},
		"past the cap":    {1000, true, "More than 1000 commits are on no branch and will be left behind: abc1234 fix the thing"},
		"a cap says more": {3, true, "More than 1000 commits are on no branch and will be left behind: abc1234 fix the thing"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := LeftBehind(tc.count, tc.capped, "abc1234", "fix the thing"); got != tc.want {
				t.Errorf("LeftBehind = %q\nwant         %q", got, tc.want)
			}
		})
	}
}

// A commit with no subject is the hash alone, with no trailing space.
func TestLeftBehindOfACommitWithNoSubject(t *testing.T) {
	got := LeftBehind(2, false, "abc1234", "")
	if want := "2 commits are on no branch and will be left behind: abc1234"; got != want {
		t.Errorf("LeftBehind = %q, want %q", got, want)
	}
}

// The subject is what the repository's author wrote: it reaches the screen drawable, masked and short.
func TestLeftBehindMakesAHostileSubjectSafe(t *testing.T) {
	const prefix = "2 commits are on no branch and will be left behind: abc1234 "
	for name, subject := range map[string]string{
		"an escape sequence":          "evil \x1b[31mred\x1b[0m \x1b]0;title\x07 end",
		"a bidirectional control":     "pay \u202eexe.txt\u2066 now",
		"a zero-width character":      "in\u200bvisible\u2060 \ufeffjoin",
		"a control and a NUL":         "a\x00b\x07c\x7fd\u0085e",
		"credentials in a URL":        "see https://user:hunter2@example.com/path?token=sekret99#frag",
		"credentials after an escape": "https://user:\x1b[0mhunter2@example.com/x",
		"a line break":                "first\nsecond\r\nthird",
		"a very long subject":         strings.Repeat("long ", 80),
		"wide characters":             strings.Repeat("日本語", 40),
	} {
		t.Run(name, func(t *testing.T) {
			got := LeftBehind(2, false, "abc1234", subject)
			if !strings.HasPrefix(got, prefix) {
				t.Fatalf("the sentence lost its start: %q", got)
			}
			for _, r := range got {
				if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
					t.Errorf("U+%04X reaches the screen in %q", r, got)
				}
			}
			for _, secret := range []string{"hunter2", "sekret99", "token="} {
				if strings.Contains(got, secret) {
					t.Errorf("%q leaks in %q", secret, got)
				}
			}
			if w := ansi.StringWidth(strings.TrimPrefix(got, prefix)); w > 60 {
				t.Errorf("the subject takes %d cells, at most 60 (the registry's cut)", w)
			}
		})
	}
}

// The line the question falls back to when what is left behind could not be read: it names the
// commit HEAD is on, and says nothing about a number, never 0.
func TestLeftBehindUnknownSaysItCouldNotTell(t *testing.T) {
	got := LeftBehindUnknown("abc1234")
	want := "HEAD is detached at abc1234: DevDesk could not tell whether commits would be left on no branch."
	if got != want {
		t.Errorf("LeftBehindUnknown = %q\nwant              %q", got, want)
	}
	if regexp.MustCompile(`\d+ commit|0 commit|no commit`).MatchString(got) {
		t.Errorf("a number was guessed: %q", got)
	}
}

// How to keep the commits: say it plainly with the hash to make the branch at, and promise no key, since
// the key that makes a branch is another story's (GG-28 replaces this line when it lands).
func TestKeepThemHintNamesTheHashAndPromisesNoKey(t *testing.T) {
	got := KeepThemHint("abc1234")
	if want := "To keep them, cancel and create a branch at abc1234 first."; got != want {
		t.Errorf("KeepThemHint = %q\nwant         %q", got, want)
	}
	// no key letter, no "press": a single capital letter or the word press would be a promise
	if regexp.MustCompile(`(?i)\b(press|ctrl|enter|esc)\b`).MatchString(got) || regexp.MustCompile(`(^|[\s(\[])[A-Z]([\s.,)\]]|$)`).MatchString(got) {
		t.Errorf("the hint promises a key: %q", got)
	}
}

// Every sentence fits a modal line of 68 cells once wrapped at a word, with a subject at its longest.
func TestTheSentencesWrapToTheWidthOfTheModal(t *testing.T) {
	long := strings.Repeat("w", 200)
	for name, s := range map[string]string{
		"main":    LeftBehind(1000, true, "abc1234", long),
		"unknown": LeftBehindUnknown("abc1234"),
		"hint":    KeepThemHint("abc1234"),
	} {
		for _, line := range strings.Split(ansi.Wrap(s, 68, ""), "\n") {
			if w := ansi.StringWidth(line); w > 68 {
				t.Errorf("%s: a line of %d cells: %q", name, w, line)
			}
		}
	}
}

func FuzzLeftBehind(f *testing.F) {
	f.Add(2, false, "abc1234", "plain")
	f.Add(1000, true, "abc1234", "\x1b[31mred https://u:p@h/x \u202e")
	f.Fuzz(func(t *testing.T, count int, capped bool, short, subject string) {
		if count < 1 {
			count = 1
		}
		got := LeftBehind(count, capped, short, subject)
		if !strings.Contains(got, " on no branch and will be left behind") {
			t.Fatalf("lost the sentence: %q", got)
		}
		if strings.ContainsRune(got, '\x1b') || strings.ContainsRune(got, '\n') || strings.ContainsRune(got, '\u202e') {
			t.Fatalf("an unsafe character in %q", got)
		}
	})
}
