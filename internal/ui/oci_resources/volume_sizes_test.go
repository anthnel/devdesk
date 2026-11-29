package ociresources

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/enginefixture"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-45 (DEVDESK-856): the Volumes tab shows the size of a volume when the engine gives it.
//
// Expected, written from the criteria and the constraints of the story, not read back from the code:
//
//   - `Size` is an optional column of the Volumes tab (Rule 116: Name and Driver outlive it on a narrow
//     terminal), plain text (Rule 122), `-` for a size that is unknown (absent from the map). A size of 0 is
//     KNOWN (docker prints `0B` for an empty volume): it shows `0 B` and counts in the totals. It is NOT sortable
//     and NOT searchable (the Volumes table has no Less and no Search today: `.` and `/` stay inert);
//     it is not right-aligned either, like `Disk Usage` of the images, which is not (datatable has no
//     alignment option);
//   - under docker the sizes come from ONE `system df -v --format {{json .}}` (docker.ListVolumeSizes), read
//     in a Cmd (Rule 110) with the lists at Init and on `ctrl+r` of the Volumes tab, answered as
//     VolumeSizesMsg{Sizes, Err}; the table is never replaced while it runs (Rule 139): the cells read
//     `-` until the answer. ONE read in flight: a second `ctrl+r` starts none. The 10 s tick never reads
//     the sizes (decision of the orchestrator: only Init and ctrl+r do); a failure after a good read keeps
//     the older sizes; the podman sentence is a derived state (status()), not a timed message;
//   - the read is independent of `volume ls`: its failure, its slowness (more than 5 s: the answer is an
//     error wrapping context.DeadlineExceeded) or an engine that cannot be asked leave the rows, the
//     cursor and every key as they were; the footer says it in a fixed sentence (never a word of the
//     engine, nothing of it in the log beyond docker.LogText);
//   - under podman there is no read (journal: no `system` call) and the footer says, at level Info, that
//     the size is not available with this engine (the story, to be confirmed by OC-01);
//   - the confirmation of `P` on Volumes shows the size of each volume it lists when it is known, and
//     freezes it (a size arriving while the confirmation is open changes nothing, OC-22); the bilan says
//     `(about <size>)` only when the size of EVERY removed volume is known, like OC-27 for images.
//
// NOT RECORDED: every `system df -v` text below is written by hand (see internal/docker/volume_sizes_test.go).
// The sentences below are PROPOSED here (the story fixes none); see the report. No test calls t.Parallel.

const (
	// volumeSizePodman is the Info line under podman (criterion 2).
	volumeSizePodman = "Volume size is not available with this engine"
	// volumeSizeSlow is the Warn line when `system df -v` outlived its 5 s (criterion 3).
	volumeSizeSlow = "Volume sizes are taking too long — shown as -"
	// volumeSizeFailed is the Warn line of a read that failed for a reason nobody classifies.
	volumeSizeFailed = "Volume sizes could not be read — check logs"
)

// sizesArgv is the one invocation the read makes under docker.
var sizesArgv = []string{"system", "df", "-v", "--format", "{{json .}}"}

// dfVolumes is what `system df -v --format {{json .}}` prints for volumes, name to the size text.
func dfVolumes(sizes map[string]string) fakecli.Reply {
	var items []string
	for name, size := range sizes {
		items = append(items, fmt.Sprintf(`{"Driver":"local","Links":"0","Name":%q,"Scope":"local","Size":%q}`, name, size))
	}
	slices.Sort(items)
	return fakecli.Reply{Stdout: `{"BuildCache":[],"Containers":[],"Images":[],"Volumes":[` + strings.Join(items, ",") + `]}`}
}

// sizesCalls counts the reads of the sizes the engine saw, and systemCalls every `system` call.
func sizesCalls(fake *fakecli.Fake) (sizes, system int) {
	for _, inv := range fake.Invocations() {
		if len(inv.Args) > 0 && inv.Args[0] == "system" {
			system++
		}
		if slices.Equal(inv.Args, sizesArgv) {
			sizes++
		}
	}
	return sizes, system
}

func sizesMsgIn(msgs []tea.Msg) (VolumeSizesMsg, bool) {
	for _, msg := range msgs {
		if s, ok := msg.(VolumeSizesMsg); ok {
			return s, true
		}
	}
	return VolumeSizesMsg{}, false
}

// volumeSizesModel is the Volumes tab (pgdata, shared, pair, spare) on the engine.
func volumeSizesModel(t *testing.T) Model {
	t.Helper()
	return volumesModel(t, volumeUsedByList()...)
}

func sizeCells(t *testing.T, m Model) map[string]string {
	t.Helper()
	return volumeCells(t, m, "Size")
}

// someSizes: pgdata 1.5 MB, shared 12.0 kB, spare empty (0 B, known), pair unknown (absent).
func someSizes() docker.VolumeSizes {
	return docker.VolumeSizes{"pgdata": 1_500_000, "shared": 12_000, "spare": 0}
}

// footerSaid is the footer as drawn, whatever carries the line (a message or the derived state).
func footerSaid(m Model) string { return ansi.Strip(m.RenderFooter(180)) }

// footerLevelOf is the level of the line the footer carries: a message's, else the state's.
func footerLevelOf(m Model) sharedcomponents.Level {
	if m.footer.Text() != "" {
		return m.footer.Level()
	}
	return m.status().Level
}

