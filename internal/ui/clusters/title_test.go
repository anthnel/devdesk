package clusters

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-62b review: the title of an open cluster carries untrusted text, so it is cut like the footer line
// and never widens the title line of the frame (Rule 116).
func TestTheTitleOfAnOpenClusterIsBounded(t *testing.T) {
	long := strings.Repeat("n", 150)
	c := richDev()
	c.Name = long
	m := opened(t, loaded(t, rowOf(c, cluster.OriginDevDesk)), long)

	title := m.GetTitle()
	want := theme.IconKubernetes + " Clusters " + theme.IconChevronRight + " " + theme.TruncateWidth(long, maxNameCells)
	if title != want {
		t.Errorf("GetTitle() = %q, want %q", title, want)
	}
	if w := ansi.StringWidth(title); w > 80 {
		t.Errorf("GetTitle() is %d cells wide, want it to fit an 80-column frame", w)
	}
}
