package clusters

import (
	"net/netip"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-63a2 (DEVDESK-880), step 13 of the amended plan, section E (exact texts and layout): what the form
// says about the profile before the user can press Create. Every test that reads the whole body gives the
// form a tall window, so nothing is hidden; the scrolling is in create_form_window_test.go.

const (
	timeLine         = "usually 1 to 2 min; waits up to 5 min for it to be ready"
	chosenByTheTool  = "chosen by the cluster tool"
	otherDigest      = "sha256:fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
	otherRef         = "n:2@" + otherDigest
	toolLineExpected = toolPath + " " + toolVersion
)

// tall opens the form of the default profile on a window that shows all of it.
func tall(t *testing.T, cfg *config.Config, width int, rows ...ClusterRow) Model {
	t.Helper()
	m, _ := ready(t, cfg, rows...)
	m = feed(t, m, testutil.Resize(width, 100))
	return openedChecked(t, m)
}

func TestTheSummaryDescribesTheDefaultProfile(t *testing.T) {
	m := tall(t, config.Default(), 120)
	entries := summaryOf(t, m)

	for _, want := range []struct{ label, value string }{
		{"Nodes", "1 control-plane"},
		{"Node image", pinnedRef},
		{"API server", "127.0.0.1, on a free port"},
		{"Ports and mounts", "none"},
		{"Kubeconfig", "~/.kube/devdesk-dev.yaml"},
		{"Cluster tool", toolLineExpected},
		{"Time", timeLine},
	} {
		got := entryNamed(t, entries, want.label)
		if v := got.full(""); strings.ReplaceAll(v, " ", "") != strings.ReplaceAll(want.value, " ", "") {
			t.Errorf("%s = %q, want %q", want.label, v, want.value)
		}
	}
	if len(entries) != 8 {
		t.Errorf("%d entries, want 8 (one line for ports and mounts when both are empty)", len(entries))
	}
	if hasEntry(entries, "Ports") || hasEntry(entries, "Mounts") {
		t.Error("Ports or Mounts has its own line while both are empty")
	}
	// The order of the entries is the order of E.
	var labels []string
	for _, e := range entries {
		labels = append(labels, e.Label)
	}
	if got, want := strings.Join(labels, ","), "Nodes,Kubernetes,Node image,API server,Ports and mounts,Kubeconfig,Cluster tool,Time"; got != want {
		t.Errorf("entries = %s, want %s", got, want)
	}
	wantLine(t, m, "  What will be created")
}

func TestTheSummaryDescribesAProfileWithPortsMountsAndTwoImages(t *testing.T) {
	skipOnWindows(t)
	p := profileNamed("mix", "control-plane", "control-plane", "worker")
	p.Nodes[0].Image, p.Nodes[1].Image, p.Nodes[2].Image = pinnedRef, otherRef, pinnedRef
	p.Ports = []config.ProfilePort{{HostPort: 8080, NodePort: 80, ListenAddress: "0.0.0.0"}, {HostPort: 8443, NodePort: 443, Protocol: "udp"}}
	p.Mounts = []config.ProfileMount{{HostPath: "/home/u/src", NodePath: "/src", ReadOnly: true}, {HostPath: "/data", NodePath: "/data"}}
	m := tall(t, configWith(p), 120)
	m, _ = press(t, m, "right")
	if profileValue(t, m) != "mix" {
		t.Fatalf("Profile = %q", profileValue(t, m))
	}
	entries := summaryOf(t, m)

	if got := entryNamed(t, entries, "Nodes").full(" "); got != "2 control-planes, 1 worker" {
		t.Errorf("Nodes = %q", got)
	}
	var images []string
	for _, e := range entries {
		if e.Label == "Node image" {
			images = append(images, e.full(""))
		}
	}
	if len(images) != 2 || images[0] != pinnedRef+" (2 nodes)" || images[1] != otherRef {
		t.Errorf("Node image lines = %q, want one per distinct image, in order, with (2 nodes) on the shared one only", images)
	}
	if got := entryNamed(t, entries, "Ports").full(""); got != "0.0.0.0:8080 → node 80/TCP, 127.0.0.1:8443 → node 443/UDP" {
		t.Errorf("Ports = %q: an empty address is 127.0.0.1 and the protocol is in capitals", got)
	}
	if got := entryNamed(t, entries, "Mounts").full(""); got != "/home/u/src → /src (read-only), /data → /data" {
		t.Errorf("Mounts = %q", got)
	}
	if hasEntry(entries, "Ports and mounts") {
		t.Error("the one-line form is shown while there are ports and mounts")
	}
}

// R3 (1): the one-line form only when both are empty; with one of them the other says none.
func TestPortsAndMountsShareALineOnlyWhenBothAreEmpty(t *testing.T) {
	skipOnWindows(t)
	port := []config.ProfilePort{{HostPort: 8080, NodePort: 80}}
	mount := []config.ProfileMount{{HostPath: "/data", NodePath: "/data"}}
	for _, tc := range []struct {
		name         string
		ports        []config.ProfilePort
		mounts       []config.ProfileMount
		wantPorts    string
		wantMounts   string
		wantCombined bool
	}{
		{"both empty", nil, nil, "", "", true},
		{"a port and no mount", port, nil, "127.0.0.1:8080 → node 80/TCP", "none", false},
		{"a mount and no port", nil, mount, "none", "/data → /data", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := profileNamed("p", "control-plane")
			p.Ports, p.Mounts = tc.ports, tc.mounts
			m := tall(t, configWith(p), 120)
			m, _ = press(t, m, "right")
			entries := summaryOf(t, m)
			if got := hasEntry(entries, "Ports and mounts"); got != tc.wantCombined {
				t.Fatalf("one line for both = %v, want %v", got, tc.wantCombined)
			}
			if !tc.wantCombined {
				if got := entryNamed(t, entries, "Ports").full(""); got != tc.wantPorts {
					t.Errorf("Ports = %q, want %q", got, tc.wantPorts)
				}
				if got := entryNamed(t, entries, "Mounts").full(""); got != tc.wantMounts {
					t.Errorf("Mounts = %q, want %q", got, tc.wantMounts)
				}
			}
			// The labels are aligned on the longest one that is SHOWN.
			longest := 0
			for _, e := range entries {
				longest = max(longest, len(e.Label))
			}
			for _, e := range entries {
				if want := 2 + longest + 1 + ansi.StringWidth(theme.IconChevronRight) + 1; e.Col != want {
					t.Errorf("%s: the value starts at cell %d, want %d (labels padded to the longest shown, %d)", e.Label, e.Col, want, longest)
				}
			}
		})
	}
}

