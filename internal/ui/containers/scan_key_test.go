package containers

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/shared"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	ociresources "github.com/anthnel/devdesk/internal/ui/oci_resources"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-46 (DEVDESK-857), criteria 1, 4 and 5: `S` scans the image of the selected container.
//
//   - `S` is the key of the scan everywhere (keymap.Scan, the Images tab already uses it); it is
//     advertised, greyed with its reason (Rule 130) and pressing it greyed says why at level
//     Warn and starts nothing;
//   - the guard is the one of the Images tab, fed by the same router detection
//     (shared.ScanToolsMsg): no scanner for an image, the engine's socket missing for a Trivy
//     that runs in a container, a scan already running on that image. The wording is the one
//     the Images tab says, written out below; the greying of S of the OCI view is compared too;
//   - `S` does not scan in this view: it asks the OCI view, through the router, to run its own
//     action (ociresources.ContainerImageScanRequestedMsg), so there is one implementation of
//     the scan, one guard, and `:jobs` shows it. This view issues no engine call for it;
//   - a scan under way changes nothing in the row: the dot stays the container's (criterion 5).
//
// The engine is the test binary answering as docker or podman (fakecli, strict), on both
// engines (forEachEngine). No test here calls t.Parallel.

// The sentences of the Images tab (oci_resources/availability.go), written out: the two views
// must say the same thing.
const (
	ociReasonNoScanner    = "Nothing can scan an image — install Trivy, or check scan settings"
	ociReasonImageScanned = "This image is being scanned"
)

// containerTrivy is a detection where Trivy runs in a container, with or without the engine's
// socket mounted into it.
func containerTrivy(socket string) *scan.Report {
	return &scan.Report{
		Tools:           map[scan.ToolID]scan.ToolStatus{scan.ToolTrivy: {Available: true, Source: scan.ToolSourceContainer}},
		EngineAvailable: true,
		ImageScanSocket: socket,
	}
}

// binaryTrivy is a detection where Trivy is a binary of the machine.
func binaryTrivy() *scan.Report {
	return &scan.Report{
		Tools: map[scan.ToolID]scan.ToolStatus{scan.ToolTrivy: {Available: true, Source: scan.ToolSourceBinary, Binary: "/usr/bin/trivy"}},
	}
}

// scanReady is the view with one selected container whose image ID is known, told what the
// router detected.
func scanReady(t *testing.T, report *scan.Report) Model {
	t.Helper()
	cs, ids, entries := scanFixtures()
	m := scanned(t, 160, ids, entries, cs...)
	m = selectNamed(t, m, "web1")
	return feed(t, m, shared.ScanToolsMsg{Report: report})
}

func scanShortcut(m Model) (advertised, disabled bool) {
	return testutil.HasShortcut(m.GetShortcuts(), keymap.Scan), testutil.ShortcutDisabled(m.GetShortcuts(), keymap.Scan)
}

// ── Criterion 1: S asks the OCI view for the scan of the image of the row ────

func TestSAsksTheOCIViewToScanTheImageOfTheSelectedContainer(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := installEngine(t, shape)
		for name, report := range map[string]*scan.Report{
			"before the detection has answered":  nil,
			"trivy as a binary":                  binaryTrivy(),
			"trivy in a container with a socket": containerTrivy("/var/run/docker.sock"),
		} {
			t.Run(name, func(t *testing.T) {
				m := scanReady(t, report)
				if advertised, disabled := scanShortcut(m); !advertised || disabled {
					t.Fatalf("S advertised = %v, greyed = %v, want advertised and active", advertised, disabled)
				}

				next, cmd := step(t, m, testutil.Key(keymap.Scan))

				msg, ok := testutil.MsgOf[ociresources.ContainerImageScanRequestedMsg](cmd)
				if !ok {
					t.Fatalf("S produced %T, want an ociresources.ContainerImageScanRequestedMsg", testutil.Msg(cmd))
				}
				if want := (ociresources.ContainerImageScanRequestedMsg{Image: "nginx:1.27", ImageID: idImgA}); msg != want {
					t.Errorf("the request is %+v, want %+v: the image of the row as ps prints it, and the ID the engine reported for the container", msg, want)
				}
				if next.footer.IsSet() {
					t.Errorf("S said %q: the scan's progress goes to :jobs, not to this footer", next.footer.Text())
				}
				for _, other := range testutil.Msgs(cmd) {
					if _, same := other.(ociresources.ContainerImageScanRequestedMsg); !same {
						if _, timer := other.(sharedcomponents.ClearFooterMsg); !timer {
							t.Errorf("S also produced %T", other)
						}
					}
				}
				if calls := fake.Invocations(); len(calls) != 0 {
					t.Errorf("S reached the engine from this view: %v (the scan is the OCI view's, and the row needs no call)", calls)
				}
			})
		}
	})
}

