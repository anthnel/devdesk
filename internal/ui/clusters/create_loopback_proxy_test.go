package clusters

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/netproxy"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-63b (DEVDESK-881), step 2: the form reads the proxy of the machine when it opens and says, with a
// Warn, that a proxy on the loopback cannot be reached from the cluster nodes.
//
// What the production code must provide for this package to compile (create_checks.go, create_form.go,
// create_form_render.go, help.go):
//
//	type hostProxy struct {                   // the facts of the host the checks need, read in Update
//	    credentials bool                      // netproxy.Forward.HasCredentials
//	    loopback    cluster.LoopbackProxy     // netproxy.Forward.Loopback: Variable and Display, zero for none
//	}
//	func readHostProxy(f netproxy.Forward) hostProxy   // pure: no I/O, never the value of a proxy
//	func profileChecksCmd(seq int, profiles []cluster.Profile, caps cluster.Capabilities, host hostProxy) tea.Cmd
//
// openCreateForm calls readHostProxy(proxyForward()) in Update (Rule 110) and hands the result to the Cmd,
// which sets Checks.ProxyCredentials and Checks.ProxyLoopback and never reads the seam itself.
// currentWarnings puts every warning with an empty Field first (the facts of the host, in the order
// Profile.Warnings gave them: credentials, then loopback), then the warnings of the profile, whatever
// their text. The help gains one sentence after the one about credentials.
//
// The rule never reads NO_PROXY: the tool completes it for the node itself, so a check of the user's value
// would warn falsely (measured). The proxy is still handed to the tool as it is.

const (
	loopbackHTTPS = "http://127.0.0.1:3128"
	loopbackMark  = "points at this machine"
)

// loopbackSentence is the Warn the plan agreed on, spelled here and not taken from production code.
func loopbackSentence(variable, display string) string {
	return variable + " points at this machine (" + display + "), which the cluster nodes cannot reach — images pulled inside the cluster may fail"
}

// proxyOf is a proxy environment: the variables of env, read as the process reads its own.
func proxyOf(env map[string]string) netproxy.Forward {
	return netproxy.ForwardFromLookup(func(name string) (string, bool) {
		v, ok := env[name]
		return v, ok
	})
}

// openedWith opens the form of cfg at width x height with the proxy of the test in place and the answer of
// the checks delivered.
func openedWith(t *testing.T, cfg *config.Config, width, height int, f netproxy.Forward) Model {
	t.Helper()
	m, _ := ready(t, cfg)
	m = feed(t, m, testutil.Resize(width, height))
	useProxy(t, f)
	return openedChecked(t, m)
}

// hostWarnings is what the checks say, for the default profile, of a proxy environment.
func hostWarnings(t *testing.T, env map[string]string) []cluster.Warning {
	t.Helper()
	m, _ := ready(t, config.Default())
	useProxy(t, proxyOf(env))
	_, cmd := formOpened(t, m)
	return checksOf(t, cmd).Warnings[0][0]
}

// ── The fact is read from the proxy ──────────────────────────────────────────

