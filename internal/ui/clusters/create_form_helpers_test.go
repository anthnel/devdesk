package clusters

import (
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/netproxy"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-63a2 (DEVDESK-880), the creation form: what the production code must provide for this package to
// compile.
//
//	create_checks.go
//	  var hostPathSensitivity = docker.HostPathSensitivity                  // seam: reads the file system
//	  var proxyForward = netproxy.ContainerForward                          // seam: func() netproxy.Forward
//	  type ProfileChecksMsg struct { Seq int; Warnings [][][]cluster.Warning } // [choice][variant], choice 0 the default profile, variant = worker count (create_variants_test.go)
//	  func profileChecksCmd(seq int, variants [][]cluster.Profile, caps cluster.Capabilities, facts formFacts) tea.Cmd   // OC-63b, OC-61b2: facts.proxy is readHostProxy(proxyForward()), read in Update; the other facts are the ports (create_ports_test.go)
//	create_form.go
//	  Model.form *createForm        // nil while the form is closed; N opens it, esc and a started creation close it
//	  const reasonChecking = "The profile is still being checked"
//	  func (m Model) formStatus() components.Status
//	  func (m Model) footerStatus() components.Status   // formStatus() while the form is open, else status(); RenderFooter and WantsBlink read it
//	  func (m Model) failureLine() (components.Status, bool)  // step 12b
//	New(cfg *config.Config) reads cfg.Kubernetes.Neutral() (cfg may be nil): the profiles offered and how many were dropped
//
// The Seq of a ProfileChecksMsg is NEVER the same for two openings of the form in one model (an answer
// that comes after the form was closed and opened again belongs to the first one and is dropped).
//
// What "height" means below: the height of the tea.WindowSizeMsg the router gives the view, which is
// the number of lines Render() returns when the body is taller than it.

// ── The seams ────────────────────────────────────────────────────────────────

func useSensitivity(t *testing.T, f func(hostPath string) (string, bool)) (calls *int) {
	t.Helper()
	previous := hostPathSensitivity
	calls = new(int)
	var mu sync.Mutex
	hostPathSensitivity = func(p string) (string, bool) {
		mu.Lock()
		*calls++
		mu.Unlock()
		return f(p)
	}
	t.Cleanup(func() { hostPathSensitivity = previous })
	return calls
}

func useProxy(t *testing.T, f netproxy.Forward) {
	t.Helper()
	previous := proxyForward
	proxyForward = func() netproxy.Forward { return f }
	t.Cleanup(func() { proxyForward = previous })
}

// proxyWithCredentials is a proxy variable whose value carries a user and a password: the one fact the
// form may say, never the value.
func proxyWithCredentials(secret string) netproxy.Forward {
	return netproxy.ForwardFromLookup(func(name string) (string, bool) {
		if name == "HTTPS_PROXY" {
			return "http://user:" + secret + "@proxy.invalid:3128", true
		}
		return "", false
	})
}

func nothingIsSensitive(string) (string, bool) { return "", false }

// ── Models ───────────────────────────────────────────────────────────────────

// modelWithConfig is a model built from cfg with the seams of the form neutralised: no proxy, no mount
// read. HOME is isolated and the footer timers are short.
func modelWithConfig(t *testing.T, cfg *config.Config) Model {
	t.Helper()
	testutil.FastTimers(t, &components.FooterMsgDuration)
	useProxy(t, netproxy.Forward{})
	useSensitivity(t, nothingIsSensitive)
	return feed(t, New(cfg), testutil.Resize(120, 30))
}

const (
	pinnedDigest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	// pinnedRef is the node image of the tested version: short enough to fit one line, pinned by a digest,
	// of the repository the backend declares as its default.
	pinnedRef = "n:1@" + pinnedDigest
)

// formCaps is a backend that creates, with a pinned node image for the tested version.
func formCaps() cluster.Capabilities {
	c := testCaps()
	c.DefaultImage = "n"
	c.NodeImages = map[string]string{toolVersion: pinnedRef}
	c.DefaultListenAddress = netip.MustParseAddr("127.0.0.1") // OC-61b2: where a port with no address listens
	return c
}

func formPrereq() cluster.Prerequisites {
	return cluster.Assess(cluster.Facts{
		Platform: cluster.PlatformLinux, Caps: formCaps(), Detected: true,
		Tool: cluster.Tool{Path: toolPath, Version: toolVersion},
	})
}

func formBackend(clusters ...cluster.Cluster) *clustertest.Fake {
	f := clustertest.New(clusters...)
	f.Caps = formCaps()
	f.ToolResult = cluster.Tool{Path: toolPath, Version: toolVersion}
	return f
}

// limitedBackend is a backend that gives a shorter name budget to a profile with two control planes.
type limitedBackend struct{ *clustertest.Fake }

func (limitedBackend) NameLimit(p cluster.Profile) int {
	planes := 0
	for _, n := range p.Nodes {
		if n.Role == cluster.RoleControlPlane {
			planes++
		}
	}
	if planes >= 2 {
		return 40
	}
	return cluster.MaxNameLength
}

func configWith(profiles ...config.ClusterProfile) *config.Config {
	cfg := config.Default()
	cfg.Kubernetes.Profiles = profiles
	return cfg
}

func profileNamed(name string, roles ...string) config.ClusterProfile {
	p := config.ClusterProfile{Name: name}
	for _, r := range roles {
		p.Nodes = append(p.Nodes, config.ProfileNode{Role: r})
	}
	return p
}

// readyOn is a model whose router answer named backend and whose first read delivered rows: the state
// `N` is pressed in.
func readyOn(t *testing.T, cfg *config.Config, backend cluster.Backend, rows ...ClusterRow) Model {
	t.Helper()
	isolateHome(t)
	m, _ := step(t, modelWithConfig(t, cfg), answerOf(backend, formPrereq()))
	if m.listSeq == 0 {
		t.Fatal("the answer started no read")
	}
	return feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: rows})
}

