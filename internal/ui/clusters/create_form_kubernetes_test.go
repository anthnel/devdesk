package clusters

import (
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-97 (DEVDESK-1058), step 4: the Kubernetes field of the creation form, a cycle field between Workers
// and Name (Rule 132). This file reads only what the form draws and what the backend receives.

const (
	wantReasonUnknownTool = "Kubernetes versions are offered only when the version of the cluster tool can be read"
	wantReasonUntested    = "Kubernetes versions are offered only for a tested version of the cluster tool"
	wantReasonOneVersion  = "There is only one Kubernetes version for this cluster tool"

	fromProfile = "From profile"
	toolDefault = "Cluster tool default"
)

// kubeVersions and kubeImages are the table of the tested version, newest first.
var kubeVersions = []string{"1.37.0", "1.36.4", "1.35.8", "1.34.11"}

func kubeImage(i int) string {
	return "n:v" + kubeVersions[i] + "@sha256:" + strings.Repeat(string("abcd"[i]), 64)
}

func kubeTable() []cluster.KubernetesImage {
	out := make([]cluster.KubernetesImage, len(kubeVersions))
	for i, v := range kubeVersions {
		out[i] = cluster.KubernetesImage{Version: v, Image: kubeImage(i)}
	}
	return out
}

// kubeCaps is formCaps with the table of Kubernetes versions of the tested version.
func kubeCaps() cluster.Capabilities {
	c := formCaps()
	c.KubernetesImages = map[string][]cluster.KubernetesImage{toolVersion: kubeTable()}
	c.NodeImages = map[string]string{toolVersion: kubeImage(0)}
	return c
}

// imaged is a profile of one control plane whose node names image ("" for none).
func imaged(name, image string) config.ClusterProfile {
	return config.ClusterProfile{Name: name, Nodes: []config.ProfileNode{{Role: "control-plane", Image: image}}}
}

// kubeForm is the form of cfg for a tool of that version and those capabilities, in a tall window, the
// checks back.
func kubeForm(t *testing.T, cfg *config.Config, caps cluster.Capabilities, version string) (Model, func() []cluster.Request) {
	t.Helper()
	fake := formBackend()
	fake.Caps = caps
	fake.ToolResult = cluster.Tool{Path: toolPath, Version: version}
	prereq := cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, Caps: caps, Detected: true, Tool: fake.ToolResult})
	m := readyWith(t, cfg, fake, prereq)
	m = feed(t, m, testutil.Resize(120, 100))
	return openedChecked(t, m), fake.Requests
}

func testedForm(t *testing.T, cfg *config.Config) Model {
	t.Helper()
	m, _ := kubeForm(t, cfg, kubeCaps(), toolVersion)
	return m
}

func kubeLine(t *testing.T, m Model) string {
	t.Helper()
	return wantLine(t, m, "Kubernetes "+theme.IconSelect+" "+theme.IconChevronRight)
}

// kubeValue is the value of the field, without its position.
func kubeValue(t *testing.T, m Model) string {
	t.Helper()
	_, v, _ := strings.Cut(kubeLine(t, m), theme.IconChevronRight+" ")
	if i := strings.Index(v, "  ("); i >= 0 {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}

// atKubernetes moves the focus to the Kubernetes field from wherever it is.
func atKubernetes(t *testing.T, m Model) Model {
	t.Helper()
	m = pressEach(t, m, "up", "up", "up", "up", "up", "up", "up", "up", "down", "down")
	if _, ok := lineHolding(m, field("Kubernetes "+theme.IconSelect, true)); !ok {
		t.Fatalf("two ↓ from Profile do not reach the Kubernetes field:\n%s", bodyText(m))
	}
	return m
}

// onChoice cycles the Profile field n steps to the right.
func onChoice(t *testing.T, m Model, n int) Model {
	t.Helper()
	m = pressEach(t, m, "up", "up", "up", "up", "up", "up", "up", "up")
	for range n {
		m, _ = press(t, m, "right")
	}
	return m
}

func summaryValue(t *testing.T, m Model, label string) string {
	t.Helper()
	return entryNamed(t, summaryOf(t, m), label).full("")
}

// confirmedNodes presses Create and returns the nodes the backend received.
func confirmedNodes(t *testing.T, m Model, requests func() []cluster.Request) cluster.Profile {
	t.Helper()
	_, start := created(t, m)
	if res := createdBy(t, startedBy(t, start)); res.Err != nil {
		t.Fatal(res.Err)
	}
	reqs := requests()
	if len(reqs) != 1 {
		t.Fatalf("%d requests, want 1", len(reqs))
	}
	return reqs[0].Profile
}

func TestTheKubernetesFieldStandsBetweenWorkersAndName(t *testing.T) {
	m := testedForm(t, config.Default())
	lines := bodyOf(m)
	indexOf := func(sub string) int {
		return slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, sub) })
	}
	workers, kube, name := indexOf("Workers "+theme.IconSelect), indexOf("Kubernetes "+theme.IconSelect), indexOf("Name "+theme.IconChevronRight)
	if kube < 0 || workers >= kube || kube >= name {
		t.Fatalf("lines: Workers %d, Kubernetes %d, Name %d, want them in this order:\n%s", workers, kube, name, bodyText(m))
	}
	wantLine(t, m, theme.IconCircleSmall+" Name") // the initial focus does not change (H1)
	if got := kubeValue(t, m); got != "1.37.0" {
		t.Errorf("Kubernetes = %q, want the newest version", got)
	}
	if l := kubeLine(t, m); !strings.HasSuffix(l, "(1 of 4)") {
		t.Errorf("line = %q, want the position (1 of 4)", l)
	}
}

