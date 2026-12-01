package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/ui/clusters"
)

// OC-66 (DEVDESK-884): the clipboard write of `Y` is a Cmd, so its answer can arrive after the user went to
// another view. The router hands it to the Clusters view wherever the user is; without a case it would go to
// the view on screen and the footer of the Clusters view would never say the line was copied.
func TestTheAnswerOfYReachesTheClustersViewOffScreen(t *testing.T) {
	for name, tc := range map[string]struct {
		msg  clusters.KubeconfigExportCopiedMsg
		want string
	}{
		"a copy":    {clusters.KubeconfigExportCopiedMsg{Cluster: "dev"}, "Copied the KUBECONFIG export of 'dev'"},
		"a failure": {clusters.KubeconfigExportCopiedMsg{Cluster: "dev", Err: errors.New("no clipboard")}, "Could not reach the clipboard — check logs"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newCreationBench(t)
			b.p.command("clusters")
			b.p.command("jobs") // the user leaves; the clusters view stays alive

			_, cmd := b.a.Update(tc.msg)
			b.p.run(cmd)
			b.p.settle()

			if got := footerOfClusters(t, b.a); !strings.Contains(got, tc.want) {
				t.Errorf("the footer of the Clusters view is %q, want %q", got, tc.want)
			}
		})
	}
}