// The request names the image of the row under the cursor, not the first one.
func TestSScansTheRowUnderTheCursor(t *testing.T) {
	cs, ids, entries := scanFixtures()
	m := scanned(t, 160, ids, entries, cs...)
	m = selectNamed(t, m, "api1")

	_, cmd := step(t, m, testutil.Key(keymap.Scan))

	msg, ok := testutil.MsgOf[ociresources.ContainerImageScanRequestedMsg](cmd)
	if !ok {
		t.Fatalf("S produced %T", testutil.Msg(cmd))
	}
	if msg.Image != "redis:7" || msg.ImageID != idImgC {
		t.Errorf("the request is %+v, want redis:7 and its ID", msg)
	}
}

// ── Criterion 4: the guard of the Images tab, and its reason ─────────────────

// A table of detections: S greyed or active, and the sentence pressing it says. The reasons are
// the Images tab's; the socket sentence is the one scan.Report.ImageScanBlocked gives the
// pinned engine.
func TestSIsGreyedWithTheReasonOfTheImagesTab(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		name := shape.Name
		socketGone := name + " socket not found — run `" + name + " system service` or set a Trivy server"
		cases := []struct {
			label      string
			report     *scan.Report
			wantGreyed bool
			reason     string
		}{
			{"nothing detected", &scan.Report{Tools: map[scan.ToolID]scan.ToolStatus{}}, true, ociReasonNoScanner},
			{"trivy in a container, no socket", containerTrivy(""), true, socketGone},
			{"trivy in a container, socket there", containerTrivy("/var/run/docker.sock"), false, ""},
			{"trivy as a binary", binaryTrivy(), false, ""},
			{"nothing has answered yet", nil, false, ""},
		}
		fake := installEngine(t, shape)
		for _, tc := range cases {
			t.Run(tc.label, func(t *testing.T) {
				m := scanReady(t, tc.report)
				advertised, greyed := scanShortcut(m)
				if !advertised {
					t.Fatal("S is not advertised: an entry is greyed out, never removed (Rule 130)")
				}
				if greyed != tc.wantGreyed {
					t.Fatalf("S greyed = %v, want %v", greyed, tc.wantGreyed)
				}
				got := press(t, m, keymap.Scan)
				if !tc.wantGreyed {
					return
				}
				footerIsExactly(t, got.model, sharedcomponents.LevelWarning, tc.reason)
				if !got.hasTimer {
					t.Error("the refusal has no timer: it would never disappear")
				}
				if got.acted {
					t.Error("S, greyed, started something")
				}
				if calls := fake.Invocations(); len(calls) != 0 {
					t.Errorf("a greyed S reached the engine: %v", calls)
				}
			})
		}
	})
}

