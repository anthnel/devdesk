package ociresources

import (
	"errors"
	"github.com/anthnel/devdesk/internal/ui/indicator"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/jobs"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// ── Construction and loading ─────────────────────────────────────────────────

func TestNewOpensOnImagesSortedByName(t *testing.T) {
	m := New(testConfig())

	if m.activeTab != tabImages {
		t.Errorf("activeTab = %d on a new model, want the images tab", m.activeTab)
	}
	if column, desc := m.imageTable.SortState(); column != imageColumnName || desc {
		t.Errorf("sort = (column %d, desc=%v), want name ascending", column, desc)
	}
	if !m.loading || !m.loadingNets || !m.loadingVols {
		t.Error("a new model is not marked loading on every tab")
	}
	// The registries come from config rather than from Docker, so they are
	// present before any command runs.
	if len(m.registries) != 2 {
		t.Errorf("registries = %v, want the configured two", m.registries)
	}
}

func TestInitLoadsEveryTab(t *testing.T) {
	if cmd := New(testConfig()).Init(); cmd == nil {
		t.Fatal("Init() issued no commands")
	}
}

func TestListsFillTheirTables(t *testing.T) {
	m := loadedModel(t)

	if m.loading || m.loadingNets || m.loadingVols {
		t.Error("still loading after every list arrived")
	}
	if got := cells(m.imageTable.Table().Rows(), imageColumnName); len(got) != 4 {
		t.Errorf("the image table holds %v", got)
	}
	if got := cells(m.networkTable.Table().Rows(), 2); !equal(got, []string{"bridge", "devdesk", "overlay-prod"}) {
		t.Errorf("the network table holds %v", got)
	}
	if got := cells(m.volumeTable.Table().Rows(), 1); !equal(got, []string{"pgdata", "redis"}) {
		t.Errorf("the volume table holds %v", got)
	}
}

// A Docker failure has to clear the load as well as report, or the dot blinks
// forever.
func TestListFailuresStopTheLoad(t *testing.T) {
	tests := []struct {
		name string
		tabs int // tab presses to reach the tab whose list fails
		msg  tea.Msg
		busy func(Model) bool
	}{
		{"images", 0, ImagesListMsg{Err: errors.New("docker daemon not running")}, func(m Model) bool { return m.loading }},
		{"networks", 1, NetworksListMsg{Err: errors.New("docker daemon not running")}, func(m Model) bool { return m.loadingNets }},
		{"volumes", 2, VolumesListMsg{Err: errors.New("docker daemon not running")}, func(m Model) bool { return m.loadingVols }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTestModel(t)
			// Only the tab on screen counts: the Images load would keep the
			// dot going while another tab's list fails.
			for range tt.tabs {
				m = feed(t, m, testutil.Key("tab"))
			}
			m = feed(t, m, tt.msg)

			if tt.busy(m) {
				t.Error("still loading after the failure")
			}
			if m.WantsBlink() {
				t.Error("the view still asks for the blink after the failure")
			}
			if !m.footer.IsSet() {
				t.Error("the failure was not reported")
			}
		})
	}
}

// An untagged image is "<repository>" rather than "repository:<none>", which is
// also the key the scan cache is looked up under.
func TestUntaggedImagesDropTheTagSuffix(t *testing.T) {
	m := loadedModel(t)

	names := cells(m.imageTable.Table().Rows(), imageColumnName)
	for _, name := range names {
		if strings.Contains(name, "<none>") {
			t.Errorf("the table shows a raw <none> tag: %v", names)
		}
	}
}

// ── Tabs ─────────────────────────────────────────────────────────────────────

func TestTabCyclesForwardAndBack(t *testing.T) {
	m := loadedModel(t)

	for _, want := range []ociTab{tabNetworks, tabVolumes, tabRegistries, tabImages} {
		m = feed(t, m, testutil.Key("tab"))
		if m.activeTab != want {
			t.Fatalf("tab landed on %d, want %d", m.activeTab, want)
		}
	}

	m = feed(t, m, testutil.Key("shift+tab"))
	if m.activeTab != tabRegistries {
		t.Errorf("shift+tab landed on %d, want it to wrap backwards", m.activeTab)
	}
}

// Only the active tab's table takes the keyboard, or arrow keys would move two
// cursors at once.
func TestOnlyTheActiveTablesIsFocused(t *testing.T) {
	m := loadedModel(t)
	if !m.imageTable.Table().Focused() {
		t.Error("the image table is not focused on the images tab")
	}

	m = feed(t, m, testutil.Key("tab"))
	if m.imageTable.Table().Focused() {
		t.Error("the image table kept focus after switching away")
	}
	if !m.networkTable.Table().Focused() {
		t.Error("the network table did not take focus")
	}
}

