package cluster_test

import (
	"net/netip"
	"strings"
	"testing"
	"unicode"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-61b3 (DEVDESK-878), step 3.2: the two Warn of resources of the creation form. They are facts of the
// host, so they have no field and come after the Warn of the proxy; they warn and never refuse.
//
//   - Criterion 4: two or more clusters already running say so (a threshold documented, no ceiling: the
//     creation stays permitted whatever their number).
//   - Criterion 3: an engine whose memory the clusters already running and the new one would eat says so.
//     The estimate is the measured one (OC-58 section 8, D197): the engine alone 512 MiB,
//     512 MiB per cluster already there, 700 MiB for the new one, and 1 GiB that must stay free. A Warn
//     when MemTotal - 512 MiB - 512 MiB x others - 700 MiB < 1 GiB, with the memory the engine reports
//     (MemTotal of `info`), the only figure readable for any engine, a remote one included.
//
// Expected production API (internal/cluster/resources.go, profile.go):
//
//	const (
//	    EngineBaselineMemory  = 512 << 20 // OC-58 section 8: 379 to 460 MiB for the engine alone, rounded up
//	    IdleClusterMemory     = 512 << 20 // OC-58 section 8: +474 to +513 MiB per idle one-node cluster
//	    NewClusterMemory      = 700 << 20 // one cluster plus a margin
//	    MemoryFloor           = 1 << 30   // what must stay free
//	    RunningClustersWarnAt = 2         // criterion 4: a Warn, never a cap
//	)
//	func RunningClustersWarning(n int) string          // "2 clusters are already running — memory and CPU may run short"
//	func LowMemoryWarning(total int64, others, newNodes, otherExtraNodes int) string // the last two: OC-91, resources_nodes_test.go
//	type Checks struct { ...; Running, Pending int; MemTotal int64 } // facts of the host, set by the caller
//
// Profile.Warnings adds, after the Warn of the proxy and with no field: the running-clusters sentence (when
// Running >= RunningClustersWarnAt) then the memory sentence (when MemTotal > 0 and the estimate for
// Running+Pending others is short). Pending, the creations of other names queued or under way, count toward
// the memory only: they will occupy it before the new one, but they are not "running" yet. Capabilities.
// ProfileChecks never sets these fields.

const (
	mib = int64(1) << 20
	gib = int64(1) << 30
)

// hostWarn is what Warnings says, with no field, of the resources alone: an empty profile has no warning of
// its own.
func hostWarn(running, pending int, memTotal int64) []string {
	var out []string
	for _, w := range (cluster.Profile{}).Warnings(cluster.Checks{Running: running, Pending: pending, MemTotal: memTotal}) {
		out = append(out, w.Text)
	}
	return out
}

func TestTheResourceConstantsAreTheMeasuredOnes(t *testing.T) {
	for name, tc := range map[string]struct{ got, want int64 }{
		"EngineBaselineMemory":  {int64(cluster.EngineBaselineMemory), 512 * mib},
		"IdleClusterMemory":     {int64(cluster.IdleClusterMemory), 512 * mib},
		"NewClusterMemory":      {int64(cluster.NewClusterMemory), 700 * mib},
		"MemoryFloor":           {int64(cluster.MemoryFloor), gib},
		"RunningClustersWarnAt": {int64(cluster.RunningClustersWarnAt), 2},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %d, want %d", name, tc.got, tc.want)
		}
	}
}

