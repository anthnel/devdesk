package viewer

import (
	"regexp"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

const sampleDiff = "diff --git a/a.txt b/a.txt\nindex 1..2 100644\n--- a/a.txt\n+++ b/a.txt\n@@ -1,2 +1,2 @@\n context\n-old\n+new\n"

// The diff lexer is chroma's and the classes are read off it: a removed line is not the
// strikethrough Markdown uses the same token for.
func TestDiffTokensAreClassified(t *testing.T) {
	tokens := Tokenize(KindDiff, sampleDiff)
	assertFirstPerClass(t, tokens, map[TokenClass]string{
		ClassHeading:  "diff --git a/a.txt b/a.txt\nindex 1..2 100644\n",
		ClassKeyword:  "@@ -1,2 +1,2 @@\n",
		ClassDeleted:  "--- a/a.txt\n",
		ClassInserted: "+++ b/a.txt\n",
		ClassText:     " context\n",
	})
	for _, tok := range tokens {
		if tok.Class == ClassStrike {
			t.Errorf("%q is strikethrough in a diff", tok.Text)
		}
	}
	var deleted, inserted string
	for _, tok := range tokens {
		switch {
		case tok.Class == ClassDeleted && strings.HasPrefix(tok.Text, "-old"):
			deleted = tok.Text
		case tok.Class == ClassInserted && strings.HasPrefix(tok.Text, "+new"):
			inserted = tok.Text
		}
	}
	if deleted == "" || inserted == "" {
		t.Errorf("-old is %q, +new is %q", deleted, inserted)
	}
}

func TestDiffHighlightingReproducesTheInput(t *testing.T) {
	for _, text := range []string{sampleDiff, "", "no newline", "@@\n\\ No newline at end of file\n"} {
		var b strings.Builder
		for _, tok := range Tokenize(KindDiff, text) {
			b.WriteString(tok.Text)
		}
		// the diff lexer ends a text with a line feed (ensure_nl), and nothing else changes
		if got := b.String(); got != text && got != text+"\n" {
			t.Errorf("%q came back as %q", text, got)
		}
	}
}

// A diff is declared by its producer, never taken from a name or a content.
func TestADiffIsNeverSniffed(t *testing.T) {
	for _, name := range []string{"x.diff", "x.patch", "changes"} {
		if got := DetectKind(name, []byte(sampleDiff)); got == KindDiff {
			t.Errorf("%s was taken for a diff", name)
		}
	}
	if doc := Open("x", KindDiff, []byte(sampleDiff)); doc.Kind != KindDiff {
		t.Errorf("a declared diff opened as %s", doc.Kind)
	}
}

func TestVisibleNeutralisesWhatATerminalWouldAct(t *testing.T) {
	cases := map[string]string{
		"clear \x1b[2J":                   "clear ␛[2J",
		"title \x1b]0;pwned\x07 x":        "title ␛]0;pwned␇ x",
		"clipboard \x1b]52;c;AAAA\x1b\\":  "clipboard ␛]52;c;AAAA␛\\",
		"unterminated \x1b]52;c;AAAA\nok": "unterminated ␛]52;c;AAAA\nok",
		"csi \u009b31m":                   "csi <U+009B>31m",
		"osc \u009d0;x\u009c":             "osc <U+009D>0;x<U+009C>",
		"bidi a\u202eb\u2066c":            "bidi a<U+202E>b<U+2066>c",
		"zero\u200bwidth \ufeff":          "zero<U+200B>width <U+FEFF>",
		"line sep":                        "line<U+2028>sep",
		"crlf\r\nbare\rcr":                "crlf␍\nbare␍cr",
		"del\x7fbs\x08nul\x00":            "del␡bs␈nul␀",
		"tab\tkept\nnl kept":              "tab\tkept\nnl kept",
		"bad \xff\xfe bytes":              "bad � bytes",
	}
	for in, want := range cases {
		got := Visible(in)
		if got != want {
			t.Errorf("Visible(%q) = %q, want %q", in, got, want)
		}
		if !utf8.ValidString(got) {
			t.Errorf("Visible(%q) is not UTF-8", in)
		}
		for _, r := range got {
			if r != '\n' && r != '\t' && (r < 0x20 || (r >= 0x7f && r < 0xa0)) {
				t.Errorf("Visible(%q) kept the control %U", in, r)
			}
		}
	}
	// the text of an ordinary diff is untouched
	if got := Visible(sampleDiff); got != sampleDiff {
		t.Errorf("an ordinary diff changed:\n%q", got)
	}
}

func FuzzVisibleNeverLeavesAControl(f *testing.F) {
	for _, s := range []string{sampleDiff, "\x1b]52;c;x\x07", "\u009b0m", "a\u202eb", "\xff\r\n", "z\u200bw\ufeff\u061c\u180e"} {
		f.Add(s)
	}
	sgr := regexp.MustCompile(`\x1b\[[0-9;:]*m`)
	f.Fuzz(func(t *testing.T, s string) {
		got := Visible(s)
		if !utf8.ValidString(got) {
			t.Fatalf("not UTF-8: %q", got)
		}
		for _, r := range got {
			if r == '\n' || r == '\t' {
				continue
			}
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
				t.Fatalf("Visible(%q) kept %U", s, r)
			}
		}
		// the document the viewer builds from it: Normalize has nothing left to change, and no
		// escape other than a colour of the pane can come out of it
		doc := Open("x", KindDiff, []byte(got))
		if doc.Text != got {
			t.Fatalf("Normalize changed what Visible returned: %q -> %q", got, doc.Text)
		}
		if rest := sgr.ReplaceAllString(doc.Text, ""); strings.ContainsRune(rest, 0x1b) {
			t.Fatalf("an escape is left in %q", doc.Text)
		}
	})
}