// The tool pins no image for this version: the form says the tool chooses, in the normal colour, with no
// suffix (the warning of OC-60a says it is not pinned, when it is true).
func TestAVersionWithNoImageSaysTheToolChoosesItInTheNormalColour(t *testing.T) {
	prereq := cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, Caps: formCaps(), Detected: true,
		Tool: cluster.Tool{Path: toolPath, Version: untestedVersion}})
	m := readyWith(t, config.Default(), formBackend(), prereq)
	m = feed(t, m, testutil.Resize(120, 100))
	m = openedChecked(t, m)

	got := entryNamed(t, summaryOf(t, m), "Node image")
	if v := got.full(" "); v != chosenByTheTool {
		t.Errorf("Node image = %q, want exactly %q (no suffix)", v, chosenByTheTool)
	}
	var line string
	for _, l := range strings.Split(m.Render(), "\n") {
		if strings.Contains(ansi.Strip(l), chosenByTheTool) {
			line = l
		}
	}
	prefix := line[:strings.Index(line, chosenByTheTool)]
	text, dim := foregroundOf(lipgloss.NewStyle().Foreground(theme.ColorText)), foregroundOf(lipgloss.NewStyle().Foreground(theme.ColorDim))
	if text == "" || dim == "" || text == dim {
		t.Fatalf("setup: the two inks are %q and %q", text, dim)
	}
	if !strings.Contains(lastSGR(prefix), text) {
		t.Errorf("the value is not drawn in ColorText: the last style before it is %q, want it to hold %q", lastSGR(prefix), text)
	}
	if strings.Contains(lastSGR(prefix), dim) {
		t.Error("the value is dimmed: it is information, only the decoration is dim (R7)")
	}
	// The sentence of OC-60a is what says it is not pinned.
	if !strings.Contains(flat(m), "A node has no image: the cluster tool picks its own default, which it does not pin by digest") {
		t.Errorf("the warning that the image is not pinned is missing:\n%s", bodyText(m))
	}
}

var sgrForeground = regexp.MustCompile(`38;2;\d+;\d+;\d+`)

