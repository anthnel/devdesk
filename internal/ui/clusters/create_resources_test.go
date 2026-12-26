package clusters

import (
	"fmt"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-61b3 (DEVDESK-878), step 3.4: the create form says, with two Warn, that the clusters already running and
// the memory of the engine make a new one risky. They are facts of the host: no field, after the Warn of the
// proxy, before nothing but the warnings of the profile itself, which the form puts after them. They warn and
// never refuse: `N` stays lit and `Create anyway` starts the creation.
//
// What the production code must provide for this package to compile (create_ports.go, create_form.go):
//
//	type formFacts struct {
//	    ...                          // proxy, proxyPort, clusters (OC-61b2)
//	    running   int                // the listed clusters whose state is running (partial and stopped do not count)
//	    pending   int                // the creations of other names queued or under way: inFlight U beingCreated, by name
//	    memTotal  int64              // m.prereq.Host.MemTotal, 0 when unknown
//	}
//
// Model.formFacts() fills them in Update from what the model holds (the list, inFlight, the registry copy and
// the prerequisites): it reads no file and asks no engine. profileChecksCmd hands them to cluster.Checks
// (Running, Pending, MemTotal). A creation that is in flight in this view AND shown by the registry is one
// creation, counted once: a name is pending once.

const (
	mebibyte = int64(1) << 20
	gibibyte = int64(1) << 30
	roomy    = 64 * gibibyte // an engine with room for any number of clusters
)

// hostPrereq is the verdict of a Linux machine with a tool of the tested version and the facts of an engine.
func hostPrereq(host cluster.HostFacts) cluster.Prerequisites {
	return cluster.Assess(cluster.Facts{
		Platform: cluster.PlatformLinux, Caps: formCaps(), Detected: true,
		Tool: cluster.Tool{Path: toolPath, Version: toolVersion}, Host: host,
	})
}

// runningRows are n listed clusters that run, named c01, c02...
func runningRows(n int) []ClusterRow {
	rows := make([]ClusterRow, n)
	for i := range rows {
		rows[i] = rowOf(clusterOf(fmt.Sprintf("c%02d", i+1), 1, 0), cluster.OriginDevDesk)
	}
	return rows
}

// resourceModel is a model that lists rows on an engine with the facts given, at the given size.
func resourceModel(t *testing.T, cfg *config.Config, host cluster.HostFacts, width, height int, rows ...ClusterRow) Model {
	t.Helper()
	m := readyWith(t, cfg, formBackend(), hostPrereq(host), rows...)
	return feed(t, m, testutil.Resize(width, height))
}

// hostChecks is what the checks say, for the default profile, of an engine and a list.
func hostChecks(t *testing.T, host cluster.HostFacts, rows ...ClusterRow) []cluster.Warning {
	t.Helper()
	m := resourceModel(t, config.Default(), host, 120, 100, rows...)
	_, cmd := formOpened(t, m)
	return checksOf(t, cmd).Warnings[0][0]
}

func texts(ws []cluster.Warning) []string {
	var out []string
	for _, w := range ws {
		out = append(out, w.Text)
	}
	return out
}

const (
	twoRunning = "2 clusters are already running — memory and CPU may run short"
	memoryMark = "of memory"
)

// ── What the form copies in Update ───────────────────────────────────────────

func TestTheFormCountsTheRunningClustersOfTheList(t *testing.T) {
	rows := []ClusterRow{
		rowOf(clusterOf("aa", 2, 0), cluster.OriginDevDesk), // running: every node runs
		rowOf(clusterOf("bb", 1, 0), cluster.OriginOther),   // running, not made by DevDesk: still the engine's memory
		rowOf(clusterOf("cc", 1, 1), cluster.OriginDevDesk), // partial
		rowOf(clusterOf("dd", 0, 2), cluster.OriginDevDesk), // stopped
	}
	m := resourceModel(t, config.Default(), cluster.HostFacts{MemTotal: roomy}, 120, 100, rows...)

	facts := m.formFacts()
	if facts.running != 2 {
		t.Errorf("running = %d, want 2: only a cluster whose every node runs counts, not a partial or a stopped one", facts.running)
	}
	if facts.pending != 0 {
		t.Errorf("pending = %d, want 0", facts.pending)
	}
	if facts.memTotal != roomy {
		t.Errorf("memTotal = %d, want the engine's %d", facts.memTotal, roomy)
	}

	got := hostChecks(t, cluster.HostFacts{MemTotal: roomy}, rows...)
	if want := []string{twoRunning}; strings.Join(texts(got), "|") != strings.Join(want, "|") {
		t.Errorf("warnings = %q, want %q", texts(got), want)
	}
	for _, w := range got {
		if w.Field != "" {
			t.Errorf("%+v has a field: the clusters running are a fact of the host", w)
		}
	}
}

func TestOneRunningClusterOrNoneSaysNothingOfTheirNumber(t *testing.T) {
	for _, n := range []int{0, 1} {
		got := hostChecks(t, cluster.HostFacts{MemTotal: roomy}, runningRows(n)...)
		if len(got) != 0 {
			t.Errorf("%d running: warnings = %q, want none", n, texts(got))
		}
	}
}

func TestTheFactsAreCopiedInUpdateWithoutAskingAnyone(t *testing.T) {
	fake := formBackend()
	m := readyOn(t, config.Default(), fake, runningRows(3)...)
	m, _ = step(t, m, answerOf(fake, hostPrereq(cluster.HostFacts{CPUs: 4, MemTotal: 3 * gibibyte})))
	listed := fake.ListCalls()

	facts := m.formFacts()

	if fake.ListCalls() != listed {
		t.Error("formFacts read the list of the backend: it must copy what the model holds")
	}
	if facts.running != 3 || facts.memTotal != 3*gibibyte {
		t.Errorf("facts = running %d, memTotal %d, want 3 and 3 GiB", facts.running, facts.memTotal)
	}
	// The copy is the Cmd's: a later change of the model does not reach it.
	cloned := facts.clone()
	if cloned.running != 3 || cloned.memTotal != 3*gibibyte || cloned.pending != facts.pending {
		t.Errorf("clone() = %+v, want the same facts", cloned)
	}
}

// profileChecksCmd hands the facts to the checks as they are.
func TestTheChecksReadTheFactsTheFormGaveThem(t *testing.T) {
	m := resourceModel(t, config.Default(), cluster.HostFacts{}, 120, 100)
	profiles := []cluster.Profile{cluster.DefaultProfile(formCaps(), cluster.Tool{Path: toolPath, Version: toolVersion})}
	facts := formFacts{running: 2, pending: 1, memTotal: 3 * gibibyte}

	msg := checksOf(t, profileChecksCmd(7, oneVariantEach(profiles), m.prereq.Caps, facts))

	want := []string{twoRunning, cluster.LowMemoryWarning(3*gibibyte, 3, 1, 0)}
	if got := texts(msg.Warnings[0][0]); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("warnings = %q, want the clusters running then the memory for three others", got)
	}
}

