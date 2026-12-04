package clusters

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-61b1 (DEVDESK-878, criteria 1, 5 and 6): on a Podman that runs without root, `N` is greyed when the cgroup
// version is v1 or the controllers the tool needs are not delegated to the user. The reason is in the footer
// (pressing the key), the correction is in the `?` help (section "Creating a cluster as a regular user") and on
// the Clusters page, and it is never run. ONLY `N` is touched: the table, the rows, `D`, `Y`, `→` and the status
// line stay as they are (a block of the creation, not a Problem that Blocks()).
//
// Expected production code in this package: nothing but the help section (help.go), written from
// m.prereq.CreateCause() and CreateFixes(); the greying itself is cluster.CreateAvailability, which
// createAvailability() already reads, so the header, the key and the Create button of the form agree (Rule 130).
//
// The facts below that are not marked measured are DERIVED from the measured shape (the states were not observed
// on a machine, see docs/measurements/2026-12-04-cluster-rootless.md section 5).

const (
	rootlessSectionTitle = "Creating a cluster as a regular user"

	footerNoCPU    = "Cannot create a cluster as a regular user: CPU is not delegated (see ?)"
	footerNoV2     = "Cannot create a cluster as a regular user: cgroup v2 is needed (see ?)"
	footerNoLimits = "Cannot create a cluster as a regular user: limits not delegated (see ?)"

	helpNoCPU    = "N is greyed here: the engine runs without root and CPU is not delegated to your user."
	helpV1       = "N is greyed here: the engine runs without root and this machine uses cgroup v1."
	helpNone     = "This does not apply to this machine."
	helpFixDeleg = "Fix (needs administrator rights): add a drop-in for user@.service with Delegate=yes, log in again, then press ctrl+r."
	helpFixV1    = "Fix: boot with cgroup v2 (systemd.unified_cgroup_hierarchy=1), then press ctrl+r."
	helpNever    = "DevDesk never runs these commands."
)

func rootlessCaps() cluster.Capabilities {
	c := formCaps()
	c.RootlessCgroup = 2
	c.RootlessControllers = []string{"cpu", "memory", "pids"}
	return c
}

func rootlessBackend(clusters ...cluster.Cluster) *clustertest.Fake {
	f := clustertest.New(clusters...)
	f.Caps = rootlessCaps()
	f.ToolResult = cluster.Tool{Path: toolPath, Version: toolVersion}
	return f
}

func podmanHost(rootless cluster.Known, cgroup int, controllers ...string) cluster.HostFacts {
	return cluster.HostFacts{Engine: engine.Podman, CPUs: 4, MemTotal: roomy, Rootless: rootless, Cgroup: cgroup, Controllers: controllers}
}

func rootlessPrereq(host cluster.HostFacts) cluster.Prerequisites {
	return cluster.Assess(cluster.Facts{
		Platform: cluster.PlatformLinux, Caps: rootlessCaps(), Detected: true,
		Tool: cluster.Tool{Path: toolPath, Version: toolVersion}, Host: host,
	})
}

var (
	// measured: rootless Podman with the cpu controller delegated, and rootful Podman.
	hostDelegated = podmanHost(cluster.KnownYes, 2, "cpuset", "cpu", "io", "memory", "pids")
	hostRootful   = podmanHost(cluster.KnownNo, 2, "cpuset", "cpu", "io", "memory", "hugetlb", "pids", "rdma", "misc")
	// derived: the three states of the story.
	hostNoCPU    = podmanHost(cluster.KnownYes, 2, "cpuset", "io", "memory", "pids")
	hostV1       = podmanHost(cluster.KnownYes, 1)
	hostNoLimits = podmanHost(cluster.KnownYes, 2, "cpuset", "io")
)

var devRow = rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk)

func rootlessModel(t *testing.T, host cluster.HostFacts) (Model, *clustertest.Fake) {
	t.Helper()
	fake := rootlessBackend()
	return readyWith(t, config.Default(), fake, rootlessPrereq(host), devRow), fake
}

// ── `N`: greyed, with the reason, by the one computation ─────────────────────