// ── Images: sorting and filtering ────────────────────────────────────────────

func TestSortCyclesDirectionThenColumn(t *testing.T) {
	m := loadedModel(t)

	m = feed(t, m, testutil.Key("."))
	if column, desc := m.imageTable.SortState(); column != imageColumnName || !desc {
		t.Errorf("after one '.', sort = (column %d, desc=%v), want the same column reversed", column, desc)
	}

	m = feed(t, m, testutil.Key("."))
	// +3: Update and Sig sit between Name and Disk Usage and do not sort
	// (§3.88, §3.82).
	if column, desc := m.imageTable.SortState(); column != imageColumnName+3 || desc {
		t.Errorf("after two '.', sort = (column %d, desc=%v), want Disk Usage ascending", column, desc)
	}
}

func TestSortReordersTheImages(t *testing.T) {
	m := loadedModel(t)

	if got := cells(m.imageTable.Table().Rows(), imageColumnName); !equal(got, []string{"api:v1", "cache:v2", "orphan", "web:v3"}) {
		t.Errorf("names ascending = %v", got)
	}

	m = feed(t, m, testutil.Key("."))
	if got := cells(m.imageTable.Table().Rows(), imageColumnName); !equal(got, []string{"web:v3", "orphan", "cache:v2", "api:v1"}) {
		t.Errorf("names descending = %v", got)
	}
}

func TestFilterNarrowsTheImages(t *testing.T) {
	m := feed(t, loadedModel(t), testutil.Key("/"))
	m = feed(t, m, testutil.Type("ca")...)

	if got := cells(m.imageTable.Table().Rows(), imageColumnName); !equal(got, []string{"cache:v2"}) {
		t.Errorf("rows while filtering on \"ca\" = %v", got)
	}
}

// The Name column shows the alias substituted in, so the filter has to match
// it: searching for what is on screen is the first thing anyone tries. The raw
// repository stays searchable, which is all the filter matched before.
func TestTheFilterMatchesBothTheAliasAndTheRawName(t *testing.T) {
	m := feed(t, newTestModel(t), ImagesListMsg{Images: []docker.Image{
		{ID: "eee5555", Repository: "registry.example.com/team/svc", Tag: "v9"},
	}})

	shown := cells(m.imageTable.Table().Rows(), imageColumnName)
	if !equal(shown, []string{"prod/team/svc:v9"}) {
		t.Fatalf("the Name column = %v, want the configured alias substituted in", shown)
	}

	for _, query := range []string{"prod", "registry.example.com", "svc", "v9"} {
		filtered := feed(t, feed(t, m, testutil.Key("/")), testutil.Type(query)...)
		if got := cells(filtered.imageTable.Table().Rows(), imageColumnName); len(got) != 1 {
			t.Errorf("filtering on %q left %v, want the one image", query, got)
		}
	}
}

// While the search box has focus it owns every key, so view shortcuts must not
// fire from inside it.
func TestSearchModeSwallowsViewShortcuts(t *testing.T) {
	m := feed(t, loadedModel(t), testutil.Key("/"))

	m = feed(t, m, testutil.Key(keymap.Prune))

	if m.confirmModal != nil {
		t.Error("'p' opened the prune confirmation while the search box had focus")
	}
	if !strings.Contains(m.imageTable.FilterBar().SearchQuery(), keymap.Prune) {
		t.Errorf("'p' did not reach the search box; query = %q", m.imageTable.FilterBar().SearchQuery())
	}
}

// ── Images: scanning ─────────────────────────────────────────────────────────

// A scan in flight marks its row, so the user can tell a stale count from one
// being recomputed. The mark comes from the registry snapshot now, so this is
// the view's half: it reads the snapshot, and it caches the result.
func TestScanProgressMarksTheRow(t *testing.T) {
	m := scanning(t, loadedModel(t), "web:v3")

	if !m.scanningImage("web:v3") {
		t.Error("the image does not read as scanning")
	}

	m = withJobs(t, m, settledScanRun("web:v3"))
	m = feed(t, m, ImageScanFinishedMsg{
		ImageName: "web:v3",
		Entry:     cache.ImageScanEntry{Critical: 1, ScannedAt: at(3)},
	})

	if m.scanningImage("web:v3") {
		t.Error("the image still reads as scanning after it finished")
	}
	if got := m.scanCache["web:v3"]; got.Critical != 1 {
		t.Errorf("the cache entry = %+v, want the scan result", got)
	}
}