// ── The column ───────────────────────────────────────────────────────────────

func TestTheVolumesTabHasAnOptionalSizeColumn(t *testing.T) {
	var size int
	cols := volumeColumns()
	for i := range cols {
		if strings.TrimSpace(cols[i].Title) == "Size" {
			size++
			if !cols[i].Optional {
				t.Error("Size is not Optional: on a narrow terminal it would push Name or Driver out")
			}
			if cols[i].Cell == nil {
				t.Error("Size has no Cell")
			}
		}
	}
	if size != 1 {
		t.Fatalf("the Volumes tab has %d Size columns, want exactly one", size)
	}
}

// At a wide width it is there, header and cells; at every width the line spans the viewport and
// Name and Driver outlive it.
func TestSizeGivesWayBeforeNameAndDriver(t *testing.T) {
	m := feed(t, volumeSizesModel(t), VolumeSizesMsg{Sizes: someSizes()})

	wide := ansi.Strip(m.Render())
	if !strings.Contains(wide, "Size") || !strings.Contains(wide, "1.5 MB") {
		t.Fatalf("the Volumes table shows no Size header or no `1.5 MB` at width 180:\n%s", wide)
	}
	for _, width := range []int{46, 60, 80, 100, 140, 200, 260} {
		narrow := feed(t, m, testutil.Resize(width, 30))
		if got, want := narrow.volumeTable.RenderedWidth(), width-2; got != want {
			t.Errorf("at width %d the volume line spans %d, want %d", width, got, want)
		}
		screen := ansi.Strip(narrow.Render())
		for _, required := range []string{"Name", "Driver", "pgdata"} {
			if !strings.Contains(screen, required) {
				t.Errorf("at width %d the table lost %q: Size must go before a required column is cut:\n%s", width, required, screen)
			}
		}
	}
}

// ── Criterion 1: `-` while it loads, the table never replaced ────────────────

func TestSizeIsADashUntilTheSizesArrive(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m := volumeSizesModel(t)

		got := sizeCells(t, m)

		if len(got) != len(volumeUsedByList()) {
			t.Fatalf("Size has %d cells for %d volumes: %v", len(got), len(volumeUsedByList()), got)
		}
		for volume, cell := range got {
			if cell != "-" {
				t.Errorf("Size of %s = %q before any answer, want \"-\"", volume, cell)
			}
		}
		// Rule 139: the body is the table, with its rows, never a loading screen.
		body := ansi.Strip(m.Render())
		for _, want := range []string{"Name", "Size", "pgdata", "shared"} {
			if !strings.Contains(body, want) {
				t.Errorf("the body lacks %q while the sizes load:\n%s", want, body)
			}
		}
		if strings.Contains(strings.ToLower(body), "loading") {
			t.Errorf("the body says it is loading (Rule 139):\n%s", body)
		}
	})
}

func TestSizeShowsTheSizeOfEachVolumeWhenTheyArrive(t *testing.T) {
	pinEngine(t, engine.Docker)
	m := feed(t, volumeSizesModel(t), VolumeSizesMsg{Sizes: someSizes()})

	got := sizeCells(t, m)

	want := map[string]string{"pgdata": "1.5 MB", "shared": "12.0 kB", "pair": "-", "spare": "0 B"}
	for volume, cell := range want {
		if got[volume] != cell {
			t.Errorf("Size of %s = %q, want %q (pair has no size: unknown, `-`; spare is empty: known, `0 B`)", volume, got[volume], cell)
		}
	}
	for volume, cell := range got {
		if cell != ansi.Strip(cell) {
			t.Errorf("the Size cell of %s holds escape sequences: %q (Rule 122)", volume, cell)
		}
	}
}

// Sizes belong to a volume NAME, not to a position: a list that comes back in another order, with a
// volume gone and a new one, keeps each size with its volume, and the new one has none.
func TestSizesFollowTheNameThroughAListRefresh(t *testing.T) {
	pinEngine(t, engine.Docker)
	m := feed(t, volumeSizesModel(t), VolumeSizesMsg{Sizes: someSizes()})

	m = feed(t, m, VolumesListMsg{Volumes: []docker.Volume{
		{Name: "fresh", Driver: "local"}, {Name: "shared", Driver: "local"}, {Name: "pgdata", Driver: "local"},
	}})

	got := sizeCells(t, m)
	if got["pgdata"] != "1.5 MB" || got["shared"] != "12.0 kB" {
		t.Errorf("sizes after a refresh = %v, want pgdata 1.5 MB and shared 12.0 kB", got)
	}
	if got["fresh"] != "-" {
		t.Errorf("Size of a volume nobody measured = %q, want \"-\"", got["fresh"])
	}
	if _, ok := got["pair"]; ok {
		t.Errorf("a volume that left the list is still in the table: %v", got)
	}
}

// A newer answer replaces the older one: a volume the engine no longer sizes goes back to `-`.
func TestTheNewestSizesReplaceTheOlderOnes(t *testing.T) {
	pinEngine(t, engine.Docker)
	m := feed(t, volumeSizesModel(t), VolumeSizesMsg{Sizes: someSizes()})

	m = feed(t, m, VolumeSizesMsg{Sizes: docker.VolumeSizes{"shared": 3_400_000_000}})

	got := sizeCells(t, m)
	if got["shared"] != "3.4 GB" || got["pgdata"] != "-" {
		t.Errorf("sizes = %v, want shared 3.4 GB and pgdata back to \"-\"", got)
	}
}