// "As in OCI": the same detection greys S in the Images tab and here, in every state of the
// table above. The OCI view is driven through its own messages, the way the router does.
func TestSIsGreyedExactlyWhenTheImagesTabGreysIt(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for label, report := range map[string]*scan.Report{
			"nothing detected": {Tools: map[scan.ToolID]scan.ToolStatus{}},
			"no socket":        containerTrivy(""),
			"socket":           containerTrivy("/var/run/docker.sock"),
			"binary":           binaryTrivy(),
			"not detected yet": nil,
		} {
			t.Run(label, func(t *testing.T) {
				oci := ociresources.New(config.Default())
				var model tea.Model = oci
				for _, msg := range []tea.Msg{
					ociresources.ImagesListMsg{Images: []docker.Image{{ID: "sha256:abc", Repository: "nginx", Tag: "1.27"}}},
					shared.ScanToolsMsg{Report: report},
				} {
					model, _ = model.Update(msg)
				}
				ociView, ok := model.(ociresources.Model)
				if !ok {
					t.Fatalf("the OCI view is %T", model)
				}
				if !testutil.HasShortcut(ociView.GetShortcuts(), keymap.Scan) {
					t.Fatal("setup: the Images tab does not advertise S")
				}
				want := testutil.ShortcutDisabled(ociView.GetShortcuts(), keymap.Scan)

				_, got := scanShortcut(scanReady(t, report))
				if got != want {
					t.Errorf("S greyed = %v here and %v in the Images tab, for the same detection", got, want)
				}
			})
		}
	})
}

// Greyed without a row, with the sentence of the other keys (OC-31): the footer says why and
// nothing starts.
func TestSIsGreyedWithoutARowAndSaysSo(t *testing.T) {
	m := feed(t, newTestModel(t), shared.ScanToolsMsg{Report: binaryTrivy()})
	advertised, greyed := scanShortcut(m)
	if !advertised || !greyed {
		t.Fatalf("S advertised = %v, greyed = %v, want advertised and greyed", advertised, greyed)
	}
	got := press(t, m, keymap.Scan)
	footerIsExactly(t, got.model, sharedcomponents.LevelWarning, reasonNoContainer)
	if got.acted {
		t.Error("S with no row started something")
	}
}

// A container whose image is already being scanned (by this view's request, by the Images tab,
// by `:sec` or by an agent: the registry knows) greys S with the Images tab's sentence, so a
// second scan cannot write the same cache entry. A scan of another image greys nothing.
func TestSIsGreyedWhileThatImageIsBeingScanned(t *testing.T) {
	m := scanReady(t, binaryTrivy())
	scanning := func(target string, state jobs.ItemState) jobs.ChangedMsg {
		run := jobs.NewRun(jobs.KindScan, command.ViewOCIResources, "", "images", target)
		run.Items[0].State = state
		return jobs.ChangedMsg{Runs: []jobs.Run{run}}
	}

	for _, state := range []jobs.ItemState{jobs.ItemQueued, jobs.ItemRunning} {
		busy := feed(t, m, scanning("nginx:1.27", state))
		if _, greyed := scanShortcut(busy); !greyed {
			t.Errorf("S is active while its image is %s", state)
		}
		footerIsExactly(t, press(t, busy, keymap.Scan).model, sharedcomponents.LevelWarning, ociReasonImageScanned)
	}

	elsewhere := feed(t, m, scanning("redis:7", jobs.ItemRunning))
	if _, greyed := scanShortcut(elsewhere); greyed {
		t.Error("S is greyed by the scan of another image")
	}
	settled := feed(t, m, scanning("nginx:1.27", jobs.ItemDone))
	if _, greyed := scanShortcut(settled); greyed {
		t.Error("S is greyed by a scan that is over")
	}
}

// ── Criterion 5: the dot of the row stays the container's ────────────────────