// ── Memory ───────────────────────────────────────────────────────────────────

func TestTheMemoryWarnComesFromTheEnginesMemory(t *testing.T) {
	for _, tc := range []struct {
		name    string
		total   int64
		running int
		want    bool
	}{
		{"3 GiB, none running", 3 * gibibyte, 0, false},
		{"3 GiB, one running", 3 * gibibyte, 1, false},
		{"3 GiB, two running", 3 * gibibyte, 2, true},
		{"2 GiB, none running", 2 * gibibyte, 0, true},
		{"16 GiB, five running", 16 * gibibyte, 5, false},
		{"unknown memory, five running", 0, 5, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var memory []string
			for _, text := range texts(hostChecks(t, cluster.HostFacts{CPUs: 4, MemTotal: tc.total}, runningRows(tc.running)...)) {
				if strings.Contains(text, memoryMark) {
					memory = append(memory, text)
				}
			}
			if tc.want && (len(memory) != 1 || memory[0] != cluster.LowMemoryWarning(tc.total, tc.running, 1, 0)) {
				t.Errorf("memory warnings = %q, want %q", memory, cluster.LowMemoryWarning(tc.total, tc.running, 1, 0))
			}
			if !tc.want && len(memory) != 0 {
				t.Errorf("memory warnings = %q, want none", memory)
			}
		})
	}
}