func TestReadHostProxyReadsTheFactsAndNeverTheValue(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
		want hostProxy
	}{
		{"no proxy", nil, hostProxy{}},
		{"a remote proxy", map[string]string{"HTTPS_PROXY": "http://proxy.invalid:3128"}, hostProxy{}},
		{"a remote proxy with credentials", map[string]string{"HTTPS_PROXY": "http://user:s3cr3t@proxy.invalid:3128"}, hostProxy{credentials: true}},
		{"a loopback proxy", map[string]string{"HTTPS_PROXY": loopbackHTTPS},
			hostProxy{loopback: cluster.LoopbackProxy{Variable: "HTTPS_PROXY", Display: loopbackHTTPS}}},
		{"a loopback proxy with credentials, shown without them", map[string]string{"HTTPS_PROXY": "http://user:s3cr3t@127.0.0.1:3128"},
			hostProxy{credentials: true, loopback: cluster.LoopbackProxy{Variable: "HTTPS_PROXY", Display: loopbackHTTPS}}},
		{"the lower case variable is the one named", map[string]string{"http_proxy": "localhost:8080"},
			hostProxy{loopback: cluster.LoopbackProxy{Variable: "http_proxy", Display: "http://localhost:8080"}}},
		{"HTTPS before HTTP", map[string]string{"HTTP_PROXY": "http://localhost:1", "HTTPS_PROXY": "http://127.0.0.1:2"},
			hostProxy{loopback: cluster.LoopbackProxy{Variable: "HTTPS_PROXY", Display: "http://127.0.0.1:2"}}},
		{"a remote HTTPS proxy does not hide a loopback HTTP one", map[string]string{"HTTPS_PROXY": "http://proxy.invalid:3128", "HTTP_PROXY": loopbackHTTPS},
			hostProxy{loopback: cluster.LoopbackProxy{Variable: "HTTP_PROXY", Display: loopbackHTTPS}}},
		{"NO_PROXY alone is no proxy", map[string]string{"NO_PROXY": "127.0.0.1,localhost"}, hostProxy{}},
		{"a query and a fragment are not shown", map[string]string{"HTTPS_PROXY": "http://127.0.0.1:3128/?token=canary#frag"},
			hostProxy{loopback: cluster.LoopbackProxy{Variable: "HTTPS_PROXY", Display: loopbackHTTPS}}},
		{"credentials and a path are not shown", map[string]string{"HTTPS_PROXY": "socks5://u:canary@localhost:1080/path"},
			hostProxy{credentials: true, loopback: cluster.LoopbackProxy{Variable: "HTTPS_PROXY", Display: "socks5://localhost:1080"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := readHostProxy(proxyOf(tc.env))
			for _, hostile := range []string{"canary", "token", "frag", "/path", "?", "#", "@"} {
				if strings.Contains(got.loopback.Display, hostile) {
					t.Errorf("the display %q holds %q", got.loopback.Display, hostile)
				}
			}
			if got != tc.want {
				t.Errorf("readHostProxy = %+v, want %+v", got, tc.want)
			}
			for _, shown := range []string{fmt.Sprintf("%+v", got), fmt.Sprintf("%#v", got), fmt.Sprintf("%v", got)} {
				if strings.Contains(shown, "s3cr3t") || strings.Contains(shown, "user:") {
					t.Errorf("the fact shows the value of the proxy: %s", shown)
				}
			}
		})
	}
}

// Criterion 1's own exclusion, at the reading: whatever NO_PROXY holds, the fact is the same.
func TestTheLoopbackRuleNeverReadsNoProxy(t *testing.T) {
	base := map[string]string{"HTTPS_PROXY": loopbackHTTPS}
	want := readHostProxy(proxyOf(base))
	if want.loopback.Variable == "" {
		t.Fatal("setup: the loopback proxy is not read as one")
	}
	for _, noProxy := range []string{"127.0.0.1,localhost", "127.0.0.0/8", "*", ".corp.example,10.0.0.0/8", "canary-host.invalid"} {
		for _, name := range []string{"NO_PROXY", "no_proxy"} {
			env := map[string]string{"HTTPS_PROXY": loopbackHTTPS, name: noProxy}
			if got := readHostProxy(proxyOf(env)); got != want {
				t.Errorf("with %s=%q the fact is %+v, want %+v: the rule must not read it", name, noProxy, got, want)
			}
			// A remote proxy stays silent whatever NO_PROXY says.
			remote := map[string]string{"HTTPS_PROXY": "http://proxy.invalid:3128", name: noProxy}
			if got := readHostProxy(proxyOf(remote)); got != (hostProxy{}) {
				t.Errorf("a remote proxy with %s=%q gives the fact %+v", name, noProxy, got)
			}
		}
	}
	// On screen: the Warn is there when NO_PROXY "covers" the proxy, and it says nothing of NO_PROXY.
	m := openedWith(t, config.Default(), 120, 100, proxyOf(map[string]string{
		"HTTPS_PROXY": loopbackHTTPS, "NO_PROXY": "127.0.0.1,localhost,.corp.example",
	}))
	if !strings.Contains(flat(m), loopbackSentence("HTTPS_PROXY", loopbackHTTPS)) {
		t.Errorf("a NO_PROXY that names the proxy took the Warn away:\n%s", bodyText(m))
	}
	for _, surface := range []string{bodyText(m), stripped(m.RenderFooter(200)), m.footerStatus().Text} {
		if strings.Contains(surface, "NO_PROXY") || strings.Contains(surface, ".corp.example") {
			t.Errorf("NO_PROXY or its value is on a surface of the form: %q", surface)
		}
	}
}

