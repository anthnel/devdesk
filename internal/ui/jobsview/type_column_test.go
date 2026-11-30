package jobsview

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/help"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-62 (DEVDESK-879), PR 62b, step 7: the column that was titled `Kind` is titled `Type`, and the
// package is read by guard G10 (internal/engineguard). A job's `Kind` is also the name of the tool that
// runs the clusters: once a cluster has jobs, the word on a screen of :jobs would be a homonym of the
// tool's name. The identifier jobs.Kind and the constant runColumnKind do not change (an identifier is not
// a text); neither does the wire name `kind` of the MCP tools (plan, C7).
//
// What the production code changes, in internal/ui/jobsview: model.go `Title: "Kind"` becomes "Type";
// view.go "Filter by kind, state, label or target" becomes "Filter by type, state, label or target", the
// Runs section starts "Type: what the run does — scan, sync, clone, pull, create, delete, index (…)", and
// the sentence "whatever the kind" of the Stopping work section becomes "whatever its type".

// toolWord is guard G10's word, insensitive to case and whole: the English "kind" is a hit too.
var toolWord = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])kind([^\p{L}\p{N}_]|$)`)

func runsColumnTitles() []string {
	var titles []string
	for _, c := range runColumns() {
		titles = append(titles, c.Title)
	}
	return titles
}

func TestTheRunsColumnsAreTypeNotKind(t *testing.T) {
	want := []string{"", "Type", "Label", "Progress", "State", "Started"}
	if got := runsColumnTitles(); !slices.Equal(got, want) {
		t.Errorf("the runs columns are %q, want %q", got, want)
	}
}

func TestTheRunsTableShowsTypeAndNotKind(t *testing.T) {
	m := withRuns(t, run(1, jobs.KindScan, "~/work", jobs.ItemDone))
	view := ansi.Strip(m.Render())
	if !strings.Contains(view, "Type") {
		t.Errorf("the runs table has no Type header:\n%s", view)
	}
	if strings.Contains(view, "Kind") {
		t.Errorf("the runs table still shows Kind:\n%s", view)
	}
	// The cell is still what the run does.
	if !strings.Contains(view, "scan") {
		t.Errorf("the type of the run is not in the table:\n%s", view)
	}
}

// Filtering by what the run does still works, by the word of its column.
func TestTheFilterFindsARunByItsType(t *testing.T) {
	m := withRuns(t,
		run(1, jobs.KindScan, "~/a", jobs.ItemDone),
		run(2, jobs.KindSync, "~/b", jobs.ItemDone),
		run(3, jobs.KindSync, "~/c", jobs.ItemFailed),
	)
	m, _ = step(t, m, testutil.Key("/"))
	for _, msg := range testutil.Type("sync") {
		m, _ = step(t, m, msg)
	}
	var labels []string
	for _, r := range m.runTable.Visible() {
		labels = append(labels, r.Run.Label)
	}
	slices.Sort(labels)
	if want := []string{"~/b", "~/c"}; !slices.Equal(labels, want) {
		t.Errorf("/sync leaves %q, want %q", labels, want)
	}
}

func TestTheHelpSaysTypeWhereItSaidKind(t *testing.T) {
	content := newModel(t).GetHelpContent()

	var filter string
	for _, b := range content.KeyBindings {
		if b.Key == "/" {
			filter = b.Description
		}
	}
	if filter != "Filter by type, state, label or target" {
		t.Errorf("the / binding is %q, want %q", filter, "Filter by type, state, label or target")
	}

	var runs, stopping string
	for _, s := range content.Sections {
		switch s.Title {
		case "Runs":
			runs = s.Body
		case "Stopping work":
			stopping = s.Body
		}
	}
	if !strings.Contains(runs, "Type: what the run does — scan, sync, clone, pull, create, delete, index") {
		t.Errorf("the Runs section does not describe the Type column:\n%s", runs)
	}
	if strings.Contains(runs, "Kind:") {
		t.Errorf("the Runs section still describes a Kind column:\n%s", runs)
	}
	if !strings.Contains(stopping, "whatever its type") {
		t.Errorf("the Stopping work section does not say \"whatever its type\":\n%s", stopping)
	}
}

// The run-time double of G10 for everything the view says: the guard reads the literals, this reads
// what comes out (the title, the header, the shortcuts, the whole help, the footer).
func TestNoTextOfJobsContainsTheWordKind(t *testing.T) {
	var texts []string
	for name, m := range map[string]Model{
		"empty":      newModel(t),
		"with a run": withRuns(t, run(1, jobs.KindScan, "~/work", jobs.ItemDone, jobs.ItemRunning)),
		"in a run": func() Model {
			m := withRuns(t, run(1, jobs.KindScan, "~/work", jobs.ItemRunning))
			m, _ = step(t, m, testutil.Key("right"))
			return m
		}(),
		"a sync": withRuns(t, run(1, jobs.KindSync, "~/work", jobs.ItemDone)),
	} {
		texts = append(texts, name+": "+m.GetTitle())
		for _, info := range m.GetHeaderInfo("work") {
			texts = append(texts, info.Key, info.Value)
		}
		for _, s := range m.GetShortcuts() {
			texts = append(texts, s.Key, s.Description)
		}
		texts = append(texts, ansi.Strip(m.RenderFooter(160)), ansi.Strip(m.Render()))
		texts = append(texts, helpWords(m.GetHelpContent())...)
	}
	for _, text := range texts {
		if loc := toolWord.FindStringIndex(text); loc != nil {
			from, to := max(loc[0]-30, 0), min(loc[1]+30, len(text))
			t.Errorf("a text holds the word kind (guard G10: the cluster tool's name is a homonym): ...%q...", text[from:to])
		}
	}
}

func helpWords(c help.Content) []string {
	out := []string{c.Title, c.Description}
	for _, b := range c.KeyBindings {
		out = append(out, b.Key, b.Description)
	}
	for _, s := range c.Sections {
		out = append(out, s.Title, s.Body)
	}
	return out
}