// Criterion 5: not knowing is not knowing it is short. An engine that said nothing gives no memory Warn,
// however many clusters run, and the number of clusters still speaks.
func TestUnknownMemoryShowsNoMemoryWarn(t *testing.T) {
	fake := formBackend()
	m := feed(t, readyOn(t, config.Default(), fake, runningRows(5)...), testutil.Resize(120, 100)) // formPrereq: no facts
	_, cmd := formOpened(t, m)

	got := texts(checksOf(t, cmd).Warnings[0][0])

	if want := []string{"5 clusters are already running — memory and CPU may run short"}; strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("warnings = %q, want only the number of clusters", got)
	}
}

// H6: a creation of another name that is queued or under way takes the memory before this one. A creation
// the view started and the registry shows is ONE creation: a name is pending once.
func TestACreationInFlightCountsTowardMemory(t *testing.T) {
	const total = 3500 * mebibyte // room for two others (3260 MiB) and not for three (3772 MiB)
	host := cluster.HostFacts{MemTotal: total}
	rows := runningRows(1)
	fake := formBackend()

	t.Run("none: one cluster runs and there is room", func(t *testing.T) {
		if got := hostChecks(t, host, rows...); len(got) != 0 {
			t.Fatalf("setup: warnings = %q, want none for one cluster on 3500 MiB", texts(got))
		}
	})
	t.Run("a creation of another name in flight", func(t *testing.T) {
		m := resourceModel(t, config.Default(), host, 120, 100, rows...)
		m, _ = startOf(t, m, confirmedFor(t, fake, "other", profileFor("other")))
		if got := m.formFacts().pending; got != 1 {
			t.Fatalf("pending = %d, want 1", got)
		}
		_, cmd := formOpened(t, m)
		got := texts(checksOf(t, cmd).Warnings[0][0])
		// Two others are there (one running, one coming): room on 3500 MiB, so nothing yet; the memory is
		// counted, not the sentence.
		if len(got) != 0 {
			t.Errorf("warnings = %q, want none: two others fit in 3500 MiB", got)
		}
	})
	t.Run("a second one in flight tips it", func(t *testing.T) {
		m := resourceModel(t, config.Default(), host, 120, 100, rows...)
		m, _ = startOf(t, m, confirmedFor(t, fake, "other", profileFor("other")))
		m, _ = startOf(t, m, confirmedFor(t, fake, "third", profileFor("third")))
		_, cmd := formOpened(t, m)
		got := texts(checksOf(t, cmd).Warnings[0][0])
		if want := []string{cluster.LowMemoryWarning(total, 3, 1, 0)}; strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("warnings = %q, want the memory warning for three others and no sentence about clusters running (one runs)", got)
		}
	})
	t.Run("in flight and in the registry is one creation", func(t *testing.T) {
		m := resourceModel(t, config.Default(), host, 120, 100, rows...)
		m, _ = startOf(t, m, confirmedFor(t, fake, "other", profileFor("other")))
		reg := newRegistryAt(startAt)
		reg.start(reg.provision(ctxName, "other"), "other")
		m = feed(t, m, reg.changed(ctxName))
		if got := m.formFacts().pending; got != 1 {
			t.Errorf("pending = %d, want 1: the same name, in flight and in the registry, is counted once", got)
		}
		_, cmd := formOpened(t, m)
		if got := texts(checksOf(t, cmd).Warnings[0][0]); len(got) != 0 {
			t.Errorf("warnings = %q, want none: counted twice it would say three others and warn", got)
		}
	})
}