// The registry is one bookkeeping, so a scan started in another view marks the
// row here. The two would otherwise write the same cache entry — which is what
// the per-view map allowed.
func TestAScanStartedElsewhereMarksTheRow(t *testing.T) {
	fromSecurity := jobs.NewRun(jobs.KindScan, command.ViewSecurity, "default", "inventory", "web:v3")
	fromSecurity.Items[0].State = jobs.ItemRunning

	m := withJobs(t, loadedModel(t), fromSecurity)

	if !m.scanningImage("web:v3") {
		t.Error("a scan started from the security view is invisible here")
	}
	if !m.anyScanRunning() {
		t.Error("the view reports itself idle while a scan runs on one of its images")
	}
}

// A failed scan is distinct from an unscanned one: the row says the scan was
// tried and did not work, rather than silently staying blank.
func TestAFailedScanIsRemembered(t *testing.T) {
	m := scanning(t, loadedModel(t), "web:v3")
	m = withJobs(t, m, settledScanRun("web:v3"))
	m = feed(t, m, ImageScanFinishedMsg{ImageName: "web:v3", Err: errors.New("trivy: exit status 1")})

	if m.scanningImage("web:v3") {
		t.Error("a failed scan left the row reading as scanning")
	}
	// The view keeps no failure of its own (DEVDESK-146): the router's memory
	// is the only source, and it was not handed a snapshot here.
	if got := m.rowActivity(imageRowByName(t, m, "web:v3")).State; got == indicator.Failed {
		t.Errorf("the view invented a failure of its own: state %v", got)
	}
	if _, cached := m.scanCache["web:v3"]; cached {
		t.Error("a failed scan wrote a cache entry")
	}
}

// ── Images: pulling ──────────────────────────────────────────────────────────

// A pull in flight for an image already listed locally marks its existing
// row — no second row appears for the same name.
func TestPullingAnExistingImageMarksItsRow(t *testing.T) {
	m := pulling(t, loadedModel(t), "web:v3")

	var matches int
	for _, row := range m.imageTable.Items() {
		if row.RawName != "web:v3" {
			continue
		}
		matches++
		if !row.PullRunning {
			t.Error("the existing row does not read as pulling")
		}
		if row.Image.ID == "" {
			t.Error("the existing row lost its image identity")
		}
	}
	if matches != 1 {
		t.Errorf("found %d rows for web:v3, want exactly one", matches)
	}
}

// The common case when browsing a registry is pulling an image never seen
// locally before — the table gets a placeholder row rather than staying
// silent until the pull completes.
func TestPullingANewImageAddsAPlaceholderRow(t *testing.T) {
	m := pulling(t, loadedModel(t), "registry.example.com/new:v1")

	var found *imageRow
	for i, row := range m.imageTable.Items() {
		if row.RawName == "registry.example.com/new:v1" {
			found = &m.imageTable.Items()[i]
		}
	}
	if found == nil {
		t.Fatal("no placeholder row appeared for the image being pulled")
	}
	if !found.PullRunning {
		t.Error("the placeholder row does not read as pulling")
	}
	if found.Image.ID != "" {
		t.Error("the placeholder row should carry no local image identity yet")
	}
}

// A pull settling — however it settles — drops the row's PullRunning mark.
func TestAFinishedPullStopsMarkingTheRow(t *testing.T) {
	m := pulling(t, loadedModel(t), "web:v3")
	m = withJobs(t, m, settledPullRun("web:v3"))

	for _, row := range m.imageTable.Items() {
		if row.RawName == "web:v3" && row.PullRunning {
			t.Error("the row still reads as pulling once the job settled")
		}
	}
}

// G asks the parent model to admit the pull as a job — the browser no longer
// calls docker.PullImage itself, it just opens its own status screen.
func TestGAsksTheParentToStartAPullJob(t *testing.T) {
	m := resultsModel(t)

	_, cmd := step(t, m, testutil.Key(keymap.Get))

	msg, ok := testutil.MsgOf[RegistryPullRequestedMsg](cmd)
	if !ok {
		t.Fatal("G did not ask for a pull")
	}
	if want := m.registryBrowser.selectedImageName(); msg.ImageName != want {
		t.Errorf("ImageName = %q, want the selected tag %q", msg.ImageName, want)
	}
}