// readyWith is readyOn with the verdict of the router given: another tool, another version.
func readyWith(t *testing.T, cfg *config.Config, backend cluster.Backend, p cluster.Prerequisites, rows ...ClusterRow) Model {
	t.Helper()
	isolateHome(t)
	m, _ := step(t, modelWithConfig(t, cfg), answerOf(backend, p))
	return feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: rows})
}

// ready is readyOn with an untouched backend and no row.
func ready(t *testing.T, cfg *config.Config, rows ...ClusterRow) (Model, *clustertest.Fake) {
	t.Helper()
	fake := formBackend()
	return readyOn(t, cfg, fake, rows...), fake
}

// quickMsgs runs a Cmd and returns the messages that came back within a moment: a cursor blink or any other
// timer a form arms is not waited for (testutil.Msgs would sleep for it). The Cmds of a batch run in
// parallel.
func quickMsgs(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	answer := make(chan tea.Msg, 1)
	go func() { answer <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-answer:
	case <-time.After(100 * time.Millisecond):
		return nil
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		results := make([][]tea.Msg, len(batch))
		var wg sync.WaitGroup
		for i, c := range batch {
			wg.Add(1)
			go func() { defer wg.Done(); results[i] = quickMsgs(c) }()
		}
		wg.Wait()
		var out []tea.Msg
		for _, r := range results {
			out = append(out, r...)
		}
		return out
	}
	if msg == nil {
		return nil
	}
	return []tea.Msg{msg}
}

// settle feeds the messages of a Cmd (those that come back quickly) to the model, as the program would.
func settle(t testing.TB, m Model, cmd tea.Cmd) (Model, []tea.Msg) {
	t.Helper()
	msgs := quickMsgs(cmd)
	for _, msg := range msgs {
		if _, ok := msg.(shared.ClusterPrerequisitesRequestMsg); ok {
			continue
		}
		m, _ = step(t, m, msg)
	}
	return m, msgs
}

// formOpened presses N and returns the model with the form open and the answer of the checks NOT delivered
// (the profile is still being checked), with the Cmd of the key press.
func formOpened(t *testing.T, m Model) (Model, tea.Cmd) {
	t.Helper()
	m, cmd := press(t, m, keymap.New)
	if m.form == nil {
		t.Fatalf("N did not open the form (footer %q)", m.footer.Text())
	}
	return m, cmd
}

// openedChecked is formOpened, with the answer of the checks delivered: the button is live.
func openedChecked(t *testing.T, m Model) Model {
	t.Helper()
	m, cmd := formOpened(t, m)
	m, msgs := settle(t, m, cmd)
	if _, ok := firstOf[ProfileChecksMsg](msgs); !ok {
		t.Fatal("the opening of the form returned no ProfileChecksMsg")
	}
	return m
}

// checksOf is the ProfileChecksMsg the Cmd of N produces.
func checksOf(t *testing.T, cmd tea.Cmd) ProfileChecksMsg {
	t.Helper()
	msg, ok := firstOf[ProfileChecksMsg](quickMsgs(cmd))
	if !ok {
		t.Fatal("the Cmd produced no ProfileChecksMsg")
	}
	return msg
}

// ── Reading what the form shows ──────────────────────────────────────────────