func TestNIsGreyedWithTheRootlessReason(t *testing.T) {
	for _, tc := range []struct {
		name string
		host cluster.HostFacts
		want string
	}{
		{"cpu is not delegated", hostNoCPU, footerNoCPU},
		{"cgroup v1", hostV1, footerNoV2},
		{"several controllers are not delegated", hostNoLimits, footerNoLimits},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, fake := rootlessModel(t, tc.host)

			// The header: greyed, never dropped.
			if !testutil.HasShortcut(m.GetShortcuts(), keymap.New) || !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.New) {
				t.Errorf("N is not advertised and greyed: %v", m.GetShortcuts())
			}
			// The one computation, read twice.
			if got := m.createAvailability().Reason; got != tc.want {
				t.Errorf("createAvailability().Reason = %q, want %q", got, tc.want)
			}
			if got := m.availability().Create; got != m.createAvailability() {
				t.Errorf("availability().Create = %+v differs from createAvailability() = %+v: two computations for one question", got, m.createAvailability())
			}
			if n := lineWidth(tc.want); n > 78 {
				t.Errorf("the sentence is %d cells wide, want at most 78 for an 80 column footer", n)
			}

			// The handler: the reason, exactly, at level Warn, and nothing opens or starts.
			next, cmd := press(t, m, keymap.New)
			if got := next.footer.Text(); got != tc.want || next.footer.Level() != components.LevelWarning {
				t.Errorf("pressing N says %q at level %v, want %q at Warn", got, next.footer.Level(), tc.want)
			}
			if next.form != nil {
				t.Error("N opened the form")
			}
			for _, msg := range quickMsgs(cmd) {
				switch msg.(type) {
				case components.ClearFooterMsg:
				case ProfileChecksMsg, jobs.StartMsg:
					t.Errorf("pressing N produced %T: the profile was checked or a creation started on a machine that cannot create", msg)
				}
			}
			if calls := fake.Calls(); len(calls) != 0 || fake.CreateCalls() != 0 {
				t.Errorf("pressing N started %v on the backend", calls)
			}
		})
	}
}

// At 80 columns the whole sentence is in the footer line, none of it cut (the fact first, 78 cells).
func TestTheRootlessSentenceIsWholeInAnEightyColumnFooter(t *testing.T) {
	for _, tc := range []struct {
		host cluster.HostFacts
		want string
	}{{hostNoCPU, footerNoCPU}, {hostV1, footerNoV2}, {hostNoLimits, footerNoLimits}} {
		m, _ := rootlessModel(t, tc.host)
		m = feed(t, m, testutil.Resize(80, 24))
		m, _ = press(t, m, keymap.New)

		got := stripped(m.RenderFooter(80))

		if !strings.Contains(got, tc.want) {
			t.Errorf("the footer at 80 columns is %q, want it to hold the whole sentence %q", got, tc.want)
		}
	}
}

// ── Only `N`: the list, the rows and the other keys stay ─────────────────────

func TestTheRootlessBlockLeavesTheListAndTheOtherKeysAlone(t *testing.T) {
	blockedFake := rootlessBackend(clusterOf("dev", 1, 0))
	blocked := listedBy(t, newModel(t), blockedFake, rootlessPrereq(hostNoCPU))
	freeFake := rootlessBackend(clusterOf("dev", 1, 0))
	free := listedBy(t, newModel(t), freeFake, rootlessPrereq(hostDelegated))

	if blockedFake.ListCalls() != 1 {
		t.Errorf("the list was read %d times under a rootless block, want 1: a block of the creation does not stop the list (OC-62a)", blockedFake.ListCalls())
	}
	if len(blocked.table.Items()) != 1 || len(free.table.Items()) != 1 {
		t.Fatalf("rows = %d under the block and %d without: the table must keep its rows", len(blocked.table.Items()), len(free.table.Items()))
	}
	if !testutil.ShortcutDisabled(blocked.GetShortcuts(), keymap.New) || testutil.ShortcutDisabled(free.GetShortcuts(), keymap.New) {
		t.Fatal("setup: N must be greyed under the block and lit without it")
	}

	a, b := blocked.availability(), free.availability()
	if a.Delete != b.Delete || a.Copy != b.Copy || a.Open != b.Open || a.Close != b.Close || a.Sort != b.Sort {
		t.Errorf("availability under the block = %+v, without = %+v: only Create may differ", a, b)
	}
	if !a.Delete.Enabled() || !a.Open.Enabled() {
		t.Errorf("D says %q and → says %q under a rootless block, want both lit", a.Delete.Reason, a.Open.Reason)
	}
	// Rule 130: the same keys in every state.
	if got, want := testutil.ShortcutKeys(blocked.GetShortcuts()), testutil.ShortcutKeys(free.GetShortcuts()); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("keys = %v under the block, %v without", got, want)
	}
	// The status line is the selected row's, as without the block: no notice takes its place.
	st := blocked.status()
	if st.Text != "" || st.Detail.Lead == "" || st.Level != components.LevelInfo {
		t.Errorf("status() = %+v under the block, want the selected row's line and nothing else", st)
	}
	if blocked.engineDown.Active() {
		t.Error("the rootless block is not an engine state")
	}
}

