package patch

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/diffview"
)

// numbered is a file of the lines l1..ln, each ended by a line feed.
func numbered(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "l%d\n", i)
	}
	return b.String()
}

// ctx is the context lines lFrom..lTo of numbered.
func ctx(from, to int) string {
	var b strings.Builder
	for i := from; i <= to; i++ {
		fmt.Fprintf(&b, " l%d\n", i)
	}
	return b.String()
}

// change replaces the first occurrence of old.
func change(src, old, new string) Edit {
	i := strings.Index(src, old)
	return Edit{Span: Span{Start: i, End: i + len(old)}, Old: old, New: new}
}

func insertBefore(src, before, text string) Edit {
	i := strings.Index(src, before)
	return Edit{Span: Span{Start: i, End: i}, New: text}
}

func headerOf(name string) string {
	return "diff --git a/" + name + " b/" + name + "\n--- a/" + name + "\n+++ b/" + name + "\n"
}

const noEOL = "\\ No newline at end of file\n"

type unifiedCase struct {
	name  string
	src   string
	edits []Edit
	want  string // the hunks, "" for no output at all
}

func unifiedCases() []unifiedCase {
	twenty, ten := numbered(20), numbered(10)
	same := "a\nFROM x:1 AS y:2\nb\n"
	noFinal, ctxOnly := "a\nb\nx", "a\nb\nc"
	crlf := "a\r\nFROM x:1\r\nb\r\n"
	return []unifiedCase{
		{"one line in the middle", twenty, []Edit{change(twenty, "l10", "L10")},
			"@@ -7,7 +7,7 @@\n" + ctx(7, 9) + "-l10\n+L10\n" + ctx(11, 13)},
		{"first line", twenty, []Edit{change(twenty, "l1\n", "L1\n")},
			"@@ -1,4 +1,4 @@\n-l1\n+L1\n" + ctx(2, 4)},
		{"last line", twenty, []Edit{change(twenty, "l20", "L20")},
			"@@ -17,4 +17,4 @@\n" + ctx(17, 19) + "-l20\n+L20\n"},
		{"six unchanged lines between make one hunk", twenty,
			[]Edit{change(twenty, "l5", "L5"), change(twenty, "l12", "L12")},
			"@@ -2,14 +2,14 @@\n" + ctx(2, 4) + "-l5\n+L5\n" + ctx(6, 11) + "-l12\n+L12\n" + ctx(13, 15)},
		{"seven unchanged lines between make two hunks", twenty,
			[]Edit{change(twenty, "l5", "L5"), change(twenty, "l13", "L13")},
			"@@ -2,7 +2,7 @@\n" + ctx(2, 4) + "-l5\n+L5\n" + ctx(6, 8) +
				"@@ -10,7 +10,7 @@\n" + ctx(10, 12) + "-l13\n+L13\n" + ctx(14, 16)},
		{"an insertion shifts the numbers of the next hunk", twenty,
			[]Edit{insertBefore(twenty, "l3\n", "A\n"), change(twenty, "l15", "L15")},
			"@@ -1,5 +1,6 @@\n" + ctx(1, 2) + "+A\n" + ctx(3, 5) +
				"@@ -12,7 +13,7 @@\n" + ctx(12, 14) + "-l15\n+L15\n" + ctx(16, 18)},
		{"two spans on one line", same, []Edit{change(same, "x:1", "x:9"), change(same, "y:2", "y:8")},
			"@@ -1,3 +1,3 @@\n a\n-FROM x:1 AS y:2\n+FROM x:9 AS y:8\n b\n"},
		{"insertion of two lines", ten, []Edit{insertBefore(ten, "l5\n", "A\nB\n")},
			"@@ -2,6 +2,8 @@\n" + ctx(2, 4) + "+A\n+B\n" + ctx(5, 7)},
		{"deletion of a line", ten, []Edit{change(ten, "l5\n", "")},
			"@@ -2,7 +2,6 @@\n" + ctx(2, 4) + "-l5\n" + ctx(6, 8)},
		{"insertion in an empty file", "", []Edit{{New: "x\n"}}, "@@ -0,0 +1 @@\n+x\n"},
		{"last line without a line feed, changed", noFinal, []Edit{change(noFinal, "x", "y")},
			"@@ -1,3 +1,3 @@\n a\n b\n-x\n" + noEOL + "+y\n" + noEOL},
		{"last line without a line feed, as context", ctxOnly, []Edit{change(ctxOnly, "a", "A")},
			"@@ -1,3 +1,3 @@\n-a\n+A\n b\n c\n" + noEOL},
		{"only the final line feed is added", "a\nx", []Edit{{Span: Span{Start: 3, End: 3}, New: "\n"}},
			"@@ -1,2 +1,2 @@\n a\n-x\n" + noEOL + "+x\n"},
		{"CRLF keeps the carriage return", crlf, []Edit{change(crlf, "x:1", "x:2")},
			"@@ -1,3 +1,3 @@\n a\r\n-FROM x:1\r\n+FROM x:2\r\n b\r\n"},
		{"an edit that changes nothing", ten, []Edit{change(ten, "l5", "l5")}, ""},
		{"no edit", ten, nil, ""},
	}
}