// ── What the checks say ──────────────────────────────────────────────────────

// Criterion 1: the Warn is there for every profile the form offers, and Create anyway stays permitted.
func TestALoopbackProxyIsAnnouncedForEveryProfile(t *testing.T) {
	want := loopbackSentence("HTTPS_PROXY", loopbackHTTPS)
	m, _ := ready(t, configWith(pinnedProfile("ci")))
	m = feed(t, m, testutil.Resize(120, 100))
	useProxy(t, proxyOf(map[string]string{"HTTPS_PROXY": loopbackHTTPS}))
	m, cmd := formOpened(t, m)
	msg := checksOf(t, cmd)
	if len(msg.Warnings) != 2 {
		t.Fatalf("Warnings has %d entries, want one per choice (default, ci)", len(msg.Warnings))
	}
	for i, variants := range msg.Warnings {
		ws := variants[0]
		if len(ws) != 1 || ws[0].Field != "" || ws[0].Text != want {
			t.Errorf("Warnings[%d] = %+v, want the loopback warning alone, with no field", i, ws)
		}
	}

	m = feed(t, m, msg)
	for _, profile := range []string{"default", "ci"} {
		if !strings.Contains(flat(m), want) {
			t.Errorf("on the %s profile the warning is not on screen:\n%s", profile, bodyText(m))
		}
		wantLine(t, m, theme.IconWarning+" Warnings (1)")
		if l := wantLine(t, m, theme.IconWarning+" HTTPS_PROXY"); !strings.HasPrefix(l, "  "+theme.IconWarning+" ") {
			t.Errorf("the warning line starts %q, want two spaces, the icon and a space", l)
		}
		if !strings.Contains(buttonLine(m), "Create anyway") {
			t.Errorf("%s: button = %q, want Create anyway: there is a warning to accept", profile, buttonLine(m))
		}
		m, _ = press(t, m, "right")
	}

	m = atButton(t, m)
	if got, wantText := m.footerStatus().Text, "Create anyway — 1 warning above"; got != wantText {
		t.Errorf("footer on the button = %q, want %q: the count follows the warnings", got, wantText)
	}
	// The creation is permitted: enter on the button starts it.
	if _, _, started := submitted(t, m); !started {
		t.Errorf("Create anyway started nothing (footer %q): the warning must not refuse", m.footerStatus().Text)
	}
}

// The variable named is the one that was read, in the case it had.
func TestTheLowerCaseVariableIsTheOneNamed(t *testing.T) {
	m := openedWith(t, config.Default(), 120, 100, proxyOf(map[string]string{"http_proxy": "localhost:8080"}))
	if want := loopbackSentence("http_proxy", "http://localhost:8080"); !strings.Contains(flat(m), want) {
		t.Errorf("the warning is not on screen as %q:\n%s", want, bodyText(m))
	}
}