// ── What reads them: one call at Init, on ctrl+r, never a second while one runs ──

func TestInitReadsTheSizesOnceUnderDocker(t *testing.T) {
	shape := pinEngine(t, engine.Docker)
	fake := engineWith(t, shape, usageReplies(shape, volumeUsedByMachine()),
		exchange(dfVolumes(map[string]string{"pgdata": "1.5MB", "shared": "12kB"}), sizesArgv...))
	testutil.FastTimers(t, &refreshInterval)

	msgs := testutil.Msgs(newTestModel(t).Init())

	if sizes, _ := sizesCalls(fake); sizes != 1 {
		t.Errorf("Init ran %d `system df -v --format {{json .}}`, want exactly one", sizes)
	}
	got, ok := sizesMsgIn(msgs)
	if !ok {
		t.Fatalf("Init produced no VolumeSizesMsg; got %v", types(msgs))
	}
	if got.Err != nil || got.Sizes["pgdata"] != 1_500_000 || got.Sizes["shared"] != 12_000 {
		t.Errorf("VolumeSizesMsg = %+v, want pgdata 1500000 and shared 12000, no error", got)
	}
}

// Under podman nothing is asked: the story's criterion 2, to be confirmed by OC-01.
func TestPodmanReadsNoSizeAtInitOrOnCtrlR(t *testing.T) {
	shape := pinEngine(t, engine.Podman)
	fake := engineWith(t, shape, usageReplies(shape, volumeUsedByMachine()))
	testutil.FastTimers(t, &refreshInterval)

	testutil.Msgs(newTestModel(t).Init())
	m := volumeSizesModel(t)
	_, cmd := step(t, m, testutil.Key("ctrl+r"))
	testutil.Msgs(cmd)

	if _, system := sizesCalls(fake); system != 0 {
		t.Errorf("podman was asked %d `system` calls, want none: no size, no read", system)
	}
}

func TestCtrlROnTheVolumesTabReadsTheSizesOnceAndNeverTwiceAtATime(t *testing.T) {
	shape := pinEngine(t, engine.Docker)
	fake := engineWith(t, shape, usageReplies(shape, volumeUsedByMachine()),
		exchange(dfVolumes(map[string]string{"pgdata": "1.5MB"}), sizesArgv...))
	testutil.FastTimers(t, &refreshInterval)
	m := volumeSizesModel(t)

	m, first := step(t, m, testutil.Key("ctrl+r"))
	m, second := step(t, m, testutil.Key("ctrl+r")) // the first read has not answered
	m, tick := step(t, m, RefreshTickMsg{})         // nor does the tick start one
	firstMsgs, secondMsgs, tickMsgs := testutil.Msgs(first), testutil.Msgs(second), testutil.Msgs(tick)

	if sizes, _ := sizesCalls(fake); sizes != 1 {
		t.Errorf("two ctrl+r and a tick with one read in flight ran %d `system df -v --format`, want ONE", sizes)
	}
	if !hasType[VolumesListMsg](secondMsgs) {
		t.Errorf("the second ctrl+r stopped listing the volumes too; got %v", types(secondMsgs))
	}
	if _, ok := sizesMsgIn(secondMsgs); ok {
		t.Error("the second ctrl+r produced a VolumeSizesMsg: a second read ran")
	}
	if _, ok := sizesMsgIn(tickMsgs); ok {
		t.Error("the tick produced a VolumeSizesMsg while a read was in flight")
	}
	answer, ok := sizesMsgIn(firstMsgs)
	if !ok {
		t.Fatalf("the first ctrl+r produced no VolumeSizesMsg; got %v", types(firstMsgs))
	}

	// The answer ends the wait: the next ctrl+r reads again.
	m = feed(t, m, answer)
	_, third := step(t, m, testutil.Key("ctrl+r"))
	testutil.Msgs(third)
	if sizes, _ := sizesCalls(fake); sizes != 2 {
		t.Errorf("after the answer a ctrl+r made %d reads in all, want 2", sizes)
	}
}

// The 10 s tick refreshes the lists, never the sizes: only Init and ctrl+r read them (a second
// `system df -v` every 10 s next to the one of the images would be heavy).
func TestTheTickNeverReadsTheSizes(t *testing.T) {
	shape := pinEngine(t, engine.Docker)
	fake := engineWith(t, shape, usageReplies(shape, volumeUsedByMachine()),
		exchange(dfVolumes(map[string]string{"pgdata": "1.5MB"}), sizesArgv...))
	testutil.FastTimers(t, &refreshInterval)
	m := volumeSizesModel(t)

	for range 2 {
		var cmd tea.Cmd
		m, cmd = step(t, m, RefreshTickMsg{})
		msgs := testutil.Msgs(cmd)
		if _, ok := sizesMsgIn(msgs); ok {
			t.Error("a tick produced a VolumeSizesMsg")
		}
	}
	m, cmd := step(t, m, shared.TerminalFocusMsg{Focused: true, Resume: true})
	testutil.Msgs(cmd)

	if sizes, _ := sizesCalls(fake); sizes != 0 {
		t.Errorf("the ticks ran %d size reads, want none (Init and ctrl+r only)", sizes)
	}
	_ = m
}

