package clusters

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/netproxy"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// OC-63a2 (DEVDESK-880), step 13 of the amended plan: the checks of the profiles (G11, G12) run in ONE Cmd
// when the form opens, for every profile offered at once, because docker.HostPathSensitivity reads the file
// system (Rule 110). The answer is numbered: one that is not the current opening's is dropped.

const sensitiveReason = "Mounts the machine's configuration"

// pinnedProfile is a profile of the user whose one node has the pinned image of the backend: it warns of nothing.
func pinnedProfile(name string) config.ClusterProfile {
	p := profileNamed(name, "control-plane")
	p.Nodes[0].Image = pinnedRef
	return p
}

// mountProfile is a profile of the user with a mount of a host path.
func mountProfile(name, hostPath string) config.ClusterProfile {
	p := pinnedProfile(name)
	p.Mounts = []config.ProfileMount{{HostPath: hostPath, NodePath: "/host"}}
	return p
}

func skipOnWindows(t *testing.T) {
	t.Helper()
	skip.OnWindows(t, "the mounts of the test are POSIX paths")
}

func TestTheChecksRunInACmd(t *testing.T) {
	skipOnWindows(t)
	m, _ := ready(t, configWith(mountProfile("src", "/etc"), pinnedProfile("plain")))
	calls := useSensitivity(t, func(p string) (string, bool) {
		if p == "/etc" {
			return sensitiveReason, true
		}
		return "", false
	})

	m, cmd := formOpened(t, m)
	if *calls != 0 {
		t.Fatalf("%d mount reads in Update, want 0 (Rule 110: HostPathSensitivity reads links and sockets)", *calls)
	}
	msg := checksOf(t, cmd)
	if *calls != 1 {
		t.Errorf("%d mount reads after the Cmd, want exactly 1: one mount, read once for all the profiles", *calls)
	}
	if len(msg.Warnings) != 3 {
		t.Fatalf("Warnings has %d entries, want one per choice (default, src, plain)", len(msg.Warnings))
	}
	if len(msg.Warnings[0][0]) != 0 || len(msg.Warnings[2][0]) != 0 {
		t.Errorf("Warnings = %+v: the default profile and the plain one warn of nothing", msg.Warnings)
	}
	if len(msg.Warnings[1][0]) != 1 || msg.Warnings[1][0][0].Text != sensitiveReason {
		t.Errorf("Warnings[1] = %+v, want the reason of the sensitive mount", msg.Warnings[1][0])
	}
	m = feed(t, m, msg)
	m, _ = press(t, m, "right") // src
	if !strings.Contains(flat(m), sensitiveReason) {
		t.Errorf("the warning of the mount is not on screen for the profile that has it:\n%s", bodyText(m))
	}
	m, _ = press(t, m, "right") // plain
	if strings.Contains(flat(m), sensitiveReason) {
		t.Error("the warning of src stays on screen for the next profile")
	}
}

func TestAStaleChecksAnswerIsDropped(t *testing.T) {
	m, _ := ready(t, config.Default())
	stale := ProfileChecksMsg{Warnings: [][][]cluster.Warning{{{{Text: "A stale warning that must never be shown"}}}}}

	m, cmd := formOpened(t, m)
	first := checksOf(t, cmd)
	stale.Seq = first.Seq + 1000
	m = feed(t, m, stale)
	if !strings.Contains(buttonLine(m), "Checking the profile...") {
		t.Errorf("an answer of another number ended the checks: button = %q", buttonLine(m))
	}
	if strings.Contains(flat(m), "stale warning") {
		t.Error("the warning of a stale answer is on screen")
	}

	// An answer of an earlier opening: the form was closed and opened again.
	m, _ = press(t, m, "esc")
	m, cmd = formOpened(t, m)
	second := checksOf(t, cmd)
	if second.Seq == first.Seq {
		t.Fatalf("two openings of the form share the number %d: an answer of the first would be taken for the second", first.Seq)
	}
	late := first
	late = withWarnings(late, []cluster.Warning{{Text: "A stale warning that must never be shown"}})
	m = feed(t, m, late)
	if strings.Contains(flat(m), "stale warning") || !strings.Contains(buttonLine(m), "Checking the profile...") {
		t.Errorf("the answer of the first opening was taken by the second:\n%s", bodyText(m))
	}

	m = feed(t, m, second)
	if got := buttonLine(m); !strings.Contains(got, "Create") || strings.Contains(got, "Checking") {
		t.Errorf("button = %q after the right answer, want Create", got)
	}
}

func TestAChecksAnswerAfterTheFormClosedIsDropped(t *testing.T) {
	m, _ := ready(t, config.Default())
	m, cmd := formOpened(t, m)
	msg := checksOf(t, cmd)
	m, _ = press(t, m, "esc")

	m = feed(t, m, msg) // must not panic, must not open or change anything

	if m.form != nil {
		t.Error("an answer of the checks re-opened the form")
	}
}

// G11: the proxy fact is said, never the proxy.
func TestProxyCredentialsAreAnnouncedAndNeverShown(t *testing.T) {
	const secret = "s3cr3t-canary"
	t.Run("with credentials", func(t *testing.T) {
		m, _ := ready(t, config.Default())
		useProxy(t, proxyWithCredentials(secret))
		m, cmd := formOpened(t, m)
		msg := checksOf(t, cmd)
		if len(msg.Warnings) == 0 || len(msg.Warnings[0][0]) != 1 || msg.Warnings[0][0][0].Text != cluster.WarnProxyCredentials {
			t.Fatalf("Warnings[0] = %+v, want the proxy-credentials warning for the default profile", msg.Warnings)
		}
		m = feed(t, m, msg)
		if !strings.Contains(flat(m), cluster.WarnProxyCredentials) {
			t.Errorf("the warning is not on screen:\n%s", bodyText(m))
		}
		for _, surface := range []string{m.Render(), m.RenderFooter(120), bodyText(m)} {
			if strings.Contains(surface, secret) || strings.Contains(surface, "proxy.invalid") {
				t.Fatalf("the value of the proxy is on screen: %q", surface)
			}
		}
	})
	t.Run("a proxy with no credentials", func(t *testing.T) {
		m, _ := ready(t, config.Default())
		useProxy(t, netproxy.ForwardFromLookup(func(name string) (string, bool) {
			return "http://proxy.invalid:3128", name == "HTTPS_PROXY"
		}))
		_, cmd := formOpened(t, m)
		if msg := checksOf(t, cmd); len(msg.Warnings[0][0]) != 0 {
			t.Errorf("Warnings[0] = %+v: a remote proxy with no credentials warns of nothing here (a proxy on the loopback has its own Warn, create_loopback_proxy_test.go)", msg.Warnings[0][0])
		}
	})
}

// A profile the user wrote is checked with what the backend declares: an image that is not pinned warns.
func TestTheChecksUseWhatTheBackendDeclares(t *testing.T) {
	p := profileNamed("loose", "control-plane")
	p.Nodes[0].Image = "n:latest"
	m, _ := ready(t, configWith(p))
	_, cmd := formOpened(t, m)
	msg := checksOf(t, cmd)
	if len(msg.Warnings) != 2 || len(msg.Warnings[0][0]) != 0 {
		t.Fatalf("Warnings = %+v, want none for the default profile (its image is pinned) and some for loose", msg.Warnings)
	}
	var found bool
	for _, w := range msg.Warnings[1][0] {
		if strings.Contains(w.Text, "not pinned by a digest") {
			found = true
		}
	}
	if !found {
		t.Errorf("Warnings[1] = %+v, want the warning of an image that is not pinned", msg.Warnings[1][0])
	}
}
