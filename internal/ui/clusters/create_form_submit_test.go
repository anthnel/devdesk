package clusters

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-63a2 (DEVDESK-880), step 13 of the amended plan: the keys of the form, the one barrier (the Create
// button, G11b is its static half), the name judged like the backend judges it (Rule 140) and what the
// button freezes (G14).

const curlyUnderline = "4:3" // the SGR of the curly underline of theme.StyleInvalidField

// focusIs says which of the six stops has the focus, from the rendered form.
func focusIs(t *testing.T, m Model) string {
	t.Helper()
	body := bodyText(m)
	switch {
	case strings.Contains(body, theme.IconCircleSmall+" Profile"):
		return "profile"
	case strings.Contains(body, theme.IconCircleSmall+" Workers"):
		return "workers"
	case strings.Contains(body, theme.IconCircleSmall+" Kubernetes"):
		return "kubernetes"
	case strings.Contains(body, theme.IconCircleSmall+" Routing"):
		return "routing"
	case strings.Contains(body, theme.IconCircleSmall+" Name"):
		return "name"
	}
	lines := strings.Split(m.Render(), "\n")
	last := lines[len(lines)-1]
	if strings.Contains(last, theme.RenderButton("Create", true, "primary")) || strings.Contains(last, theme.RenderButton("Create anyway", true, "primary")) ||
		strings.Contains(last, theme.RenderButton("Checking the profile...", true, "disabled")) {
		return "button"
	}
	t.Fatalf("no field has the focus:\n%s", bodyText(m))
	return ""
}

func cfgCI() *config.Config { return configWith(profileNamed("ci", "control-plane")) }

func TestOnlyTheCreateButtonStartsACreation(t *testing.T) {
	m, fake := ready(t, cfgCI())
	m = openedChecked(t, m)

	// Every key at every stop but the button's enter: none of them creates, none closes the form.
	for _, key := range []string{"enter", "down", "up", "left", "right", "pgdown", "pgup", "x", "N", "?", "tab", "ctrl+r", "space"} {
		for _, stop := range []string{"profile", "workers", "kubernetes", "routing", "name", "button"} {
			if key == "enter" && stop == "button" {
				continue
			}
			m = pressEach(t, m, "up", "up", "up", "up", "up", "up", "up", "up")
			m = downTo(t, m, stop)
			var started bool
			m, _, started = submittedKey(t, m, key)
			if started {
				t.Errorf("%q at the %s stop started a creation", key, stop)
			}
			if m.form == nil {
				t.Fatalf("%q at the %s stop closed the form", key, stop)
			}
		}
	}
	if fake.CreateCalls() != 0 {
		t.Fatalf("Create was called %d times by keys that are not the button", fake.CreateCalls())
	}
}

// With no routing the stops are six and only six, in order, with no wrap; enter walks them and only the button creates.
func TestEnterWalksTheSixStopsAndOnlyTheButtonCreates(t *testing.T) {
	m, fake := ready(t, cfgCI())
	m = openedChecked(t, m)

	var walked []string
	for range 7 {
		walked = append(walked, focusIs(t, m))
		m, _ = press(t, m, "down")
	}
	if got, want := strings.Join(walked, ","), "profile,workers,kubernetes,routing,name,button,button"; got != want {
		t.Errorf("↓ visits %s, want %s", got, want)
	}
	walked = nil
	for range 7 {
		walked = append(walked, focusIs(t, m))
		m, _ = press(t, m, "up")
	}
	if got, want := strings.Join(walked, ","), "button,name,routing,kubernetes,workers,profile,profile"; got != want {
		t.Errorf("↑ visits %s, want %s", got, want)
	}

	for _, want := range []string{"workers", "kubernetes", "routing", "name", "button"} {
		var started bool
		m, _, started = submitted(t, m)
		if started || focusIs(t, m) != want {
			t.Fatalf("enter: started %v, focus %s, want a move to %s and no creation", started, focusIs(t, m), want)
		}
	}
	m, start, started := submitted(t, m)
	if !started {
		t.Fatal("enter on the button started nothing")
	}
	if m.form != nil {
		t.Error("the form is still open after Create")
	}
	if got := start.Run.Items[0].Target; got != "cluster:dev" {
		t.Errorf("the run targets %q, want cluster:dev (the name the form showed)", got)
	}
	if fake.CreateCalls() != 0 {
		t.Error("Create was called in Update: the call is the Work of the registration")
	}
	// One creation, not two: a second enter has no form to answer.
	if _, _, again := submitted(t, m); again {
		t.Error("a second enter started a second creation")
	}
}

// downTo moves the focus down until it is on stop, and fails rather than loop when the stop does not exist.
func downTo(t *testing.T, m Model, stop string) Model {
	t.Helper()
	for range 6 {
		if focusIs(t, m) == stop {
			return m
		}
		m, _ = press(t, m, "down")
	}
	t.Fatalf("↓ never reaches the %s stop", stop)
	return m
}

// submittedKey sends one key and says whether it produced a registration.
func submittedKey(t *testing.T, m Model, key string) (Model, jobs.StartMsg, bool) {
	t.Helper()
	m, cmd := press(t, m, key)
	for _, msg := range quickMsgs(cmd) {
		if start, ok := msg.(jobs.StartMsg); ok {
			return m, start, true
		}
	}
	return m, jobs.StartMsg{}, false
}

func TestEscClosesTheFormAndCreatesNothing(t *testing.T) {
	for _, stop := range []string{"profile", "workers", "kubernetes", "routing", "name", "button"} {
		t.Run(stop, func(t *testing.T) {
			m, fake := ready(t, cfgCI())
			m = openedChecked(t, m)
			m = pressEach(t, m, "up", "up", "up", "up", "up", "up", "up", "up")
			m = downTo(t, m, stop)

			m, start, started := submittedKey(t, m, "esc")

			if m.form != nil || started || start.Work != nil {
				t.Errorf("esc at %s: form open %v, creation started %v", stop, m.form != nil, started)
			}
			if m.InEditMode() {
				t.Error("the form is closed and the view still says it is in edit mode")
			}
			if fake.CreateCalls() != 0 {
				t.Error("Create was called")
			}
		})
	}
}

func TestCreateIsDisabledWhileTheProfileIsChecked(t *testing.T) {
	m, _ := ready(t, config.Default())
	m, _ = formOpened(t, m)
	m = atButton(t, m)

	m, _, started := submitted(t, m)

	if started {
		t.Fatal("Create started a creation before the checks came back: the warnings had not been shown")
	}
	if m.form == nil {
		t.Error("the form closed")
	}
	if reasonChecking != "The profile is still being checked" {
		t.Errorf("reasonChecking = %q", reasonChecking)
	}
	if got := m.footer.Text(); got != "The profile is still being checked" {
		t.Errorf("footer = %q, want %q", got, "The profile is still being checked")
	}
	if m.footer.Level() != components.LevelWarning {
		t.Errorf("level = %v, want Warning: a refusal is never silent", m.footer.Level())
	}
}

func TestSubmitChecksTheAvailabilityAgain(t *testing.T) {
	m, fake := ready(t, config.Default())
	m = openedChecked(t, m)
	m = atButton(t, m)

	// The engine goes away while the user types.
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Err: engineDownError(dockerUnreachable())})
	if m.form == nil {
		t.Fatal("setup: the form closed when the engine went away")
	}
	want := (&docker.UnavailableError{Reason: docker.EngineUnreachable, Engine: engine.Docker}).UserMessage()
	if got := m.createAvailability().Reason; got == "" || got != want {
		t.Fatalf("createAvailability() = %q, want the sentence of the engine layer %q", got, want)
	}

	m, _, started := submitted(t, m)

	if started {
		t.Error("Create started a creation on an engine that cannot be asked")
	}
	if m.form == nil {
		t.Error("the form closed: the user keeps what they typed")
	}
	if got := m.footer.Text(); got != want || m.footer.Level() != components.LevelWarning {
		t.Errorf("footer = %q at level %v, want %q at Warning", got, m.footer.Level(), want)
	}
	if fake.CreateCalls() != 0 {
		t.Error("Create was called")
	}
}