// ctrl+r on another tab does not read the sizes of volumes.
func TestCtrlROnTheImagesTabDoesNotReadTheSizes(t *testing.T) {
	shape := pinEngine(t, engine.Docker)
	fake := engineWith(t, shape, usageReplies(shape, volumeUsedByMachine()),
		exchange(dfVolumes(map[string]string{"pgdata": "1.5MB"}), sizesArgv...))
	m := newTestModel(t)

	_, cmd := step(t, m, testutil.Key("ctrl+r"))
	testutil.Msgs(cmd)

	if sizes, _ := sizesCalls(fake); sizes != 0 {
		t.Errorf("ctrl+r on the Images tab ran %d size reads, want none", sizes)
	}
}

// ── Criterion 2: podman, `-` and an Info line ────────────────────────────────

func TestPodmanSaysTheSizeIsNotAvailable(t *testing.T) {
	pinEngine(t, engine.Podman)
	m := volumeSizesModel(t)

	if got := footerSaid(m); !strings.Contains(got, volumeSizePodman) {
		t.Errorf("footer = %q, want it to say %q", got, volumeSizePodman)
	}
	if level := footerLevelOf(m); level != sharedcomponents.LevelInfo {
		t.Errorf("footer level = %v, want Info", level)
	}
	if !strings.Contains(ansi.Strip(m.Render()), "pgdata") {
		t.Error("the table lost its rows under podman")
	}
	for volume, cell := range sizeCells(t, m) {
		if cell != "-" {
			t.Errorf("Size of %s under podman = %q, want \"-\"", volume, cell)
		}
	}
}

// It is a state, not an event: it is still there once the footer's timers have run out, and it is
// what status() says (no timed message to wait for).
func TestThePodmanSentenceIsAStateNotATimedMessage(t *testing.T) {
	pinEngine(t, engine.Podman)
	m := volumeSizesModel(t)

	m = feed(t, m, sharedcomponents.ClearFooterMsg{ID: m.footer.ID()})

	if got := m.status().Text; got != volumeSizePodman {
		t.Errorf("status().Text = %q, want %q", got, volumeSizePodman)
	}
	if got := footerSaid(m); !strings.Contains(got, volumeSizePodman) {
		t.Errorf("footer = %q after the timers, want it to still say %q", got, volumeSizePodman)
	}
	if m.status().Level != sharedcomponents.LevelInfo {
		t.Errorf("status().Level = %v, want Info", m.status().Level)
	}
}

// Only the Volumes tab says it, and only under podman.
func TestTheSizeSentenceIsForPodmanAndTheVolumesTabOnly(t *testing.T) {
	t.Run("docker says nothing", func(t *testing.T) {
		pinEngine(t, engine.Docker)
		if got := footerSaid(volumeSizesModel(t)); strings.Contains(got, volumeSizePodman) {
			t.Errorf("under docker the footer says %q", got)
		}
	})
	t.Run("podman on another tab says nothing", func(t *testing.T) {
		pinEngine(t, engine.Podman)
		m := feed(t, newTestModel(t), VolumesListMsg{Volumes: volumeUsedByList()}, ImagesListMsg{Images: usageImages()})
		if m.activeTab != tabImages {
			t.Fatalf("setup: active tab = %d", m.activeTab)
		}
		if got := footerSaid(m); strings.Contains(got, volumeSizePodman) {
			t.Errorf("on the Images tab the footer talks about volumes: %q", got)
		}
	})
}

// ── Criterion 3: slow, failed, away: the list stays usable ───────────────────

// A failure after a good read keeps the sizes already known (Warn): older sizes say more than dashes.
func TestAFailureAfterAGoodReadKeepsTheOlderSizes(t *testing.T) {
	for name, err := range map[string]error{
		"failed": errors.New("docker system df failed: boom"),
		"slow":   fmt.Errorf("docker system df failed: %w", context.DeadlineExceeded),
	} {
		t.Run(name, func(t *testing.T) {
			pinEngine(t, engine.Docker)
			m := feed(t, volumeSizesModel(t), VolumeSizesMsg{Sizes: someSizes()})

			m = feed(t, m, VolumeSizesMsg{Err: err})

			got := sizeCells(t, m)
			if got["pgdata"] != "1.5 MB" || got["shared"] != "12.0 kB" || got["spare"] != "0 B" {
				t.Errorf("sizes after a failed read = %v, want the older ones kept", got)
			}
			if m.footer.Level() != sharedcomponents.LevelWarning {
				t.Errorf("footer level = %v (%q), want Warn", m.footer.Level(), m.footer.Text())
			}
		})
	}
}

// pending is the Volumes tab with a read in flight (ctrl+r pressed, no answer yet).
func pendingSizes(t *testing.T) (Model, VolumeSizesMsg) {
	t.Helper()
	shape := pinEngine(t, engine.Docker)
	engineWith(t, shape, usageReplies(shape, volumeUsedByMachine()),
		exchange(dfVolumes(map[string]string{"pgdata": "1.5MB"}), sizesArgv...))
	testutil.FastTimers(t, &refreshInterval)
	m, cmd := step(t, volumeSizesModel(t), testutil.Key("ctrl+r"))
	answer, ok := sizesMsgIn(testutil.Msgs(cmd))
	if !ok {
		t.Fatal("setup: ctrl+r started no size read")
	}
	return m, answer
}

