package clusters

import (
	"strconv"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-70 (DEVDESK-888), what the confirmation of a deletion says about stopping. The sentence "Stopping a cluster
// is not available yet" became false the day a backend can stop; the confirmation now says what is true of THIS
// cluster, frozen when it opens:
//
//   - a backend that cannot stop, and a cluster that runs or is partial: the old sentence, word for word;
//   - a backend that can, and a cluster it can stop (one node, none paused, running): to keep it, cancel and
//     stop it with K;
//   - a backend that can, and a cluster it cannot stop (several nodes, a paused node): DevDesk cannot stop it,
//     deleting it is the only way to free its resources;
//   - a stopped cluster: nothing about stopping, whatever the backend, since a stopped cluster frees nothing
//     more by being stopped.

const (
	sentenceKeepIt        = "To keep it and free its resources, cancel and stop it with K instead."
	sentenceKeepItShort   = "To keep it, cancel and stop it with K instead."
	sentenceCannotStop    = "DevDesk cannot stop it: deleting it is the only way to free its resources."
	sentenceCannotStopSht = "DevDesk cannot stop it: only deleting frees its resources."
)

// stopSentences are every sentence of the confirmation that talks about stopping.
var stopSentences = []string{stopSentence, sentenceKeepIt, sentenceKeepItShort, sentenceCannotStop, sentenceCannotStopSht}

// deleteFor opens the confirmation of a deletion of dev on a backend that stops clusters of at most max nodes
// (max < 0: a backend that cannot stop).
func deleteFor(t *testing.T, max int, row ClusterRow) Model {
	t.Helper()
	if max < 0 {
		m, _ := deleteBase(t, row)
		return openDelete(t, m, "dev")
	}
	m, _ := gestureBase(t, max, row)
	return openDelete(t, m, "dev")
}

func sayings(m Model) []string {
	text := joined(m.Render())
	var out []string
	for _, s := range stopSentences {
		if strings.Contains(text, s) {
			out = append(out, s)
		}
	}
	return out
}

func TestTheDeleteModalSaysWhatIsTrueAboutStopping(t *testing.T) {
	run3 := rowOf(clusterOf("dev", 3, 0), cluster.OriginDevDesk)
	part := rowOf(clusterOf("dev", 1, 2), cluster.OriginDevDesk)
	for _, tc := range []struct {
		name string
		max  int
		row  ClusterRow
		want string // "" says nothing about stopping
	}{
		{"no stop in the backend, running", -1, run3, stopSentence},
		{"no stop in the backend, partial", -1, part, stopSentence},
		{"no stop in the backend, stopped", -1, rowOf(clusterOf("dev", 0, 3), cluster.OriginDevDesk), ""},
		{"a stop that works, one node running", 1, soloRow("dev", true), sentenceKeepIt},
		{"a stop that works, one node stopped", 1, soloRow("dev", false), ""},
		{"a stop that cannot, three nodes running", 1, run3, sentenceCannotStop},
		{"a stop that cannot, partial", 1, part, sentenceCannotStop},
		{"a stop that cannot, a paused node", 1, pausedRow("dev", 1, 0), sentenceCannotStop},
		{"a stop that cannot, stopped", 1, rowOf(clusterOf("dev", 0, 3), cluster.OriginDevDesk), ""},
		{"the limit lifted, three nodes running", 5, run3, sentenceKeepIt},
		{"one control plane and three workers", 4, rowOf(clusterOf("dev", 4, 0), cluster.OriginDevDesk), sentenceKeepIt},
		{"several control planes within the node limit", 4, haRow("dev", 3), sentenceCannotStop},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := sayings(deleteFor(t, tc.max, tc.row))
			want := []string(nil)
			if tc.want != "" {
				want = []string{tc.want}
			}
			if strings.Join(got, "|") != strings.Join(want, "|") {
				t.Errorf("the confirmation says %q about stopping, want %q", got, want)
			}
		})
	}
}