// foregroundOf is the SGR parameters of the true-colour foreground a style writes: how a test tells inks apart.
func foregroundOf(s lipgloss.Style) string {
	out := s.Render("x")
	return sgrForeground.FindString(out)
}

// lastSGR is the last escape sequence of s.
func lastSGR(s string) string {
	i := strings.LastIndex(s, "\x1b[")
	if i < 0 {
		return ""
	}
	return s[i:]
}

func TestTheKubeconfigFollowsTheTypedName(t *testing.T) {
	m := tall(t, config.Default(), 120)
	m = retyped(t, m, "ci-9")
	if got := entryNamed(t, summaryOf(t, m), "Kubeconfig").full(""); got != "~/.kube/devdesk-ci-9.yaml" {
		t.Errorf("Kubeconfig = %q, want the typed name", got)
	}
	// A name that is not valid is not put in a path: the literal placeholder.
	m = retyped(t, m, "Not Valid")
	if got := entryNamed(t, summaryOf(t, m), "Kubeconfig").full(""); got != "~/.kube/devdesk-<name>.yaml" {
		t.Errorf("Kubeconfig = %q, want the placeholder for a name that is refused", got)
	}
}

// The tool line is a path of the machine: drawn printable, home folded.
func TestTheToolPathIsDrawnPrintable(t *testing.T) {
	hostile := "/opt/\x1b[2J\u202eevil/tool"
	prereq := cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, Caps: formCaps(), Detected: true,
		Tool: cluster.Tool{Path: hostile, Version: toolVersion}})
	m := readyWith(t, config.Default(), formBackend(), prereq)
	m = feed(t, m, testutil.Resize(120, 100))
	m = openedChecked(t, m)

	raw := m.Render() + m.RenderFooter(120)
	if strings.Contains(raw, "\x1b[2J") || strings.ContainsRune(raw, '‮') {
		t.Errorf("a control sequence or a bidirectional override of the path reached the screen: %q", raw)
	}
	if got := entryNamed(t, summaryOf(t, m), "Cluster tool").full(""); !strings.Contains(got, "evil/tool") {
		t.Errorf("Cluster tool = %q, want the printable part of the path", got)
	}
}

func TestTheToolPathFoldsTheHomeDirectory(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	prereq := cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, Caps: formCaps(), Detected: true,
		Tool: cluster.Tool{Path: filepath.Join(home, "bin", "tool"), Version: toolVersion}})
	m := readyWith(t, config.Default(), formBackend(), prereq)
	t.Setenv("HOME", home) // after readyWith, which isolates HOME: the form folds it to ~
	t.Setenv("USERPROFILE", home)
	m = feed(t, m, testutil.Resize(120, 100))
	m = openedChecked(t, m)

	want := "~" + string(filepath.Separator) + filepath.Join("bin", "tool") + " " + toolVersion
	if got := entryNamed(t, summaryOf(t, m), "Cluster tool").full(""); got != want {
		t.Errorf("Cluster tool = %q, want %q", got, want)
	}
}

// ── Warnings (R12, R6) ───────────────────────────────────────────────────────

// riskyProfile has an image that is not pinned and is not the default's, a port open to the network and a
// sensitive mount: four warnings with the proxy fact (two for the image).
func riskyProfile() config.ClusterProfile {
	p := profileNamed("risky", "control-plane")
	p.Nodes[0].Image = "ghcr.io/x/node:1"
	// 8081 and not 8080: 8080 is the default network.proxy_port, which has its own warning (OC-61b2).
	p.Ports = []config.ProfilePort{{HostPort: 8081, NodePort: 80, ListenAddress: "0.0.0.0"}}
	p.Mounts = []config.ProfileMount{{HostPath: "/etc", NodePath: "/host-etc"}}
	return p
}

func riskySensitivity(p string) (string, bool) {
	if p == "/etc" {
		return sensitiveReason, true
	}
	return "", false
}