// RegistryPullRequestedMsg is what admits the pull as a job — jobs.Start with
// a run of the right kind and target.
func TestPullRequestStartsAJob(t *testing.T) {
	m := loadedModel(t)

	_, cmd := step(t, m, RegistryPullRequestedMsg{ImageName: "registry.example.com/new:v1"})

	run, started := startedPullRun(cmd)
	if !started {
		t.Fatal("no pull run was registered")
	}
	if run.Kind != jobs.KindPull {
		t.Errorf("run kind = %q, want %q", run.Kind, jobs.KindPull)
	}
	if len(run.Items) != 1 || run.Items[0].Target != "registry.example.com/new:v1" {
		t.Errorf("run.Items = %+v, want one item for the requested image", run.Items)
	}

	// The work the run carries has to actually report, or the item never
	// leaves the state it was admitted in — which is the whole of the queued
	// row that would not stop spinning.
	installFakeDocker(t, fakeScript{"docker pull": {}})
	work, _ := testutil.MsgOf[jobs.StartMsg](cmd)
	msgs := testutil.Msgs(work.Work("default"))
	if len(msgs) == 0 {
		t.Fatal("the run was registered but its work produced nothing")
	}
	start, ok := msgs[0].(RegistryPullStartingMsg)
	if !ok {
		t.Fatalf("msgs[0] = %#v, want the pull announcing itself", msgs[0])
	}
	if start.ImageName != "registry.example.com/new:v1" {
		t.Errorf("ImageName = %q, want the requested image", start.ImageName)
	}
	if got := start.Transition().State; got != jobs.ItemRunning {
		t.Errorf("the starting transition is %q, want running", got)
	}
}

// A second pull request for the same image while one is already running is
// refused rather than started twice.
func TestPullAlreadyInProgressIsRefused(t *testing.T) {
	// This test drains the Cmd, and the footer timer inside it really sleeps.
	testutil.FastTimers(t, &sharedcomponents.FooterMsgDuration)
	m := pulling(t, loadedModel(t), "web:v3")

	_, cmd := step(t, m, RegistryPullRequestedMsg{ImageName: "web:v3"})

	// Run the command once and read everything out of it: tea.Tick drains its
	// timer on the first execution, so a second one would block forever.
	msgs := testutil.Msgs(cmd)
	for _, msg := range msgs {
		if _, started := msg.(jobs.StartMsg); started {
			t.Error("a second pull of the same image was registered")
		}
	}
	if len(msgs) == 0 {
		t.Error("the refusal set a footer message with no timer to clear it")
	}
}

// Rule 126: A with the purge unchecked scans only what has never been scanned,
// so pressing it twice does not redo work. The assertion is on the run it asks
// the router to register — reading the command runs it, and what it registers is
// exactly the list.
func TestScanAllUnscannedSkipsWhatIsCached(t *testing.T) {
	m := loadedModel(t)

	_, cmd := scanAll(t, m, false)

	run := wantScanRun(t, cmd)
	if len(run.Items) == 0 {
		t.Error("'A' did not queue anything while images were unscanned")
	}
	for _, item := range run.Items {
		if item.State != jobs.ItemQueued {
			t.Errorf("%s starts as %q, want every target queued (D6)", item.Target, item.State)
		}
	}
}

// With every image cached there is nothing to do, and saying so beats starting
// a scan that immediately finishes.
func TestScanAllUnscannedWithNothingLeft(t *testing.T) {
	m := loadedModel(t)
	m.scanCache = map[string]cache.ImageScanEntry{
		"api:v1": {ScannedAt: at(1)}, "cache:v2": {ScannedAt: at(2)},
		// An untagged name is read only by the image its entry records (DEVDESK-1083).
		"web:v3": {ScannedAt: at(3)}, "orphan": {ImageID: "ddd4444", ScannedAt: at(4)},
	}

	m, cmd := scanAll(t, m, false)

	if _, started := startedScanRun(cmd); started {
		t.Error("'A' registered a batch with nothing left to scan")
	}
	if !m.footer.IsSet() {
		t.Error("'A' said nothing when there was nothing to do")
	}
}

// A batch already running must not be restarted on a second press.
func TestScanAllIgnoredWhileABatchRuns(t *testing.T) {
	// This test drains the Cmd, and the footer timer inside it really sleeps.
	testutil.FastTimers(t, &sharedcomponents.FooterMsgDuration)

	m := scanning(t, loadedModel(t), "web:v3")

	m, cmd := step(t, m, testutil.Key(keymap.ScanAll))

	// Refused before the question is even put: there is nothing to confirm.
	if m.scanAllModal != nil {
		t.Error("'A' opened its confirmation while a batch was already running")
	}
	if testutil.Msg(cmd) == nil {
		t.Error("the refusal set a footer message with no timer to clear it")
	}
}

// Rule 126: A with the purge checked clears the cache first, so nothing is
// skipped and no stale entry survives an interrupted run. It was ctrl+a, a key
// that differed from A by the modifier alone with nothing saying which one
// destroyed data (§3.26).
func TestScanAllPurgesTheCacheFirst(t *testing.T) {
	m := loadedModel(t)

	m, cmd := scanAll(t, m, true)

	if len(m.scanCache) != 0 {
		t.Errorf("the in-memory cache still holds %v", m.scanCache)
	}
	if run := wantScanRun(t, cmd); len(run.Items) == 0 {
		t.Error("the purging scan queued nothing")
	}
}

