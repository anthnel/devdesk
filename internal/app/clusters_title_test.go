package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-62b review: with a cluster whose name is 150 characters open, the title line the router draws is as
// wide as the frame, never wider (Rule 116).
func TestTheTitleLineOfAnOpenClusterFitsTheFrame(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {200, 50}} {
		width, height := size[0], size[1]
		t.Run(fmt.Sprintf("%dx%d", width, height), func(t *testing.T) {
			useDefaultTheme(t)
			testutil.FastTimers(t, &components.FooterMsgDuration)
			bench := newClusterBench(t)
			long := cluster.Cluster{Name: strings.Repeat("n", 150), Nodes: []cluster.Node{
				{Name: "n-control-plane", Role: cluster.RoleControlPlane, Running: true},
			}}
			bench.fake.SetClusters(long)
			a := trueColorRouter(t, &fakeView{}, width, height)

			openCommand(t, a, "clusters")
			pressThrough(t, a, "right")

			line := a.renderTitleLine()
			if got := ansi.StringWidth(line); got != width {
				t.Errorf("the title line is %d cells wide, want %d", got, width)
			}
			if !strings.Contains(ansi.Strip(line), "Clusters") {
				t.Errorf("the title line lost the title: %q", ansi.Strip(line))
			}
			for i, row := range strings.Split(a.Render(), "\n") {
				if w := ansi.StringWidth(row); w > width {
					t.Errorf("row %d of the frame is %d cells wide in %d", i, w, width)
					break
				}
			}
		})
	}
}