// A creation of another view of the same engine (the registry shows it, this view did not start it) counts
// too, whatever the context: the cluster lives on the engine.
func TestACreationOfTheRegistryCountsWhateverTheContext(t *testing.T) {
	m := resourceModel(t, config.Default(), cluster.HostFacts{MemTotal: 3 * gibibyte}, 120, 100, runningRows(1)...)
	reg := newRegistryAt(startAt)
	reg.provision("another-context", "elsewhere") // queued, not started
	reg.start(reg.provision(ctxName, "here"), "here")
	m = feed(t, m, reg.changed(ctxName))

	facts := m.formFacts()

	if facts.pending != 2 {
		t.Errorf("pending = %d, want 2: both creations, queued or running, whatever the context", facts.pending)
	}
	_, cmd := formOpened(t, m)
	got := texts(checksOf(t, cmd).Warnings[0][0])
	if want := []string{cluster.LowMemoryWarning(3*gibibyte, 3, 1, 0)}; strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("warnings = %q, want the memory warning for three others", got)
	}
}

// A deletion under way is not a creation: it takes nothing the new cluster will need.
func TestADeletionIsNotAPendingCreation(t *testing.T) {
	m := resourceModel(t, config.Default(), cluster.HostFacts{MemTotal: 3 * gibibyte}, 120, 100, runningRows(1)...)
	reg := newRegistryAt(startAt)
	reg.startDeleted(reg.deletion(ctxName, "old"), "old")
	m = feed(t, m, reg.changed(ctxName))

	if got := m.formFacts().pending; got != 0 {
		t.Errorf("pending = %d, want 0: a deletion is not a creation", got)
	}
}

// ── What the form says and permits ───────────────────────────────────────────

func TestTheResourceWarningsAreOnScreenForEveryProfileAndNeverRefuse(t *testing.T) {
	cfg := configWith(pinnedProfile("ci"))
	// An engine that is nearly full and fifty clusters running: all of it is a Warn.
	m := resourceModel(t, cfg, cluster.HostFacts{CPUs: 1, MemTotal: 256 * mebibyte}, 120, 100, runningRows(50)...)
	m, cmd := formOpened(t, m)
	msg := checksOf(t, cmd)
	if len(msg.Warnings) != 2 {
		t.Fatalf("Warnings has %d entries, want one per choice (default, ci)", len(msg.Warnings))
	}
	wantTexts := []string{"50 clusters are already running — memory and CPU may run short", cluster.LowMemoryWarning(256*mebibyte, 50, 1, 0)}
	for i, variants := range msg.Warnings {
		ws := variants[0]
		if strings.Join(texts(ws), "|") != strings.Join(wantTexts, "|") {
			t.Errorf("Warnings[%d] = %q, want the two resource warnings", i, texts(ws))
		}
	}
	m = feed(t, m, msg)

	for _, profile := range []string{"default", "ci"} {
		wantLine(t, m, theme.IconWarning+" Warnings (2)")
		for _, text := range wantTexts {
			if !strings.Contains(flat(m), text) {
				t.Errorf("%s: %q is not on screen:\n%s", profile, text, bodyText(m))
			}
		}
		if !strings.Contains(buttonLine(m), "Create anyway") {
			t.Errorf("%s: button = %q, want Create anyway", profile, buttonLine(m))
		}
		m, _ = press(t, m, "right")
	}
	m = atButton(t, m)
	if got, want := m.footerStatus().Text, "Create anyway — 2 warnings above"; got != want {
		t.Errorf("footer on the button = %q, want %q", got, want)
	}
	if _, _, started := submitted(t, m); !started {
		t.Errorf("Create anyway started nothing (footer %q): a resource warning must not refuse", m.footerStatus().Text)
	}
}