func TestTheWarningsAreShownBeforeCreate(t *testing.T) {
	skipOnWindows(t)
	m, _ := ready(t, configWith(riskyProfile()))
	m = feed(t, m, testutil.Resize(120, 100))
	useSensitivity(t, riskySensitivity)
	useProxy(t, proxyWithCredentials("canary"))
	m = openedChecked(t, m)
	m, _ = press(t, m, "right") // risky

	want := (cluster.Profile{
		Nodes:      []cluster.NodeSpec{{Role: cluster.RoleControlPlane, Image: "ghcr.io/x/node:1"}},
		Ports:      []cluster.PortMapping{{HostPort: 8081, NodePort: 80, ListenAddress: mustAddr("0.0.0.0")}},
		Mounts:     []cluster.Mount{{HostPath: "/etc", NodePath: "/host-etc"}},
		APIAddress: cluster.DefaultAPIAddress,
	}).Warnings(cluster.Checks{DefaultImage: "n", DefaultImagePinned: false, SensitiveMount: riskySensitivity, ProxyCredentials: true})
	if len(want) < 4 {
		t.Fatalf("setup: %d warnings, want at least 4 (image, registry, port, mount, proxy)", len(want))
	}
	// The proxy warning goes first, the others keep the order of Profile.Warnings.
	order := []string{cluster.WarnProxyCredentials}
	for _, w := range want {
		if w.Text != cluster.WarnProxyCredentials {
			order = append(order, w.Text)
		}
	}

	text := flat(m)
	wantLine(t, m, theme.IconWarning+" Warnings ("+strconv.Itoa(len(want))+")")
	last := -1
	for i, w := range order {
		at := strings.Index(text, w)
		if at < 0 {
			t.Fatalf("warning %d is not on screen: %q\n%s", i, w, bodyText(m))
		}
		if at < last {
			t.Errorf("warning %d (%q) comes before the one that precedes it: the proxy credentials are shown first, then the order of the profile", i, w)
		}
		last = at
	}
	if !strings.Contains(buttonLine(m), "Create anyway") {
		t.Errorf("button = %q, want Create anyway: there are warnings to accept", buttonLine(m))
	}
	// Each warning has a bullet, and the continuation of a long one is aligned under its text.
	for _, w := range order {
		first := strings.Fields(w)[0]
		if l := wantLine(t, m, theme.IconCircle+" "+first); !strings.HasPrefix(l, "  "+theme.IconCircle+" ") {
			t.Errorf("a warning line starts %q, want two spaces, the bullet and a space", l)
		}
	}
}

func mustAddr(s string) netip.Addr { return netip.MustParseAddr(s) }

func TestNoWarningsShowsNothingAndCreateIsPlain(t *testing.T) {
	m := tall(t, config.Default(), 120)
	wantNoLine(t, m, "No warnings")
	wantNoLine(t, m, theme.IconWarning)
	if l := buttonLine(m); !strings.Contains(l, "Create") || strings.Contains(l, "anyway") {
		t.Errorf("button = %q, want plain Create", l)
	}
	wantNoLine(t, m, "Warnings")
	// The section leaves no hole: one blank line between the summary and the button.
	lines := bodyOf(m)
	if n := len(lines); n < 3 || strings.TrimSpace(lines[n-2]) != "" || strings.TrimSpace(lines[n-3]) == "" {
		t.Errorf("want exactly one blank line above the button:\n%s", bodyText(m))
	}
}

// R12, R6: a long warning wraps under its own text, never under the icon, and loses nothing.
func TestAWarningWrapsUnderItsText(t *testing.T) {
	long := strings.Repeat("A node image of a very long sentence that has to wrap ", 3)
	long = strings.TrimSpace(long)
	m, _ := ready(t, config.Default())
	m = feed(t, m, testutil.Resize(80, 100))
	m, cmd := formOpened(t, m)
	msg := checksOf(t, cmd)
	msg = withWarnings(msg, []cluster.Warning{{Text: long}})
	m = feed(t, m, msg)

	lines := bodyOf(m)
	var block []string
	for i, l := range lines {
		if strings.HasPrefix(l, "  "+theme.IconWarning+" Warnings") {
			for _, w := range lines[i+1:] {
				if strings.TrimSpace(w) == "" {
					break
				}
				block = append(block, w)
			}
		}
	}
	if len(block) < 2 {
		t.Fatalf("the warning did not wrap at 80 columns: %q", block)
	}
	indent := strings.Repeat(" ", 2+ansi.StringWidth(theme.IconCircle)+1)
	var parts []string
	for i, l := range block {
		if w := ansi.StringWidth(l); w > 80 {
			t.Errorf("line %d is %d cells wide, want at most 80: %q", i, w, l)
		}
		switch {
		case i == 0 && !strings.HasPrefix(l, "  "+theme.IconCircle+" "):
			t.Errorf("first line = %q, want two spaces, the bullet and a space", l)
		case i > 0 && !strings.HasPrefix(l, indent):
			t.Errorf("continuation %d = %q, want it indented by %d to sit under the text", i, l, len(indent))
		}
		parts = append(parts, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), theme.IconCircle)))
	}
	if got := strings.Join(parts, " "); got != long {
		t.Errorf("the wrapped warning reads %q, want %q", got, long)
	}
}

