package clusters

import (
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-91 (DEVDESK-994), step 4: the Workers field of the creation form, a cycle field between Profile and
// Name (Rule 132), 0 to cluster.MaxFormWorkers, initialised from the profile and never saved.
//
//	create_form.go
//	  fieldWorkers, between fieldProfile and fieldName
//	  createForm.workers int; func (f *createForm) effective() cluster.Profile
//	  func (f *createForm) workersStep() shortcut.Availability
//	  const reasonWorkersControlPlanes, reasonWorkersMany

const (
	wantReasonControlPlanes = "The profile has several control-planes: its nodes are set in the configuration"
	wantReasonManyWorkers   = "The profile has more than 3 workers: its nodes are set in the configuration"
	setByTheProfile         = "(set by the profile)"
)

// workersLineOf is the rendered line of the Workers field, stripped.
func workersLineOf(t *testing.T, m Model) string {
	t.Helper()
	return wantLine(t, m, "Workers "+theme.IconSelect)
}

func workersValue(t *testing.T, m Model) string {
	t.Helper()
	_, v, _ := strings.Cut(workersLineOf(t, m), theme.IconChevronRight+" ")
	return strings.TrimSpace(v)
}

// atWorkers moves the focus to the Workers field from wherever it is.
func atWorkers(t *testing.T, m Model) Model {
	t.Helper()
	m = pressEach(t, m, "up", "up", "up", "up", "up", "up", "up", "up", "down")
	if _, ok := lineHolding(m, field("Workers "+theme.IconSelect, true)); !ok {
		t.Fatalf("↓ from Profile does not reach the Workers field:\n%s", bodyText(m))
	}
	return m
}

// workersForm is the form of cfg in a tall window, the checks back.
func workersForm(t *testing.T, cfg *config.Config) Model {
	t.Helper()
	return tall(t, cfg, 120)
}

// onProfile cycles the Profile field n steps to the right and returns with the focus on Workers.
func onProfile(t *testing.T, m Model, n int) Model {
	t.Helper()
	m = pressEach(t, m, "up", "up", "up", "up", "up", "up", "up", "up")
	for range n {
		m, _ = press(t, m, "right")
	}
	return atWorkers(t, m)
}

func nodesEntry(t *testing.T, m Model) string {
	t.Helper()
	return entryNamed(t, summaryOf(t, m), "Nodes").full("")
}

func changeShortcut(t *testing.T, m Model) shortcut.Shortcut {
	t.Helper()
	for _, s := range m.GetShortcuts() {
		if s.Key == "←→" {
			return s
		}
	}
	t.Fatalf("no ←→ shortcut: %+v", m.GetShortcuts())
	return shortcut.Shortcut{}
}

func TestTheWorkersFieldStandsBetweenProfileAndName(t *testing.T) {
	m := workersForm(t, config.Default())
	lines := bodyOf(m)
	indexOf := func(sub string) int {
		return slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, sub) })
	}
	profile, workers, name := indexOf("Profile "+theme.IconSelect), indexOf("Workers "+theme.IconSelect), indexOf("Name "+theme.IconChevronRight)
	if workers < 0 || profile >= workers || workers >= name {
		t.Fatalf("lines: Profile %d, Workers %d, Name %d, want them in this order:\n%s", profile, workers, name, bodyText(m))
	}
	// The focus does not start on it.
	wantLine(t, m, theme.IconCircleSmall+" Name")
	if got := workersValue(t, m); got != "0" {
		t.Errorf("Workers = %q for the default profile, want 0", got)
	}
}

func TestLeftAndRightCycleTheWorkersFromZeroToThree(t *testing.T) {
	m := atWorkers(t, workersForm(t, config.Default()))

	for _, step := range []struct{ key, value, nodes string }{
		{"right", "1", "1 control-plane, 1 worker"},
		{"right", "2", "1 control-plane, 2 workers"},
		{"right", "3", "1 control-plane, 3 workers"},
		{"right", "0", "1 control-plane"},
		{"left", "3", "1 control-plane, 3 workers"},
		{"left", "2", "1 control-plane, 2 workers"},
	} {
		m, _ = press(t, m, step.key)
		if got := workersValue(t, m); got != step.value {
			t.Fatalf("after %q: Workers = %q, want %q", step.key, got, step.value)
		}
		if got := nodesEntry(t, m); got != step.nodes {
			t.Errorf("after %q: Nodes = %q, want %q", step.key, got, step.nodes)
		}
	}
}