func TestTheResourceSentencesAreTheAgreedOnes(t *testing.T) {
	for _, tc := range []struct {
		n    int
		want string
	}{
		{2, "2 clusters are already running — memory and CPU may run short"},
		{3, "3 clusters are already running — memory and CPU may run short"},
		{50, "50 clusters are already running — memory and CPU may run short"},
	} {
		if got := cluster.RunningClustersWarning(tc.n); got != tc.want {
			t.Errorf("RunningClustersWarning(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
	// The memory sentence says what the engine has, how many clusters already run, the floor and the effect.
	const want = "The engine has 2.5 GiB of memory and 2 clusters already run: a new one may leave less than 1 GiB — the creation may fail or slow this machine down"
	if got := cluster.LowMemoryWarning(5*gib/2, 2, 1, 0); got != want {
		t.Errorf("LowMemoryWarning(2.5 GiB, 2, 0) = %q, want %q", got, want)
	}
	const wantMore = "The engine has 4.0 GiB of memory and 5 clusters already run: a new one may leave less than 1 GiB — the creation may fail or slow this machine down"
	if got := cluster.LowMemoryWarning(4*gib, 5, 1, 0); got != wantMore {
		t.Errorf("LowMemoryWarning(4 GiB, 5, 0) = %q, want %q: the values are the ones given, not constants", got, wantMore)
	}
}

// To confirm with ux: with no cluster (or one) already there the sentence must still read as
// English. A small engine (2 GiB) is short for the new cluster alone.
func TestTheMemorySentenceReadsRightForZeroAndOneCluster(t *testing.T) {
	for _, n := range []int{0, 1} {
		got := cluster.LowMemoryWarning(2*gib, n, 1, 0)
		if !strings.Contains(got, "2.0 GiB") || !strings.Contains(got, "1 GiB") {
			t.Errorf("LowMemoryWarning(2 GiB, %d, 0) = %q, want the memory and the floor in it", n, got)
		}
		for _, wrong := range []string{"0 clusters", "1 clusters"} {
			if strings.Contains(got, wrong) {
				t.Errorf("LowMemoryWarning(2 GiB, %d, 0) = %q: %q is not English", n, got, wrong)
			}
		}
	}
}

// ── Criterion 4: how many clusters run ───────────────────────────────────────

func TestTwoRunningClustersWarnWithTheStorySentence(t *testing.T) {
	const plenty = 64 * 1024 * mib // no memory warning from the machine itself
	for _, tc := range []struct {
		running int
		want    []string
	}{
		{0, nil},
		{1, nil},
		{2, []string{"2 clusters are already running — memory and CPU may run short"}},
		{3, []string{"3 clusters are already running — memory and CPU may run short"}},
		{5, []string{"5 clusters are already running — memory and CPU may run short"}},
	} {
		got := hostWarn(tc.running, 0, plenty)
		if strings.Join(got, "|") != strings.Join(tc.want, "|") {
			t.Errorf("%d running: warnings = %q, want %q", tc.running, got, tc.want)
		}
	}
	// With the facts and no memory known: the number alone speaks.
	if got := hostWarn(2, 0, 0); len(got) != 1 || got[0] != cluster.RunningClustersWarning(2) {
		t.Errorf("2 running, memory unknown: warnings = %q, want the sentence of the story alone", got)
	}
}

// Criterion 4: there is no ceiling. Whatever the number, a creation is a Warn and never a refusal.
func TestNoNumberOfClustersRefusesACreation(t *testing.T) {
	// The profile stays valid and the request stays valid: the facts of the host are not read by Validate.
	p := portProfile(mapping(8080))
	if err := p.Validate(); err != nil {
		t.Fatalf("setup: the profile is refused: %v", err)
	}
	req := validRequest(t)
	req.Profile = p
	if err := req.Validate(); err != nil {
		t.Fatalf("setup: the request is refused: %v", err)
	}
	checks := cluster.Checks{DefaultImage: "docker.io/acme/node", Running: 50, Pending: 5, MemTotal: 256 * mib}
	got := p.Warnings(checks)
	if len(got) != 2 {
		t.Fatalf("Warnings = %+v, want the two resource warnings and nothing else", got)
	}
	for _, w := range got {
		if w.Field != "" {
			t.Errorf("Warning %+v has a field: a fact of the host has none", w)
		}
	}
	if err := p.Validate(); err != nil {
		t.Errorf("the profile is refused after the checks: %v", err)
	}
	// N stays lit on a machine that says 50 clusters and 256 MiB.
	pre := cluster.Assess(cluster.Facts{
		Platform: cluster.PlatformLinux, Caps: readyFake().Caps, Detected: true,
		Tool: cluster.Tool{Path: "/opt/tool/bin/x", Version: "1.0.0"},
		Host: cluster.HostFacts{CPUs: 1, MemTotal: 256 * mib},
	})
	if a := cluster.CreateAvailability(&pre, ""); !a.Enabled() {
		t.Errorf("CreateAvailability = %+v on a small machine, want N lit: a resource shortage is a Warn", a)
	}
}

// ── Criterion 3: the memory ──────────────────────────────────────────────────

func TestTheMemoryWarnFollowsTheMeasuredThreshold(t *testing.T) {
	tests := []struct {
		name    string
		total   int64
		running int
		short   bool
	}{
		// The measured VM: 3 GiB holds two clusters, the third leaves about 0.9 GiB (OC-58 section 8).
		{"3 GiB, none running", 3 * gib, 0, false},
		{"3 GiB, one running", 3 * gib, 1, false},
		{"3 GiB, two running", 3 * gib, 2, true},
		{"3 GiB, three running", 3 * gib, 3, true},
		{"2.9 GiB, none running", 29 * gib / 10, 0, false},
		{"2.9 GiB, one running", 29 * gib / 10, 1, false},
		{"2.9 GiB, two running", 29 * gib / 10, 2, true},
		// A machine of 2 GiB is short for the new cluster alone.
		{"2 GiB, none running", 2 * gib, 0, true},
		// The edges of the formula: short means strictly less than the floor.
		{"none running, exactly enough", 2236 * mib, 0, false},
		{"none running, one byte short", 2236*mib - 1, 0, true},
		{"two running, exactly enough", 3260 * mib, 2, false},
		{"two running, one byte short", 3260*mib - 1, 2, true},
		// A big engine holds many.
		{"16 GiB, ten running", 16 * gib, 10, false},
		{"16 GiB, 27 running", 16 * gib, 27, false},
		{"16 GiB, 28 running", 16 * gib, 28, true},
		// Unknown is not short.
		{"unknown memory, none", 0, 0, false},
		{"unknown memory, many", 0, 12, false},
		{"a negative memory", -1, 4, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var memory []string
			for _, text := range hostWarn(tt.running, 0, tt.total) {
				if strings.Contains(text, "of memory") {
					memory = append(memory, text)
				}
			}
			switch {
			case tt.short && len(memory) != 1:
				t.Fatalf("no memory warning, want one: %q", memory)
			case tt.short && memory[0] != cluster.LowMemoryWarning(tt.total, tt.running, 1, 0):
				t.Errorf("warning = %q, want %q", memory[0], cluster.LowMemoryWarning(tt.total, tt.running, 1, 0))
			case !tt.short && len(memory) != 0:
				t.Errorf("a memory warning where there is room: %q", memory)
			}
		})
	}
}

// H6: a creation of another name that is queued or under way will occupy the memory before the new one, so it
// counts for the memory; it does not run yet, so it does not count for the sentence of criterion 4.
func TestPendingCreationsCountTowardMemoryNotTowardTheSentence(t *testing.T) {
	t.Run("one running and one pending", func(t *testing.T) {
		got := hostWarn(1, 1, 3*gib)
		if want := []string{cluster.LowMemoryWarning(3*gib, 2, 1, 0)}; strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("warnings = %q, want only the memory one for two others", got)
		}
	})
	t.Run("two pending, none running", func(t *testing.T) {
		got := hostWarn(0, 2, 3*gib)
		if want := []string{cluster.LowMemoryWarning(3*gib, 2, 1, 0)}; strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("warnings = %q, want only the memory one: two creations ahead are not two running clusters", got)
		}
	})
	t.Run("one pending is not short on a roomy engine", func(t *testing.T) {
		if got := hostWarn(0, 1, 3*gib); len(got) != 0 {
			t.Errorf("warnings = %q, want none: one other cluster fits in 3 GiB", got)
		}
	})
	t.Run("the sentence counts the running ones only", func(t *testing.T) {
		got := hostWarn(2, 1, 16*gib)
		if want := []string{cluster.RunningClustersWarning(2)}; strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("warnings = %q, want %q", got, want)
		}
	})
	t.Run("both", func(t *testing.T) {
		got := hostWarn(2, 1, 3*gib)
		want := []string{cluster.RunningClustersWarning(2), cluster.LowMemoryWarning(3*gib, 3, 1, 0)}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("warnings = %q, want the sentence of the running ones, then the memory for three others", got)
		}
	})
}