// While the read runs the list is a list: the rows, the cursor, J and the other keys answer.
func TestTheListStaysUsableWhileTheSizesAreRead(t *testing.T) {
	m, _ := pendingSizes(t)

	if got := ansi.Strip(m.Render()); !strings.Contains(got, "pgdata") || !strings.Contains(got, "Size") {
		t.Errorf("the table is not on screen while the sizes load:\n%s", got)
	}
	m = feed(t, selectVolumeName(t, m, "pgdata"), testutil.Key("down"))
	if v := m.getSelectedVolume(); v == nil || v.Name == "pgdata" {
		t.Errorf("the cursor did not move while the sizes load: %v", v)
	}
	m = selectVolumeName(t, m, "shared")
	_, cmd := step(t, m, testutil.Key(keymap.Jump))
	if len(testutil.Msgs(cmd)) == 0 {
		t.Error("J did nothing while the sizes load")
	}
	// Rule 128: a dot that moves needs WantsBlink, so a state that shows the dot is one that blinks.
	if m.status().Activity && !m.WantsBlink() {
		t.Error("the footer shows an activity dot for the size read but WantsBlink() is false: the dot would stay fixed")
	}
}

// A read that outlived its 5 s: every size stays `-`, the rows are untouched, the footer says so.
func TestASlowReadLeavesTheListUsableAndSaysSo(t *testing.T) {
	m, _ := pendingSizes(t)
	rows := len(m.volumeTable.Items())
	slow := fmt.Errorf("docker system df failed: %w", context.DeadlineExceeded)

	m = feed(t, m, VolumeSizesMsg{Err: slow})

	for volume, cell := range sizeCells(t, m) {
		if cell != "-" {
			t.Errorf("Size of %s after a slow read = %q, want \"-\"", volume, cell)
		}
	}
	if len(m.volumeTable.Items()) != rows || m.volumesDown.Active() {
		t.Errorf("a slow read changed the list: %d rows (was %d), engine down = %v", len(m.volumeTable.Items()), rows, m.volumesDown.Active())
	}
	footerIsExactly(t, m, sharedcomponents.LevelWarning, volumeSizeSlow)
	// And the keys still work, ctrl+r reads again.
	m = feed(t, selectVolumeName(t, m, "shared"), testutil.Key("down"))
	if v := m.getSelectedVolume(); v == nil || v.Name == "shared" {
		t.Errorf("the cursor does not move after a slow read: %v", v)
	}
	_, cmd := step(t, m, testutil.Key("ctrl+r"))
	if _, ok := sizesMsgIn(testutil.Msgs(cmd)); !ok {
		t.Error("ctrl+r after a slow read started no new read: the wait was never released")
	}
}

// An error nobody classifies: the generic sentence, the list untouched, the engine's text only in
// the log (docker.LogText), never on screen.
func TestAFailedReadSaysItInOneFixedSentence(t *testing.T) {
	pinEngine(t, engine.Docker)
	logged := engineDownLog(t)
	m := volumeSizesModel(t)
	failure := errors.New("docker system df failed: Error: canary exploded at https://u:s3cret@canary.example")

	m = feed(t, m, VolumeSizesMsg{Err: failure})

	footerIsExactly(t, m, sharedcomponents.LevelWarning, volumeSizeFailed)
	if m.volumesDown.Active() || !strings.Contains(ansi.Strip(m.Render()), "pgdata") {
		t.Error("a failed size read emptied the list or marked the engine down")
	}
	for _, leak := range []string{"canary", "s3cret", "exploded"} {
		if strings.Contains(screen(m), leak) {
			t.Errorf("the screen shows %q", leak)
		}
	}
	if strings.Contains(logged.String(), "s3cret") {
		t.Errorf("the log holds a credential: %q", logged.String())
	}
}

// An engine that cannot be asked (read through fakecli, with the probed text): the fixed sentence
// of OC-24 at level Error, and the rows of the list stay.
func TestAnEngineThatCannotBeAskedForTheSizesIsSaidInTheFixedSentence(t *testing.T) {
	for _, probe := range append(append([]engineProbe{}, probesUnreachable...), probesPermission...) {
		if probe.tool != engine.Docker {
			continue
		}
		t.Run(probe.String(), func(t *testing.T) {
			shape := pinEngine(t, engine.Docker)
			engineWith(t, shape, usageReplies(shape, volumeUsedByMachine()),
				exchange(fakecli.Reply{Exit: probe.exit, Stderr: probe.stderr}, sizesArgv...))
			testutil.FastTimers(t, &refreshInterval)
			logged := engineDownLog(t)
			m, cmd := step(t, volumeSizesModel(t), testutil.Key("ctrl+r"))
			answer, ok := sizesMsgIn(testutil.Msgs(cmd))
			if !ok {
				t.Fatal("ctrl+r started no size read")
			}
			if _, typed := docker.UnavailableMessage(answer.Err); !typed {
				t.Fatalf("VolumeSizesMsg.Err = %v, want an *UnavailableError of OC-24", answer.Err)
			}

			m = feed(t, m, answer)

			footerIsExactly(t, m, sharedcomponents.LevelError, probe.want)
			if m.volumesDown.Active() {
				t.Error("a size read marked the whole tab as engine down: its table would be emptied")
			}
			if !strings.Contains(ansi.Strip(m.Render()), "pgdata") {
				t.Error("the rows are gone")
			}
			if strings.Contains(logged.String(), "s3cret") {
				t.Errorf("the log holds a credential: %q", logged.String())
			}
		})
	}
}