// Criterion 4: `N` itself does not depend on how many clusters run or how little memory there is.
func TestResourceWarningsLeaveNAndCreateAlone(t *testing.T) {
	m := resourceModel(t, config.Default(), cluster.HostFacts{CPUs: 1, MemTotal: 256 * mebibyte}, 120, 30, runningRows(50)...)
	if a := m.createAvailability(); !a.Enabled() {
		t.Errorf("createAvailability() = %+v with 50 running and 256 MiB, want N lit", a)
	}
	if m.createAvailability().Reason != "" {
		t.Error("N carries a reason")
	}
	m, _ = formOpened(t, m)
	if m.form == nil {
		t.Fatal("N did not open the form")
	}
}

// Docker and Podman: the same facts, the same warnings, nothing greyed for either.
func TestTheSameWarningsForBothEngines(t *testing.T) {
	var want []string
	for i, name := range []string{"docker", "podman"} {
		host := cluster.HostFacts{Engine: name, CPUs: 4, MemTotal: 3 * gibibyte}
		got := texts(hostChecks(t, host, runningRows(2)...))
		if i == 0 {
			want = got
			if len(want) != 2 {
				t.Fatalf("setup: warnings = %q, want the two resource ones", got)
			}
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%s: warnings = %q, want the ones of the other engine %q", name, got, want)
		}
		for _, text := range got {
			for _, word := range []string{"docker", "podman", "Docker", "Podman", name} {
				if strings.Contains(text, word) {
					t.Errorf("%s: %q names the engine", name, text)
				}
			}
		}
		m := resourceModel(t, config.Default(), host, 120, 30, runningRows(2)...)
		if a := m.createAvailability(); !a.Enabled() {
			t.Errorf("%s: N is %+v, want it lit", name, a)
		}
	}
}

// ── Where they stand on screen ───────────────────────────────────────────────

// The facts of the host come first, in this order (proxy credentials, proxy on the loopback, the clusters
// running, the memory), and the warnings of the profile, port by port, after them: the partition by an empty
// Field of OC-63b, unchanged.
func TestResourceWarningsComeAfterTheProxyOnesAndBeforeThoseOfTheProfile(t *testing.T) {
	cfg := configWith(portsProfile("web", published(18443)))
	m := resourceModel(t, cfg, cluster.HostFacts{CPUs: 2, MemTotal: 3 * gibibyte}, 120, 100, runningRows(2)...)
	useTable(t, listener("tcp", "127.0.0.1", 18443)) // the port of the profile is held: a warning of the profile
	useProxy(t, proxyOf(map[string]string{"HTTPS_PROXY": "http://user:s3cr3t@127.0.0.1:3128"}))
	m, cmd := formOpened(t, m)
	msg := checksOf(t, cmd)
	m = feed(t, m, msg)
	m, _ = press(t, m, "right") // the profile of the user

	text := flat(m)
	order := []string{
		cluster.WarnProxyCredentials,
		"points at this machine",
		twoRunning,
		cluster.LowMemoryWarning(3*gibibyte, 2, 1, 0),
		"Port 18443 is already in use on this machine",
	}
	last := -1
	for _, want := range order {
		i := strings.Index(text, want)
		if i < 0 {
			t.Fatalf("%q is not on screen:\n%s", want, bodyText(m))
		}
		if i <= last {
			t.Errorf("%q is at %d, before the end of the previous warning (%d): want credentials, loopback, running, memory, then the profile's own", want, i, last)
		}
		last = i
	}
	wantLine(t, m, theme.IconWarning+" Warnings (5)")
	if got, want := atButton(t, m).footerStatus().Text, "Create anyway — 5 warnings above"; got != want {
		t.Errorf("footer = %q, want %q: the count follows every warning", got, want)
	}
}