// A scan that runs on the image of a container changes nothing in the row of that container: not
// the activity column, and not any other cell either (the scan's progress is in :jobs and on the
// Images tab). Compared on the exact rendered row, on a running and on a failed container.
func TestAScanUnderWayDoesNotChangeTheRowOfItsContainers(t *testing.T) {
	failed := scanContainer("c5", "boom1", "nginx:1.27")
	failed.State = "exited"
	failed.Facts = facts(137)
	cs, ids, entries := scanFixtures()
	cs = append(cs, failed)
	ids[failed.ID] = idImgA
	m := scanned(t, 300, ids, entries, cs...)

	run := jobs.NewRun(jobs.KindScan, command.ViewOCIResources, "", "images", "nginx:1.27")
	run.Items[0].State = jobs.ItemRunning
	busy := feed(t, m, jobs.ChangedMsg{Runs: []jobs.Run{run}})

	for _, name := range []string{"web1", "twin1", "boom1", "api1"} {
		if before, after := renderedRowFor(t, m, name), renderedRowFor(t, busy, name); before != after {
			t.Errorf("%s: the row changed while its image is scanned:\n before %q\n after  %q", name, before, after)
		}
	}
	if busy.WantsBlink() != m.WantsBlink() {
		t.Error("a scan under way changed whether the view animates: the dot of the container is not the scan's")
	}
}

// ── Rule 130, Rule 114 ───────────────────────────────────────────────────────

// The set of keys does not change from one state to another within the screen: only whether they
// are greyed (Rule 130).
func TestTheKeysDoNotChangeWithTheScanState(t *testing.T) {
	cs, ids, entries := scanFixtures()
	states := map[string]Model{
		"no row":            feed(t, newTestModel(t), shared.ScanToolsMsg{Report: binaryTrivy()}),
		"a row":             scanReady(t, binaryTrivy()),
		"no scanner":        scanReady(t, &scan.Report{Tools: map[scan.ToolID]scan.ToolStatus{}}),
		"no socket":         scanReady(t, containerTrivy("")),
		"image unknown":     feed(t, selectNamed(t, activityModel(t, 160, cs...), "web1"), shared.ScanToolsMsg{Report: binaryTrivy()}),
		"scan cache loaded": selectNamed(t, scanned(t, 160, ids, entries, cs...), "api1"),
	}
	var want []string
	for name, m := range states {
		keys := testutil.ShortcutKeys(m.GetShortcuts())
		if !slices.Contains(keys, keymap.Scan) {
			t.Errorf("%s: S is not among the advertised keys %v", name, keys)
		}
		if want == nil {
			want = keys
			continue
		}
		if !slices.Equal(keys, want) {
			t.Errorf("%s: the keys are %v, want %v", name, keys, want)
		}
	}
}

// `s` stays the filter of the stopped containers: the capital letter is the scan, and the
// scan does not touch the filters.
func TestTheLowerCaseSStillFiltersAndTheCapitalDoesNot(t *testing.T) {
	m := scanReady(t, binaryTrivy())
	before := m.containerTable.IsTokenActive(filterTokenStopped) // the filter bar is shared by copies of the model
	feed(t, m, testutil.Key(keymap.Scan))
	if got := m.containerTable.IsTokenActive(filterTokenStopped); got != before {
		t.Error("S toggled the stopped filter")
	}
	feed(t, m, testutil.Key("s"))
	if got := m.containerTable.IsTokenActive(filterTokenStopped); got == before {
		t.Error("s no longer toggles the stopped filter")
	}
}

// The help tells about S (Rule 114): its description names the scan of the image of the row, the
// columns, and where the scan's progress is. That the key is bound is checked by
// TestContainersHelpCitesOnlyKeysTheViewActsOn.
func TestTheHelpDocumentsSAndTheCAndHColumns(t *testing.T) {
	content := loadedModel(t).GetHelpContent()
	var line string
	for _, b := range content.KeyBindings {
		if b.Key == keymap.Scan {
			line = b.Description
		}
	}
	if line == "" {
		t.Fatal("the help has no binding for S")
	}
	lower := strings.ToLower(line)
	for _, word := range []string{"scan", "image", ":jobs"} {
		if !strings.Contains(lower, word) {
			t.Errorf("the description of S, %q, does not mention %q", line, word)
		}
	}
	all := content.Description
	for _, s := range content.Sections {
		all += " " + s.Title + " " + s.Body
	}
	if !strings.Contains(all, "C") || !strings.Contains(strings.ToLower(all), "critical") || !strings.Contains(strings.ToLower(all), "high") {
		t.Error("the help describes no C and H column (critical and high counts of the scan of the image)")
	}
}
