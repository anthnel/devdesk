package clusters

import (
	"context"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ports"
	"github.com/anthnel/devdesk/internal/testutil/canary"
)

// OC-61b2 (DEVDESK-878) and rule S9: the Warn of a held port says WHICH port and, for a cluster, which cluster,
// and nothing else. The table of sockets and the list of nodes carry more (the address of the holder, the
// container names and ids of the nodes, whatever an error of the read says about a path under /proc), and none
// of it reaches a surface: not the body, not the footer at two widths, not the status, the header, the help, the
// shortcuts, nor the log. The canary stands in the node names and ids, and in the path of the error of the read;
// canary.AssertPresent first proves the test can see it.

func TestAHeldPortNamesNothingButThePortAndTheCluster(t *testing.T) {
	const otherAddress = "198.51.100.23" // a socket the profile's port does not even overlap: never shown either

	for _, tc := range []struct {
		name  string
		table func(context.Context) ([]ports.Listener, error)
		// the sentences that must be on screen, so the walk is known to reach the warnings
		want []string
	}{
		{
			"a table that answers",
			func(context.Context) ([]ports.Listener, error) {
				return []ports.Listener{listener("tcp", "0.0.0.0", 18082), listener("tcp", otherAddress, 18083)}, nil
			},
			[]string{cluster.PortUsedByClusterWarning(18081, "dev"), cluster.PortInUseWarning(18082)},
		},
		{
			"a table that fails with a path in its error",
			func(context.Context) ([]ports.Listener, error) {
				return nil, fmt.Errorf("reading the socket table: %w",
					&os.PathError{Op: "open", Path: "/proc/4242/fd/" + canary.Value, Err: syscall.EACCES})
			},
			[]string{cluster.PortUsedByClusterWarning(18081, "dev")},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, files := canary.Home(t)
			_ = home
			logs := canary.CaptureLog(t, "DevDesk log")
			useListeners(t, tc.table)
			usePortsLocal(t, true)

			dev := clusterOf("dev", 1, 0)
			dev.Nodes[0].Name = "dev-control-plane-" + canary.Value
			dev.Nodes[0].ContainerID = canary.Value + "00000000"
			dev.Nodes[0].HostPorts = []cluster.HostPort{{Address: addr("127.0.0.1"), Port: 18081, Protocol: "tcp"}}
			rows := []ClusterRow{rowOf(dev, cluster.OriginDevDesk)}

			cfg := configWith(portsProfile("ci", publishedOn(18081, "", ""), publishedOn(18082, "0.0.0.0", ""), published(18083)))
			m := portsOpened(t, cfg, 120, 100, rows...)
			m = pressEach(t, m, "right")
			for _, want := range tc.want {
				if !strings.Contains(flat(m), want) {
					t.Fatalf("the warning is not on screen, so the test would prove nothing there: %q\n%s", want, bodyText(m))
				}
			}
			if strings.Contains(flat(m), otherAddress) || strings.Contains(flat(m), "198.51.100") {
				t.Errorf("the address of a socket is on screen:\n%s", bodyText(m))
			}

			canary.AssertPresent(t, canary.Lines("what the model was given", func() []string {
				return []string{rows[0].Cluster.Nodes[0].Name, rows[0].Cluster.Nodes[0].ContainerID}
			}))
			canary.AssertPresent(t, canary.Text("the error the reader may return", func() string {
				_, err := tc.table(context.Background())
				if err == nil {
					return canary.Value
				}
				return err.Error()
			}))

			cur := m
			var surfaces canary.Surfaces
			surfaces.Add(
				logs, files, canary.Environ("DevDesk process environment"),
				canary.Text("body", func() string { return stripped(cur.Render()) }),
				canary.Text("raw body", func() string { return cur.Render() }),
				canary.Text("footer at 80", func() string { return stripped(cur.RenderFooter(80)) }),
				canary.Text("footer at 200", func() string { return stripped(cur.RenderFooter(200)) }),
				canary.Lines("footer status", func() []string { return []string{cur.footerStatus().Text, cur.status().Text, cur.footer.Text()} }),
				canary.Lines("header", func() []string {
					var out []string
					for _, i := range cur.GetHeaderInfo("work") {
						out = append(out, i.Key, i.Value)
					}
					return out
				}),
				canary.Lines("shortcuts", func() []string {
					var out []string
					for _, s := range cur.GetShortcuts() {
						out = append(out, s.Key, s.Description)
					}
					return out
				}),
				canary.Lines("help", func() []string { return helpText(cur.GetHelpContent()) }),
			)
			surfaces.AssertAbsent(t)
			for _, key := range []string{"down", "down", "up", "left", "right"} {
				cur, _ = press(t, cur, key)
				surfaces.AssertAbsent(t)
			}

			// The log may say the table failed, and says it in fixed words and the errno: never the path.
			parts, err := logs.Read()
			if err != nil {
				t.Fatalf("the log surface cannot be read: %v", err)
			}
			var logged strings.Builder
			for _, p := range parts {
				logged.WriteString(p.Text)
			}
			if strings.Contains(tc.name, "fails") {
				if !strings.Contains(logged.String(), "socket table") {
					t.Errorf("the failure of the table left no line in the log: %q", logged.String())
				}
				for _, leak := range []string{"/proc", "4242", "fd/"} {
					if strings.Contains(logged.String(), leak) {
						t.Errorf("the log holds %q of the path of the error: %q", leak, logged.String())
					}
				}
			}
		})
	}
}

// What a cluster calls itself is its own text: control and bidirectional characters are dropped from the
// sentence before it reaches a line of the form.
func TestTheNameOfAnotherClusterIsDrawnPrintableInTheForm(t *testing.T) {
	useTable(t)
	c := clusterOf("x", 1, 0)
	c.Name = "\x1b[31mdev\u202e"
	c.Nodes[0].HostPorts = []cluster.HostPort{{Address: addr("127.0.0.1"), Port: 18081, Protocol: "tcp"}}
	m := portsOpened(t, configWith(portsProfile("ci", published(18081))), 120, 80, rowOf(c, cluster.OriginOther))
	m = pressEach(t, m, "right")

	if want := "Port 18081 is already used by cluster '[31mdev'"; !strings.Contains(flat(m), want) {
		t.Errorf("the warning is not %q:\n%s", want, bodyText(m))
	}
	for _, surface := range []string{m.Render(), m.RenderFooter(120)} {
		if strings.Contains(surface, "\u202e") || strings.Contains(surface, "\x1b[31mdev") {
			t.Errorf("a control or bidirectional character of the name reached the screen: %q", surface)
		}
	}
}
