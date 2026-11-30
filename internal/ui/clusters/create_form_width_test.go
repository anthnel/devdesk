package clusters

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-63a2 (DEVDESK-880), review finding 1 (blocking), the half the model can see: a view is given the width
// of its frame, borders included (the router's tea.WindowSizeMsg), and its viewport takes two cells off
// for them. The form's content width is therefore the width less two, capped at maxContentCells, and no
// row it renders may be wider than that: a wider row is wrapped by the viewport and the end of a value
// falls on the next row, at the first cell.

func TestTheContentWidthIsTheFrameLessItsBordersCappedAtOneHundred(t *testing.T) {
	for _, tc := range []struct{ width, want int }{
		{1, 1}, {2, 1}, {3, 1}, {4, 2},
		{80, 78}, {100, 98}, {101, 99}, {102, 100}, {103, 100}, {200, 100},
	} {
		f := newCreateForm(nil, 0, cluster.Capabilities{}, cluster.Tool{}, "", tc.width, 30)
		if got := f.contentWidth(); got != tc.want {
			t.Errorf("a form built at width %d has a content width of %d, want %d", tc.width, got, tc.want)
		}
		f.resize(tc.width+7, 30)
		if got, want := f.contentWidth(), min(max(tc.width+5, 1), maxContentCells); got != want {
			t.Errorf("after a resize to width %d the content width is %d, want %d", tc.width+7, got, want)
		}
	}
}

func TestNoRowOfTheFormIsWiderThanTheFrameLessItsBorders(t *testing.T) {
	image := "registry.example.test/" + strings.Repeat("segment-", 12) + "node:1"
	cfg := configWith(config.ClusterProfile{
		Name:   strings.Repeat("p", 44),
		Nodes:  []config.ProfileNode{{Role: "control-plane", Image: image}},
		Ports:  []config.ProfilePort{{HostPort: 8080, NodePort: 80, ListenAddress: "0.0.0.0"}},
		Mounts: []config.ProfileMount{{HostPath: "/srv/" + strings.Repeat("directory-", 15), NodePath: "/data"}},
	})
	for _, width := range []int{80, 100, 102, 200} {
		m := feed(t, readyOn(t, cfg, formBackend()), testutil.Resize(width, 80))
		m = openedChecked(t, m)
		m = pressEach(t, m, "right") // the profile of the user: long values and warnings
		for i, line := range strings.Split(ansi.Strip(m.Render()), "\n") {
			if w := ansi.StringWidth(line); w > width-2 {
				t.Errorf("width %d, row %d is %d cells wide, over the %d the viewport has: %q", width, i, w, width-2, strings.TrimRight(line, " "))
			}
		}
	}
}