// bodyOf is the lines Render() returns, stripped and trimmed on the right.
func bodyOf(m Model) []string {
	lines := strings.Split(ansi.Strip(m.Render()), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	return lines
}

func bodyText(m Model) string { return strings.Join(bodyOf(m), "\n") }

// flat is the body on one line with every run of spaces folded: a wrapped sentence reads as written.
func flat(m Model) string { return strings.Join(strings.Fields(bodyText(m)), " ") }

// lineHolding is the first line of the body that contains sub.
func lineHolding(m Model, sub string) (string, bool) {
	for _, l := range bodyOf(m) {
		if strings.Contains(l, sub) {
			return l, true
		}
	}
	return "", false
}

func wantLine(t *testing.T, m Model, sub string) string {
	t.Helper()
	l, ok := lineHolding(m, sub)
	if !ok {
		t.Fatalf("no line holds %q:\n%s", sub, bodyText(m))
	}
	return l
}

func wantNoLine(t *testing.T, m Model, sub string) {
	t.Helper()
	if l, ok := lineHolding(m, sub); ok {
		t.Errorf("a line holds %q: %q", sub, l)
	}
}

// field is a field line: the marker (the focus mark or two spaces), the label, the chevron, the value.
func field(label string, focused bool) string {
	if focused {
		return theme.IconCircleSmall + " " + label + " "
	}
	return "  " + label + " "
}

// cycleLabels are the fields drawn with the select icon (Rule 132).
var cycleLabels = map[string]bool{"Profile": true, "Workers": true, "Kubernetes": true, "Routing": true}

// isFieldLine reports whether a stripped line is the line of the top field label, however the label is
// padded. A cycle field needs its select icon, so a summary entry of the same name is not taken for it.
func isFieldLine(line, label string) bool {
	rest, ok := strings.CutPrefix(line, field(label, false))
	if !ok {
		rest, ok = strings.CutPrefix(line, field(label, true))
	}
	if !ok {
		return false
	}
	rest = strings.TrimLeft(rest, " ")
	if cycleLabels[label] {
		if rest, ok = strings.CutPrefix(rest, theme.IconSelect+" "); !ok {
			return false
		}
		rest = strings.TrimLeft(rest, " ")
	}
	return strings.HasPrefix(rest, theme.IconChevronRight)
}

// fieldIndex is the index of the line of a field, -1 when there is none.
func fieldIndex(lines []string, label string) int {
	return slices.IndexFunc(lines, func(l string) bool { return isFieldLine(stripped(l), label) })
}

// fieldLine is the line of a top field, stripped and trimmed on the right.
func fieldLine(t *testing.T, m Model, label string) string {
	t.Helper()
	lines := bodyOf(m)
	i := fieldIndex(lines, label)
	if i < 0 {
		t.Fatalf("no %q field line:\n%s", label, bodyText(m))
	}
	return lines[i]
}

// nameLine is the line of the Name field, without the cursor.
func nameLine(t *testing.T, m Model) string {
	t.Helper()
	return fieldLine(t, m, "Name")
}

// nameValue is what the Name field holds, read from its line.
func nameValue(t *testing.T, m Model) string {
	t.Helper()
	_, v, _ := strings.Cut(nameLine(t, m), theme.IconChevronRight+" ")
	return strings.TrimSpace(v)
}

func profileValue(t *testing.T, m Model) string {
	t.Helper()
	_, v, _ := strings.Cut(fieldLine(t, m, "Profile"), theme.IconChevronRight+" ")
	if i := strings.Index(v, "  ("); i >= 0 {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}

// buttonLine is the line of the Create button, "" when it is out of the window.
func buttonLine(m Model) string {
	lines := strings.Split(m.Render(), "\n")
	if i := buttonAt(lines); i >= 0 {
		return strings.TrimSpace(stripped(lines[i]))
	}
	return ""
}

// entry is one labelled line of the summary: Label › value, then the lines that continue it.
type entry struct {
	Group string // the title of its group, "" for the lines after the groups
	Label string
	Value string   // the first line
	Cont  []string // the continuation lines, indentation removed
	Col   int      // the cell column where the value starts
}

// full is the value with its continuation lines put back, joined with join.
func (e entry) full(join string) string {
	return strings.Join(append([]string{e.Value}, e.Cont...), join)
}

// lines is the value line by line.
func (e entry) lines() []string { return append([]string{e.Value}, e.Cont...) }

// The groups of the summary (DEVDESK-1094).
const (
	groupCluster = "Cluster"
	groupImages  = "Images"
	groupPorts   = "Ports on this machine"
	groupFiles   = "Files"
)

var summaryTitles = []string{groupCluster, groupImages, groupPorts, groupFiles}

// summaryBlock is the block "What will be created".
type summaryBlock struct {
	Order   []string // the titles, and the labels of the lines that are in no group, in screen order
	Entries []entry
	Images  []string // the lines of the Images group at indent 4, indentation removed
	Mirrors []string // the lines of the Images group at indent 6, indentation removed
}

// imageText is the image lines put back together, without any space nor node count: what a full reference is
// looked up in.
func (s summaryBlock) imageText() string {
	return nodeCount.ReplaceAllString(unspacedText(strings.Join(s.Images, "")), "")
}

var nodeCount = regexp.MustCompile(`\(\d+nodes\)`)

func unspacedText(s string) string { return strings.Join(strings.Fields(s), "") }

// parseSummary reads the block "What will be created" of the body (the form must be tall enough to show it):
// group titles at indent 2, their entries at indent 4 (images have no label, a mirror is at indent 6), then
// the lines of no group at indent 2.
func parseSummary(t *testing.T, m Model) summaryBlock {
	t.Helper()
	lines := bodyOf(m)
	start := slices.IndexFunc(lines, func(l string) bool { return strings.TrimSpace(l) == "What will be created" })
	if start < 0 {
		t.Fatalf("no \"What will be created\" line:\n%s", bodyText(m))
	}
	var out summaryBlock
	group, open := "", false // open: the last entry can still be continued
	for _, l := range lines[start+1:] {
		text := strings.TrimSpace(l)
		if text == "" {
			break
		}
		indent := len(l) - len(strings.TrimLeft(l, " "))
		before, after, isEntry := strings.Cut(l, " "+theme.IconChevronRight+" ")
		switch {
		case indent == 2 && slices.Contains(summaryTitles, text):
			group, open = text, false
			out.Order = append(out.Order, text)
		case isEntry && (indent == 2 || (indent == 4 && group != "")):
			e := entry{Group: group, Label: strings.TrimSpace(before), Value: after, Col: ansi.StringWidth(before) + 2 + ansi.StringWidth(theme.IconChevronRight)}
			if indent == 2 {
				e.Group, group = "", ""
				out.Order = append(out.Order, e.Label)
			}
			out.Entries, open = append(out.Entries, e), true
		case group == groupImages && indent == 4:
			out.Images = append(out.Images, text)
		case group == groupImages && indent == 6:
			out.Mirrors = append(out.Mirrors, text)
		case open && indent >= out.Entries[len(out.Entries)-1].Col:
			last := &out.Entries[len(out.Entries)-1]
			last.Cont = append(last.Cont, l[last.Col:])
		default:
			t.Fatalf("a summary line that is no title, no entry, no image and continues none (indent %d): %q\n%s", indent, l, bodyText(m))
		}
	}
	return out
}

// summaryOf is the labelled lines of the summary.
func summaryOf(t *testing.T, m Model) []entry {
	t.Helper()
	return parseSummary(t, m).Entries
}

func entryNamed(t *testing.T, entries []entry, label string) entry {
	t.Helper()
	for _, e := range entries {
		if e.Label == label {
			return e
		}
	}
	var labels []string
	for _, e := range entries {
		labels = append(labels, e.Label)
	}
	t.Fatalf("no summary entry %q among %v", label, labels)
	return entry{}
}

func hasEntry(entries []entry, label string) bool {
	for _, e := range entries {
		if e.Label == label {
			return true
		}
	}
	return false
}

// retyped deletes what the focused text field holds and types s.
func retyped(t *testing.T, m Model, s string) Model {
	t.Helper()
	for range 80 {
		m, _ = press(t, m, "backspace")
	}
	return typeText(t, m, s)
}

// pressEach sends the keys in order.
func pressEach(t *testing.T, m Model, keys ...string) Model {
	t.Helper()
	for _, k := range keys {
		m, _ = press(t, m, k)
	}
	return m
}

// atButton moves the focus to the Create button from wherever it is.
func atButton(t *testing.T, m Model) Model {
	return pressEach(t, m, "down", "down", "down", "down", "down", "down", "down", "down")
}

// atName moves the focus to the Name field: down to the button, then one up.
func atName(t *testing.T, m Model) Model {
	return pressEach(t, atButton(t, m), "up")
}

// submitted presses enter and returns the registration the router would receive, if there is one.
func submitted(t *testing.T, m Model) (Model, jobs.StartMsg, bool) {
	t.Helper()
	m, cmd := press(t, m, "enter")
	for _, msg := range quickMsgs(cmd) {
		if start, ok := msg.(jobs.StartMsg); ok {
			return m, start, true
		}
	}
	return m, jobs.StartMsg{}, false
}