// What the engine wrote never reaches the screen, whatever the failure.
func TestTheSizeReadShowsNoWordOfTheEngine(t *testing.T) {
	for _, probe := range trapped {
		t.Run(probe.String(), func(t *testing.T) {
			shape := pinEngine(t, engine.Docker)
			engineWith(t, shape, usageReplies(shape, volumeUsedByMachine()),
				exchange(fakecli.Reply{Exit: probe.exit, Stderr: probe.stderr}, sizesArgv...))
			testutil.FastTimers(t, &refreshInterval)
			logged := engineDownLog(t)
			m, cmd := step(t, volumeSizesModel(t), testutil.Key("ctrl+r"))
			m = drive(t, m, cmd)
			for _, msg := range testutil.Msgs(cmd) {
				if s, ok := msg.(VolumeSizesMsg); ok {
					m = feed(t, m, s)
				}
			}

			text := screen(m)
			for _, fragment := range neverOnScreen {
				if strings.Contains(text, fragment) {
					t.Errorf("the screen shows %q:\n%s", fragment, text)
				}
			}
			if strings.Contains(logged.String(), "s3cret") {
				t.Errorf("the log holds a credential: %q", logged.String())
			}
		})
	}
}

// ── Rule 130: no key was added, none changes with the sizes ──────────────────

func TestTheKeysOfTheVolumesTabDoNotDependOnTheSizes(t *testing.T) {
	pinEngine(t, engine.Docker)
	base := testutil.ShortcutKeys(volumeSizesModel(t).GetShortcuts())
	states := map[string]Model{
		"sizes known":    feed(t, volumeSizesModel(t), VolumeSizesMsg{Sizes: someSizes()}),
		"read failed":    feed(t, volumeSizesModel(t), VolumeSizesMsg{Err: errors.New("boom")}),
		"read slow":      feed(t, volumeSizesModel(t), VolumeSizesMsg{Err: context.DeadlineExceeded}),
		"no size at all": volumeSizesModel(t),
	}
	for name, m := range states {
		if got := testutil.ShortcutKeys(m.GetShortcuts()); !slices.Equal(got, base) {
			t.Errorf("%s: keys = %v, want the same as without sizes %v (Rule 130)", name, got, base)
		}
	}
	podman := pinEngine(t, engine.Podman)
	_ = podman
	if got := testutil.ShortcutKeys(volumeSizesModel(t).GetShortcuts()); !slices.Equal(got, base) {
		t.Errorf("podman: keys = %v, want the same set as docker %v: no key appears or goes for the size", got, base)
	}
}

// ── Criterion 4: the confirmation of P on Volumes ────────────────────────────

// The machine of ociVolumes()/ociContainers(): scratch and spare are nobody's. pgdata, redis, the
// long name and the anonymous volume are used and carry sizes that must never show in the modal.
func pruneSizes() docker.VolumeSizes {
	return docker.VolumeSizes{
		"pgdata": 9_000_000_000, "redis": 8_000_000_000, "projectname_database_data": 7_000_000_000, anonVolume: 6_000_000_000,
		"scratch": 5_000_000, "spare": 2_500_000,
	}
}

var anySize = regexp.MustCompile(`\d(\.\d)? ?(B|kB|MB|GB)\b`)

func linesWith(lines []string, word string) []string {
	var out []string
	for _, l := range lines {
		if strings.Contains(l, word) {
			out = append(out, l)
		}
	}
	return out
}

func prunableVolumes(t *testing.T, shape engine.Shape, sizes docker.VolumeSizes, exch ...fakecli.Exchange) Model {
	t.Helper()
	engineWith(t, shape, usersOf(shape, ociContainers()), exch...)
	m := volumesModel(t, ociVolumes()...)
	if sizes != nil {
		m = feed(t, m, VolumeSizesMsg{Sizes: sizes})
	}
	return m
}

// The size of each listed volume is in the confirmation, next to its name, and only the volumes
// the confirmation lists.
func TestThePruneConfirmationShowsTheSizeOfEachVolumeItLists(t *testing.T) {
	m := previewP(t, prunableVolumes(t, pinEngine(t, engine.Docker), pruneSizes()))

	lines := modalLines(t, m)

	if got := linesWith(lines, "scratch"); len(got) != 1 || !strings.Contains(got[0], "5.0 MB") {
		t.Errorf("the line of scratch = %q, want it to carry 5.0 MB", got)
	}
	if got := linesWith(lines, "spare"); len(got) != 1 || !strings.Contains(got[0], "2.5 MB") {
		t.Errorf("the line of spare = %q, want it to carry 2.5 MB", got)
	}
	text := strings.Join(lines, "\n")
	for _, used := range []string{"GB", "9.0", "8.0", "7.0", "6.0"} {
		if strings.Contains(text, used) {
			t.Errorf("the confirmation shows %q: the size of a volume that is not listed (or a wrong sum)\n%s", used, text)
		}
	}
	if strings.Contains(strings.ToLower(text), "freed") {
		t.Errorf("the confirmation says `freed`: a size is never what is freed\n%s", text)
	}
	if !strings.Contains(text, "Their data cannot be recovered.") {
		t.Errorf("the OC-28 warning is gone from the confirmation:\n%s", text)
	}
}