// ── Where they stand ─────────────────────────────────────────────────────────

// The facts of the host have no field and come last, in this order: the credentials of the proxy, a proxy on
// the loopback, the clusters running, the memory. The warnings of the profile, port by port, come before
// them and do not move.
func TestResourceWarningsComeAfterTheProxyOnes(t *testing.T) {
	p := cluster.Profile{
		Nodes:  []cluster.NodeSpec{{Role: cluster.RoleControlPlane, Image: "ghcr.io/x/node:1"}},
		Ports:  []cluster.PortMapping{{HostPort: 80, NodePort: 80, ListenAddress: netip.MustParseAddr("0.0.0.0")}},
		Mounts: []cluster.Mount{{HostPath: "/etc", NodePath: "/etc"}},
	}
	checks := cluster.Checks{
		DefaultImage:   "docker.io/acme/node",
		SensitiveMount: func(string) (string, bool) { return "Mounts the machine's configuration", true },
		PortHolder: func(cluster.PortMapping) (cluster.PortHolder, bool) {
			return cluster.PortHolder{Kind: cluster.HolderMachine}, true
		},
	}
	without := p.Warnings(checks)
	if len(without) < 4 {
		t.Fatalf("setup: the profile has %d warnings, want the image, the address, the port holder and the mount: %+v", len(without), without)
	}

	checks.ProxyCredentials = true
	checks.ProxyLoopback = loopbackFact
	checks.Running, checks.Pending, checks.MemTotal = 2, 1, 3*gib
	got := p.Warnings(checks)

	if len(got) != len(without)+4 {
		t.Fatalf("%d warnings, want %d (the profile's and the four facts of the host): %+v", len(got), len(without)+4, got)
	}
	for i := range without {
		if got[i] != without[i] {
			t.Errorf("warning %d of the profile changed or moved: %+v then %+v", i, without[i], got[i])
		}
	}
	tail := got[len(without):]
	want := []string{
		cluster.WarnProxyCredentials,
		wantLoopbackWarning,
		cluster.RunningClustersWarning(2),
		cluster.LowMemoryWarning(3*gib, 3, 1, 0),
	}
	for i, w := range tail {
		if w.Field != "" || w.Text != want[i] {
			t.Errorf("fact %d = %+v, want %q with no field", i, w, want[i])
		}
	}

	// Without the proxy facts the resource ones are the whole tail, in the same order.
	checks.ProxyCredentials, checks.ProxyLoopback = false, cluster.LoopbackProxy{}
	got = p.Warnings(checks)
	if len(got) != len(without)+2 || got[len(got)-2].Text != want[2] || got[len(got)-1].Text != want[3] {
		t.Errorf("without the proxy facts the tail is %+v, want the running sentence then the memory one", got[len(without):])
	}
}