// R6: data wraps with a hanging indent and loses nothing: a 130 character image, a path with spaces.
func TestDataValuesWrapWithoutLosingACharacter(t *testing.T) {
	skipOnWindows(t)
	image := "registry.example.com/" + strings.Repeat("team-", 20) + "node:1" // 21 + 100 + 6 = 127
	image += "@sha256:" + strings.Repeat("a", 64)
	hostPath := "/home/some user/my projects/with spaces in the name/and another directory with more spaces/src dir"
	p := profileNamed("wide", "control-plane")
	p.Nodes[0].Image = image
	p.Mounts = []config.ProfileMount{{HostPath: hostPath, NodePath: "/src"}}
	m, _ := ready(t, configWith(p))
	m = feed(t, m, testutil.Resize(80, 100))
	m = openedChecked(t, m)
	m, _ = press(t, m, "right")

	for _, l := range bodyOf(m) {
		if w := ansi.StringWidth(l); w > 80 {
			t.Errorf("a line is %d cells wide at width 80: %q", w, l)
		}
	}
	entries := summaryOf(t, m) // fails on a continuation that does not start under the value
	img := entryNamed(t, entries, "Node image")
	if len(img.Cont) == 0 {
		t.Fatalf("a %d character image fits one line of 80: %q", len(image), img.Value)
	}
	if got := img.full(""); got != image {
		t.Errorf("Node image = %q, want the whole reference %q", got, image)
	}
	mounts := entryNamed(t, entries, "Mounts")
	if got, want := strings.ReplaceAll(mounts.full(""), " ", ""), strings.ReplaceAll(hostPath+" → /src", " ", ""); got != want {
		t.Errorf("Mounts = %q, want the whole path and the node path (spaces aside) %q", got, want)
	}
}

// A name of 49 characters makes a path of more than 60 cells: it wraps, it is never shortened to ~/.k/...
func TestTheKubeconfigIsNeverShortened(t *testing.T) {
	name := strings.Repeat("a", 49)
	m, _ := ready(t, config.Default())
	m = feed(t, m, testutil.Resize(80, 100))
	m = openedChecked(t, m)
	m = retyped(t, m, name)

	got := entryNamed(t, summaryOf(t, m), "Kubeconfig").full("")
	if want := "~/.kube/devdesk-" + name + ".yaml"; got != want {
		t.Errorf("Kubeconfig = %q, want %q", got, want)
	}
	for _, l := range bodyOf(m) {
		if strings.Contains(l, "~/.k/") {
			t.Errorf("a line shortens a path: %q", l)
		}
	}
}

// R5: the content is at most 100 cells wide, each line is painted on the whole width: the width of the frame
// the router gave, less the two cells of its borders (review finding 1: a line of the whole frame is wrapped
// by the viewport).
func TestTheContentIsAtMost100CellsWide(t *testing.T) {
	p := profileNamed("wide", "control-plane")
	p.Nodes[0].Image = "registry.example.com/" + strings.Repeat("team-", 20) + "node:1@sha256:" + strings.Repeat("a", 64)
	m, _ := ready(t, configWith(p))
	m = feed(t, m, testutil.Resize(200, 80))
	m = openedChecked(t, m)
	m, _ = press(t, m, "right")

	for i, l := range strings.Split(m.Render(), "\n") {
		if w := ansi.StringWidth(l); w != 198 {
			t.Errorf("line %d is %d cells wide, want exactly 198 (200 less the two borders): a line is painted on the whole width (Rule 115)", i, w)
		}
	}
	for i, l := range bodyOf(m) {
		if w := ansi.StringWidth(l); w > 100 {
			t.Errorf("line %d holds %d cells of content, want at most 100: %q", i, w, l)
		}
	}
	// At 120x40 the default profile fits whole: there is nothing to scroll.
	m2 := tall(t, config.Default(), 120)
	m2 = feed(t, m2, testutil.Resize(120, 40))
	for _, l := range bodyOf(m2) {
		if strings.Contains(l, theme.IconArrowUp) || strings.Contains(l, theme.IconArrowDown) {
			t.Errorf("a hint is drawn although the default profile fits 120x40: %q", l)
		}
	}
}