func TestLeftAndRightCycleTheKubernetesVersions(t *testing.T) {
	m := atKubernetes(t, testedForm(t, config.Default()))

	for _, step := range []struct {
		key   string
		index int
	}{{"right", 1}, {"right", 2}, {"right", 3}, {"right", 0}, {"left", 3}, {"left", 2}} {
		var cmd any
		next, c := press(t, m, step.key)
		m = next
		if c != nil {
			cmd = c
		}
		if cmd != nil {
			t.Errorf("%q returned a Cmd, want no I/O", step.key)
		}
		if got := kubeValue(t, m); got != kubeVersions[step.index] {
			t.Fatalf("after %q: Kubernetes = %q, want %q", step.key, got, kubeVersions[step.index])
		}
		if got := summaryValue(t, m, "Kubernetes"); got != kubeVersions[step.index] {
			t.Errorf("after %q: summary Kubernetes = %q, want %q", step.key, got, kubeVersions[step.index])
		}
		if got := summaryValue(t, m, "Node image"); got != kubeImage(step.index) {
			t.Errorf("after %q: Node image = %q, want %q", step.key, got, kubeImage(step.index))
		}
	}
}

func TestTheKubernetesEntryComesBetweenNodesAndNodeImage(t *testing.T) {
	var labels []string
	for _, e := range summaryOf(t, testedForm(t, config.Default())) {
		labels = append(labels, e.Label)
	}
	if got := strings.Join(labels, ","); !strings.HasPrefix(got, "Nodes,Kubernetes,Node image,") {
		t.Errorf("entries = %s, want Nodes, Kubernetes, Node image first", got)
	}
}

func TestCreateConfirmsTheChosenVersionOnEveryNode(t *testing.T) {
	useLane(t)
	useHome(t, t.TempDir(), nil)
	cfg := config.Default()
	m, requests := kubeForm(t, cfg, kubeCaps(), toolVersion)
	m = pressEach(t, atWorkers(t, m), "right", "right")
	m = pressEach(t, atKubernetes(t, m), "left") // 1.34.11
	form := m.form
	before := form.choices[0].profile.Clone()

	got := confirmedNodes(t, m, requests)

	want := []cluster.NodeSpec{
		{Role: cluster.RoleControlPlane, Image: kubeImage(3)},
		{Role: cluster.RoleWorker, Image: kubeImage(3)},
		{Role: cluster.RoleWorker, Image: kubeImage(3)},
	}
	if !slices.Equal(got.Nodes, want) {
		t.Errorf("confirmed nodes = %+v, want %+v", got.Nodes, want)
	}
	if after := form.choices[0].profile.Clone(); !reflect.DeepEqual(after, before) {
		t.Errorf("the profile of the form was modified: %+v, was %+v", after, before)
	}
	if len(cfg.Kubernetes.Profiles) != 0 {
		t.Errorf("the configuration gained profiles: %+v", cfg.Kubernetes.Profiles)
	}
}