// 80 columns: a warning wraps, it is never cut, and no row is wider than the frame less its borders.
func TestTheResourceWarningsWrapAt80Columns(t *testing.T) {
	m := resourceModel(t, config.Default(), cluster.HostFacts{CPUs: 2, MemTotal: 5 * gibibyte / 2}, 80, 60, runningRows(2)...)
	m = openedChecked(t, m)

	for _, want := range []string{twoRunning, cluster.LowMemoryWarning(5*gibibyte/2, 2, 1, 0)} {
		if !strings.Contains(flat(m), want) {
			t.Errorf("the sentence is cut or missing at 80 columns: %q\n%s", want, bodyText(m))
		}
	}
	for i, line := range bodyOf(m) {
		if w := lineWidth(line); w > 78 {
			t.Errorf("row %d is %d cells wide, over the 78 the viewport has: %q", i, w, strings.TrimRight(line, " "))
		}
	}
	// The long one really wrapped: it does not fit one row, so it needs more than one line.
	long := cluster.LowMemoryWarning(5*gibibyte/2, 2, 1, 0)
	if lineWidth(long) <= 78 {
		t.Fatalf("setup: the sentence (%d cells) fits one row at 80 columns", lineWidth(long))
	}
	if got := strings.Count(bodyText(m), "\n"); got < 3 {
		t.Errorf("the body has %d lines: the long warning did not wrap", got)
	}
}

// The window of a small terminal still reaches the button with resource warnings above it.
func TestTheResourceWarningsDoNotHideTheButton(t *testing.T) {
	m := resourceModel(t, config.Default(), cluster.HostFacts{CPUs: 2, MemTotal: 5 * gibibyte / 2}, 80, 24, runningRows(2)...)
	m = openedChecked(t, m)
	m = atButton(t, m)
	if !strings.Contains(buttonLine(m), "Create anyway") {
		t.Errorf("at 80x24 the button is not reachable or not Create anyway: %q", buttonLine(m))
	}
}

// ── What stays out of the surfaces ───────────────────────────────────────────

// The facts are a count and a figure the user's own engine gave. The engine's name, a machine name or any
// text of its answer is on no surface of the form, and opening the form with these warnings logs nothing.
func TestResourceFactsAreOnlyNumbersOnTheSurfaces(t *testing.T) {
	const canaryHost = "canary-host.invalid"
	logs := capturedLog(t)
	host := cluster.HostFacts{Engine: "docker", CPUs: 6, MemTotal: 3 * gibibyte}
	m := resourceModel(t, config.Default(), host, 120, 100, runningRows(2)...)
	m = openedChecked(t, m)
	m = atButton(t, m)

	for what, surface := range map[string]string{
		"body":   bodyText(m),
		"footer": stripped(m.RenderFooter(160)),
		"status": m.footerStatus().Text,
		"title":  m.GetTitle(),
	} {
		for _, word := range []string{canaryHost, "Docker", "Podman", "podman", "6 CPU", "cpus"} {
			if strings.Contains(surface, word) {
				t.Errorf("the %s holds %q:\n%s", what, word, surface)
			}
		}
	}
	if strings.Contains(strings.ToLower(bodyText(m)), "docker") {
		t.Error("the form names the engine")
	}
	if got := logs.String(); strings.Contains(got, "memory") || strings.Contains(got, "ERROR") {
		t.Errorf("opening the form wrote to the journal: %q", got)
	}
}

// ── The help ─────────────────────────────────────────────────────────────────

// Rule 114: the help says what the new warnings are and that they do not refuse.
func TestTheHelpSaysWhatTheResourceWarningsAre(t *testing.T) {
	body := strings.ToLower(strings.Join(strings.Fields(creatingSection(t)), " "))
	for _, want := range []string{
		"already running", // two or more clusters running
		"memory",          // the engine's memory
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the section \"Creating a cluster\" does not mention %q:\n%s", want, body)
		}
	}
	if !strings.Contains(body, "not a refusal") && !strings.Contains(body, "never a refusal") && !strings.Contains(body, "does not stop") {
		t.Errorf("the section does not say that the resource warnings do not refuse a creation:\n%s", body)
	}
}