// The purge is a deliberate gesture: A alone asks, and declining does nothing.
func TestDecliningTheScanAllConfirmationDoesNothing(t *testing.T) {
	m := loadedModel(t)

	m, _ = step(t, m, testutil.Key(keymap.ScanAll))
	_, cmd := step(t, m, sharedcomponents.OptionConfirmModalNoMsg{})

	if _, started := startedScanRun(cmd); started {
		t.Error("declining still registered a scan")
	}
	if cmd != nil {
		t.Errorf("declining issued %T", testutil.Msg(cmd))
	}
}

// Enter opens the cached details, which only the router can do — it owns the
// security view.
func TestEnterAsksForTheCachedDetails(t *testing.T) {
	m := loadedModel(t)

	_, cmd := step(t, m, testutil.Key("enter"))

	msg, ok := testutil.MsgOf[ScanDetailsRequestMsg](cmd)
	if !ok {
		t.Fatalf("enter produced %T, want a details request", testutil.Msg(cmd))
	}
	if msg.ImageName != "api:v1" {
		t.Errorf("enter asked for %q, want the highlighted row", msg.ImageName)
	}
}

// An image being scanned has no stable state to act on, so the destructive and
// configuring keys are inert until it finishes.
func TestKeysAreInertWhileTheSelectedImageScans(t *testing.T) {
	m := scanning(t, loadedModel(t), "api:v1")

	for _, key := range []string{keymap.New, keymap.Delete, keymap.Scan} {
		next := feed(t, m, testutil.Key(key))
		if next.launchForm != nil || next.confirmModal != nil {
			t.Errorf("%q acted on an image being scanned", key)
		}
	}
}

// ── Images: destructive actions ──────────────────────────────────────────────

func TestDeleteAsksFirstAndNamesTheImage(t *testing.T) {
	m := feed(t, loadedModel(t), testutil.Key(keymap.Delete))

	if m.confirmModal == nil {
		t.Fatal("ctrl+d removed an image without asking")
	}
	if view := m.confirmModal.View(); !strings.Contains(view, "api:v1") {
		t.Errorf("the confirmation does not name the image:\n%s", view)
	}
}

func TestPruneAsksFirst(t *testing.T) {
	m := prunableModel(t)
	m, cmd := step(t, m, testutil.Key(keymap.Prune))
	if m.confirmModal != nil || cmd == nil {
		t.Fatal("'p' opened the confirmation before the engine said which containers use the images")
	}
	m = feed(t, m, ImagePruneUsersMsg{Candidates: []string{"eee5555aaaa1"}})

	if m.confirmModal == nil {
		t.Fatal("'p' pruned without asking")
	}
}

func TestDecliningAConfirmationActsOnNothing(t *testing.T) {
	m := feed(t, loadedModel(t), testutil.Key(keymap.Delete))

	m, cmd := step(t, m, sharedcomponents.ConfirmModalNoMsg{})

	if cmd != nil {
		t.Errorf("declining issued %T", testutil.Msg(cmd))
	}
	if m.confirmModal != nil || m.pendingAction != "" {
		t.Errorf("declining left modal=%v action=%q", m.confirmModal, m.pendingAction)
	}
}

func TestConfirmingADeleteIssuesIt(t *testing.T) {
	m := feed(t, loadedModel(t), testutil.Key(keymap.Delete))

	m, cmd := step(t, m, sharedcomponents.ConfirmModalYesMsg{})

	if cmd == nil {
		t.Error("confirming a delete issued no command")
	}
	if m.confirmModal != nil {
		t.Error("the confirmation stayed open after being answered")
	}
}

// A refused removal is the common case — the image is in use — so it has to be
// reported rather than silently leaving the row in place.
func TestImageActionFailureIsReported(t *testing.T) {
	m := feed(t, loadedModel(t), ImageActionMsg{
		Action: "remove", ID: "aaa1111",
		Err: errors.New("image is being used by running container"),
	})

	if !m.footer.IsSet() {
		t.Error("a failed removal reported nothing")
	}
}

// ── Networks and volumes ─────────────────────────────────────────────────────

func TestNetworkAndVolumeActionsAskFirst(t *testing.T) {
	tests := []struct {
		name string
		tab  int
		key  string
	}{
		{"delete a network", 1, keymap.Delete},
		{"prune networks", 1, keymap.Prune},
		{"delete a volume", 2, keymap.Delete},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := loadedModel(t)
			for range tt.tab {
				m = feed(t, m, testutil.Key("tab"))
			}

			m = feed(t, m, testutil.Key(tt.key))

			if m.confirmModal == nil {
				t.Errorf("%q acted without asking", tt.key)
			}
		})
	}
}

