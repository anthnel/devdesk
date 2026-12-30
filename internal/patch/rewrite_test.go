package patch

import (
	"errors"
	"strings"
	"testing"
)

// editAt builds the edit that replaces the first occurrence of old with new.
//
// The tests below use Dockerfile-looking text because that is what this package
// was written for, but they are about bytes: nothing here parses anything. The
// tests that check a *parsed* span drives a correct rewrite live in
// internal/dockerfile, which is the package that produces those spans.
func editAt(t *testing.T, src, old, new string) Edit {
	t.Helper()
	i := strings.Index(src, old)
	if i < 0 {
		t.Fatalf("%q is not in %q", old, src)
	}
	return Edit{Span: Span{Start: i, End: i + len(old)}, Old: old, New: new}
}

func TestRewriteReplacesTheSpanAndNothingElse(t *testing.T) {
	src := "# a comment\nFROM alpine:3.18 AS base\nRUN echo alpine:3.18\n"
	got, err := Rewrite([]byte(src), []Edit{editAt(t, src, "alpine:3.18", "alpine:3.21")})
	if err != nil {
		t.Fatalf("Rewrite: %v", err)
	}
	// The second occurrence is untouched: an edit is a position, not a
	// search-and-replace.
	want := "# a comment\nFROM alpine:3.21 AS base\nRUN echo alpine:3.18\n"
	if string(got) != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// The reason to edit by byte range: everything else is byte-for-byte the same.
func TestRewriteKeepsCRLFAndAMissingFinalNewline(t *testing.T) {
	src := "FROM alpine:3.18\r\nRUN true\r\nFROM debian:12"
	got, err := Rewrite([]byte(src), []Edit{
		editAt(t, src, "alpine:3.18", "alpine:3.21"),
		editAt(t, src, "debian:12", "debian:13"),
	})
	if err != nil {
		t.Fatalf("Rewrite: %v", err)
	}
	if want := "FROM alpine:3.21\r\nRUN true\r\nFROM debian:13"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// The same span asked for the same text twice is one edit; asked for two
// different texts it is a conflict, never a silent pick.
func TestTheSameSpanTwiceIsOneEditOrAConflict(t *testing.T) {
	src := "ARG BASE=alpine:3.18\nFROM ${BASE} AS a\nFROM ${BASE} AS b\n"

	same := []Edit{
		editAt(t, src, "alpine:3.18", "alpine:3.21"),
		editAt(t, src, "alpine:3.18", "alpine:3.21"),
	}
	got, err := Rewrite([]byte(src), same)
	if err != nil {
		t.Fatalf("the same choice twice: %v", err)
	}
	if want := "ARG BASE=alpine:3.21\nFROM ${BASE} AS a\nFROM ${BASE} AS b\n"; string(got) != want {
		t.Errorf("got %q", got)
	}

	different := []Edit{
		editAt(t, src, "alpine:3.18", "alpine:3.21"),
		editAt(t, src, "alpine:3.18", "alpine:3.20"),
	}
	if _, err := Rewrite([]byte(src), different); !errors.Is(err, ErrConflict) {
		t.Errorf("err = %v, want ErrConflict", err)
	}
}

func TestOverlappingEditsConflict(t *testing.T) {
	src := "FROM alpine:3.18\n"
	edits := []Edit{
		{Span: Span{Start: 5, End: 16}, Old: "alpine:3.18", New: "a"},
		{Span: Span{Start: 8, End: 12}, Old: "ine:", New: "b"},
	}
	if _, err := Rewrite([]byte(src), edits); !errors.Is(err, ErrConflict) {
		t.Errorf("err = %v, want ErrConflict", err)
	}
}

// An offset belongs to the content it was measured on. A file that changed
// since is refused, not cut at a stale position.
func TestRewriteRefusesAFileThatChanged(t *testing.T) {
	src := "FROM alpine:3.18\n"
	edit := editAt(t, src, "alpine:3.18", "alpine:3.21")
	changed := "FROM debian:12abc\n"
	_, err := Rewrite([]byte(changed), []Edit{edit})
	if err == nil || !strings.Contains(err.Error(), "changed") {
		t.Errorf("err = %v, want it to say the file changed", err)
	}
}

func TestRewriteRefusesASpanOutsideTheFile(t *testing.T) {
	for _, span := range []Span{{Start: -1, End: 3}, {Start: 0, End: 99}, {Start: 5, End: 2}} {
		if _, err := Rewrite([]byte("FROM a\n"), []Edit{{Span: span}}); err == nil {
			t.Errorf("span %+v was accepted", span)
		}
	}
}

func TestRewriteWithNoEditsIsTheSameBytes(t *testing.T) {
	src := "FROM alpine\r\n"
	got, err := Rewrite([]byte(src), nil)
	if err != nil || string(got) != src {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestEditsAreAppliedInPositionOrderWhateverTheOrderGiven(t *testing.T) {
	src := "FROM alpine:3.18\nFROM debian:12\n"
	second := editAt(t, src, "debian:12", "debian:13")
	first := editAt(t, src, "alpine:3.18", "alpine:3.21")
	got, err := Rewrite([]byte(src), []Edit{second, first})
	if err != nil {
		t.Fatalf("Rewrite: %v", err)
	}
	if want := "FROM alpine:3.21\nFROM debian:13\n"; string(got) != want {
		t.Errorf("got %q", got)
	}
}

func TestDiffShowsTheChangedLinesOnly(t *testing.T) {
	src := "# c\r\nFROM alpine:3.18 AS a\r\nRUN true\r\nFROM debian:12\r\n"
	got, err := Diff("svc/Dockerfile", []byte(src), []Edit{editAt(t, src, "alpine:3.18", "alpine:3.21")})
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	want := "--- svc/Dockerfile\n+++ svc/Dockerfile\n@@ line 2 @@\n-FROM alpine:3.18 AS a\n+FROM alpine:3.21 AS a\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestDiffOfTwoEditsOnDifferentLines(t *testing.T) {
	src := "FROM alpine:3.18\nRUN true\nFROM debian:12\n"
	got, err := Diff("Dockerfile", []byte(src), []Edit{
		editAt(t, src, "alpine:3.18", "alpine:3.21"),
		editAt(t, src, "debian:12", "debian:13"),
	})
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	for _, want := range []string{"@@ line 1 @@", "-FROM alpine:3.18", "+FROM alpine:3.21", "@@ line 3 @@", "-FROM debian:12", "+FROM debian:13"} {
		if !strings.Contains(got, want) {
			t.Errorf("diff lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "RUN true") {
		t.Errorf("diff shows an unchanged line:\n%s", got)
	}
}

func TestDiffPropagatesARefusal(t *testing.T) {
	if _, err := Diff("Dockerfile", []byte("FROM a\n"), []Edit{{Span: Span{Start: 0, End: 99}}}); err == nil {
		t.Error("a bad edit produced a diff")
	}
}

// An insertion shows every line it inserts, and reports nothing as removed.
//
// Diff used to pair the two sides by index and stop at the shorter one, which
// is correct only while an edit replaces as many lines as it removes. Inserting
// four lines made it report the line they were inserted before as replaced, and
// drop everything past the end of the shorter side — so a confirmation showed
// two of the four lines about to be written, read as the whole change.
func TestDiffOfAnInsertionShowsEveryInsertedLine(t *testing.T) {
	src := "FROM debian:12\nRUN true\nCMD [\"/app\"]\n"
	at := strings.Index(src, "CMD")
	insert := patch4Lines
	got, err := Diff("Dockerfile", []byte(src), []Edit{{Span: Span{Start: at, End: at}, New: insert}})
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	for _, want := range []string{"+one", "+two", "+three", "+four"} {
		if !strings.Contains(got, want) {
			t.Errorf("the diff lacks %q:\n%s", want, got)
		}
	}
	// Nothing was removed, so nothing is reported as removed.
	if strings.Contains(body(got), "\n-") {
		t.Errorf("an insertion reported a removal:\n%s", got)
	}
	// And the line it was inserted before is not repeated on both sides.
	if strings.Count(got, "CMD") != 0 {
		t.Errorf("the untouched line appears in the diff:\n%s", got)
	}
}

const patch4Lines = "one\ntwo\nthree\nfour\n"

// body drops the two header lines, whose "---" and "+++" would otherwise match
// a search for a removed or added line.
func body(diff string) string {
	_, rest, _ := strings.Cut(diff, "+++ ")
	_, rest, _ = strings.Cut(rest, "\n")
	return "\n" + rest
}

// A deletion is the mirror case, and was broken the same way.
func TestDiffOfADeletionShowsEveryRemovedLine(t *testing.T) {
	src := "FROM debian:12\nRUN a\nRUN b\nCMD [\"/app\"]\n"
	start := strings.Index(src, "RUN a")
	end := strings.Index(src, "CMD")
	got, err := Diff("Dockerfile", []byte(src), []Edit{{Span: Span{Start: start, End: end}, Old: src[start:end], New: ""}})
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	for _, want := range []string{"-RUN a", "-RUN b"} {
		if !strings.Contains(got, want) {
			t.Errorf("the diff lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(body(got), "\n+") {
		t.Errorf("a deletion reported an addition:\n%s", got)
	}
}

// DEVDESK-1045 criterion 7: the confirmation modals read Diff, whose output does not change.
func TestDiffOutputIsUnchanged(t *testing.T) {
	edit := func(src, old, new string) Edit { return editAt(t, src, old, new) }
	insert := func(src, before, text string) Edit {
		i := strings.Index(src, before)
		return Edit{Span: Span{Start: i, End: i}, New: text}
	}
	const head = "--- Dockerfile\n+++ Dockerfile\n"
	two := "FROM a:1\nRUN x\nFROM b:1\n"
	crlf := "FROM a:1\r\nRUN x\r\n"
	one := "FROM alpine:3.18 AS base\nRUN echo alpine:3.18\n"
	tests := []struct {
		name  string
		src   string
		edits []Edit
		want  string
	}{
		{"one line", one, []Edit{edit(one, "alpine:3.18", "alpine:3.21")},
			head + "@@ line 1 @@\n-FROM alpine:3.18 AS base\n+FROM alpine:3.21 AS base\n"},
		{"two edits", two, []Edit{edit(two, "a:1", "a:2"), edit(two, "b:1", "b:2")},
			head + "@@ line 1 @@\n-FROM a:1\n+FROM a:2\n@@ line 3 @@\n-FROM b:1\n+FROM b:2\n"},
		{"insertion", "a\nb\nc\n", []Edit{insert("a\nb\nc\n", "b", "X\nY\n")},
			head + "@@ line 2 @@\n+X\n+Y\n"},
		{"crlf drops the carriage return", crlf, []Edit{edit(crlf, "a:1", "a:2")},
			head + "@@ line 1 @@\n-FROM a:1\n+FROM a:2\n"},
		{"no change", one, []Edit{edit(one, "base", "base")}, head},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Diff("Dockerfile", []byte(tt.src), tt.edits)
			if err != nil {
				t.Fatalf("Diff: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %q\nwant %q", got, tt.want)
			}
		})
	}
}