func TestUnifiedPrintsTheHunksGitWould(t *testing.T) {
	for _, tt := range unifiedCases() {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Unified("Dockerfile", []byte(tt.src), tt.edits)
			if err != nil {
				t.Fatalf("Unified: %v", err)
			}
			want := tt.want
			if want != "" {
				want = headerOf("Dockerfile") + want
			}
			if got != want {
				t.Errorf("got %q\nwant %q", got, want)
			}
			checkUnified(t, "Dockerfile", []byte(tt.src), tt.edits, got)
		})
	}
}

func TestUnifiedQuotesAPathAsGitDoes(t *testing.T) {
	src := "FROM a:1\n"
	for _, tt := range []struct {
		name   string
		quoted bool
	}{
		{"svc/Dockerfile", false},
		{"x y/Dockerfile", false},
		{`a"b`, true},
		{`a\b`, true},
		{"tab\tname", true},
		{"é/Dockerfile", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			edits := []Edit{change(src, "a:1", "a:2")}
			got, err := Unified(tt.name, []byte(src), edits)
			if err != nil {
				t.Fatalf("Unified: %v", err)
			}
			a, b := "a/"+tt.name, "b/"+tt.name
			if tt.quoted {
				a, b = strconv.Quote(a), strconv.Quote(b)
			}
			want := "diff --git " + a + " " + b + "\n--- " + a + "\n+++ " + b + "\n@@ -1 +1 @@\n-FROM a:1\n+FROM a:2\n"
			if got != want {
				t.Errorf("got %q\nwant %q", got, want)
			}
			checkUnified(t, tt.name, []byte(src), edits, got)
		})
	}
}

func TestUnifiedPropagatesARefusal(t *testing.T) {
	src := "FROM a:1\n"
	_, err := Unified("f", []byte(src), []Edit{change(src, "a:1", "a:2"), change(src, "a:1", "a:3")})
	if !errors.Is(err, ErrConflict) {
		t.Errorf("two texts on one span: err = %v, want ErrConflict", err)
	}
	for name, e := range map[string]Edit{
		"the file changed": {Span: Span{Start: 0, End: 4}, Old: "COPY", New: "x"},
		"outside":          {Span: Span{Start: 4, End: 400}, Old: "x", New: "y"},
	} {
		out, err := Unified("f", []byte(src), []Edit{e})
		if err == nil || !strings.Contains(err.Error(), name) || out != "" {
			t.Errorf("%s: out %q, err %v", name, out, err)
		}
	}
}