// ── The name (Rule 140, G5, G6) ──────────────────────────────────────────────

func TestTheNameIsJudgedLikeTheBackendJudgesIt(t *testing.T) {
	devRow := rowOf(clusterOf("dev", 1, 0), cluster.OriginDevDesk)
	dev := mustParse("dev")
	being := func(m Model) Model {
		reg := newRegistryAt(startAt)
		reg.start(reg.provision("other", "dev"), "dev")
		return feed(t, m, reg.changed(ctxName))
	}
	files := func(kind cluster.DedicatedFile) func(Model) Model {
		return func(m Model) Model {
			return feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: m.table.Items(), Dedicated: map[string]cluster.DedicatedFile{"dev": kind}})
		}
	}
	long := func(n int) string { return strings.Repeat("a", n) }
	for _, tc := range []struct {
		name    string
		rows    []ClusterRow
		prepare func(Model) Model
		profile bool // step to the profile with two control planes
		typed   string
		want    string // "" = accepted
	}{
		{name: "empty", typed: "", want: cluster.ReasonNameEmpty},
		{name: "a capital", typed: "Dev", want: cluster.ReasonNameStart},
		{name: "a character the rule refuses", typed: "a_b", want: cluster.ReasonNameCharacters},
		{name: "a trailing dash", typed: "dev-", want: cluster.ReasonNameEnd},
		{name: "fifty characters", typed: long(50), want: cluster.ReasonNameTooLong},
		{name: "forty-one characters, a profile with two control planes", profile: true, typed: long(41), want: cluster.ReasonNameTooLongForProfile(40)},
		{name: "forty-one characters, the default profile", typed: long(41)},
		{name: "a name that is listed", rows: []ClusterRow{devRow}, typed: "dev", want: cluster.NameTakenMessage(dev)},
		{name: "a name being created in another context", prepare: being, typed: "dev", want: cluster.NameBeingCreatedMessage(dev)},
		{name: "a kubeconfig that may hold credentials", prepare: files(cluster.DedicatedHeld), typed: "dev", want: cluster.KubeconfigLeftMessage(dev)},
		{name: "a dedicated path that is not a file", prepare: files(cluster.DedicatedOther), typed: "dev", want: cluster.KubeconfigUnsafeMessage(dev)},
		{name: "the residue of a deletion is replaced by Create", prepare: files(cluster.DedicatedResidue), typed: "dev"},
		{name: "listed wins over being created", rows: []ClusterRow{devRow}, prepare: being, typed: "dev", want: cluster.NameTakenMessage(dev)},
		{name: "being created wins over a kubeconfig", prepare: func(m Model) Model { return files(cluster.DedicatedHeld)(being(m)) }, typed: "dev", want: cluster.NameBeingCreatedMessage(dev)},
		{name: "a free name", typed: "ok-name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := configWith(profileNamed("two", "control-plane", "control-plane"))
			m := readyOn(t, cfg, limitedBackend{formBackend()}, tc.rows...)
			if tc.prepare != nil {
				m = tc.prepare(m)
			}
			m = openedChecked(t, m)
			if tc.profile {
				m, _ = press(t, m, "right")
			}
			m = atName(t, m)
			m = retyped(t, m, tc.typed)

			// Nothing is invalid before the first refused Create, however wrong the text is.
			if strings.Contains(m.Render(), curlyUnderline) || m.footerStatus().Text != "" {
				t.Fatalf("the field is marked before any Create (underline %v, footer %q): Rule 140", strings.Contains(m.Render(), curlyUnderline), m.footerStatus().Text)
			}

			m = pressEach(t, m, "down")
			m, _, started := submitted(t, m)

			if tc.want == "" {
				if !started {
					t.Fatalf("Create refused a name that is fine: footer %q", m.footerStatus().Text)
				}
				return
			}
			if started {
				t.Fatal("Create started a creation with a name the backend refuses")
			}
			if m.form == nil {
				t.Fatal("the form closed on a refusal")
			}
			if st := m.footerStatus(); st.Text != tc.want || st.Level != components.LevelError || st.Activity {
				t.Errorf("footer = %+v, want %q at level Error, derived", st, tc.want)
			}
			if got := footerLine(m); got != tc.want {
				t.Errorf("the rendered footer says %q, want %q", got, tc.want)
			}
			if !strings.Contains(nameLineRaw(t, m), curlyUnderline) {
				t.Error("the Name field is not underlined (Rule 140: the underline is never the only carrier, nor is the footer)")
			}
			if strings.Contains(footerLine(m), "(+") {
				t.Errorf("footer = %q: one error at a time", footerLine(m))
			}

			// A keystroke that corrects removes the underline and the sentence.
			m = atName(t, m) // the refusal already put the focus there
			m = retyped(t, m, "fixed-name")
			if strings.Contains(m.Render(), curlyUnderline) || m.footerStatus().Text != "" {
				t.Errorf("after the correction: underline %v, footer %q, want neither", strings.Contains(m.Render(), curlyUnderline), m.footerStatus().Text)
			}
			// And a later error shows at once, since the first refusal armed the revalidation.
			m = retyped(t, m, "Bad")
			if !strings.Contains(m.Render(), curlyUnderline) || m.footerStatus().Text != cluster.ReasonNameStart {
				t.Errorf("after a new mistake: underline %v, footer %q, want it said at once", strings.Contains(m.Render(), curlyUnderline), m.footerStatus().Text)
			}
		})
	}
}

