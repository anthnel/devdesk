package diffview

import (
	"strings"
	"testing"
)

func newParser() *parser { return &parser{budget: intraBudget} }

// marked draws the changed ranges of a line between brackets.
func marked(s string, spans []Span) string {
	var b strings.Builder
	at := 0
	for _, sp := range spans {
		b.WriteString(s[at:sp.Start] + "[" + s[sp.Start:sp.End] + "]")
		at = sp.End
	}
	return b.String() + s[at:]
}

func TestTheChangedCharactersOfAModifiedLineAreFound(t *testing.T) {
	for _, tc := range []struct{ a, b, wantA, wantB string }{
		{"timeout := 30", "timeout := 60", "timeout := [3]0", "timeout := [6]0"},
		{"call(a, b)", "call(a, c, b)", "call(a, b)", "call(a, [c, ]b)"},
		{"say hello world", "say hello there world", "say hello world", "say hello [there ]world"},
		{"héllo wörld", "héllo wurld", "héllo w[ö]rld", "héllo w[u]rld"},
		{"abc", "abc", "abc", "abc"},
		{"name: a", "name:  a", "name: a", "name: [ ]a"},
	} {
		as, bs := newParser().changed(tc.a, tc.b)
		if gotA, gotB := marked(tc.a, as), marked(tc.b, bs); gotA != tc.wantA || gotB != tc.wantB {
			t.Errorf("%q vs %q: %q and %q, want %q and %q", tc.a, tc.b, gotA, gotB, tc.wantA, tc.wantB)
		}
	}
}

// Two lines with nothing in common are two lines: colouring every character of both says nothing
// the line colour does not.
func TestTwoDifferentLinesGetNoInnerHighlight(t *testing.T) {
	as, bs := newParser().changed("completely different text", "zzzzzzzzzzzzzzzzzzzzzzzzz")
	if as != nil || bs != nil {
		t.Errorf("got %v and %v", as, bs)
	}
}

func TestAGraphemeClusterIsNeverCut(t *testing.T) {
	// e + combining acute against e + combining grave: one grapheme each, changed whole.
	a, b := "xxéxx", "xxèxx"
	as, bs := newParser().changed(a, b)
	if marked(a, as) != "xx[é]xx" || marked(b, bs) != "xx[è]xx" {
		t.Errorf("got %q and %q", marked(a, as), marked(b, bs))
	}
	// an emoji with a skin tone is one grapheme
	a, b = "ok \U0001F44D\U0001F3FD done", "ok \U0001F44D\U0001F3FF done"
	as, bs = newParser().changed(a, b)
	for _, sp := range append(as, bs...) {
		if sp.End-sp.Start != len("\U0001F44D\U0001F3FD") {
			t.Errorf("span %v does not cover the whole cluster", sp)
		}
	}
}

func TestTheComparisonIsBoundedForLongLinesAndBigPairs(t *testing.T) {
	long := strings.Repeat("a", maxIntraBytes+1)
	if as, bs := newParser().changed(long, long+"b"); as != nil || bs != nil {
		t.Error("a line over the cap was compared")
	}
	// Two middles over the table cap: the stretch between the shared ends is marked, no table is built.
	shared := strings.Repeat("s", 200)
	a := shared + strings.Repeat("ab", 125) + shared
	b := shared + strings.Repeat("cd", 125) + shared
	p := newParser()
	as, bs := p.changed(a, b)
	if len(as) != 1 || len(bs) != 1 || as[0].Start != 200 || as[0].End != 450 {
		t.Errorf("spans %v %v", as, bs)
	}
	if cap(p.scratch.dp) != 0 {
		t.Errorf("a table of %d cells was built for a pair over the cap", cap(p.scratch.dp))
	}
}

func TestAnExhaustedBudgetStopsTheTables(t *testing.T) {
	p := &parser{budget: 10}
	a, b := "aaaa bbbb cccc dddd", "aaaa xxxx cccc dddd"
	as, bs := p.changed(a, b)
	if cap(p.scratch.dp) != 0 {
		t.Error("a table was built with no budget left")
	}
	if len(as) == 0 || len(bs) == 0 {
		t.Errorf("the stretch between the shared ends was not marked: %v %v", as, bs)
	}
}

// A document of many pairs spends its budget and no more.
func TestAWholeDocumentOfPairsStaysWithinItsBudget(t *testing.T) {
	var b strings.Builder
	b.WriteString("@@ -1,3000 +1,3000 @@\n")
	for range 3000 {
		b.WriteString("-" + strings.Repeat("old text ", 20) + "\n")
	}
	for range 3000 {
		b.WriteString("+" + strings.Repeat("new text ", 20) + "\n")
	}
	p := &parser{doc: &Doc{}, budget: intraBudget}
	for i, l := range splitLines(b.String()) {
		p.line(l, i+1)
	}
	p.endHunk()
	if p.budget < -intraBudget/10 {
		t.Errorf("budget %d: the document spent far more than it had", p.budget)
	}
}