// Docker refuses to remove the networks it created, which is the common failure
// here.
func TestNetworkActionFailureIsReported(t *testing.T) {
	m := feed(t, loadedModel(t), NetworkActionMsg{
		Action: "remove", Err: errors.New("bridge is a pre-defined network and cannot be removed"),
	})

	if !m.footer.IsSet() {
		t.Error("a failed network action reported nothing")
	}
}

// A successful network prune refetches rather than reporting: the reclaimed space is
// visible in the list that comes back, and a message would just be noise.
// A failure has to say so, since nothing visible changes. (The images and the
// volumes report what they removed since OC-22: see TestPruneOfImagesAndVolumesReportsTheBilan.)
func TestPruneReportsOnlyFailures(t *testing.T) {
	tests := []struct {
		ok     tea.Msg
		failed tea.Msg
	}{
		{NetworkPruneCompleteMsg{Output: "Deleted Networks: devdesk"}, NetworkPruneCompleteMsg{Err: errors.New("no")}},
	}

	for _, tt := range tests {
		m, cmd := step(t, loadedModel(t), tt.ok)
		if m.footer.IsSet() {
			t.Errorf("%T reported %q on success", tt.ok, m.footer.Text())
		}
		if cmd == nil {
			t.Errorf("%T did not refetch", tt.ok)
		}

		failed := feed(t, loadedModel(t), tt.failed)
		if !failed.footer.IsSet() {
			t.Errorf("%T reported nothing", tt.failed)
		}
	}
}

// OC-22: removing the frozen list of images or volumes ends in a one-line bilan, at
// the level the outcome calls for, and refetches the list.
func TestPruneOfImagesAndVolumesReportsTheBilan(t *testing.T) {
	removed := docker.RemovalReport{{Target: "x", Status: docker.RemovalRemoved}}
	failed := docker.RemovalReport{{Target: "x", Status: docker.RemovalRefused, Reason: docker.ReasonOther, Err: errors.New("no")}}
	for _, kind := range []struct {
		name            string
		msg             func(docker.RemovalReport) tea.Msg
		removed, failed string
	}{
		{"images", func(r docker.RemovalReport) tea.Msg { return PruneCompleteMsg{Report: r} },
			"Removed 1 image", "1 image could not be removed (see logs)"},
		{"volumes", func(r docker.RemovalReport) tea.Msg { return VolumePruneCompleteMsg{Report: r} },
			"Removed 1 volume", "1 volume could not be removed (see logs)"},
	} {
		t.Run(kind.name, func(t *testing.T) {
			m, cmd := step(t, loadedModel(t), kind.msg(removed))
			if m.footer.Text() != kind.removed || m.footer.Level() != sharedcomponents.LevelInfo {
				t.Errorf("footer = %q at %v, want the Info bilan %q", m.footer.Text(), m.footer.Level(), kind.removed)
			}
			if cmd == nil {
				t.Error("a removal did not refetch")
			}

			bad := feed(t, loadedModel(t), kind.msg(failed))
			if bad.footer.Level() != sharedcomponents.LevelError || bad.footer.Text() != kind.failed {
				t.Errorf("footer = %q at %v, want the Error %q", bad.footer.Text(), bad.footer.Level(), kind.failed)
			}
		})
	}
}

// ── Registries ───────────────────────────────────────────────────────────────

func TestRegistryTabShowsTheConfiguredRegistries(t *testing.T) {
	m := loadedModel(t)
	for range 3 {
		m = feed(t, m, testutil.Key("tab"))
	}

	if got := cells(m.registryTable.Table().Rows(), 2); !equal(got, []string{"registry.example.com", "docker.io"}) {
		t.Errorf("the registry table holds %v", got)
	}
}

// The URL column shows the entry's *address* — the host with its repo prefix —
// because that is what tells one line from another once several proxies are
// declared on one instance, and it is exactly the head of the pull reference
// (§3.18). Without it a group's members are the same host repeated.
func TestTheRegistryTabShowsTheAddressAndNotTheBareHost(t *testing.T) {
	cfg := testConfig()
	cfg.Registry.Registries = []config.RegistryItem{
		{URL: "nexus.example.com", Alias: "dhi", Slug: "dhi", AuthMode: config.AuthAnonymous, RepoPrefix: "dhi-io-proxy"},
		{URL: "nexus.example.com", Alias: "quay", Slug: "quay", AuthMode: config.AuthAnonymous, RepoPrefix: "quay-io-proxy"},
		{URL: "docker.io", Alias: "hub", Slug: "hub", AuthMode: config.AuthAnonymous},
	}
	m := feed(t, New(cfg), tea.WindowSizeMsg{Width: 180, Height: 30}, ImagesListMsg{Images: imageFixtures()})
	for range 3 {
		m = feed(t, m, testutil.Key("tab"))
	}

	want := []string{"nexus.example.com/dhi-io-proxy", "nexus.example.com/quay-io-proxy", "docker.io"}
	if got := cells(m.registryTable.Table().Rows(), 2); !equal(got, want) {
		t.Errorf("the registry table holds %v, want %v", got, want)
	}
}