// nameLineRaw is the line of the Name field with its styles.
func nameLineRaw(t *testing.T, m Model) string {
	t.Helper()
	for _, l := range strings.Split(m.Render(), "\n") {
		if strings.Contains(stripped(l), "Name "+theme.IconChevronRight) {
			return l
		}
	}
	t.Fatalf("no Name line:\n%s", bodyText(m))
	return ""
}

// G5: the profile is a step of the form, and a step revalidates: a name that fits one profile does not fit the
// next, and the first refusal armed the revalidation.
func TestAProfileStepRevalidatesTheName(t *testing.T) {
	cfg := configWith(profileNamed("two", "control-plane", "control-plane"))
	m := readyOn(t, cfg, limitedBackend{formBackend()})
	m = openedChecked(t, m)
	m, _ = press(t, m, "right") // two: limit 40
	m = atName(t, m)
	m = retyped(t, m, strings.Repeat("a", 41))
	m = pressEach(t, m, "down")
	m, _, started := submitted(t, m)
	if started || m.footerStatus().Text != cluster.ReasonNameTooLongForProfile(40) {
		t.Fatalf("setup: started %v, footer %q, want the refusal of the limit of 40", started, m.footerStatus().Text)
	}

	m = pressEach(t, m, "up", "up", "up", "up", "up", "up", "up", "up", "left") // the default profile has no such limit
	if st := m.footerStatus(); st.Text != "" || strings.Contains(m.Render(), curlyUnderline) {
		t.Errorf("after stepping to the default profile: footer %q, underline %v, want the error gone", st.Text, strings.Contains(m.Render(), curlyUnderline))
	}
	m, _ = press(t, m, "right") // and back
	if got := m.footerStatus().Text; got != cluster.ReasonNameTooLongForProfile(40) {
		t.Errorf("after stepping back: footer %q, want the limit said again", got)
	}
}