func TestMovingTheWorkersReadsNothingAndShowsTheWarningsOfTheCount(t *testing.T) {
	m, _ := ready(t, config.Default())
	m = feed(t, m, testutil.Resize(120, 100))
	m, cmd := formOpened(t, m)
	msg := checksOf(t, cmd)
	for j := range msg.Warnings[0] {
		msg.Warnings[0][j] = []cluster.Warning{{Text: "Variant of " + strconv.Itoa(j) + " workers"}}
	}
	m = atWorkers(t, feed(t, m, msg))

	for _, n := range []string{"1", "2", "3", "0"} {
		var c any
		m, cmd = press(t, m, "right")
		if cmd != nil {
			c = cmd
		}
		if c != nil {
			t.Errorf("%s workers: the key returned a Cmd, want no I/O", n)
		}
		wantLine(t, m, "Variant of "+n+" workers")
		wantNoLine(t, m, msgCheckingLabel)
	}
}

func TestChangingTheProfileResetsTheWorkers(t *testing.T) {
	cfg := configWith(profileNamed("two", "control-plane", "worker", "worker"))
	m := atWorkers(t, workersForm(t, cfg))
	m, _ = press(t, m, "right") // default: 1

	m = onProfile(t, m, 1)
	if got := workersValue(t, m); got != "2" {
		t.Fatalf("on the profile \"two\": Workers = %q, want its own 2", got)
	}
	m, _ = press(t, m, "right") // 3
	m = onProfile(t, m, 1)      // back to the default
	if got := workersValue(t, m); got != "0" {
		t.Errorf("back on the default profile: Workers = %q, want 0", got)
	}
	m = onProfile(t, m, 1)
	if got := workersValue(t, m); got != "2" {
		t.Errorf("on \"two\" again: Workers = %q, want 2: an override never survives a profile change", got)
	}
}

func TestAProfileTheFormCannotOverrideGreysTheWorkers(t *testing.T) {
	many := profileNamed("many", "control-plane", "worker", "worker", "worker", "worker", "worker")
	for _, tc := range []struct {
		name          string
		profile       config.ClusterProfile
		value, reason string
		nodes         string
		evenWarning   bool
	}{
		{"three control-planes", profileNamed("ha", "control-plane", "control-plane", "control-plane"), "0", wantReasonControlPlanes, "3 control-planes", false},
		{"two control-planes", profileNamed("pair", "control-plane", "control-plane"), "0", wantReasonControlPlanes, "2 control-planes", true},
		{"five workers", many, "5", wantReasonManyWorkers, "1 control-plane, 5 workers", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := onProfile(t, workersForm(t, configWith(tc.profile)), 1)

			if got, want := workersValue(t, m), tc.value+" "+setByTheProfile; got != want {
				t.Fatalf("Workers = %q, want %q", got, want)
			}
			dim := foregroundOf(theme.DimStyle)
			raw := ""
			for _, l := range strings.Split(m.Render(), "\n") {
				if strings.Contains(stripped(l), "Workers "+theme.IconSelect) {
					raw = l
				}
			}
			if !strings.Contains(raw, dim) {
				t.Errorf("the greyed value is not drawn dim: %q", raw)
			}
			if s := changeShortcut(t, m); s.Description != "Change workers" || !s.Disabled {
				t.Errorf("shortcut = %+v, want \"Change workers\" greyed", s)
			}
			if got := nodesEntry(t, m); got != tc.nodes {
				t.Errorf("Nodes = %q, want %q: the topology is shown, never reduced", got, tc.nodes)
			}
			even := cluster.EvenControlPlanesWarning(2)
			if got := strings.Contains(flat(m), even); got != tc.evenWarning {
				t.Errorf("even control-planes warning shown = %v, want %v", got, tc.evenWarning)
			}
			for _, key := range []string{"right", "left"} {
				m, _ = press(t, m, key)
				if got := m.footer.Text(); got != tc.reason {
					t.Errorf("%q: footer = %q, want %q", key, got, tc.reason)
				}
				if m.footer.Level() != components.LevelWarning {
					t.Errorf("%q: level = %v, want Warning", key, m.footer.Level())
				}
				if got := workersValue(t, m); got != tc.value+" "+setByTheProfile {
					t.Errorf("%q changed the greyed value to %q", key, got)
				}
			}
		})
	}
	if !strings.Contains(wantReasonManyWorkers, "more than "+strconv.Itoa(cluster.MaxFormWorkers)+" workers") {
		t.Error("the reason of many workers does not follow cluster.MaxFormWorkers")
	}
}

