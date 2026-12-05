package gitaudit

import (
	"fmt"
	"io"
	"sort"
)

// Tally counts what the audit finds across a set of repositories, to answer one question:
// how often would the audit refuse a write. It keeps counts and key shapes, never a path, a
// value or a subsection, so its report can be pasted anywhere.
type Tally struct {
	Repos      int // repositories given
	Unreadable int // repositories whose configuration could not be read
	// The readable ones, by the worst class they hold.
	AllKnown    int // only safe and neutralized settings
	UnknownOnly int // at least one unknown setting, none refused
	WithRefused int // at least one refused setting

	shapes map[shapeKey]int
}

type shapeKey struct {
	key   string
	class Class
}

// Add counts one repository: the verdict of Audit and its error.
func (t *Tally) Add(v Verdict, err error) {
	t.Repos++
	if err != nil || !v.read {
		t.Unreadable++
		return
	}
	switch {
	case v.Refused > 0:
		t.WithRefused++
	case v.Unknown > 0:
		t.UnknownOnly++
	default:
		t.AllKnown++
	}
	seen := map[shapeKey]bool{}
	for _, f := range v.Findings {
		k := shapeKey{f.Key, f.Class}
		if seen[k] {
			continue
		}
		seen[k] = true
		if t.shapes == nil {
			t.shapes = map[shapeKey]int{}
		}
		t.shapes[k]++
	}
}

// Read is the number of repositories that were read.
func (t *Tally) Read() int { return t.Repos - t.Unreadable }

// The thresholds the report states: a sample under 20 repositories proves little, more
// than 20 % of them holding a key outside the safe list would leave the view read-only in
// practice, and the strict audit is switched on only when it would refuse at most one
// repository and at most 5 %.
const (
	minSample          = 20
	notSafeShare       = 20
	strictMaxRepos     = 1
	strictMaxShare     = 5
	percentDenominator = 100
	labelWidth         = 38
)

func percent(n, of int) int {
	if of == 0 {
		return 0
	}
	return (n*percentDenominator + of/2) / of
}

// Write prints the report. With shapes it also lists, by count of repositories, the shapes of
// the refused and unknown keys (section and variable, the subsection left out): that is
// what completes the table of safe keys.
func (t *Tally) Write(w io.Writer, shapes bool) error {
	read := t.Read()
	notSafe := t.UnknownOnly + t.WithRefused
	p := func(format string, a ...any) { _, _ = fmt.Fprintf(w, format+"\n", a...) }
	if read > 0 && percent(notSafe, read) > notSafeShare {
		p("WARNING: %d%% of the repositories hold a setting outside the safe list (more than %d%%): writes would be refused too often.",
			percent(notSafe, read), notSafeShare)
	}
	if read < minSample {
		p("NOTE: %d repositories read; a sample of at least %d is needed to judge the thresholds.", read, minSample)
	}
	count := func(label string, n int) { p("%-*s %d", labelWidth, label, n) }
	count("repositories given:", t.Repos)
	count("  could not be read:", t.Unreadable)
	count("  read:", read)
	count("    only known settings:", t.AllKnown)
	count("    an unknown setting, none refused:", t.UnknownOnly)
	count("    a refused setting:", t.WithRefused)
	p("outside the safe list: %d of %d (%d%%)", notSafe, read, percent(notSafe, read))
	p("refused today (programs, network, work tree): %d of %d (%d%%)", t.WithRefused, read, percent(t.WithRefused, read))
	strictOK := notSafe <= strictMaxRepos && percent(notSafe, read) <= strictMaxShare
	p("the strict audit would refuse: %d of %d (%d%%); it needs at most %d and %d%% (and none synced every week, which this report cannot tell): %s",
		notSafe, read, percent(notSafe, read), strictMaxRepos, strictMaxShare, map[bool]string{true: "met", false: "not met"}[strictOK])
	if !shapes {
		return nil
	}
	type row struct {
		shapeKey
		n int
	}
	rows := make([]row, 0, len(t.shapes))
	for k, n := range t.shapes {
		rows = append(rows, row{k, n})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].n != rows[j].n {
			return rows[i].n > rows[j].n
		}
		if rows[i].class != rows[j].class {
			return rows[i].class < rows[j].class
		}
		return rows[i].key < rows[j].key
	})
	p("key shapes (repositories holding each):")
	for _, r := range rows {
		p("  %-8s %-40s %d", r.class, r.key, r.n)
	}
	return nil
}