// Criterion 1: credentials first, then the loopback, then the warnings of the profile.
func TestALoopbackProxyWithCredentialsGivesTwoWarningsCredentialsFirst(t *testing.T) {
	const secret = "s3cr3t-canary"
	loose := profileNamed("loose", "control-plane")
	loose.Nodes[0].Image = "n:latest" // not pinned by a digest: one warning of the profile
	m, _ := ready(t, configWith(loose))
	m = feed(t, m, testutil.Resize(120, 100))
	useProxy(t, proxyOf(map[string]string{"HTTPS_PROXY": "http://user:" + secret + "@127.0.0.1:3128"}))
	m, cmd := formOpened(t, m)
	msg := checksOf(t, cmd)

	var hostFacts []string
	for _, w := range msg.Warnings[0][0] {
		hostFacts = append(hostFacts, w.Text)
	}
	if want := []string{cluster.WarnProxyCredentials, loopbackSentence("HTTPS_PROXY", loopbackHTTPS)}; fmt.Sprint(hostFacts) != fmt.Sprint(want) {
		t.Errorf("the default profile gets %q, want the credentials sentence then the loopback one", hostFacts)
	}
	m = feed(t, m, msg)
	m, _ = press(t, m, "right") // loose

	wantLine(t, m, theme.IconWarning+" Warnings (3)")
	text := flat(m)
	creds := strings.Index(text, cluster.WarnProxyCredentials)
	loop := strings.Index(text, loopbackSentence("HTTPS_PROXY", loopbackHTTPS))
	profile := strings.Index(text, "not pinned by a digest")
	if creds < 0 || loop < 0 || profile < 0 {
		t.Fatalf("a warning is missing (credentials %d, loopback %d, profile %d):\n%s", creds, loop, profile, bodyText(m))
	}
	if creds >= loop || loop >= profile {
		t.Errorf("order on screen: credentials at %d, loopback at %d, profile at %d, want credentials < loopback < profile", creds, loop, profile)
	}
	if got, want := atButton(t, m).footerStatus().Text, "Create anyway — 3 warnings above"; got != want {
		t.Errorf("footer = %q, want %q", got, want)
	}
	for _, surface := range []string{m.Render(), m.RenderFooter(160), bodyText(m)} {
		if strings.Contains(surface, secret) || strings.Contains(surface, "user:") {
			t.Fatalf("the credentials of the proxy are on screen: %q", surface)
		}
	}
}

// The form puts the warnings with no field first, whatever their text: the facts of the host do not depend
// on one sentence being equal to a constant.
func TestTheHostFactsComeFirstWhateverTheirText(t *testing.T) {
	m, _ := ready(t, config.Default())
	m = feed(t, m, testutil.Resize(120, 100))
	m, cmd := formOpened(t, m)
	msg := checksOf(t, cmd)
	msg = withWarnings(msg, []cluster.Warning{
		{Field: "nodes[0].image", Text: "A warning of the profile"},
		{Field: "", Text: "First fact of the host"},
		{Field: "ports[0].listen_address", Text: "Another warning of the profile"},
		{Field: "", Text: "Second fact of the host"},
	})
	m = feed(t, m, msg)
	wantLine(t, m, theme.IconWarning+" Warnings (4)")
	text := flat(m)
	var at []int
	for _, s := range []string{"First fact of the host", "Second fact of the host", "A warning of the profile", "Another warning of the profile"} {
		i := strings.Index(text, s)
		if i < 0 {
			t.Fatalf("%q is not on screen:\n%s", s, bodyText(m))
		}
		at = append(at, i)
	}
	if at[0] >= at[1] || at[1] >= at[2] || at[2] >= at[3] {
		t.Errorf("positions %v: want the two facts of the host first, then the warnings of the profile, each group in its own order", at)
	}
}