func TestTheArrowShortcutNamesTheFocusedFieldAndKeepsItsKeys(t *testing.T) {
	m := workersForm(t, configWith(profileNamed("ci", "control-plane")))
	// The model holds the form by pointer, so each state is read before the focus moves on.
	var want []string
	check := func(at Model, field, description string, disabled bool) {
		t.Helper()
		if s := changeShortcut(t, at); s.Description != description || s.Disabled != disabled {
			t.Errorf("on %s: %+v, want %q, greyed %v", field, s, description, disabled)
		}
		keys := testutil.ShortcutKeys(at.GetShortcuts())
		if want == nil {
			want = keys
		} else if !slices.Equal(keys, want) {
			t.Errorf("the keys changed with the focus on %s: %v, want %v", field, keys, want)
		}
	}

	check(pressEach(t, m, "up", "up", "up", "up", "up", "up", "up", "up"), "Profile", "Change profile", false)
	check(atWorkers(t, m), "Workers", "Change workers", false)
	check(atName(t, m), "Name", "Change profile", true)
	check(atButton(t, m), "Create", "Change profile", true)
}

// created presses Create and returns the request the backend received.
func created(t *testing.T, m Model) (Model, jobs.StartMsg) {
	t.Helper()
	m = atButton(t, m)
	m, start, started := submitted(t, m)
	if !started {
		t.Fatalf("Create started nothing: %q", m.footerStatus().Text)
	}
	return m, start
}

func TestTheConfirmedProfileHasTheWorkersShownAndTheSourceIsNotModified(t *testing.T) {
	useLane(t)
	useHome(t, t.TempDir(), nil)
	cfg := config.Default()
	m, fake := ready(t, cfg)
	m = atWorkers(t, openedChecked(t, m))
	form := m.form
	before := form.choices[0].profile.Clone()
	m = pressEach(t, m, "right", "right")
	if got := form.choices[0].profile; !reflect.DeepEqual(got.Clone(), before) {
		t.Errorf("the profile of the form was modified: %+v, was %+v", got, before)
	}

	_, start := created(t, m)
	if res := createdBy(t, startedBy(t, start)); res.Err != nil {
		t.Fatal(res.Err)
	}

	got := fake.Requests()[0].Profile.Nodes
	want := []cluster.NodeSpec{
		{Role: cluster.RoleControlPlane, Image: pinnedRef},
		{Role: cluster.RoleWorker, Image: pinnedRef},
		{Role: cluster.RoleWorker, Image: pinnedRef},
	}
	if !slices.Equal(got, want) {
		t.Errorf("confirmed nodes = %+v, want %+v", got, want)
	}
	if len(cfg.Kubernetes.Profiles) != 0 {
		t.Errorf("the configuration gained profiles: %+v", cfg.Kubernetes.Profiles)
	}
}