// The order of the paragraphs is the one the confirmation always had: what is destroyed, who made it, the
// sentence about stopping, then the kubeconfigs.
func TestTheStopSentenceStaysWhereTheOldOneWas(t *testing.T) {
	m := deleteFor(t, 1, withOrigin(soloRow("dev", true), cluster.OriginOther))
	text := joined(m.Render())
	order := []string{destroyed1, notOurs, sentenceKeepIt, filesOther}
	last := -1
	for _, s := range order {
		i := strings.Index(text, s)
		if i < 0 {
			t.Fatalf("the confirmation does not say %q:\n%s", s, stripped(m.Render()))
		}
		if i < last {
			t.Errorf("%q comes before the paragraph it follows:\n%s", s, stripped(m.Render()))
		}
		last = i
	}
}

// It still fits 80x24 (12 lines, 78 cells): every paragraph, every origin, the longest name, no line hidden.
// The sentence may be the short form the modal has for the height.
func TestTheDeleteModalFitsAt80x24WithTheStopSentences(t *testing.T) {
	cases := map[string]struct {
		max  int
		row  func(name string) ClusterRow
		want []string // any one of
	}{
		"no stop in the backend": {-1, func(n string) ClusterRow { return rowWith(n, 3, 0, cluster.OriginDevDesk) }, []string{stopSentence}},
		"a stop that works":      {1, func(n string) ClusterRow { return rowWith(n, 1, 0, cluster.OriginDevDesk) }, []string{sentenceKeepIt, sentenceKeepItShort}},
		"a stop that cannot":     {1, func(n string) ClusterRow { return rowWith(n, 3, 0, cluster.OriginDevDesk) }, []string{sentenceCannotStop, sentenceCannotStopSht}},
		"a stopped cluster":      {1, func(n string) ClusterRow { return rowWith(n, 0, 1, cluster.OriginDevDesk) }, nil},
	}
	for name, tc := range cases {
		for _, origin := range []cluster.Origin{cluster.OriginDevDesk, cluster.OriginUnknown, cluster.OriginOther} {
			for _, cname := range []string{"dev", longName(cluster.MaxNameLength)} {
				t.Run(name+" "+origin.String()+" "+strconv.Itoa(len(cname)), func(t *testing.T) {
					row := withOrigin(tc.row(cname), origin)
					var m Model
					if tc.max < 0 {
						base, _ := deleteBase(t, row)
						m = openDelete(t, base, cname)
					} else {
						base, _ := gestureBase(t, tc.max, row)
						m = openDelete(t, base, cname)
					}
					m = feed(t, m, testutil.Resize(80, 12))
					frame := m.Render()
					if h := lipgloss.Height(frame); h > 12 {
						t.Errorf("the frame is %d lines high, the router gives 12:\n%s", h, stripped(frame))
					}
					for i, line := range strings.Split(frame, "\n") {
						if w := lineWidth(line); w > 78 {
							t.Errorf("line %d is %d cells wide, the usable width is 78", i, w)
						}
					}
					text := joined(frame)
					for _, sentence := range []string{"Delete cluster '" + cname + "'?", "Cluster name", modalHint, "Cancel"} {
						if !strings.Contains(text, sentence) {
							t.Errorf("the frame does not say %q:\n%s", sentence, stripped(frame))
						}
					}
					if len(tc.want) > 0 {
						found := false
						for _, w := range tc.want {
							found = found || strings.Contains(text, w)
						}
						if !found {
							t.Errorf("the frame says none of %q:\n%s", tc.want, stripped(frame))
						}
					}
					if hiddenLines.MatchString(text) {
						t.Errorf("something was hidden although 80x24 must hold the whole question:\n%s", stripped(frame))
					}
				})
			}
		}
	}
}

// The sentences name no tool (G10).
func TestNoStopSentenceOfTheDeletionNamesTheTool(t *testing.T) {
	for _, s := range stopSentences {
		if toolWord.MatchString(s) {
			t.Errorf("the sentence %q names the cluster tool", s)
		}
	}
}