func TestTheStartValueConfirmsTheDefaultProfile(t *testing.T) {
	useLane(t)
	useHome(t, t.TempDir(), nil)
	m, requests := kubeForm(t, config.Default(), kubeCaps(), toolVersion)

	got := confirmedNodes(t, m, requests)

	want := cluster.DefaultProfile(kubeCaps(), cluster.Tool{Path: toolPath, Version: toolVersion}).Clone()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("confirmed profile = %+v, want %+v (H6)", got, want)
	}
}

func TestAProfileWithAnImageStartsOnFromProfile(t *testing.T) {
	for _, tc := range []struct{ name, image, summary string }{
		{"an image outside the table", pinnedRef, "from the profile"},
		{"an image of the table", kubeImage(1), "1.36.4, from the profile"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useLane(t)
			useHome(t, t.TempDir(), nil)
			m, requests := kubeForm(t, configWith(imaged("ci", tc.image)), kubeCaps(), toolVersion)
			m = atKubernetes(t, onChoice(t, m, 1))

			if got := kubeValue(t, m); got != fromProfile {
				t.Fatalf("Kubernetes = %q, want %q", got, fromProfile)
			}
			if l := kubeLine(t, m); !strings.HasSuffix(l, "(1 of 5)") {
				t.Errorf("line = %q, want (1 of 5)", l)
			}
			if got := summaryValue(t, m, "Kubernetes"); got != tc.summary {
				t.Errorf("summary Kubernetes = %q, want %q", got, tc.summary)
			}
			if got := summaryValue(t, m, "Node image"); got != tc.image {
				t.Errorf("Node image = %q, want the profile's %q", got, tc.image)
			}

			m, _ = press(t, m, "right") // overrides
			if got := kubeValue(t, m); got != "1.37.0" {
				t.Fatalf("after right: %q, want 1.37.0", got)
			}
			got := confirmedNodes(t, m, requests)
			for _, n := range got.Nodes {
				if n.Image != kubeImage(0) {
					t.Errorf("node image = %q, want the chosen %q", n.Image, kubeImage(0))
				}
			}
		})
	}
}

// H3: a user profile with no image on a tested tool starts on the newest version.
func TestAProfileWithNoImageStartsOnTheNewestVersion(t *testing.T) {
	m := atKubernetes(t, onChoice(t, testedForm(t, configWith(imaged("ci", ""))), 1))

	if got := kubeValue(t, m); got != "1.37.0" {
		t.Errorf("Kubernetes = %q, want 1.37.0", got)
	}
	if l := kubeLine(t, m); !strings.HasSuffix(l, "(1 of 4)") {
		t.Errorf("line = %q: a profile with no image offers no %q", l, fromProfile)
	}
}

// H5: a profile change resets the choice; a change of the workers keeps it.
func TestTheKubernetesChoiceFollowsTheProfile(t *testing.T) {
	m := atKubernetes(t, testedForm(t, configWith(imaged("ci", pinnedRef))))
	m, _ = press(t, m, "right") // default: 1.36.4

	m = pressEach(t, atWorkers(t, m), "right")
	if got := kubeValue(t, m); got != "1.36.4" {
		t.Errorf("after a change of the workers: %q, want 1.36.4 kept", got)
	}
	m = onChoice(t, m, 1)
	if got := kubeValue(t, m); got != fromProfile {
		t.Errorf("on \"ci\": %q, want its start value %q", got, fromProfile)
	}
	m = onChoice(t, m, 1) // back to the default
	if got := kubeValue(t, m); got != "1.37.0" {
		t.Errorf("back on the default profile: %q, want 1.37.0", got)
	}
}

func TestTheArrowShortcutOnTheKubernetesField(t *testing.T) {
	m := testedForm(t, config.Default())
	keys := testutil.ShortcutKeys(m.GetShortcuts())

	m = atKubernetes(t, m)

	if s := changeShortcut(t, m); s.Description != "Change version" || s.Disabled {
		t.Errorf("shortcut = %+v, want \"Change version\" enabled", s)
	}
	if got := testutil.ShortcutKeys(m.GetShortcuts()); !slices.Equal(got, keys) {
		t.Errorf("the keys changed: %v, want %v (Rule 130)", got, keys)
	}
}