func TestZeroWorkersOnTheDefaultProfileConfirmsTheDefaultProfile(t *testing.T) {
	useLane(t)
	useHome(t, t.TempDir(), nil)
	m, fake := ready(t, config.Default())
	m = atWorkers(t, openedChecked(t, m))
	m = pressEach(t, m, "right", "left")

	_, start := created(t, m)
	if res := createdBy(t, startedBy(t, start)); res.Err != nil {
		t.Fatal(res.Err)
	}

	want := cluster.DefaultProfile(formCaps(), cluster.Tool{Path: toolPath, Version: toolVersion}).Clone()
	if got := fake.Requests()[0].Profile; !reflect.DeepEqual(got, want) {
		t.Errorf("confirmed profile = %+v, want %+v", got, want)
	}
}

// workerLimited gives a shorter name budget to a profile of three workers or more, so the limit shows which
// profile the name is judged against.
type workerLimited struct{ limitedBackend }

func (w workerLimited) NameLimit(p cluster.Profile) int {
	if _, workers := p.Topology(); workers >= 3 {
		return 40
	}
	return w.limitedBackend.NameLimit(p)
}

func TestTheNameLimitIsReadOnTheEffectiveProfile(t *testing.T) {
	long := strings.Repeat("a", 45)

	t.Run("refused when the count shown lowers the limit, and judged again when it moves", func(t *testing.T) {
		m := readyOn(t, config.Default(), workerLimited{limitedBackend{formBackend()}})
		m = feed(t, m, testutil.Resize(120, 100))
		m = atWorkers(t, openedChecked(t, m))
		m = pressEach(t, m, "left") // 3
		m = retyped(t, atName(t, m), long)
		m = atButton(t, m)
		m, _, started := submitted(t, m)
		if started || m.footerStatus().Text != cluster.ReasonNameTooLongForProfile(40) {
			t.Fatalf("started %v, footer %q, want the limit of the profile with 3 workers", started, m.footerStatus().Text)
		}
		m = atWorkers(t, m)
		m, _ = press(t, m, "right") // 0
		if got := m.footerStatus().Text; got != "" {
			t.Errorf("after moving to 0 workers: footer %q, want the error gone", got)
		}
	})

	t.Run("workers do not count against the real limit", func(t *testing.T) {
		useLane(t)
		useHome(t, t.TempDir(), nil)
		m := readyOn(t, config.Default(), limitedBackend{formBackend()})
		m = atWorkers(t, openedChecked(t, m))
		m = pressEach(t, m, "left")
		m = retyped(t, atName(t, m), long)
		created(t, m)
	})
}

// powerCaps is formCaps with stop and start declared up to limit nodes.
func powerCaps(limit int) cluster.Capabilities {
	c := formCaps()
	c.Operations = append(slices.Clone(c.Operations), cluster.OpStop, cluster.OpStart)
	c.PowerMaxNodes = limit
	c.PowerMaxControlPlanes = 1
	c.PowerRoles = []cluster.Role{cluster.RoleControlPlane, cluster.RoleWorker}
	return c
}

func powerForm(t *testing.T, limit int) Model {
	t.Helper()
	return powerFormOn(t, config.Default(), limit)
}

func powerFormOn(t *testing.T, cfg *config.Config, limit int) Model {
	t.Helper()
	fake := formBackend()
	fake.Caps = powerCaps(limit)
	prereq := cluster.Assess(cluster.Facts{
		Platform: cluster.PlatformLinux, Caps: powerCaps(limit), Detected: true,
		Tool: cluster.Tool{Path: toolPath, Version: toolVersion},
	})
	m := readyWith(t, cfg, fake, prereq)
	m = feed(t, m, testutil.Resize(120, 100))
	return atWorkers(t, openedChecked(t, m))
}

