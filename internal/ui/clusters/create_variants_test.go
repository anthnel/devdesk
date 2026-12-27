package clusters

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-91 (DEVDESK-994), step 3: the checks run once, at the opening, for every (profile, worker count) the
// form can show, and the form reads the variant of the count it has.
//
//	type ProfileChecksMsg struct { Seq int; Warnings [][][]cluster.Warning } // [choice][variant]
//	func variantsOf(c profileChoice) []cluster.Profile     // per worker count (editable), per Kubernetes value (OC-97)
//	func profileChecksCmd(seq int, variants [][]cluster.Profile, caps cluster.Capabilities, facts formFacts) tea.Cmd
//	type formFacts struct { ...; runningNodes int }        // nodes of the clusters counted in running

// plainChoice is a choice of the form on a tool with no Kubernetes table: one value, the profile's images.
func plainChoice(p cluster.Profile) profileChoice {
	return profileChoice{profile: p, images: imageChoicesOf(p.GivesNodeImage(), nil)}
}

// oneVariantEach wraps profiles for profileChecksCmd when a test needs no other worker count. It shares the
// memory of the profiles on purpose: the Cmd must clone them itself.
func oneVariantEach(profiles []cluster.Profile) [][]cluster.Profile {
	out := make([][]cluster.Profile, len(profiles))
	for i, p := range profiles {
		out[i] = []cluster.Profile{p}
	}
	return out
}

// withWarnings replaces the answer of the checks, keeping its shape: perChoice[i] is what every variant of
// the choice i says. A choice with no list given says nothing; a list beyond the choices is ignored.
func withWarnings(msg ProfileChecksMsg, perChoice ...[]cluster.Warning) ProfileChecksMsg {
	out := make([][][]cluster.Warning, len(msg.Warnings))
	for i, variants := range msg.Warnings {
		out[i] = make([][]cluster.Warning, len(variants))
		if i < len(perChoice) {
			for j := range out[i] {
				out[i][j] = perChoice[i]
			}
		}
	}
	msg.Warnings = out
	return msg
}

func rolesProfile(controlPlanes, workers int) cluster.Profile {
	p := cluster.Profile{Name: "p"}
	for range controlPlanes {
		p.Nodes = append(p.Nodes, cluster.NodeSpec{Role: cluster.RoleControlPlane, Image: pinnedRef})
	}
	for range workers {
		p.Nodes = append(p.Nodes, cluster.NodeSpec{Role: cluster.RoleWorker, Image: pinnedRef})
	}
	return p
}

func TestAnEditableProfileHasOneVariantPerWorkerCount(t *testing.T) {
	for _, tc := range []struct {
		name            string
		profile         cluster.Profile
		want            int
		editableWorkers bool
	}{
		{"no node", cluster.Profile{Name: "p"}, cluster.MaxFormWorkers + 1, true},
		{"one control-plane", rolesProfile(1, 0), cluster.MaxFormWorkers + 1, true},
		{"one control-plane, three workers", rolesProfile(1, 3), cluster.MaxFormWorkers + 1, true},
		{"three control-planes", rolesProfile(3, 0), 1, false},
		{"five workers", rolesProfile(1, 5), 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := variantsOf(plainChoice(tc.profile))
			if len(got) != tc.want {
				t.Fatalf("%d variants, want %d", len(got), tc.want)
			}
			for i, v := range got {
				_, workers := v.Topology()
				_, own := tc.profile.Topology()
				want := own
				if tc.editableWorkers {
					want = i
				}
				if workers != want {
					t.Errorf("variant %d has %d workers, want %d", i, workers, want)
				}
			}
		})
	}
}

func TestTheAnswerOfNHasTheShapeOfTheVariants(t *testing.T) {
	cfg := configWith(profileNamed("ha", "control-plane", "control-plane", "control-plane"))
	m, _ := ready(t, cfg)
	_, cmd := formOpened(t, m)

	msg := checksOf(t, cmd)

	var got []int
	for _, variants := range msg.Warnings {
		got = append(got, len(variants))
	}
	if want := []int{cluster.MaxFormWorkers + 1, 1}; !slices.Equal(got, want) {
		t.Errorf("variants per choice = %v, want %v", got, want)
	}
}