// ── What the button freezes (G14) ────────────────────────────────────────────

func TestTheButtonFreezesTheProfileThatWasShown(t *testing.T) {
	useLane(t)
	home := t.TempDir()
	useHome(t, home, nil)
	p := profileNamed("two", "control-plane", "worker")
	p.Ports = []config.ProfilePort{{HostPort: 8080, NodePort: 80}}
	m, fake := ready(t, configWith(p))
	m = openedChecked(t, m)
	m, _ = press(t, m, "right") // two
	m, _, started := submitted(t, m)
	if started {
		t.Fatal("enter on Profile started a creation")
	}
	m = atButton(t, m)
	_, start, started := submitted(t, m)
	if !started {
		t.Fatal("Create started nothing")
	}

	if got := start.Run.Items[0].Target; got != "cluster:two" {
		t.Errorf("the run targets %q, want cluster:two", got)
	}
	startedMsg := startedBy(t, start)
	created := createdBy(t, startedMsg)
	if created.Err != nil {
		t.Fatalf("Create failed: %v", created.Err)
	}

	reqs := fake.Requests()
	if len(reqs) != 1 {
		t.Fatalf("%d requests, want 1", len(reqs))
	}
	req := reqs[0]
	if req.Name.String() != "two" || req.Wait != cluster.DefaultWait {
		t.Errorf("request = name %q, wait %v, want two and the default wait", req.Name, req.Wait)
	}
	if want := filepath.Join(home, ".kube", "devdesk-two.yaml"); req.Kubeconfig != want {
		t.Errorf("kubeconfig = %q, want %q", req.Kubeconfig, want)
	}
	wantNodes := []cluster.NodeSpec{{Role: cluster.RoleControlPlane}, {Role: cluster.RoleWorker}}
	if len(req.Profile.Nodes) != 2 || req.Profile.Nodes[0] != wantNodes[0] || req.Profile.Nodes[1] != wantNodes[1] {
		t.Errorf("nodes = %+v, want the profile that was shown %+v", req.Profile.Nodes, wantNodes)
	}
	if len(req.Profile.Ports) != 1 || req.Profile.Ports[0].HostPort != 8080 {
		t.Errorf("ports = %+v, want the shown 8080", req.Profile.Ports)
	}
}