func TestTheSummarySaysTimeAndStopAndStartForSeveralNodes(t *testing.T) {
	stopAndStart := func(t *testing.T, m Model) (string, bool) {
		entries := summaryOf(t, m)
		if !hasEntry(entries, "Stop and start") {
			return "", false
		}
		return entryNamed(t, entries, "Stop and start").full(" "), true
	}
	wantTime := func(t *testing.T, m Model, several bool) {
		t.Helper()
		got := strings.Join(strings.Fields(entryNamed(t, summaryOf(t, m), "Time").full(" ")), " ")
		want := timeLine
		if several {
			want = "longer with several nodes (not measured); waits up to 5 min for it to be ready"
		}
		if got != want {
			t.Errorf("Time = %q, want %q", got, want)
		}
	}

	t.Run("one node limit", func(t *testing.T) {
		m := powerForm(t, 1)
		wantTime(t, m, false)
		if v, ok := stopAndStart(t, m); ok {
			t.Errorf("Stop and start = %q for one node, want no line", v)
		}
		m, _ = press(t, m, "right")
		wantTime(t, m, true)
		v, ok := stopAndStart(t, m)
		if !ok || strings.Join(strings.Fields(v), " ") != "not available for 2 nodes yet; K offers Delete cluster" {
			t.Errorf("Stop and start = %q (present %v)", v, ok)
		}
	})

	t.Run("a backend that stops four nodes", func(t *testing.T) {
		m := powerForm(t, 4)
		m, _ = press(t, m, "left") // 3 workers, 4 nodes
		if got := nodesEntry(t, m); got != "1 control-plane, 3 workers" {
			t.Fatalf("Nodes = %q", got)
		}
		wantTime(t, m, true)
		if v, ok := stopAndStart(t, m); ok {
			t.Errorf("Stop and start = %q, want no line: 4 nodes are within the limit", v)
		}
	})
}

func TestTheFormWithItsWorkersLineIsPaintedEverywhere(t *testing.T) {
	m := atWorkers(t, workersForm(t, configWith(profileNamed("ha", "control-plane", "control-plane"))))
	painted := func(at Model) {
		t.Helper()
		workersLineOf(t, at)
		bg := theme.Hex(theme.ColorBackground)
		// The button has its own background: its row is painted around it, and the rest of the frame whole.
		var rest []string
		for _, line := range strings.Split(at.Render(), "\n") {
			label := strings.TrimSpace(stripped(line))
			if label != "Create" && label != "Create anyway" {
				rest = append(rest, line)
				continue
			}
			button := ansi.StringWidth(theme.RenderButton(label, false, "primary"))
			cells := testutil.Cells(line)[0]
			if len(cells) != 118 {
				t.Errorf("the button row is %d cells wide, want 118", len(cells))
			}
			for c, cell := range cells {
				if cell.BG == "" || ((c < 2 || c >= 2+button) && cell.BG != bg) {
					t.Errorf("the button row has background %q at col %d, want %q", cell.BG, c, bg)
					break
				}
			}
		}
		testutil.AssertPainted(t, strings.Join(rest, "\n"), 118, len(rest), bg)
	}
	painted(m)
	painted(onProfile(t, m, 1))
}

// OC-95 (DEVDESK-998): the form judges the shape of the profile, not its number of nodes (a profile of three
// control planes has no balancer node, and two or three nodes are within a limit of four).
func TestTheSummaryRefusesStopAndStartByTheShapeOfTheProfile(t *testing.T) {
	const several = "not available for several control planes; K offers Delete cluster"
	for _, tc := range []struct {
		name  string
		roles []string
		want  string // "" is no line
	}{
		{"three control planes", []string{"control-plane", "control-plane", "control-plane"}, several},
		{"two control planes", []string{"control-plane", "control-plane"}, several},
		{"four workers", []string{"control-plane", "worker", "worker", "worker", "worker"}, "not available for 5 nodes yet; K offers Delete cluster"},
		{"three workers", []string{"control-plane", "worker", "worker", "worker"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := powerFormOn(t, configWith(profileNamed("ha", tc.roles...)), 4)
			m = onProfile(t, m, 1)
			if got := entryNamed(t, summaryOf(t, m), "Nodes").full(" "); got == "1 control-plane" {
				t.Fatalf("setup: the profile was not chosen (Nodes = %q)", got)
			}
			entries := summaryOf(t, m)
			got := ""
			if hasEntry(entries, "Stop and start") {
				got = strings.Join(strings.Fields(entryNamed(t, entries, "Stop and start").full(" ")), " ")
			}
			if got != tc.want {
				t.Errorf("Stop and start = %q, want %q", got, tc.want)
			}
		})
	}
}