// Criterion 2: no proxy, no Warn of this kind.
func TestNoProxyNoProxyWarning(t *testing.T) {
	m, _ := ready(t, config.Default())
	m = feed(t, m, testutil.Resize(120, 100))
	m, cmd := formOpened(t, m)
	msg := checksOf(t, cmd)
	for i, variants := range msg.Warnings {
		ws := variants[0]
		for _, w := range ws {
			if strings.Contains(w.Text, loopbackMark) {
				t.Errorf("Warnings[%d] holds %q with no proxy", i, w.Text)
			}
		}
	}
	if len(msg.Warnings[0][0]) != 0 {
		t.Fatalf("Warnings[0] = %+v, want none for the default profile and no proxy", msg.Warnings[0][0])
	}
	m = feed(t, m, msg)
	wantLine(t, m, "  No warnings")
	wantNoLine(t, m, loopbackMark)
	if l := buttonLine(m); !strings.Contains(l, "Create") || strings.Contains(l, "anyway") {
		t.Errorf("button = %q, want plain Create", l)
	}
	if got, want := atButton(t, m).footerStatus().Text, "Create — no warnings"; got != want {
		t.Errorf("footer = %q, want %q", got, want)
	}
}

// Criterion 2: a proxy that is not on this machine says nothing of this kind; neither does one the rule
// does not treat as the loopback. The cases are the ones netproxy.Forward.Loopback settles.
func TestARemoteProxyGivesNoLoopbackWarning(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
	}{
		{"a remote host", map[string]string{"HTTPS_PROXY": "http://proxy.invalid:3128"}},
		{"a remote host, HTTP", map[string]string{"HTTP_PROXY": "http://proxy.invalid:3128"}},
		{"a host that only ends in localhost", map[string]string{"HTTPS_PROXY": "http://proxy.localhost:3128"}},
		{"a private address", map[string]string{"HTTPS_PROXY": "http://10.0.0.1:3128"}},
		// 0.0.0.0 is not the loopback: the rule is the one netproxy shares with the scanners, unchanged.
		{"the unspecified address", map[string]string{"HTTPS_PROXY": "http://0.0.0.0:3128"}},
		{"a value that is not a proxy", map[string]string{"HTTPS_PROXY": "http://"}},
		{"NO_PROXY alone, naming the loopback", map[string]string{"NO_PROXY": "127.0.0.1,localhost"}},
		{"no_proxy alone, naming the loopback", map[string]string{"no_proxy": "127.0.0.1,localhost"}},
		{"nothing defined", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := hostWarnings(t, tc.env); len(got) != 0 {
				t.Errorf("Warnings[0] = %+v, want none", got)
			}
		})
	}
}

// The same precedence as the tool and the other readers: an upper case variable that is set wins, so a
// remote one hides a loopback lower case.
func TestTheUpperCaseRemoteProxyHidesALoopbackLowerCase(t *testing.T) {
	env := map[string]string{"HTTPS_PROXY": "http://proxy.invalid:3128", "https_proxy": loopbackHTTPS}
	if got := hostWarnings(t, env); len(got) != 0 {
		t.Errorf("Warnings[0] = %+v, want none: the tool reads HTTPS_PROXY, which is remote", got)
	}
	// And the other way: a loopback upper case is the one named, a remote lower case is not read.
	env = map[string]string{"HTTPS_PROXY": loopbackHTTPS, "https_proxy": "http://proxy.invalid:3128"}
	got := hostWarnings(t, env)
	if len(got) != 1 || got[0].Text != loopbackSentence("HTTPS_PROXY", loopbackHTTPS) {
		t.Errorf("Warnings[0] = %+v, want the warning that names HTTPS_PROXY", got)
	}
}

