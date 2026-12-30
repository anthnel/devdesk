package clusters

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-90 (DEVDESK-993), step 5: the registries of a profile in the creation form.
//
// Expected production seam (create_checks.go):
//
//	var registryDirReader = cluster.ReadRegistryDir // func(string) cluster.RegistryDirState
//
// Amendment (user decision): a configuration directory that is missing or not a directory greys Create with
// the reason cluster.ReasonRegistryDirMissing / cluster.ReasonRegistryDirNotDir (Rule 130).

// useRegistryDirs replaces the reader of the registry directories: a path absent of states is fine. The
// returned slice is every path asked, in order; it is read after the Cmd has returned.
func useRegistryDirs(t *testing.T, states map[string]cluster.RegistryDirState) *[]string {
	t.Helper()
	previous := registryDirReader
	asked := new([]string)
	registryDirReader = func(path string) cluster.RegistryDirState {
		*asked = append(*asked, path)
		return states[path]
	}
	t.Cleanup(func() { registryDirReader = previous })
	return asked
}

var (
	corpDir = absPath("home", "dev", "certs", "corp")
	hubDir  = absPath("home", "dev", "certs", "hub")
)

// absPath builds an absolute path on the volume the tests run on: "/home/u" on a POSIX system,
// `C:\home\u` on Windows, where a path that starts with a slash is not absolute.
func absPath(parts ...string) string {
	root := filepath.VolumeName(os.TempDir()) + string(filepath.Separator)
	return filepath.Join(append([]string{root}, parts...)...)
}

// registryProfile is a profile of one control plane, with a listed image, and these registries.
func registryProfile(name string, registries ...config.ProfileRegistry) config.ClusterProfile {
	p := imaged(name, kubeImage(0))
	p.Registries = registries
	return p
}

func corp(dir string) config.ProfileRegistry {
	return config.ProfileRegistry{Host: "registry.corp:5000", ConfigDir: dir}
}

func hub(dir string) config.ProfileRegistry {
	return config.ProfileRegistry{Host: "docker.io", ConfigDir: dir}
}

// registryForm is the form of cfg with the first profile of the user on screen and the checks back.
func registryForm(t *testing.T, cfg *config.Config) Model {
	t.Helper()
	m := testedForm(t, cfg)
	return pressEach(t, m, "right")
}

func unspaced(e entry) string { return strings.ReplaceAll(e.full(""), " ", "") }

func TestTheSummaryListsTheRegistriesAfterTheMounts(t *testing.T) {
	skipOnWindows(t)
	p := registryProfile("mirror", corp(corpDir), hub(hubDir))
	p.Mounts = []config.ProfileMount{{HostPath: "/srv/data", NodePath: "/data"}}
	useRegistryDirs(t, nil)
	m := kubeReady(t, configWith(p))
	t.Setenv("HOME", "/home/dev") // after readyOn, which isolates HOME: the summary folds it to ~
	m = feed(t, m, testutil.Resize(160, 100))
	m = pressEach(t, openedChecked(t, m), "right")

	entries := summaryOf(t, m)
	registries := entryNamed(t, entries, "Registries")
	want := []string{"registry.corp:5000 → ~/certs/corp", "docker.io → ~/certs/hub"}
	if got := registries.lines(); len(got) < 2 || !strings.HasPrefix(got[0], want[0]) || !strings.HasPrefix(got[1], want[1]) {
		t.Errorf("Registries = %q, want one per line %q", got, want)
	}
	if got, all := unspaced(registries), unspacedText(strings.Join(want, "")+"(read-only, every node)"); got != all {
		t.Errorf("Registries = %q, want the two then (read-only, every node)", registries.lines())
	}
	if registries.Group != groupFiles {
		t.Errorf("Registries is in the group %q, want %q", registries.Group, groupFiles)
	}
	var labels []string
	for _, e := range entries {
		labels = append(labels, e.Label)
	}
	if i := slices.Index(labels, "Mounts"); i < 0 || i+1 >= len(labels) || labels[i+1] != "Registries" {
		t.Errorf("entries = %v, want Registries right after Mounts", labels)
	}
}

// Without mounts nor ports both lines say none, and Registries is added.
func TestRegistriesAreListedWithoutPortsNorMounts(t *testing.T) {
	useRegistryDirs(t, nil)
	m := registryForm(t, configWith(registryProfile("mirror", corp(corpDir))))
	entries := summaryOf(t, m)
	for _, label := range []string{"From profile", "Mounts"} {
		if got := entryNamed(t, entries, label).full(""); got != "none" {
			t.Errorf("%s = %q, want none", label, got)
		}
	}
	entryNamed(t, entries, "Registries")
}

