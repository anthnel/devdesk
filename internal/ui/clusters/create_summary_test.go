package clusters

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// DEVDESK-1094: "What will be created" is grouped under titles, its labels are short and dim, an image is cut
// before its digest, and nothing is hidden, whatever the profile and the routing.

const (
	longDigest = "sha256:abcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcd"
	kindRef    = "kindest/node:v1.37.0@" + longDigest
)

// summaryProfile is a profile of the matrix; nil profile is the default one.
type summaryProfile struct {
	name     string
	profile  func() *config.ClusterProfile
	routable bool // Gateway API and Ingress are offered for it
}

func summaryProfiles() []summaryProfile {
	ports := []config.ProfilePort{{HostPort: 9000, NodePort: 30000, ListenAddress: "0.0.0.0"}, {HostPort: 9001, NodePort: 30001, Protocol: "udp"}}
	mounts := []config.ProfileMount{{HostPath: "/home/u/a long directory name/another long directory name/src", NodePath: "/src", ReadOnly: true}, {HostPath: "/data", NodePath: "/data"}}
	return []summaryProfile{
		{"default", func() *config.ClusterProfile { return nil }, true},
		{"ports, mounts and two images", func() *config.ClusterProfile {
			p := profileNamed("mix", "control-plane", "worker", "worker", "worker", "worker")
			for i := range p.Nodes {
				p.Nodes[i].Image = kindRef
			}
			p.Nodes[1].Image = otherRef
			p.Ports, p.Mounts = ports, mounts
			return &p
		}, true},
		{"registries", func() *config.ClusterProfile {
			p := registryProfile("mirror", corp(corpDir), hub(hubDir))
			return &p
		}, true},
		{"several control planes", func() *config.ClusterProfile {
			p := profileNamed("ha", "control-plane", "control-plane", "control-plane")
			p.Ports = ports
			return &p
		}, false},
	}
}

// eachSummary runs check on the form of every profile with every routing it offers, at that width.
func eachSummary(t *testing.T, width int, check func(t *testing.T, m Model, p cluster.Profile, spec cluster.RoutingSpec)) {
	t.Helper()
	for _, sp := range summaryProfiles() {
		for _, mode := range []cluster.RoutingMode{cluster.RoutingNone, cluster.RoutingGatewayAPI, cluster.RoutingIngress} {
			if mode != cluster.RoutingNone && !sp.routable {
				continue
			}
			t.Run(sp.name+"/"+mode.Label(), func(t *testing.T) {
				skipOnWindows(t)
				useRegistryDirs(t, nil)
				cfg, custom := config.Default(), sp.profile()
				if custom != nil {
					cfg = configWith(*custom)
				}
				m, fake := bothForm(t, cfg)
				if custom != nil {
					m, _ = press(t, focusOn(t, m, "Profile"), "right")
				}
				switch mode {
				case cluster.RoutingGatewayAPI:
					m = withGateway(t, m)
				case cluster.RoutingIngress:
					m = withIngress(t, m)
				}
				m = resized(t, m, width, 200)
				spec, _ := fake.Caps.RoutingSpecFor(mode)
				check(t, m, m.form.effective(), spec)
			})
		}
	}
}

// rawSummary is the rendered lines of the block, escape sequences kept.
func rawSummary(t *testing.T, m Model) []string {
	t.Helper()
	lines := strings.Split(m.Render(), "\n")
	start := slices.IndexFunc(lines, func(l string) bool { return strings.TrimSpace(stripped(l)) == "What will be created" })
	if start < 0 {
		t.Fatalf("no \"What will be created\" line:\n%s", bodyText(m))
	}
	lines = lines[start+1:]
	if end := slices.IndexFunc(lines, func(l string) bool { return strings.TrimSpace(stripped(l)) == "" }); end >= 0 {
		lines = lines[:end]
	}
	return lines
}