// Every address the rule treats as this machine, written the way a user writes it. The display is the
// scheme://host:port form, with no credentials.
func TestEveryWayToWriteTheLoopbackIsAnnounced(t *testing.T) {
	for _, tc := range []struct {
		name, variable, value, display string
	}{
		{"IPv4", "HTTPS_PROXY", "http://127.0.0.1:3128", "http://127.0.0.1:3128"},
		{"another address of 127/8", "HTTPS_PROXY", "http://127.0.0.2:3128", "http://127.0.0.2:3128"},
		{"localhost with no scheme", "HTTPS_PROXY", "localhost:3128", "http://localhost:3128"},
		{"localhost in capitals", "HTTPS_PROXY", "http://LOCALHOST:1", "http://LOCALHOST:1"},
		{"IPv6 with a scheme", "HTTPS_PROXY", "http://[::1]:3128", "http://[::1]:3128"},
		{"IPv6 with no scheme", "HTTPS_PROXY", "[::1]:3128", "http://[::1]:3128"},
		{"no port shows the default of the scheme", "HTTPS_PROXY", "http://127.0.0.1", "http://127.0.0.1:80"},
		{"a socks proxy", "HTTPS_PROXY", "socks5://localhost:1080", "socks5://localhost:1080"},
		{"HTTP_PROXY alone", "HTTP_PROXY", "http://127.0.0.1:3128", "http://127.0.0.1:3128"},
		{"credentials are not in the display", "HTTPS_PROXY", "http://u:secret@127.0.0.1:3128", "http://127.0.0.1:3128"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := hostWarnings(t, map[string]string{tc.variable: tc.value})
			var loop []cluster.Warning
			for _, w := range got {
				if strings.Contains(w.Text, loopbackMark) {
					loop = append(loop, w)
				}
			}
			if len(loop) != 1 || loop[0].Field != "" || loop[0].Text != loopbackSentence(tc.variable, tc.display) {
				t.Errorf("Warnings[0] = %+v, want the one loopback warning for %s (%s)", got, tc.variable, tc.display)
			}
		})
	}
}

// ── Where the proxy is read (Rule 110) ───────────────────────────────────────

// The proxy is read in Update, when the form opens: the Cmd carries what was read and never asks the seam.
func TestTheProxyIsReadWhenTheFormOpens(t *testing.T) {
	want := loopbackSentence("HTTPS_PROXY", loopbackHTTPS)
	t.Run("a proxy that goes away before the Cmd runs is still announced", func(t *testing.T) {
		m, _ := ready(t, config.Default())
		useProxy(t, proxyOf(map[string]string{"HTTPS_PROXY": loopbackHTTPS}))
		_, cmd := formOpened(t, m)
		useProxy(t, netproxy.Forward{}) // the Cmd runs after the proxy changed
		got := checksOf(t, cmd).Warnings[0][0]
		if len(got) != 1 || got[0].Text != want {
			t.Errorf("Warnings[0] = %+v, want the warning read at the opening: the Cmd must not read the proxy again", got)
		}
	})
	t.Run("a proxy that appears before the Cmd runs is not announced", func(t *testing.T) {
		m, _ := ready(t, config.Default())
		_, cmd := formOpened(t, m)
		useProxy(t, proxyOf(map[string]string{"HTTPS_PROXY": loopbackHTTPS}))
		if got := checksOf(t, cmd).Warnings[0][0]; len(got) != 0 {
			t.Errorf("Warnings[0] = %+v, want none: nothing was read at the opening", got)
		}
	})
	t.Run("each opening reads it again", func(t *testing.T) {
		m, _ := ready(t, config.Default())
		useProxy(t, proxyOf(map[string]string{"HTTPS_PROXY": loopbackHTTPS}))
		m, cmd := formOpened(t, m)
		if got := checksOf(t, cmd).Warnings[0][0]; len(got) != 1 {
			t.Fatalf("first opening: Warnings[0] = %+v, want the warning", got)
		}
		m, _ = press(t, m, "esc")
		useProxy(t, netproxy.Forward{})
		_, cmd = formOpened(t, m)
		if got := checksOf(t, cmd).Warnings[0][0]; len(got) != 0 {
			t.Errorf("second opening: Warnings[0] = %+v, want none: the proxy is gone", got)
		}
	})
}

