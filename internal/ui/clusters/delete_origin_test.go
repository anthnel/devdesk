package clusters

import (
	"strconv"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-65b (DEVDESK-883), security finding (low): an origin the list could not read (the dash) said nothing
// about who made the cluster, so the confirmation read like the one of a cluster DevDesk created. It now says
// so, in the position the "not created by DevDesk" sentence has for another origin (after what is destroyed,
// before the sentence about stopping), and a cluster DevDesk created says nothing more:
//
//	DevDesk could not tell who created this cluster — check that it is yours.
//
// The height budget of 80x24 (12 lines for the view) still holds for the three origins, with the longest
// name DevDesk creates (49 characters): the reduction gives up its blank lines, then its short texts, and the
// sentences that matter (the origin, stopping, the title, the field, the buttons) stay whole.

func TestOnlyAnUnreadOriginSaysDevDeskCouldNotTell(t *testing.T) {
	for _, tc := range []struct {
		origin cluster.Origin
		says   bool
	}{
		{cluster.OriginUnknown, true},
		{cluster.OriginDevDesk, false},
		{cluster.OriginOther, false},
	} {
		t.Run(tc.origin.String(), func(t *testing.T) {
			m, _ := deleteBase(t, rowWith("dev", 3, 0, tc.origin))
			m = openDelete(t, m, "dev")
			text := joined(m.Render())
			if got := strings.Contains(text, unknownOrigin); got != tc.says {
				t.Errorf("the confirmation says %q: %v, want %v:\n%s", unknownOrigin, got, tc.says, stripped(m.Render()))
			}
			if tc.origin == cluster.OriginUnknown && strings.Contains(text, "not created by DevDesk") {
				t.Error("an origin that is unknown is told it is not DevDesk's: DevDesk could not tell, that is all it knows")
			}
		})
	}
}

// The sentence is a paragraph of its own, whole, and no word of it names the tool (G10).
func TestTheUnknownOriginSentenceIsAParagraphAndNamesNoTool(t *testing.T) {
	m, _ := deleteBase(t, rowWith("dev", 3, 0, cluster.OriginUnknown))
	m = openDelete(t, m, "dev")
	m = feed(t, m, testutil.Resize(120, 28))
	if toolWord.MatchString(unknownOrigin) {
		t.Fatal("the sentence names the tool")
	}
	block := modalBlock(m.Render())
	first, last := -1, -1
	for i, line := range block {
		if first < 0 && strings.Contains(inside(line), "DevDesk could not tell who created") {
			first = i
		}
		if first >= 0 && last < 0 && strings.Contains(inside(line), "yours.") {
			last = i
		}
	}
	if first < 0 || last < 0 {
		t.Fatalf("the sentence is not whole in the modal:\n%s", strings.Join(block, "\n"))
	}
	if above := inside(block[first-1]); above != "" {
		t.Errorf("the sentence does not start a paragraph: %q above it", above)
	}
	if below := inside(block[last+1]); below != "" {
		t.Errorf("the sentence is not followed by a blank line: %q below it", below)
	}
}

func TestTheOriginSentenceHoldsAt80x24(t *testing.T) {
	for _, origin := range []cluster.Origin{cluster.OriginDevDesk, cluster.OriginUnknown, cluster.OriginOther} {
		for _, name := range []string{"dev", longName(cluster.MaxNameLength)} {
			t.Run(origin.String()+" "+strconv.Itoa(len(name)), func(t *testing.T) {
				m, _ := deleteBase(t, rowWith(name, 3, 0, origin))
				m = openDelete(t, m, name)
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
				want := map[cluster.Origin]string{cluster.OriginUnknown: unknownOrigin, cluster.OriginOther: notOurs}[origin]
				for _, sentence := range []string{want, stopSentence, "Delete cluster '" + name + "'?", "Cluster name", modalHint, "Cancel"} {
					if !strings.Contains(text, sentence) {
						t.Errorf("the frame does not say %q:\n%s", sentence, stripped(frame))
					}
				}
				if hiddenLines.MatchString(text) {
					t.Errorf("something was hidden although 80x24 must hold the whole question:\n%s", stripped(frame))
				}
			})
		}
	}
}