func TestTheSummaryIsGroupedInThatOrder(t *testing.T) {
	want := []string{groupCluster, groupImages, groupPorts, groupFiles, "Cluster tool", "Time"}
	eachSummary(t, 120, func(t *testing.T, m Model, p cluster.Profile, spec cluster.RoutingSpec) {
		summary := parseSummary(t, m)
		got := slices.DeleteFunc(slices.Clone(summary.Order), func(s string) bool { return s == "Stop, start" })
		if !slices.Equal(got, want) {
			t.Errorf("order = %q, want %q:\n%s", summary.Order, want, bodyText(m))
		}
		groups := map[string]string{
			"Nodes": groupCluster, "Kubernetes": groupCluster, "Gateway API": groupCluster, "Ingress": groupCluster, "Stop, start": groupCluster,
			"API server": groupPorts, "HTTP": groupPorts, "HTTPS": groupPorts, "From profile": groupPorts,
			"Kubeconfig": groupFiles, "Mounts": groupFiles, "Registries": groupFiles,
			"Cluster tool": "", "Time": "",
		}
		for _, e := range summary.Entries {
			if group, known := groups[e.Label]; !known || e.Group != group {
				t.Errorf("entry %q is in the group %q (known label: %v, want %q)", e.Label, e.Group, known, group)
			}
		}
	})
}

func TestTheSummaryLabelsAreShortAndDimAndTheValuesAreNot(t *testing.T) {
	dim, text := theme.Hex(theme.ColorDim), theme.Hex(theme.ColorText)
	if dim == text {
		t.Fatalf("setup: the two inks are both %q", dim)
	}
	eachSummary(t, 120, func(t *testing.T, m Model, p cluster.Profile, spec cluster.RoutingSpec) {
		entries := summaryOf(t, m)
		for _, e := range entries {
			if w := ansi.StringWidth(e.Label); w > 13 {
				t.Errorf("label %q is %d cells wide, want at most 13", e.Label, w)
			}
			if e.Col != entries[0].Col {
				t.Errorf("%s: the value starts at cell %d, want %d", e.Label, e.Col, entries[0].Col)
			}
		}
		seen := 0
		for _, line := range rawSummary(t, m) {
			plain := stripped(line)
			before, _, ok := strings.Cut(plain, " "+theme.IconChevronRight+" ")
			if !ok {
				continue
			}
			seen++
			cells := testutil.Cells(line)[0]
			chevron := ansi.StringWidth(before) + 1
			value := chevron + ansi.StringWidth(theme.IconChevronRight) + 1
			for c := range value {
				if cells[c].Glyph != " " && cells[c].Glyph != "" && cells[c].FG != dim {
					t.Errorf("label or chevron not dim at cell %d: %q", c, plain)
					break
				}
			}
			if cells[value].FG != text {
				t.Errorf("the value is drawn %q, want the text colour %q: %q", cells[value].FG, text, plain)
			}
		}
		if seen != len(entries) {
			t.Errorf("%d labelled lines, %d entries", seen, len(entries))
		}
	})
}

var boldSGR = regexp.MustCompile(`^\x1b\[1;`)

func TestTheGroupTitlesAreBold(t *testing.T) {
	m := tall(t, config.Default(), 120)
	raw := rawSummary(t, m)
	for _, title := range summaryTitles {
		i := slices.IndexFunc(raw, func(l string) bool { return strings.TrimRight(stripped(l), " ") == "  "+title })
		if i < 0 {
			t.Errorf("no title line %q:\n%s", title, bodyText(m))
			continue
		}
		sgr := lastSGR(raw[i][:strings.Index(raw[i], title)])
		if !boldSGR.MatchString(sgr) || !strings.Contains(sgr, foregroundOf(theme.DetailLabelStyle)) {
			t.Errorf("title %q is drawn after %q, want theme.DetailLabelStyle", title, sgr)
		}
	}
}