// profileChecksCmd takes the facts as a value: a seam changed afterwards, or set while the value is empty,
// changes nothing.
func TestProfileChecksCmdTakesTheFactsAsAValue(t *testing.T) {
	caps := formCaps()
	profiles := []cluster.Profile{cluster.DefaultProfile(caps, cluster.Tool{Path: toolPath, Version: toolVersion})}
	useSensitivity(t, nothingIsSensitive)

	useProxy(t, proxyOf(map[string]string{"HTTPS_PROXY": "http://user:x@127.0.0.1:3128"}))
	quiet := profileChecksCmd(1, oneVariantEach(profiles), caps, formFacts{})().(ProfileChecksMsg)
	if len(quiet.Warnings) != 1 || len(quiet.Warnings[0][0]) != 0 {
		t.Errorf("with no fact given the Cmd warns %+v: it must not read the proxy itself", quiet.Warnings)
	}

	useProxy(t, netproxy.Forward{})
	fact := cluster.LoopbackProxy{Variable: "HTTPS_PROXY", Display: loopbackHTTPS}
	loud := profileChecksCmd(7, oneVariantEach(profiles), caps, formFacts{proxy: hostProxy{credentials: true, loopback: fact}})().(ProfileChecksMsg)
	if loud.Seq != 7 || len(loud.Warnings) != 1 {
		t.Fatalf("answer = %+v, want Seq 7 and one entry", loud)
	}
	var texts []string
	for _, w := range loud.Warnings[0][0] {
		texts = append(texts, w.Text)
	}
	if want := []string{cluster.WarnProxyCredentials, loopbackSentence("HTTPS_PROXY", loopbackHTTPS)}; fmt.Sprint(texts) != fmt.Sprint(want) {
		t.Errorf("warnings = %q, want the credentials sentence then the loopback one", texts)
	}
}

// ── What the screen shows ────────────────────────────────────────────────────

// The sentence is about 130 cells: at 80 columns it wraps through the path the other warnings take, with
// the indent under the text, and nothing is cut. At 80x24 the window keeps the header and the button.
func TestTheLoopbackWarningWrapsAt80Columns(t *testing.T) {
	sentence := loopbackSentence("HTTPS_PROXY", loopbackHTTPS)
	m := openedWith(t, config.Default(), 80, 100, proxyOf(map[string]string{"HTTPS_PROXY": loopbackHTTPS}))

	lines := bodyOf(m)
	first := -1
	for i, l := range lines {
		if strings.Contains(l, "HTTPS_PROXY points at") {
			first = i
			break
		}
	}
	if first < 0 {
		t.Fatalf("the warning is not on screen:\n%s", bodyText(m))
	}
	indent := strings.Repeat(" ", 2+ansi.StringWidth(theme.IconWarning)+1)
	piece := []string{strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[first]), theme.IconWarning))}
	pieces := 1
	for _, l := range lines[first+1:] {
		if !strings.HasPrefix(l, indent) || strings.TrimSpace(l) == "" {
			break
		}
		piece = append(piece, strings.TrimSpace(l))
		pieces++
	}
	if pieces < 2 {
		t.Errorf("the sentence (%d cells) is on %d line at 80 columns, want it wrapped", ansi.StringWidth(sentence), pieces)
	}
	if got := strings.Join(piece, " "); got != sentence {
		t.Errorf("the lines of the warning read %q, want %q: nothing may be cut", got, sentence)
	}
	for i, l := range lines {
		if w := ansi.StringWidth(l); w > 78 {
			t.Errorf("row %d is %d cells wide, over the 78 the frame leaves: %q", i, w, l)
		}
		if strings.Contains(l, "…") {
			t.Errorf("row %d holds an ellipsis: %q", i, l)
		}
	}

	// A window of 24 lines, the focus on the button: the whole warning, its header and the button are in it.
	small := openedWith(t, config.Default(), 80, 24, proxyOf(map[string]string{"HTTPS_PROXY": loopbackHTTPS}))
	small = atButton(t, small)
	if got := len(bodyOf(small)); got == 0 || got > 24 {
		t.Fatalf("the body has %d lines at 80x24, want a window of at most 24", got)
	}
	if !strings.Contains(flat(small), sentence) {
		t.Errorf("at 80x24 the sentence is not whole on screen:\n%s", bodyText(small))
	}
	wantLine(t, small, theme.IconWarning+" Warnings (1)")
	if l := buttonLine(small); !strings.Contains(l, "Create anyway") {
		t.Errorf("last line = %q, want the button Create anyway in view", l)
	}
	if got, want := small.footerStatus().Text, "Create anyway — 1 warning above"; got != want {
		t.Errorf("footer = %q, want %q", got, want)
	}
}