var hunkLine = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@$`)

// applyUnified applies a diff of Unified to content, refusing one that does not fit it.
func applyUnified(content []byte, diff string) ([]byte, error) {
	if diff == "" {
		return content, nil
	}
	old := bytes.SplitAfter(content, []byte("\n"))
	if len(old[len(old)-1]) == 0 {
		old = old[:len(old)-1]
	}
	lines := strings.Split(strings.TrimSuffix(diff, "\n"), "\n")
	if len(lines) < 4 {
		return nil, fmt.Errorf("no hunk in %q", diff)
	}
	var out bytes.Buffer
	at, newAt := 0, 0
	for i := 3; i < len(lines); {
		m := hunkLine.FindStringSubmatch(lines[i])
		if m == nil {
			return nil, fmt.Errorf("line %d is not a hunk header: %q", i+1, lines[i])
		}
		i++
		num := func(s string) int {
			if s == "" {
				return 1
			}
			n, _ := strconv.Atoi(s)
			return n
		}
		a, b, c, d := num(m[1]), num(m[2]), num(m[3]), num(m[4])
		start := a - 1
		if b == 0 {
			start = a
		}
		if start < at || start > len(old) {
			return nil, fmt.Errorf("hunk starts at old line %d, after %d of %d", a, at, len(old))
		}
		for ; at < start; at++ {
			out.Write(old[at])
			newAt++
		}
		newStart := c - 1
		if d == 0 {
			newStart = c
		}
		if newStart != newAt {
			return nil, fmt.Errorf("hunk says new line %d, %d lines written", c, newAt)
		}
		for b > 0 || d > 0 {
			if i >= len(lines) || lines[i] == "" {
				return nil, fmt.Errorf("hunk cut short (%d old, %d new left)", b, d)
			}
			sign, text := lines[i][0], lines[i][1:]
			i++
			eol := "\n"
			if i < len(lines) && strings.HasPrefix(lines[i], `\ `) {
				eol = ""
				i++
			}
			if sign == ' ' || sign == '-' {
				if at >= len(old) || string(old[at]) != text+eol {
					return nil, fmt.Errorf("old line %d is not %q", at+1, text+eol)
				}
				at++
				b--
			}
			if sign == ' ' || sign == '+' {
				out.WriteString(text + eol)
				newAt++
				d--
			}
			if sign != ' ' && sign != '-' && sign != '+' {
				return nil, fmt.Errorf("unknown line %q", lines[i-1])
			}
		}
		if b < 0 || d < 0 {
			return nil, errors.New("hunk counts do not match its lines")
		}
	}
	for ; at < len(old); at++ {
		out.Write(old[at])
	}
	return out.Bytes(), nil
}

// checkUnified holds the properties of any output of Unified.
func checkUnified(t *testing.T, name string, content []byte, edits []Edit, got string) {
	t.Helper()
	rewritten, err := Rewrite(content, edits)
	if err != nil {
		t.Fatalf("Rewrite: %v", err)
	}
	applied, err := applyUnified(content, got)
	if err != nil {
		t.Fatalf("the diff does not apply: %v\n%q", err, got)
	}
	if !bytes.Equal(applied, rewritten) {
		t.Fatalf("applying the diff gives %q, the write gives %q\n%q", applied, rewritten, got)
	}
	if got == "" {
		return
	}
	doc := diffview.Parse(got)
	headers := diffview.Headers(doc)
	if len(headers) != 1 || headers[0].Path != strings.ToValidUTF8(name, "�") || headers[0].FirstHunk != 4 {
		t.Fatalf("diffview reads headers %+v in %q", headers, got)
	}
	inHunk := false
	for _, row := range doc.Rows {
		if row.Kind == diffview.RowHunk {
			inHunk = true
		} else if inHunk && row.Kind != diffview.RowCode && row.Kind != diffview.RowNote {
			t.Fatalf("diffview does not place line %d %q of %q", row.Doc, row.Text, got)
		}
	}
}