// The default profile is generated at the opening and given as it was shown, with the image the tool pins
// for its version.
func TestTheDefaultProfileIsCreatedWithItsPinnedImage(t *testing.T) {
	useLane(t)
	useHome(t, t.TempDir(), nil)
	m, fake := ready(t, config.Default())
	m = openedChecked(t, m)
	m = atButton(t, m)
	m, start, started := submitted(t, m)
	if !started {
		t.Fatalf("Create started nothing: %q", m.footerStatus().Text)
	}
	if created := createdBy(t, startedBy(t, start)); created.Err != nil {
		t.Fatal(created.Err)
	}

	req := fake.Requests()[0]
	if len(req.Profile.Nodes) != 1 || req.Profile.Nodes[0].Role != cluster.RoleControlPlane || req.Profile.Nodes[0].Image != pinnedRef {
		t.Errorf("nodes = %+v, want one control plane with %s", req.Profile.Nodes, pinnedRef)
	}
	if req.Name.String() != "dev" {
		t.Errorf("name = %q, want dev", req.Name)
	}
}

// ── Text is text (A9, Rule 111) ──────────────────────────────────────────────

func TestTheFormTakesLettersAndPastesAsText(t *testing.T) {
	m, _ := ready(t, cfgCI())
	m = openedChecked(t, m)
	for _, stop := range []string{"profile", "workers", "kubernetes", "routing", "name", "button"} {
		m = downTo(t, m, stop)
		if !m.InEditMode() {
			t.Errorf("InEditMode() is false at the %s stop: q would quit DevDesk in the middle of a form", stop)
		}
	}

	m = atName(t, m)
	m = retyped(t, m, "")
	m = typeText(t, m, "DqN?x")
	if got := nameValue(t, m); got != "DqN?x" {
		t.Errorf("Name = %q, want the letters typed as text (D, q, N and ? are keys elsewhere)", got)
	}
	if m.form == nil {
		t.Fatal("a letter closed the form")
	}

	m = retyped(t, m, "")
	m = feed(t, m, testutil.Paste("ci\nx"))
	if got := nameValue(t, m); got != "ci x" {
		t.Errorf("Name = %q after a paste, want the newline turned into a space (Rule 111)", got)
	}

	// A letter or a paste where there is no text field does nothing.
	for _, stop := range []string{"profile", "workers", "button"} {
		m = pressEach(t, m, "up", "up", "up", "up", "up", "up", "up", "up")
		m = downTo(t, m, stop)
		before := bodyText(m)
		m, cmd := press(t, m, "x")
		m = feed(t, m, testutil.Paste("zzz"))
		if after := bodyText(m); after != before {
			t.Errorf("a letter or a paste at the %s stop changed the form", stop)
		}
		for _, msg := range quickMsgs(cmd) {
			if _, ok := msg.(jobs.StartMsg); ok {
				t.Errorf("a letter at the %s stop started a creation", stop)
			}
		}
	}
}
