package configuration

import (
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/help"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-60a criterion 10 (Rule 114): the configuration view shows the `kubernetes:` section, read
// only. Two static rows, "Cluster backend" (the effective backend, a value that is data) and
// "Cluster profiles" (how many, or "none"), on a tab named after the section, `kubernetes`, in
// one group. Profiles are lists, edited in the file like monitors and registries are edited where
// they are consulted: nothing here edits them. The help says so and cites only keys that act.
//
// The rows read the configuration the view was built with (New), so a context switch, which
// rebuilds the view, shows the new context's profiles (criterion 9).

const (
	clusterBackendLabel  = "Cluster backend"
	clusterProfilesLabel = "Cluster profiles"
	clusterTab           = "kubernetes"
)

var viewToolWord = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])kind([^\p{L}\p{N}_]|$)`)

func kubernetesModel(t *testing.T, k config.KubernetesConfig) Model {
	t.Helper()
	testutil.FastTimers(t, &sharedcomponents.FooterMsgDuration)
	cfg := config.Default()
	cfg.Kubernetes = k
	m := New(cfg, MCPFacts{}, ThemeFacts{})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	return updated.(Model)
}

func twoProfiles() config.KubernetesConfig {
	return config.KubernetesConfig{Profiles: []config.ClusterProfile{{Name: "dev"}, {Name: "qa"}}}
}

func clusterRow(t *testing.T, m Model, label string) field {
	t.Helper()
	return themeFieldIn(t, m, label)
}

func TestTheKubernetesSectionHasItsOwnTab(t *testing.T) {
	m := kubernetesModel(t, config.KubernetesConfig{})
	tab := -1
	for i, s := range m.sections {
		if s.Title == clusterTab {
			tab = i
		}
	}
	if tab < 0 {
		t.Fatalf("no tab titled %q (a tab is named after the section it writes)", clusterTab)
	}
	labels := labelsOf(m.sections[tab].Fields)
	for _, want := range []string{clusterBackendLabel, clusterProfilesLabel} {
		found := false
		for _, l := range labels {
			found = found || l == want
		}
		if !found {
			t.Errorf("the %s tab has %v, want a %q row", clusterTab, labels, want)
		}
	}
}

func TestTheClusterRowsAreReadOnlyAndGrouped(t *testing.T) {
	m := kubernetesModel(t, twoProfiles())
	backend, profiles := clusterRow(t, m, clusterBackendLabel), clusterRow(t, m, clusterProfilesLabel)
	for _, f := range []field{backend, profiles} {
		if f.Kind != kindStatic || f.focusable() {
			t.Errorf("%q: kind %v, focusable %v; a fact shown, not a setting (kindStatic)", f.Label, f.Kind, f.focusable())
		}
		if f.Group == "" || f.hint == "" {
			t.Errorf("%q needs a group and a hint, got group %q hint %q", f.Label, f.Group, f.hint)
		}
		if viewToolWord.MatchString(f.Label + " " + f.Group + " " + f.hint) {
			t.Errorf("%q: label, group or hint names the cluster tool", f.Label)
		}
	}
	if backend.Group != profiles.Group {
		t.Errorf("groups differ: %q and %q", backend.Group, profiles.Group)
	}
}

// The value of the backend row is the effective backend: the default when the key is absent,
// the written value otherwise (an invalid one is shown as written: the validation says why).
func TestTheClusterBackendRowShowsTheEffectiveBackend(t *testing.T) {
	for _, tt := range []struct{ written, want string }{
		{"", cluster.DefaultBackend},
		{cluster.DefaultBackend, cluster.DefaultBackend},
		{"k3d", "k3d"},
	} {
		t.Run(tt.written, func(t *testing.T) {
			m := kubernetesModel(t, config.KubernetesConfig{Backend: tt.written})
			if got := clusterRow(t, m, clusterBackendLabel).Value(m.config); got != tt.want {
				t.Errorf("Value = %q, want %q", got, tt.want)
			}
			if m.config.Kubernetes.Backend != tt.written {
				t.Error("showing the row wrote the effective value into the configuration")
			}
		})
	}
}

func TestTheClusterProfilesRowCountsThem(t *testing.T) {
	for _, tt := range []struct {
		name string
		k    config.KubernetesConfig
		want string
	}{
		{"none", config.KubernetesConfig{}, "none"},
		{"one", config.KubernetesConfig{Profiles: []config.ClusterProfile{{Name: "dev"}}}, "1"},
		{"two", twoProfiles(), "2"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := kubernetesModel(t, tt.k)
			if got := clusterRow(t, m, clusterProfilesLabel).Value(m.config); got != tt.want {
				t.Errorf("Value = %q, want %q", got, tt.want)
			}
		})
	}
}

// What the user sees on the tab: both rows and their values.
func TestTheKubernetesTabRendersBothRows(t *testing.T) {
	m := kubernetesModel(t, twoProfiles())
	for i, s := range m.sections {
		if s.Title == clusterTab {
			m.activeTab, m.focusedField = i, 0
		}
	}
	m.bindInput()
	screen := plainRows(m)
	for _, want := range []string{clusterBackendLabel, cluster.DefaultBackend, clusterProfilesLabel, "2"} {
		if !strings.Contains(screen, want) {
			t.Errorf("the %s tab does not show %q:\n%s", clusterTab, want, screen)
		}
	}
}

// Rule 114: the help explains the rows, says the profiles are edited in the file, and cites only
// keys that act.
func clusterHelpSection(t *testing.T, m Model) help.Section {
	t.Helper()
	for _, s := range m.GetHelpContent().Sections {
		if strings.Contains(strings.ToLower(s.Title), "cluster") {
			return s
		}
	}
	t.Fatal("the help has no section about clusters (Rule 114)")
	return help.Section{}
}

func TestTheHelpExplainsTheClusterRows(t *testing.T) {
	m := kubernetesModel(t, config.KubernetesConfig{})
	s := clusterHelpSection(t, m)
	for _, want := range []string{"kubernetes.backend", "profiles"} {
		if !strings.Contains(s.Body, want) {
			t.Errorf("the cluster help lacks %q:\n%s", want, s.Body)
		}
	}
	low := strings.ToLower(s.Body)
	if !strings.Contains(low, "file") || !strings.Contains(low, "read-only") && !strings.Contains(low, "not edited here") && !strings.Contains(low, "cannot be edited") {
		t.Errorf("the cluster help must say the section is edited in the file, not here:\n%s", s.Body)
	}
	// The tool's name may appear only as data (a written value), never in the title of the section.
	if viewToolWord.MatchString(s.Title) {
		t.Errorf("the cluster help title %q names the cluster tool", s.Title)
	}
}

func TestTheClusterHelpCitesOnlyKeysThatAct(t *testing.T) {
	m := kubernetesModel(t, config.KubernetesConfig{})
	content := help.Content{Title: "Configuration", Sections: []help.Section{clusterHelpSection(t, m)}}
	check := testutil.HelpCheck{States: []testutil.HelpState{{
		Name:      "the kubernetes tab",
		Fresh:     func(t *testing.T) tea.Model { return kubernetesModel(t, twoProfiles()) },
		Render:    func(m tea.Model) string { return m.(Model).Render() },
		Shortcuts: func(m tea.Model) shortcut.Shortcuts { return m.(Model).GetShortcuts() },
	}}}
	check.AssertHelpKeysAreBound(t, content)
}