func TestAProfileWithoutRegistriesHasNoEntryAndReadsNoDirectory(t *testing.T) {
	asked := useRegistryDirs(t, nil)
	m := registryForm(t, configWith(registryProfile("plain")))
	if hasEntry(summaryOf(t, m), "Registries") {
		t.Errorf("a profile with no registry shows a Registries entry:\n%s", bodyText(m))
	}
	if len(*asked) != 0 {
		t.Errorf("directories read with no registry: %q", *asked)
	}
}

func TestTheRegistryDirectoriesAreReadInTheCmdOncePerPath(t *testing.T) {
	asked := useRegistryDirs(t, nil)
	m := kubeReady(t, configWith(
		registryProfile("a", corp(corpDir), hub(hubDir)),
		registryProfile("b", corp(corpDir)),
	))
	m, cmd := formOpened(t, m)
	if len(*asked) != 0 {
		t.Fatalf("%q read in Update, want nothing (Rule 110)", *asked)
	}
	msg := checksOf(t, cmd)
	got := slices.Clone(*asked)
	slices.Sort(got)
	if want := []string{corpDir, hubDir}; !slices.Equal(got, want) {
		t.Errorf("directories read = %q, want each path once: %q", got, want)
	}

	// Neither the answer, the keys nor the drawing reads again.
	m = feed(t, m, msg, testutil.Resize(160, 100))
	m = pressEach(t, m, "right", "down", "right", "down", "right", "down", "down")
	_, _ = m.Render(), m.RenderFooter(120)
	if len(*asked) != 2 {
		t.Errorf("%d reads after the form was used, want 2: %q", len(*asked), *asked)
	}
}

// wantButton is the state of the focused Create button.
func wantButton(t *testing.T, m Model, label, variant string) {
	t.Helper()
	lines := strings.Split(m.Render(), "\n")
	i := buttonAt(lines)
	if i < 0 || !strings.Contains(lines[i], theme.RenderButton(label, true, variant)) {
		t.Errorf("the button is not %q in variant %q: %q", label, variant, buttonLine(m))
	}
}

// buttonGreyed reports whether the focused button is drawn disabled, under either label.
func buttonGreyed(m Model) bool {
	lines := strings.Split(m.Render(), "\n")
	i := buttonAt(lines)
	if i < 0 {
		return false
	}
	return strings.Contains(lines[i], theme.RenderButton("Create", true, "disabled")) ||
		strings.Contains(lines[i], theme.RenderButton("Create anyway", true, "disabled"))
}

func TestAMissingOrNotADirectoryConfigDirGreysCreate(t *testing.T) {
	for _, tc := range []struct {
		name       string
		states     map[string]cluster.RegistryDirState
		host, want string
		state      cluster.RegistryDirState
	}{
		{"missing", map[string]cluster.RegistryDirState{corpDir: cluster.RegistryDirMissing}, "registry.corp:5000",
			cluster.ReasonRegistryDirMissing, cluster.RegistryDirMissing},
		{"not a directory", map[string]cluster.RegistryDirState{corpDir: cluster.RegistryDirNotDir}, "registry.corp:5000",
			cluster.ReasonRegistryDirNotDir, cluster.RegistryDirNotDir},
		{"the second registry only", map[string]cluster.RegistryDirState{hubDir: cluster.RegistryDirMissing}, "docker.io",
			cluster.ReasonRegistryDirMissing, cluster.RegistryDirMissing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useLane(t)
			useRegistryDirs(t, tc.states)
			fake := formBackend()
			fake.Caps = kubeCaps()
			prereq := cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, Caps: fake.Caps, Detected: true, Tool: fake.ToolResult})
			m := readyWith(t, configWith(registryProfile("mirror", corp(corpDir), hub(hubDir))), fake, prereq)
			m = feed(t, m, testutil.Resize(120, 100))
			m = pressEach(t, openedChecked(t, m), "right")
			if !testutil.ShortcutEnabled(m.GetShortcuts(), "enter") {
				t.Error("enter is greyed away from the button: it only moves on there")
			}
			keys := testutil.ShortcutKeys(m.GetShortcuts())
			m = atButton(t, m)

			if warning := cluster.RegistryDirWarning(tc.host, tc.state); !strings.Contains(flat(m), warning) {
				t.Errorf("the warning %q is not on screen:\n%s", warning, bodyText(m))
			}
			if !buttonGreyed(m) {
				t.Errorf("Create is not greyed: %q", buttonLine(m))
			}
			if !testutil.ShortcutDisabled(m.GetShortcuts(), "enter") {
				t.Errorf("enter is not greyed on a greyed button: %+v", m.GetShortcuts())
			}
			if got := testutil.ShortcutKeys(m.GetShortcuts()); !slices.Equal(got, keys) {
				t.Errorf("the keys moved: %q, were %q", got, keys)
			}

			m, start, started := submitted(t, m)
			if started {
				t.Fatalf("enter on the greyed button started a run: %+v", start.Run)
			}
			if m.form == nil {
				t.Fatal("enter on the greyed button closed the form")
			}
			if got := m.footer.Text(); got != tc.want {
				t.Errorf("the footer says %q, want the fixed reason %q", got, tc.want)
			}
			if n := len(fake.Requests()); n != 0 {
				t.Errorf("%d requests reached the backend", n)
			}

			// The refusal is the profile's: the default one can still be created.
			m = pressEach(t, m, "up", "up", "up", "up", "up", "up", "up", "up", "left")
			m = atButton(t, m)
			wantButton(t, m, "Create", "primary")
			if !testutil.ShortcutEnabled(m.GetShortcuts(), "enter") {
				t.Error("enter stays greyed for a profile with no registry")
			}
		})
	}
}