// PROPOSED (the story says only "elle l'affiche"): a total, `about <sum> in total`, when EVERY listed
// volume has a size. Drop this test if the per-volume size alone is the answer.
func TestThePruneConfirmationSumsAnUpperBoundWhenEverySizeIsKnown(t *testing.T) {
	m := previewP(t, prunableVolumes(t, pinEngine(t, engine.Docker), pruneSizes()))

	text := strings.ToLower(strings.Join(modalLines(t, m), "\n"))

	if !strings.Contains(text, "about 7.5 mb in total (sizes as last read)") {
		t.Errorf("the confirmation has no `about 7.5 MB` total:\n%s", text)
	}
}

// A volume whose size is unknown shows none (never `0 B`), and with one term missing the total goes.
func TestAVolumeWithoutASizeShowsNoneAndTheTotalGoes(t *testing.T) {
	sizes := pruneSizes()
	delete(sizes, "spare")
	m := previewP(t, prunableVolumes(t, pinEngine(t, engine.Docker), sizes))

	lines := modalLines(t, m)

	if got := linesWith(lines, "spare"); len(got) != 1 || anySize.MatchString(got[0]) {
		t.Errorf("the line of spare = %q, want no size at all (it is unknown)", got)
	}
	if got := linesWith(lines, "scratch"); len(got) != 1 || !strings.Contains(got[0], "5.0 MB") {
		t.Errorf("the line of scratch = %q, want its size, 5.0 MB", got)
	}
	if text := strings.ToLower(strings.Join(lines, "\n")); strings.Contains(text, "about") || strings.Contains(text, "0 b") {
		t.Errorf("the confirmation holds a total or a zero with one size missing:\n%s", text)
	}
}

// With no size at all the confirmation is exactly the one it was before OC-45.
func TestWithNoSizeTheConfirmationIsUnchanged(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		without := modalLines(t, previewP(t, prunableVolumes(t, shape, nil)))
		unknown := modalLines(t, previewP(t, prunableVolumes(t, shape, docker.VolumeSizes{})))

		if !slices.Equal(unknown, without) {
			t.Errorf("an empty answer changed the confirmation:\n got %q\nwant %q", unknown, without)
		}
		if anySize.MatchString(strings.Join(without, "\n")) {
			t.Errorf("a size shows in the confirmation of a view that read none:\n%q", without)
		}
	})
}

// The confirmation freezes what it showed (OC-22): a size that arrives, changes or goes while it is
// open changes neither the text nor what Yes does.
func TestASizeThatArrivesWhileTheConfirmationIsOpenChangesNothing(t *testing.T) {
	cases := map[string]struct {
		before, later docker.VolumeSizes
		wantBilan     string
	}{
		"unknown, then known": {nil, pruneSizes(), "Removed 2 volumes"},
		"known, then other":   {pruneSizes(), docker.VolumeSizes{"scratch": 4_000_000_000, "spare": 1}, "Removed 2 volumes (about 7.5 MB)"},
		"known, then gone":    {pruneSizes(), docker.VolumeSizes{}, "Removed 2 volumes (about 7.5 MB)"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			shape := pinEngine(t, engine.Docker)
			m := previewP(t, prunableVolumes(t, shape, tc.before,
				exchange(fakecli.Reply{}, "volume", "rm", "scratch"), exchange(fakecli.Reply{}, "volume", "rm", "spare")))
			frozen := modalLines(t, m)

			m = feed(t, m, VolumeSizesMsg{Sizes: tc.later})

			if got := modalLines(t, m); !slices.Equal(got, frozen) {
				t.Errorf("the open confirmation changed:\n got %q\nwant %q", got, frozen)
			}
			m = confirmYes(t, m)
			footerIsExactly(t, m, sharedcomponents.LevelInfo, tc.wantBilan)
		})
	}
}

// The bilan: `(about <size>)` after the head, the sum of the removed volumes the preview sized, only
// when every removed one has a size (OC-27's rule), never `freed`.
func TestTheVolumeBilanSaysUpToTheSumOfTheRemovedSizes(t *testing.T) {
	shape := pinEngine(t, engine.Docker)
	engineWith(t, shape, usersOf(shape, ociContainers()),
		exchange(fakecli.Reply{}, "volume", "rm", "scratch"), exchange(fakecli.Reply{}, "volume", "rm", "spare"))
	m := confirmYes(t, previewP(t, feed(t, volumesModel(t, ociVolumes()...), VolumeSizesMsg{Sizes: pruneSizes()})))

	footerIsExactly(t, m, sharedcomponents.LevelInfo, "Removed 2 volumes (about 7.5 MB)")
	if strings.Contains(strings.ToLower(m.footer.Text()), "freed") {
		t.Errorf("footer = %q: the sum is an upper bound, never the space freed", m.footer.Text())
	}
}

func TestTheVolumeBilanHasNoSizeWhenOneRemovedSizeIsUnknown(t *testing.T) {
	for name, edit := range map[string]func(docker.VolumeSizes){
		"absent": func(s docker.VolumeSizes) { delete(s, "spare") },
	} {
		t.Run(name, func(t *testing.T) {
			shape := pinEngine(t, engine.Docker)
			sizes := pruneSizes()
			edit(sizes)
			engineWith(t, shape, usersOf(shape, ociContainers()),
				exchange(fakecli.Reply{}, "volume", "rm", "scratch"), exchange(fakecli.Reply{}, "volume", "rm", "spare"))
			m := confirmYes(t, previewP(t, feed(t, volumesModel(t, ociVolumes()...), VolumeSizesMsg{Sizes: sizes})))

			footerIsExactly(t, m, sharedcomponents.LevelInfo, "Removed 2 volumes")
		})
	}
}

