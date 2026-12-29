//go:build unix

package clusters

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/testutil/canary"
)

// DEVDESK-1076, step 6: the walk N -> Gateway API or Ingress -> Create -> bilan shows and logs no proxy value and
// nothing of the kubeconfigs of this machine, and leaves both files as they were. The argv and standard
// input of the tool and the manifests are asserted in internal/kind (canary_routing_test.go).

func TestARoutedCreationNeverShowsAProxyValueOrAKubeconfig(t *testing.T) {
	cause := "apply the controller: http://user:" + canary.Value + "@127.0.0.1:3128/ refused"
	for _, tc := range []struct {
		name string
		why  cluster.RoutingFailure
		fail bool
		fifo bool                // a FIFO at the dedicated path blocks whoever opens it
		mode cluster.RoutingMode // Gateway API when zero
	}{
		{name: "success, a kubeconfig file"},
		{name: "success, a FIFO", fifo: true},
		{name: "failed install, a kubeconfig file", fail: true, why: cluster.RoutingFailureNotReady},
		{name: "no answer, a FIFO", fail: true, why: cluster.RoutingFailureNoAnswer, fifo: true},
		{name: "Ingress success, a kubeconfig file", mode: cluster.RoutingIngress},
		{name: "Ingress success, a FIFO", fifo: true, mode: cluster.RoutingIngress},
		{name: "Ingress failed install, a kubeconfig file", fail: true, why: cluster.RoutingFailureNotReady, mode: cluster.RoutingIngress},
		{name: "Ingress no answer, a FIFO", fail: true, why: cluster.RoutingFailureNoAnswer, fifo: true, mode: cluster.RoutingIngress},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useLane(t)
			home, _ := canary.Home(t)
			useHome(t, home, nil)
			logs := canary.CaptureLog(t, "DevDesk log")
			kube := filepath.Join(home, ".kube")
			if err := os.Mkdir(kube, 0o700); err != nil {
				t.Fatal(err)
			}
			user := filepath.Join(kube, "config")
			dedicated := filepath.Join(kube, "devdesk-dev.yaml")
			secret := "client-key-data: " + canary.Value + "\n"
			files := []string{user, dedicated}
			for _, path := range files {
				var err error
				if tc.fifo && path == dedicated {
					err = syscall.Mkfifo(path, 0o600)
				} else {
					err = os.WriteFile(path, []byte(secret), 0o600)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			before := map[string]os.FileInfo{}
			for _, path := range files {
				info, err := os.Lstat(path)
				if err != nil {
					t.Fatal(err)
				}
				before[path] = info
			}

			mode, choose := cluster.RoutingGatewayAPI, withGateway
			if tc.mode == cluster.RoutingIngress {
				mode, choose = tc.mode, withIngress
			}
			m, fake := bothModel(t, config.Default(), cluster.HostFacts{})
			useProxy(t, proxyOf(map[string]string{"HTTPS_PROXY": "http://user:" + canary.Value + "@127.0.0.1:3128"}))
			canary.AssertPresent(t, canary.Lines("the proxy the seam gives", func() []string { return proxyForward().Environ(nil) }))
			if tc.fail {
				fake.RoutingErr = cluster.NewRoutingError(mustParse("dev"), mode, tc.why, cause, nil)
			}

			var cur Model
			var recorded []string
			var surfaces canary.Surfaces
			surfaces.Add(
				logs, canary.Environ("DevDesk process environment"),
				canary.Text("body", func() string { return stripped(cur.Render()) }),
				canary.Text("footer at 80", func() string { return stripped(cur.RenderFooter(80)) }),
				canary.Text("footer at 200", func() string { return stripped(cur.RenderFooter(200)) }),
				canary.Lines("header", func() []string {
					var out []string
					for _, i := range cur.GetHeaderInfo("work") {
						out = append(out, i.Key, i.Value)
					}
					return out
				}),
				canary.Lines("help", func() []string { return helpText(cur.GetHelpContent()) }),
				canary.Lines("messages, run and requests", func() []string {
					out := recorded
					for _, r := range fake.Requests() {
						out = append(out, fmt.Sprintf("%+v", r))
					}
					return out
				}),
			)
			check := func(m Model) {
				t.Helper()
				cur = m
				surfaces.AssertAbsent(t)
			}

			m = openedChecked(t, m)
			check(m)
			m = choose(t, m)
			check(m)
			m, start, res := createdNow(t, m)
			recorded = append(recorded, fmt.Sprintf("%+v", start.Run))
			check(m)
			if (res.Err != nil) != tc.fail {
				t.Fatalf("Err = %v", res.Err)
			}
			useRelistAfter(t, 0)
			res.Context = m.jobsContext
			recorded = append(recorded, fmt.Sprintf("%+v %+v", res, res.Transition()))
			m, _ = step(t, m, res)
			check(m)
			if tc.fail && !strings.Contains(m.footer.Text(), mode.Label()) {
				t.Errorf("footer = %q, the failing road was not walked", m.footer.Text())
			}

			for _, path := range files {
				after, err := os.Lstat(path)
				if err != nil {
					t.Fatal(err)
				}
				was := before[path]
				if !os.SameFile(was, after) || was.Mode() != after.Mode() || !was.ModTime().Equal(after.ModTime()) {
					t.Errorf("%s changed", filepath.Base(path))
				}
				if after.Mode().IsRegular() {
					got, err := os.ReadFile(path)
					if err != nil || string(got) != secret {
						t.Errorf("%s holds %q (%v)", filepath.Base(path), got, err)
					}
				}
			}
			entries, err := os.ReadDir(kube)
			if err != nil || len(entries) != len(files) {
				t.Errorf("~/.kube holds %d entries (%v), want %d", len(entries), err, len(files))
			}
		})
	}
}