// A link, a directory of another user or one that cannot be checked warns and creates.
func TestAConfigDirThatOnlyWarnsKeepsCreateEnabled(t *testing.T) {
	for name, state := range map[string]cluster.RegistryDirState{
		"link":      cluster.RegistryDirLink,
		"no access": cluster.RegistryDirNoAccess,
		"unchecked": cluster.RegistryDirUnchecked,
	} {
		t.Run(name, func(t *testing.T) {
			useLane(t)
			useRegistryDirs(t, map[string]cluster.RegistryDirState{corpDir: state})
			m := atButton(t, registryForm(t, configWith(registryProfile("mirror", corp(corpDir)))))
			if warning := cluster.RegistryDirWarning("registry.corp:5000", state); !strings.Contains(flat(m), warning) {
				t.Errorf("the warning %q is not on screen:\n%s", warning, bodyText(m))
			}
			wantButton(t, m, "Create anyway", "primary")
			if _, _, started := submitted(t, m); !started {
				t.Errorf("Create anyway started nothing: %q", m.footerStatus().Text)
			}
		})
	}
}

func TestTheBackendReceivesTheRegistriesForEveryWorkerCountAndVersion(t *testing.T) {
	want := []cluster.Registry{{Host: "registry.corp:5000", ConfigDir: corpDir}, {Host: "docker.io", ConfigDir: hubDir}}
	// "From profile" then the table: 1 + len(kubeVersions) values.
	for workers := range cluster.MaxFormWorkers + 1 {
		for value := range len(kubeVersions) + 1 {
			t.Run(strconv.Itoa(workers)+" workers, value "+strconv.Itoa(value), func(t *testing.T) {
				useLane(t)
				useHome(t, t.TempDir(), nil)
				useRegistryDirs(t, nil)
				m, requests := kubeForm(t, configWith(registryProfile("mirror", corp(corpDir), hub(hubDir))), kubeCaps(), toolVersion)
				m = pressEach(t, m, "right", "down")
				for range workers {
					m = pressEach(t, m, "right")
				}
				m = pressEach(t, m, "down")
				for range value {
					m = pressEach(t, m, "right")
				}
				m = atButton(t, m)
				m, start, started := submitted(t, m)
				if !started {
					t.Fatalf("Create started nothing: %q", m.footerStatus().Text)
				}
				if res := createdBy(t, startedBy(t, start)); res.Err != nil {
					t.Fatal(res.Err)
				}
				if got := requests()[0].Profile.Registries; !reflect.DeepEqual(got, want) {
					t.Errorf("registries = %+v, want %+v", got, want)
				}
				if got := len(requests()[0].Profile.Nodes); got != 1+workers {
					t.Errorf("%d nodes, want %d: the walk did not reach that variant", got, 1+workers)
				}
			})
		}
	}
}

func TestARegistryWithALongPathFitsAt80By24(t *testing.T) {
	long := absPath("srv", strings.Repeat("certificates-", 15)+"corp")
	useRegistryDirs(t, nil)
	m := kubeReady(t, configWith(registryProfile("mirror", corp(long))))
	m = feed(t, m, testutil.Resize(80, 24))
	m = pressEach(t, openedChecked(t, m), "right")

	seen := false
	for range 6 {
		for i, line := range strings.Split(ansi.Strip(m.Render()), "\n") {
			if w := ansi.StringWidth(line); w > 78 {
				t.Errorf("row %d is %d cells wide, over 78: %q", i, w, strings.TrimRight(line, " "))
			}
		}
		seen = seen || strings.Contains(bodyText(m), "registry.corp:5000 →")
		m = pressEach(t, m, "pgdown")
	}
	if !seen {
		t.Error("no window of the form shows the registry")
	}
}

func TestTheHelpListsTheRegistriesAmongWhatWillBeCreated(t *testing.T) {
	body := strings.Join(strings.Fields(creatingSection(t)), " ")
	if !strings.Contains(body, "mounts, registries") {
		t.Errorf("the section \"Creating a cluster\" does not list the registries:\n%s", body)
	}
}