func TestDAndYStayLitOnARowUnderARootlessBlock(t *testing.T) {
	m, _ := rootlessModel(t, hostV1)

	if !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Delete) || !testutil.ShortcutEnabled(m.GetShortcuts(), keymap.Copy) {
		t.Errorf("D or Y is greyed under a rootless block: %v", m.GetShortcuts())
	}
	next, _ := press(t, m, keymap.Delete)
	if next.deleteModal == nil {
		t.Errorf("D did not open its confirmation (footer %q): a user must still be able to delete a cluster that exists", next.footer.Text())
	}
}

// ── What is not greyed ───────────────────────────────────────────────────────

func TestNothingIsGreyedWhenTheFactsDoNotSayIt(t *testing.T) {
	for _, tc := range []struct {
		name string
		host cluster.HostFacts
	}{
		{"measured: rootless Podman with cpu delegated", hostDelegated},
		{"measured: rootful Podman", hostRootful},
		{"Docker, whatever it is said to run on", cluster.HostFacts{Engine: engine.Docker, Rootless: cluster.KnownYes, Cgroup: 1, Controllers: []string{"memory"}}},
		{"facts that could not be read", cluster.HostFacts{}},
		{"Podman with nothing known", cluster.HostFacts{Engine: engine.Podman}},
		{"rootless but the cgroup version is unknown", podmanHost(cluster.KnownYes, 0, "memory")},
		{"rootless but the list of controllers is unknown", podmanHost(cluster.KnownYes, 2)},
		{"rootless unknown", podmanHost(cluster.KnownUnknown, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := rootlessModel(t, tc.host)

			if testutil.ShortcutDisabled(m.GetShortcuts(), keymap.New) {
				t.Errorf("N is greyed (%q)", m.createAvailability().Reason)
			}
			if next, _ := press(t, m, keymap.New); next.form == nil {
				t.Errorf("N did not open the form (footer %q)", next.footer.Text())
			}
		})
	}
}

// ── Submit reads the block again (Rule 130) ──────────────────────────────────

func TestSubmitReReadsTheRootlessBlock(t *testing.T) {
	m, fake := ready(t, config.Default())
	m = atButton(t, openedChecked(t, m))

	// The user fixed nothing, but a detection (ctrl+r) lands while the form is open and says the machine cannot create.
	m = feed(t, m, answerOf(fake, rootlessPrereq(hostNoCPU)))
	if got := m.createAvailability().Reason; got != footerNoCPU {
		t.Fatalf("setup: createAvailability() = %q, want %q", got, footerNoCPU)
	}
	if m.form == nil {
		t.Fatal("setup: the form closed when the detection landed")
	}

	m, _, started := submitted(t, m)

	if started {
		t.Error("Create started a creation on a machine that cannot create")
	}
	if m.form == nil {
		t.Error("the form closed: the user keeps what they typed")
	}
	if got := m.footer.Text(); got != footerNoCPU || m.footer.Level() != components.LevelWarning {
		t.Errorf("footer = %q at level %v, want %q at Warn", got, m.footer.Level(), footerNoCPU)
	}
	if fake.CreateCalls() != 0 {
		t.Error("Create was called")
	}
}

// ── ctrl+r: the verdict stays readable while the detection runs, then follows the answer ──

func TestNStaysReadableWhileTheDetectionRuns(t *testing.T) {
	m, fake := rootlessModel(t, hostNoCPU)

	m, cmd := press(t, m, "ctrl+r")

	if got := m.createAvailability().Reason; got != footerNoCPU {
		t.Errorf("N says %q while the detection runs, want the verdict that stands (%q), not %q", got, footerNoCPU, reasonDetecting)
	}
	asked := false
	for _, msg := range quickMsgs(cmd) {
		if req, ok := msg.(shared.ClusterPrerequisitesRequestMsg); ok && req.Refresh {
			asked = true
		}
	}
	if !asked {
		t.Fatal("ctrl+r did not ask the router to detect again")
	}

	m = feed(t, m, answerOf(fake, rootlessPrereq(hostDelegated)))
	if got := m.createAvailability(); !got.Enabled() {
		t.Errorf("after the fix and the answer N says %q, want it lit", got.Reason)
	}
	if next, _ := press(t, m, keymap.New); next.form == nil {
		t.Error("N did not open the form once the delegation was fixed")
	}

	m = feed(t, m, answerOf(fake, rootlessPrereq(hostV1)))
	if got := m.createAvailability().Reason; got != footerNoV2 {
		t.Errorf("the next answer says cgroup v1: N says %q, want %q", got, footerNoV2)
	}
}