// The login column is the point of the tab: it says whether a docker pull would
// work right now.
func TestLoginStatusReachesTheTable(t *testing.T) {
	m := loadedModel(t)
	for range 3 {
		m = feed(t, m, testutil.Key("tab"))
	}

	m = feed(t, m, RegistryLoginStatusMsg{Status: map[string]docker.LoginState{"registry.example.com": docker.LoginHelper}})

	if !m.registryLoginStatus["registry.example.com"].LoggedIn() {
		t.Error("the login status was not kept")
	}
	if m.registryLoginStatus["docker.io"].LoggedIn() {
		t.Error("an unlisted registry was marked logged in")
	}
}

// A secret inline in the auth file is still a login — U logs out — but the
// cell says it differently, and the footer says why while the row is selected
// (§3.68). Behind a helper, neither appears.
func TestAnInlineSecretIsAWarningNotACheck(t *testing.T) {
	m := loadedModel(t)
	for range 3 {
		m = feed(t, m, testutil.Key("tab"))
	}
	const file = "/home/u/.docker/config.json"

	m = feed(t, m, RegistryLoginStatusMsg{
		Status:   map[string]docker.LoginState{"registry.example.com": docker.LoginInline},
		AuthFile: file,
	})
	row, _ := m.registryTable.Selected()
	if row.logged != theme.IconWarning {
		t.Errorf("Logged cell = %q, want the warning icon", row.logged)
	}
	if got := m.status().Text; !strings.Contains(got, "unencrypted") || !strings.Contains(got, file) {
		t.Errorf("footer = %q, want it to name the file holding the secret", got)
	}

	m = feed(t, m, RegistryLoginStatusMsg{
		Status:   map[string]docker.LoginState{"registry.example.com": docker.LoginHelper},
		AuthFile: file,
	})
	row, _ = m.registryTable.Selected()
	if row.logged != theme.IconOK {
		t.Errorf("Logged cell = %q, want the check behind a helper", row.logged)
	}
	if got := m.status().Text; got != "" {
		t.Errorf("footer = %q, want nothing to say behind a helper", got)
	}
}

// A login updates the status optimistically and then re-checks against disk,
// because a credential helper can accept the login and still not persist it.
// A failure marks the registry logged out rather than leaving the old state.
func TestRegistryLoginUpdatesTheStatus(t *testing.T) {
	m, cmd := step(t, loadedModel(t), RegistryLoginCompleteMsg{RegistryURL: "registry.example.com"})

	if !m.registryLoginStatus["registry.example.com"].LoggedIn() {
		t.Error("a successful login did not mark the registry logged in")
	}
	if cmd == nil {
		t.Error("a successful login did not re-check the status from disk")
	}

	failed := feed(t, m, RegistryLoginCompleteMsg{
		RegistryURL: "registry.example.com", Err: errors.New("unauthorized"),
	})
	if failed.registryLoginStatus["registry.example.com"].LoggedIn() {
		t.Error("a failed login left the registry marked logged in")
	}
	if !failed.footer.IsSet() {
		t.Error("a failed login reported nothing")
	}
}

// ── Footer messages ──────────────────────────────────────────────────────────

// Rule 128: footer messages expire after three seconds.
func TestFooterMessagesExpire(t *testing.T) {
	tests := []tea.Msg{
		ImagesListMsg{Err: errors.New("docker daemon not running")},
		NetworksListMsg{Err: errors.New("docker daemon not running")},
		VolumesListMsg{Err: errors.New("docker daemon not running")},
		NetworkActionMsg{Action: "remove", Err: errors.New("pre-defined network")},
		PruneCompleteMsg{Report: docker.RemovalReport{{Target: "x", Status: docker.RemovalRefused, Reason: docker.ReasonOther, Err: errors.New("no such image")}}},
	}

	for _, msg := range tests {
		m, cmd := step(t, loadedModel(t), msg)

		if !m.footer.IsSet() {
			t.Errorf("%T reported nothing", msg)
			continue
		}
		if cmd == nil {
			t.Errorf("%T scheduled no clear timer", msg)
			continue
		}

		cleared := feed(t, m, sharedcomponents.ClearFooterMsg{ID: m.footer.ID()})
		if cleared.footer.IsSet() {
			t.Errorf("%T left %q after the timer", msg, cleared.footer.Text())
		}
	}
}

// ── Edit mode ────────────────────────────────────────────────────────────────