// One removed, one refused (the recorded `in use` of the configuration): only the removed volume is
// summed, the size sits after the head and before the tail; a refused volume with no size costs nothing.
func TestTheVolumeBilanCountsOnlyTheVolumesThatWereRemoved(t *testing.T) {
	shape := pinEngine(t, engine.Docker)
	for name, refusal := range recorded(t, "volumes", "rm-used", enginefixture.Tool(shape.Name)) {
		for _, refusedKnown := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, refused volume sized %v", name, refusedKnown), func(t *testing.T) {
				sizes := pruneSizes()
				if !refusedKnown {
					delete(sizes, "scratch")
				}
				engineWith(t, shape, usersOf(shape, ociContainers()),
					exchange(refusal, "volume", "rm", "scratch"), exchange(fakecli.Reply{}, "volume", "rm", "spare"))
				m := confirmYes(t, previewP(t, feed(t, volumesModel(t, ociVolumes()...), VolumeSizesMsg{Sizes: sizes})))

				footerIsExactly(t, m, sharedcomponents.LevelWarning,
					"Removed 1 of 2 volumes (about 2.5 MB) — 1 could not be removed (in use)")
			})
		}
	}
}

// A size frozen for one prune does not leak into the next.
func TestTheSizeOfAPreviousVolumePruneIsNotReused(t *testing.T) {
	shape := pinEngine(t, engine.Docker)
	engineWith(t, shape, usersOf(shape, ociContainers()),
		exchange(fakecli.Reply{}, "volume", "rm", "scratch"), exchange(fakecli.Reply{}, "volume", "rm", "spare"))
	m := confirmYes(t, previewP(t, feed(t, volumesModel(t, ociVolumes()...), VolumeSizesMsg{Sizes: pruneSizes()})))
	footerIsExactly(t, m, sharedcomponents.LevelInfo, "Removed 2 volumes (about 7.5 MB)")

	m = feed(t, m, VolumeSizesMsg{Sizes: docker.VolumeSizes{}}) // the engine sizes nothing this time
	m = confirmYes(t, previewP(t, m))

	footerIsExactly(t, m, sharedcomponents.LevelInfo, "Removed 2 volumes")
}

// ── An empty volume: `0B` is a known size ────────────────────────────────────

// The cell says `0 B`, not `-`, for a volume the engine measured at zero; `-` stays for the absent one.
func TestAnEmptyVolumeShowsZeroBytesNotADash(t *testing.T) {
	pinEngine(t, engine.Docker)
	m := feed(t, volumeSizesModel(t), VolumeSizesMsg{Sizes: docker.VolumeSizes{"pgdata": 0}})

	got := sizeCells(t, m)

	if got["pgdata"] != "0 B" {
		t.Errorf("Size of an empty volume = %q, want \"0 B\"", got["pgdata"])
	}
	if got["shared"] != "-" {
		t.Errorf("Size of a volume nobody measured = %q, want \"-\"", got["shared"])
	}
}

// A volume at zero is a known term: it is listed with `0 B` in the confirmation, and it counts in the
// total (5.0 MB + 0 B = about 5.0 MB), where an unknown one makes the total go.
func TestAnEmptyVolumeCountsInTheConfirmationTotal(t *testing.T) {
	sizes := pruneSizes()
	sizes["spare"] = 0
	m := previewP(t, prunableVolumes(t, pinEngine(t, engine.Docker), sizes))

	lines := modalLines(t, m)

	if got := linesWith(lines, "spare"); len(got) != 1 || !strings.Contains(got[0], "0 B") {
		t.Errorf("the line of spare = %q, want it to carry 0 B", got)
	}
	if text := strings.ToLower(strings.Join(lines, "\n")); !strings.Contains(text, "about 5.0 mb in total (sizes as last read)") {
		t.Errorf("the confirmation has no `about 5.0 MB` total (0 B is a known term):\n%s", text)
	}
}

// And in the bilan: every removed volume is known, one of them at zero.
func TestAnEmptyVolumeCountsInTheBilan(t *testing.T) {
	for name, tc := range map[string]struct {
		sizes docker.VolumeSizes
		want  string
	}{
		"one empty, one sized": {docker.VolumeSizes{"scratch": 5_000_000, "spare": 0}, "Removed 2 volumes (about 5.0 MB)"},
		"every one empty":      {docker.VolumeSizes{"scratch": 0, "spare": 0}, "Removed 2 volumes (about 0 B)"},
	} {
		t.Run(name, func(t *testing.T) {
			shape := pinEngine(t, engine.Docker)
			engineWith(t, shape, usersOf(shape, ociContainers()),
				exchange(fakecli.Reply{}, "volume", "rm", "scratch"), exchange(fakecli.Reply{}, "volume", "rm", "spare"))
			m := confirmYes(t, previewP(t, feed(t, volumesModel(t, ociVolumes()...), VolumeSizesMsg{Sizes: tc.sizes})))

			footerIsExactly(t, m, sharedcomponents.LevelInfo, tc.want)
		})
	}
}