func TestAnAnswerThatMissesAVariantIsDropped(t *testing.T) {
	m, _ := ready(t, config.Default())
	m = feed(t, m, testutil.Resize(120, 100))
	m, cmd := formOpened(t, m)
	real := checksOf(t, cmd)
	if len(real.Warnings) != 1 || len(real.Warnings[0]) != cluster.MaxFormWorkers+1 {
		t.Fatalf("setup: the answer is %+v, want one choice of %d variants", real.Warnings, cluster.MaxFormWorkers+1)
	}

	for name, warnings := range map[string][][][]cluster.Warning{
		"one variant short":    {real.Warnings[0][:cluster.MaxFormWorkers]},
		"one variant too many": {append(slices.Clone(real.Warnings[0]), nil)},
		"no variant":           {nil},
	} {
		t.Run(name, func(t *testing.T) {
			got := feed(t, m, ProfileChecksMsg{Seq: real.Seq, Warnings: warnings})
			if got.form.checked() {
				t.Error("the answer was taken: a variant nobody checked would read \"No warnings\"")
			}
		})
	}
	if !feed(t, m, real).form.checked() {
		t.Error("setup: the real answer was not taken")
	}
}

func TestTheSocketTableIsReadOnceForEveryVariant(t *testing.T) {
	calls := useTable(t)
	usePortsLocal(t, true)
	a, b := rolesProfile(1, 0), rolesProfile(1, 1)
	for _, p := range []*cluster.Profile{&a, &b} {
		p.Ports = []cluster.PortMapping{{HostPort: 18080, NodePort: 80}}
	}

	msg := checksOf(t, profileChecksCmd(1, [][]cluster.Profile{variantsOf(plainChoice(a)), variantsOf(plainChoice(b))}, formCaps(), formFacts{}))

	if got := calls.Load(); got != 1 {
		t.Errorf("the socket table was read %d times, want once", got)
	}
	if len(msg.Warnings) != 2 || len(msg.Warnings[1]) != cluster.MaxFormWorkers+1 {
		t.Errorf("answer = %+v, want two choices of %d variants", msg.Warnings, cluster.MaxFormWorkers+1)
	}
}

// Memory that holds a cluster of one node and not of two: the figures are those of cluster.NodeMemory.
func TestOnlyTheVariantsThatNeedMoreMemoryWarn(t *testing.T) {
	const total = 2500 * mebibyte // one node needs 2236 MiB with the floor, two need 2748
	msg := checksOf(t, profileChecksCmd(1, [][]cluster.Profile{variantsOf(plainChoice(rolesProfile(1, 0)))}, formCaps(), formFacts{memTotal: total}))

	if len(msg.Warnings) != 1 || len(msg.Warnings[0]) != cluster.MaxFormWorkers+1 {
		t.Fatalf("answer = %+v, want the four variants", msg.Warnings)
	}
	for workers, ws := range msg.Warnings[0] {
		var want []string
		if workers > 0 {
			want = []string{cluster.LowMemoryWarning(total, 0, workers+1, 0)}
		}
		if got := texts(ws); !slices.Equal(got, want) {
			t.Errorf("%d workers: warnings = %q, want %q", workers, got, want)
		}
	}
}

// The nodes of the running clusters count, not the clusters: a stopped one holds no memory.
func TestTheViewCountsTheNodesOfTheRunningClusters(t *testing.T) {
	const total = 3000 * mebibyte // one other one-node cluster fits (2748 MiB), one of three nodes does not (3772)
	host := cluster.HostFacts{MemTotal: total}

	t.Run("a running cluster of three nodes", func(t *testing.T) {
		row := rowOf(clusterOf("aa", 3, 0), cluster.OriginDevDesk)
		m := resourceModel(t, config.Default(), host, 120, 100, row)
		facts := m.formFacts()
		if facts.running != 1 || facts.runningNodes != 3 {
			t.Errorf("running = %d, runningNodes = %d, want 1 and 3", facts.running, facts.runningNodes)
		}
		if got := facts.clone().runningNodes; got != 3 {
			t.Errorf("clone().runningNodes = %d, want 3", got)
		}
		want := []string{cluster.LowMemoryWarning(total, 1, 1, 2)}
		if got := texts(hostChecks(t, host, row)); !slices.Equal(got, want) {
			t.Errorf("warnings = %q, want %q: Checks.RunningNodes must be the view's count", got, want)
		}
	})
	t.Run("a stopped or partial one is not counted", func(t *testing.T) {
		rows := []ClusterRow{
			rowOf(clusterOf("bb", 0, 3), cluster.OriginDevDesk),
			rowOf(clusterOf("cc", 1, 2), cluster.OriginDevDesk),
		}
		m := resourceModel(t, config.Default(), host, 120, 100, rows...)
		if facts := m.formFacts(); facts.runningNodes != 0 {
			t.Errorf("runningNodes = %d, want 0", facts.runningNodes)
		}
	})
}