// InEditMode tells the router to leave esc alone. Every overlay that answers
// esc itself has to claim it.
func TestInEditModeCoversEveryOverlay(t *testing.T) {
	if loadedModel(t).InEditMode() {
		t.Error("InEditMode() is true on the plain table")
	}

	searching := feed(t, loadedModel(t), testutil.Key("/"))
	if !searching.InEditMode() {
		t.Error("InEditMode() is false while the search box has focus")
	}

	confirming := feed(t, loadedModel(t), testutil.Key(keymap.Delete))
	if !confirming.InEditMode() {
		t.Error("InEditMode() is false with a confirmation open")
	}
}

// ── The datatable migration (§2 step 2) ──────────────────────────────────────

// Rule 116: the column widths sum to exactly the space available, so the
// selected row reaches the right viewport border. The volumes table used to
// clamp its last column at 20 *after* the remainder was computed, which
// overflowed on any terminal narrow enough — the component's solver is what
// removes the whole class.
func TestTheResourceTablesHoldTheWidthInvariant(t *testing.T) {
	for _, width := range []int{60, 80, 100, 120, 180, 240} {
		m := feed(t, newTestModel(t), tea.WindowSizeMsg{Width: width, Height: 30})

		// RenderedWidth rather than the declared columns plus two cells each: a
		// column dropped for want of room renders nothing and hands its padding
		// back, so that arithmetic asks for less than the line spans (D61).
		for name, span := range map[string]int{
			"networks": m.networkTable.RenderedWidth(),
			"volumes":  m.volumeTable.RenderedWidth(),
		} {
			if want := width - 2; span != want {
				t.Errorf("%s at width %d: the line spans %d, want %d", name, width, span, want)
			}
		}
	}
}

// The cursor is resolved against the slice the rows were built from, so the
// action cannot land on a different object than the one highlighted.
func TestTheSelectedResourceIsTheHighlightedRow(t *testing.T) {
	m := feed(t, loadedModel(t), testutil.Key("tab")) // Networks

	m = feed(t, m, testutil.Key("down"))

	net := m.getSelectedNetwork()
	if net == nil {
		t.Fatal("nothing selected on a filled table")
	}
	if got := m.networkTable.Table().Rows()[m.networkTable.Cursor()][2]; got != net.Name {
		t.Errorf("the highlighted row shows %q while the action would take %q", got, net.Name)
	}
}

// bubbles/table leaves the cursor where it was when rows are replaced, so a
// refresh that returns fewer networks used to strand it past the end.
func TestARefreshWithFewerResourcesClampsTheCursor(t *testing.T) {
	m := feed(t, loadedModel(t), testutil.Key("tab"))
	m = feed(t, m, testutil.Key("G")) // last row

	m = feed(t, m, NetworksListMsg{Networks: networkFixtures()[:1]})

	net := m.getSelectedNetwork()
	if net == nil {
		t.Fatal("the cursor was left pointing past the end of the list")
	}
	if net.Name != "bridge" {
		t.Errorf("selected %q, want the one network that is left", net.Name)
	}
}

// Neither tab searches today, so `/` must stay inert rather than opening a bar
// this view's footer does not render for them.
func TestSlashDoesNothingOnTheResourceTabs(t *testing.T) {
	for _, tab := range []int{1, 2} { // Networks, Volumes
		m := loadedModel(t)
		for range tab {
			m = feed(t, m, testutil.Key("tab"))
		}

		m = feed(t, m, testutil.Key("/"))

		if m.InEditMode() {
			t.Errorf("tab %d: '/' opened a search on a table with nothing to search", tab)
		}
	}
}

// ── A scan asked for from outside ────────────────────────────────────────────

// The router sends this when a cached scan's stored result has gone missing:
// the row is still in the list, and the scan that replaces it belongs here, next
// to the cache it writes. The name is both the cache key and the scan target.
func TestAScanRequestRescansTheNamedImage(t *testing.T) {
	_, cmd := step(t, loadedModel(t), ScanRequestMsg{ImageName: "web:v3"})

	run := wantScanRun(t, cmd)
	if len(run.Items) != 1 || run.Items[0].Target != "web:v3" {
		t.Errorf("run targets = %+v, want the requested image alone", run.Items)
	}
}

func TestAnEmptyImageScanRequestDoesNothing(t *testing.T) {
	if _, cmd := step(t, loadedModel(t), ScanRequestMsg{}); cmd != nil {
		t.Error("an empty request started a scan")
	}
}

// A second request for an image already being scanned is dropped rather than
// queued, as ctrl+s on the row is.
func TestAScanRequestForARunningImageScanIsRefused(t *testing.T) {
	m := loadedModel(t)
	m = scanning(t, m, "web:v3")

	if _, cmd := step(t, m, ScanRequestMsg{ImageName: "web:v3"}); cmd != nil {
		t.Error("a duplicate request started a second scan")
	}
}