// greyedKubernetes are the states where ←→ cannot change the version.
func greyedKubernetes() []struct {
	name, version, image, value, reason, confirmed string
	table                                          int
} {
	return []struct {
		name, version, image, value, reason, confirmed string
		table                                          int
	}{
		{"untested tool, default profile", untestedVersion, "", toolDefault, wantReasonUntested, "", 4},
		{"untested tool, profile with an image", untestedVersion, pinnedRef, fromProfile, wantReasonUntested, pinnedRef, 4},
		{"unreadable version", "", "", toolDefault, wantReasonUnknownTool, "", 4},
		{"unreadable version, profile with an image", "", pinnedRef, fromProfile, wantReasonUnknownTool, pinnedRef, 4},
		{"a single version", toolVersion, "", "1.37.0", wantReasonOneVersion, kubeImage(0), 1},
	}
}

func greyedForm(t *testing.T, version, image string, table int) (Model, func() []cluster.Request) {
	t.Helper()
	caps := kubeCaps()
	caps.KubernetesImages[toolVersion] = kubeTable()[:table]
	cfg := config.Default()
	if image != "" {
		cfg = configWith(imaged("ci", image))
	}
	m, requests := kubeForm(t, cfg, caps, version)
	if image != "" {
		m = onChoice(t, m, 1)
	}
	return m, requests
}

func TestAGreyedKubernetesFieldSaysWhy(t *testing.T) {
	for _, tc := range greyedKubernetes() {
		t.Run(tc.name, func(t *testing.T) {
			useLane(t)
			useHome(t, t.TempDir(), nil)
			m, requests := greyedForm(t, tc.version, tc.image, tc.table)
			m = atKubernetes(t, m)

			if got := kubeValue(t, m); got != tc.value {
				t.Fatalf("Kubernetes = %q, want %q", got, tc.value)
			}
			if l := kubeLine(t, m); strings.Contains(l, " of ") {
				t.Errorf("line = %q: a greyed field has no position", l)
			}
			dim := foregroundOf(theme.DimStyle)
			for _, l := range strings.Split(m.Render(), "\n") {
				if strings.Contains(stripped(l), "Kubernetes "+theme.IconSelect) && !strings.Contains(l, dim) {
					t.Errorf("the greyed value is not drawn dim: %q", l)
				}
			}
			if !strings.Contains(flat(m), tc.reason) {
				t.Errorf("no note says %q:\n%s", tc.reason, bodyText(m))
			}
			if s := changeShortcut(t, m); s.Description != "Change version" || !s.Disabled {
				t.Errorf("shortcut = %+v, want \"Change version\" greyed", s)
			}
			for _, key := range []string{"right", "left"} {
				m, _ = press(t, m, key)
				if got := m.footer.Text(); got != tc.reason {
					t.Errorf("%q: footer = %q, want %q", key, got, tc.reason)
				}
				if m.footer.Level() != components.LevelWarning {
					t.Errorf("%q: level = %v, want Warning", key, m.footer.Level())
				}
				if got := kubeValue(t, m); got != tc.value {
					t.Errorf("%q changed the greyed value to %q", key, got)
				}
			}
			// D14: creation stays possible, with what the profile says.
			for _, n := range confirmedNodes(t, m, requests).Nodes {
				if n.Image != tc.confirmed {
					t.Errorf("confirmed node image = %q, want %q", n.Image, tc.confirmed)
				}
			}
		})
	}
}

// H7: with no image and no table the summary says who chooses.
func TestTheSummaryOfAnUntestedToolSaysWhoChooses(t *testing.T) {
	m, _ := greyedForm(t, untestedVersion, "", 4)

	if got := summaryValue(t, m, "Kubernetes"); got != msgToolChooses {
		t.Errorf("summary Kubernetes = %q, want %q", got, msgToolChooses)
	}
}

// G10: the field, its notes, its footer and its shortcuts name no tool.
func TestNoTextOfTheKubernetesFieldNamesTheTool(t *testing.T) {
	word := regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])kind([^\p{L}\p{N}_]|$)`)
	check := func(m Model) {
		t.Helper()
		surfaces := []string{bodyText(m), stripped(m.RenderFooter(120))}
		for _, s := range m.GetShortcuts() {
			surfaces = append(surfaces, s.Key+" "+s.Description)
		}
		for _, s := range surfaces {
			if word.MatchString(s) {
				t.Errorf("a text names the tool: %q", s)
			}
		}
	}
	check(atKubernetes(t, testedForm(t, config.Default())))
	for _, tc := range greyedKubernetes() {
		m, _ := greyedForm(t, tc.version, tc.image, tc.table)
		m, _ = press(t, atKubernetes(t, m), "right")
		check(m)
	}
}