// Until the Workers field exists, the form shows the variant of the profile's own count.
func TestTheFormShowsTheVariantOfTheProfilesOwnWorkerCount(t *testing.T) {
	m, _ := ready(t, configWith(profileNamed("two", "control-plane", "worker", "worker")))
	m = feed(t, m, testutil.Resize(120, 100))
	m, cmd := formOpened(t, m)
	msg := checksOf(t, cmd)
	if len(msg.Warnings) != 2 {
		t.Fatalf("setup: %d choices, want 2", len(msg.Warnings))
	}
	for i := range msg.Warnings {
		for j := range msg.Warnings[i] {
			msg.Warnings[i][j] = []cluster.Warning{{Text: "Variant " + strconv.Itoa(i) + "." + strconv.Itoa(j)}}
		}
	}
	m = feed(t, m, msg)

	wantLine(t, m, "Variant 0.0") // the default profile has no worker
	m, _ = press(t, m, "right")
	wantLine(t, m, "Variant 1.2")
}

// Four nodes of one image of another registry say the same two sentences four times: the form says each once
// and counts what it shows. Profile.Warnings keeps one entry per node.
func TestIdenticalWarningsAreShownOnce(t *testing.T) {
	p := profileNamed("same", "control-plane", "worker", "worker", "worker")
	for i := range p.Nodes {
		p.Nodes[i].Image = "registry.example.com/node:1"
	}
	m, _ := ready(t, configWith(p))
	m = feed(t, m, testutil.Resize(120, 100))
	m, cmd := formOpened(t, m)
	msg := checksOf(t, cmd)
	m = feed(t, m, msg)
	m, _ = press(t, m, "right")

	all := texts(msg.Warnings[1][len(msg.Warnings[1])-1])
	distinct := slices.Compact(slices.Sorted(slices.Values(all)))
	if len(all) != 4*len(distinct) || len(distinct) != 2 {
		t.Fatalf("setup: Profile.Warnings gave %q, want two sentences for each of the four nodes", all)
	}

	wantLine(t, m, theme.IconWarning+" Warnings (2)")
	for _, text := range distinct {
		if got := strings.Count(flat(m), text); got != 1 {
			t.Errorf("%q is on screen %d times, want once", text, got)
		}
	}
	m = atButton(t, m)
	if got := m.formStatus().Text; got != "Create anyway — 2 warnings above" {
		t.Errorf("footer = %q, want the count of what is shown", got)
	}
}

// A greyed Workers field overrides nothing: Create sends the nodes of the profile as written.
func TestCreateSendsAGreyedProfileAsWritten(t *testing.T) {
	for name, roles := range map[string][]string{
		"three control-planes": {"control-plane", "control-plane", "control-plane"},
		"five workers":         {"control-plane", "worker", "worker", "worker", "worker", "worker"},
	} {
		t.Run(name, func(t *testing.T) {
			useLane(t)
			useHome(t, t.TempDir(), nil)
			m, fake := ready(t, configWith(profileNamed("big", roles...)))
			m = openedChecked(t, m)
			m, _ = press(t, m, "right")
			m = atButton(t, m)
			_, start, started := submitted(t, m)
			if !started {
				t.Fatalf("Create started nothing: %q", m.footerStatus().Text)
			}
			if created := createdBy(t, startedBy(t, start)); created.Err != nil {
				t.Fatalf("Create failed: %v", created.Err)
			}
			reqs := fake.Requests()
			if len(reqs) != 1 {
				t.Fatalf("%d requests, want 1", len(reqs))
			}
			var got []string
			for _, n := range reqs[0].Profile.Nodes {
				got = append(got, string(n.Role))
			}
			if !slices.Equal(got, roles) {
				t.Errorf("nodes = %q, want the profile as written %q", got, roles)
			}
		})
	}
}