// The form is never the place the tool is named: not in a warning of the host, whatever the width or the
// focus.
func TestNoTextOfTheLoopbackWarningNamesTheTool(t *testing.T) {
	word := regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])kind([^\p{L}\p{N}_]|$)`)
	var surfaces []string
	add := func(m Model) {
		surfaces = append(surfaces, bodyText(m), stripped(m.RenderFooter(80)), stripped(m.RenderFooter(200)), m.GetTitle(), m.footerStatus().Text)
		for _, s := range m.GetShortcuts() {
			surfaces = append(surfaces, s.Key+" "+s.Description)
		}
	}
	for _, env := range []map[string]string{
		{"HTTPS_PROXY": loopbackHTTPS},
		{"HTTPS_PROXY": "http://user:x@127.0.0.1:3128"},
		{"http_proxy": "localhost:8080"},
	} {
		for _, size := range [][2]int{{80, 24}, {120, 100}, {200, 50}} {
			m := openedWith(t, config.Default(), size[0], size[1], proxyOf(env))
			if !strings.Contains(strings.Join(strings.Fields(bodyText(m)), " ")+stripped(m.RenderFooter(200)), loopbackMark) && size[1] >= 100 {
				t.Fatalf("setup: the warning is not on screen at %dx%d", size[0], size[1])
			}
			add(m)
			add(atName(t, m))
			add(atButton(t, m))
		}
	}
	help := openedWith(t, config.Default(), 120, 100, proxyOf(map[string]string{"HTTPS_PROXY": loopbackHTTPS})).GetHelpContent()
	surfaces = append(surfaces, helpText(help)...)
	for _, s := range surfaces {
		if word.MatchString(s) {
			t.Errorf("a text names the cluster tool: %q", s)
		}
	}
}

// ── The help ─────────────────────────────────────────────────────────────────

// Rule 114 stays held by help_keys_test.go: the sentence cites no key.
func TestTheHelpSaysWhatALoopbackProxyDoes(t *testing.T) {
	body := strings.Join(strings.Fields(creatingSection(t)), " ")
	const want = "If a proxy variable points at this machine (localhost or a loopback address), the cluster nodes cannot reach it and images pulled inside the cluster may fail; a warning says so. Use a proxy address the nodes can reach."
	at := strings.Index(body, want)
	if at < 0 {
		t.Fatalf("the section \"Creating a cluster\" lacks the sentence %q:\n%s", want, body)
	}
	creds := strings.Index(body, "To avoid it, create the cluster from a shell where the proxy variables carry no credentials.")
	if creds < 0 || creds > at {
		t.Errorf("the sentence about the loopback (at %d) must come after the one about credentials (at %d)", at, creds)
	}
	if toolWord.MatchString(want) {
		t.Errorf("the sentence names the tool")
	}
	// It is said once.
	if strings.Count(body, "points at this machine") != 1 {
		t.Errorf("the section says it %d times, want once", strings.Count(body, "points at this machine"))
	}
}