// The engine's own state comes before the rootless reason, and leaves it back (the order of CreateAvailability).
func TestTheEngineStateComesBeforeTheRootlessReason(t *testing.T) {
	m, _ := rootlessModel(t, hostNoCPU)
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Err: engineDownError(dockerUnreachable())})
	want := dockerUnreachable().(interface{ UserMessage() string }).UserMessage()

	if got := m.createAvailability().Reason; got != want {
		t.Fatalf("N says %q with the engine down, want its sentence %q", got, want)
	}

	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: []ClusterRow{devRow}})
	if got := m.createAvailability().Reason; got != footerNoCPU {
		t.Errorf("N says %q once the engine answers, want the rootless reason %q", got, footerNoCPU)
	}
}

// ── The help: derived from the machine, the correction shown and never run ───

func rootlessHelp(m Model) (string, bool) {
	for _, s := range m.GetHelpContent().Sections {
		if s.Title == rootlessSectionTitle {
			return s.Body, true
		}
	}
	return "", false
}

func helpLastLine(body string) string {
	lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func TestTheHelpExplainsAndShowsTheFixWithoutRunningIt(t *testing.T) {
	for _, tc := range []struct {
		name string
		host cluster.HostFacts
		line string
		fix  string
		not  []string
	}{
		{"cpu", hostNoCPU, helpNoCPU, helpFixDeleg, []string{"cgroup v1", "unified_cgroup_hierarchy"}},
		{"cgroup v1", hostV1, helpV1, helpFixV1, []string{"Delegate=yes", "user@.service"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := rootlessModel(t, tc.host)

			body, ok := rootlessHelp(m)

			if !ok {
				t.Fatalf("the help has no section %q", rootlessSectionTitle)
			}
			// The first line is the fact, derived from the state of this machine.
			if !strings.HasPrefix(body, tc.line) {
				t.Errorf("the section starts with %q, want the derived line %q first", helpFirstLines(body, 1), tc.line)
			}
			flat := strings.Join(strings.Fields(body), " ")
			iFix, iNever := strings.Index(flat, tc.fix), strings.Index(flat, helpNever)
			if iFix < 0 || iNever < 0 || iFix > iNever {
				t.Errorf("the section lacks the fix %q before %q:\n%s", tc.fix, helpNever, body)
			}
			if got := helpLastLine(body); got != helpNever {
				t.Errorf("the last line is %q, want %q", got, helpNever)
			}
			for _, word := range append(tc.not, "systemd-run") {
				if strings.Contains(body, word) {
					t.Errorf("the section holds %q: the scope command was removed as unsafe, and a cause shows only its own fix", word)
				}
			}
			if toolWord.MatchString(body) {
				t.Errorf("the section names the cluster tool (guard G10): %q", body)
			}
		})
	}
}

func TestTheHelpSaysTheSeveralLimitsThatAreNotDelegated(t *testing.T) {
	m, _ := rootlessModel(t, hostNoLimits)

	body, ok := rootlessHelp(m)

	if !ok {
		t.Fatal("no section")
	}
	const prefix = "N is greyed here: the engine runs without root and "
	const suffix = " are not delegated to your user."
	first := helpFirstLines(body, 1)
	if !strings.HasPrefix(first, prefix) || !strings.HasSuffix(first, suffix) {
		t.Fatalf("the derived line is %q, want %q ... %q", first, prefix, suffix)
	}
	middle := strings.TrimSuffix(strings.TrimPrefix(first, prefix), suffix)
	at := -1
	for _, name := range []string{"CPU", "memory", "process count"} {
		i := strings.Index(middle, name)
		if i < 0 || i < at {
			t.Fatalf("the limits are %q, want CPU, memory and process count in this order", middle)
		}
		at = i
	}
	for _, raw := range []string{"cpuset", "pids", " io"} {
		if strings.Contains(first, raw) {
			t.Errorf("the line holds the engine's word %q", raw)
		}
	}
	if !strings.Contains(strings.Join(strings.Fields(body), " "), helpFixDeleg) || helpLastLine(body) != helpNever {
		t.Errorf("the section lacks the delegation fix or its last line:\n%s", body)
	}
}

// A machine that is fine, or whose facts are unknown, is told it does not apply: no fix, no command, no scare.
func TestTheHelpSaysItDoesNotApplyWhenNothingIsInTheWay(t *testing.T) {
	for name, m := range map[string]Model{
		"rootless with cpu delegated": func() Model { m, _ := rootlessModel(t, hostDelegated); return m }(),
		"rootful":                     func() Model { m, _ := rootlessModel(t, hostRootful); return m }(),
		"unknown facts":               func() Model { m, _ := rootlessModel(t, cluster.HostFacts{}); return m }(),
		"an empty list":               loadedWith(t, newModel(t), prereqOK()),
	} {
		t.Run(name, func(t *testing.T) {
			body, ok := rootlessHelp(m)

			if !ok {
				t.Fatalf("the help has no section %q", rootlessSectionTitle)
			}
			if got := strings.TrimSpace(body); got != helpNone {
				t.Errorf("the section says %q, want exactly %q", got, helpNone)
			}
		})
	}
}

// The line follows the machine: an answer that fixes it takes the cause out, one that breaks it puts it back.
func TestTheHelpLineIsDerivedFromTheLatestAnswer(t *testing.T) {
	m, fake := rootlessModel(t, hostNoCPU)
	if body, _ := rootlessHelp(m); !strings.HasPrefix(body, helpNoCPU) {
		t.Fatalf("setup: the section is %q", body)
	}

	m = feed(t, m, answerOf(fake, rootlessPrereq(hostDelegated)))
	if body, _ := rootlessHelp(m); strings.TrimSpace(body) != helpNone {
		t.Errorf("after the fix the section is %q, want %q", body, helpNone)
	}
	m = feed(t, m, answerOf(fake, rootlessPrereq(hostV1)))
	if body, _ := rootlessHelp(m); !strings.HasPrefix(body, helpV1) {
		t.Errorf("after a cgroup v1 answer the section is %q, want %q first", body, helpV1)
	}
}

// Before any answer the section exists and claims nothing about this machine.
func TestTheHelpBeforeAnyAnswerClaimsNothing(t *testing.T) {
	body, ok := rootlessHelp(newModel(t))

	if !ok {
		t.Fatal("the help has no section before the first answer")
	}
	if strings.Contains(body, "is greyed here") || strings.Contains(body, "Delegate=yes") {
		t.Errorf("the section claims a block before the machine was asked: %q", body)
	}
}

// Rule 114: the keys the section cites (N and ctrl+r) are the view's own. The check tries them in the states of
// the view with the help of a blocked machine.
func TestTheRootlessHelpCitesOnlyKeysTheViewActsOn(t *testing.T) {
	for _, host := range []cluster.HostFacts{hostNoCPU, hostV1} {
		m, _ := rootlessModel(t, host)
		clustersHelpCheck(t).AssertHelpKeysAreBound(t, m.GetHelpContent())
	}
}

// ── Nothing of the engine's words on a surface ───────────────────────────────

// A controller the tool does not need, with a name that reads as an identifier of the machine, is on no surface:
// the sentences name the limits, not what the engine listed.
func TestNoRawControllerReachesASurface(t *testing.T) {
	const word = "canary_ctl"
	log := capturedLog(t)
	m, _ := rootlessModel(t, podmanHost(cluster.KnownYes, 2, word, "memory", "pids"))
	m = feed(t, m, testutil.Resize(80, 24))
	m, _ = press(t, m, keymap.New)

	surfaces := map[string]string{
		"the screen":        stripped(m.Render()),
		"the footer at 80":  stripped(m.RenderFooter(80)),
		"the footer at 160": stripped(m.RenderFooter(160)),
		"the journal":       log.String(),
	}
	help := m.GetHelpContent()
	surfaces["the help"] = help.Description
	for _, b := range help.KeyBindings {
		surfaces["the help"] += "\n" + b.Description
	}
	for _, s := range help.Sections {
		surfaces["the help"] += "\n" + s.Title + "\n" + s.Body
	}
	for _, s := range m.GetShortcuts() {
		surfaces["the header"] += s.Key + " " + s.Description + "\n"
	}
	for what, text := range surfaces {
		if strings.Contains(text, word) {
			t.Errorf("%s holds a word of the engine's controller list", what)
		}
	}
	if m.footer.Text() != footerNoCPU {
		t.Errorf("setup: footer = %q, want %q", m.footer.Text(), footerNoCPU)
	}
}

func helpFirstLines(body string, n int) string {
	lines := strings.SplitN(body, "\n", n+1)
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}