// Nothing is hidden, and the text alone says it: read without any escape sequence nor space.
func TestTheSummaryHidesNothing(t *testing.T) {
	for _, width := range []int{80, 120} {
		eachSummary(t, width, func(t *testing.T, m Model, p cluster.Profile, spec cluster.RoutingSpec) {
			all := nodeCount.ReplaceAllString(unspacedText(bodyText(m)), "")
			want := []string{"Nodes", "APIserver", "127.0.0.1,onafreeport", "~/.kube/devdesk-" + nameValue(t, m) + ".yaml",
				unspacedText(toolLineExpected), "Time"}
			for _, n := range p.Nodes {
				if n.Image != "" {
					want = append(want, n.Image)
				}
			}
			if len(p.Ports) == 0 {
				want = append(want, "Fromprofile"+theme.IconChevronRight+"none")
			}
			for _, port := range p.Ports {
				want = append(want, unspacedText(describePortsWanted(port)))
			}
			if len(p.Mounts) == 0 {
				want = append(want, "Mounts"+theme.IconChevronRight+"none")
			}
			for _, mount := range p.Mounts {
				want = append(want, unspacedText(mount.HostPath+" → "+mount.NodePath))
			}
			for _, r := range p.Registries {
				want = append(want, unspacedText(r.Host+" → "+theme.FoldHome(r.ConfigDir)))
			}
			if len(p.Registries) > 0 {
				want = append(want, "(read-only,everynode)")
			}
			if len(spec.Images) > 0 {
				want = append(want, unspacedText(spec.API+","+spec.Controller), "127.0.0.1:8081",
					"127.0.0.1:8443(needsacertificateyouconfigure)")
				want = append(want, spec.Images...)
				if slices.ContainsFunc(p.Registries, func(r cluster.Registry) bool { return r.Host == routingImageHost }) {
					want = append(want, "(throughregistrydocker.iooftheprofile)")
				}
			}
			for _, w := range m.form.currentWarnings() {
				want = append(want, unspacedText(w.Text))
			}
			for _, s := range want {
				if !strings.Contains(all, s) {
					t.Errorf("width %d: %q is not on screen:\n%s", width, s, bodyText(m))
				}
			}
		})
	}
}

// describePortsWanted is one published port as the summary writes it.
func describePortsWanted(p cluster.PortMapping) string {
	return describePorts([]cluster.PortMapping{p})
}

func TestTheSummaryFitsIn80Columns(t *testing.T) {
	eachSummary(t, 80, func(t *testing.T, m Model, p cluster.Profile, spec cluster.RoutingSpec) {
		for _, l := range bodyOf(m) {
			if w := lineWidth(l); w > 78 {
				t.Errorf("a line is %d cells wide: %q", w, l)
			}
		}
	})
}

// At 80 columns the reference of the tested node image is cut before its digest, on two lines.
func TestAPinnedImageIsCutBeforeItsDigestAt80Columns(t *testing.T) {
	p := profileNamed("big", "control-plane", "worker", "worker", "worker")
	for i := range p.Nodes {
		p.Nodes[i].Image = kindRef
	}
	m := tall(t, configWith(p), 80)
	m, _ = press(t, m, "right")

	want := []string{"kindest/node:v1.37.0  (4 nodes)", "@" + longDigest}
	if got := parseSummary(t, m).Images; !slices.Equal(got, want) {
		t.Errorf("Images = %q, want %q", got, want)
	}
}

// The address of the API server is the profile's when it gives one.
func TestTheSummarySaysTheAPIAddressOfTheProfile(t *testing.T) {
	p := profileNamed("six", "control-plane")
	p.APIAddress = "::1"
	m := tall(t, configWith(p), 120)
	m, _ = press(t, m, "right")

	if got := entryNamed(t, summaryOf(t, m), "API server").Value; got != "::1, on a free port" {
		t.Errorf("API server = %q, want the address of the profile", got)
	}
}