// The form relies on every warning of the profile having a field and every fact of the host having none.
func TestEveryResourceWarningHasNoField(t *testing.T) {
	for _, w := range (cluster.Profile{}).Warnings(cluster.Checks{Running: 3, Pending: 2, MemTotal: 3 * gib}) {
		if w.Field != "" {
			t.Errorf("%+v has a field", w)
		}
	}
}

// Like the other facts of the host, these are the caller's: a backend knows nothing of this machine.
func TestProfileChecksNeverSetsTheResourceFacts(t *testing.T) {
	caps := cluster.Capabilities{DefaultImage: "docker.io/acme/node", DefaultImagePinned: true}
	for name, sensitive := range map[string]func(string) (string, bool){
		"no reader of mounts": nil,
		"a reader":            func(string) (string, bool) { return "x", true },
	} {
		got := caps.ProfileChecks(sensitive)
		if got.Running != 0 || got.Pending != 0 || got.MemTotal != 0 {
			t.Errorf("%s: ProfileChecks set Running=%d Pending=%d MemTotal=%d", name, got.Running, got.Pending, got.MemTotal)
		}
	}
}

// ── Guard G10 and the text ───────────────────────────────────────────────────

func TestNoResourceSentenceNamesTheTool(t *testing.T) {
	texts := []string{
		cluster.RunningClustersWarning(2), cluster.RunningClustersWarning(9),
		cluster.LowMemoryWarning(3*gib, 2, 1, 0), cluster.LowMemoryWarning(2*gib, 0, 1, 0), cluster.LowMemoryWarning(2*gib, 1, 1, 0),
		cluster.LowMemoryWarning(2*gib, 0, 2, 0), cluster.LowMemoryWarning(3*gib, 2, 4, 0),
		cluster.EvenControlPlanesWarning(2), cluster.EvenControlPlanesWarning(4),
	}
	for _, text := range texts {
		if toolWord.MatchString(text) {
			t.Errorf("%q names the tool (guard G10)", text)
		}
		for _, r := range text {
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
				t.Errorf("%q holds U+%04X", text, r)
			}
		}
		// Only what DevDesk knows is said: a count and the figures it was given, never a machine name or an engine.
		for _, word := range []string{"docker", "podman", "Docker", "Podman"} {
			if strings.Contains(text, word) {
				t.Errorf("%q names an engine (%s): the same sentence serves both", text, word)
			}
		}
	}
}
