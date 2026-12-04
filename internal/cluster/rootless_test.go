package cluster_test

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
)

// OC-61b1 (DEVDESK-878, criterion 1, 5 and 6): `N` is greyed, with the reason, when the engine is a Podman that
// runs without root and either the cgroup version is v1 or a controller the cluster tool needs is not
// delegated to the user. The correction is shown (the help, the page) and never run.
//
// Expected production API (internal/cluster):
//
//	type Known int // KnownUnknown (the zero value), KnownYes, KnownNo
//	type HostFacts struct { ...; Rootless Known; Cgroup int /* 0 unknown, 1, 2 */; Controllers []string /* nil unknown */ }
//	type Capabilities struct { ...
//	    RootlessCgroup      int      // the cgroup version the tool needs as a regular user: 2, or 0 for no requirement
//	    RootlessControllers []string // the controllers it needs, in the order the sentences name them
//	}
//	func (p Prerequisites) CreateReason() string  // the footer sentence, "" when nothing stands in the way of a creation
//	func (p Prerequisites) CreateCause() string   // the fact, for the first line of the help, "" when none
//	func (p Prerequisites) CreateFixes() []string // the correction lines of the help, nil when none
//
// The block is a field of its own, NOT a Problem: Blocks() stays false, so the list is still read, the table keeps
// its rows, `D` and `Y` stay lit and Notice() stays empty (a Problem that blocks empties the table and greys `D`,
// OC-62a: a user could no longer see or delete an existing cluster). CreateAvailability reads it after what
// blocks and after the engine state, before a backend that does not declare creation.
//
// The rule (pure, in Assess): it applies only when the engine named in the facts is Podman AND it is known to run
// without root. Cgroup 1 with a requirement of 2 is "cgroup v1". Otherwise, cgroup 2 with a KNOWN list of
// controllers and a required one missing is "not delegated". Every fact unknown (rootless, cgroup version, the
// list) or a backend that declares no requirement greys nothing (D14, Rule 130).
//
// The lines of the cases below that are not the measured ones are DERIVED from the measured shape with other
// values (the lab could not produce a missing delegation or a cgroup v1 host, section 5 of the measurement note
// of 2026-12-04): they test the rule, they are not observations.

const (
	sentenceCPU    = "Cannot create a cluster as a regular user: CPU is not delegated (see ?)"
	sentenceV1     = "Cannot create a cluster as a regular user: cgroup v2 is needed (see ?)"
	sentenceLimits = "Cannot create a cluster as a regular user: limits not delegated (see ?)"
)

func rootlessCaps() cluster.Capabilities {
	c := testedCaps()
	c.RootlessCgroup = 2
	c.RootlessControllers = []string{"cpu", "memory", "pids"}
	return c
}

func podman(rootless cluster.Known, cgroup int, controllers ...string) cluster.HostFacts {
	return cluster.HostFacts{Engine: engine.Podman, CPUs: 4, MemTotal: 8 << 30, Rootless: rootless, Cgroup: cgroup, Controllers: controllers}
}

func withHost(caps cluster.Capabilities, host cluster.HostFacts) cluster.Prerequisites {
	return cluster.Assess(facts(func(f *cluster.Facts) { f.Caps = caps; f.Host = host }))
}

func TestTheRootlessRuleGreysCreateOnlyWhenTheFactsSayIt(t *testing.T) {
	yes, no, unknown := cluster.KnownYes, cluster.KnownNo, cluster.KnownUnknown
	tests := []struct {
		name string
		caps cluster.Capabilities
		host cluster.HostFacts
		want string // CreateReason; "" is nothing in the way
	}{
		// ── the states the story is about
		{"derived: rootless, cpu not delegated", rootlessCaps(), podman(yes, 2, "memory", "pids"), sentenceCPU},
		{"derived: rootless, cpu not delegated, cpuset and io present", rootlessCaps(), podman(yes, 2, "cpuset", "io", "memory", "pids"), sentenceCPU},
		{"derived: rootless on cgroup v1", rootlessCaps(), podman(yes, 1), sentenceV1},
		{"derived: rootless on cgroup v1 with a known empty list", rootlessCaps(), podman(yes, 1, []string{}...), sentenceV1},
		{"derived: rootless on cgroup v1 whatever it lists", rootlessCaps(), podman(yes, 1, "cpu", "memory", "pids"), sentenceV1},
		// The footer names CPU alone (the case the feature was written for; derived, not measured); any other
		// limit is "limits not delegated" and the help line names it (a sentence that names "process count" is 81
		// cells and does not fit an 80 column footer).
		{"derived: rootless, memory missing alone", rootlessCaps(), podman(yes, 2, "cpu", "pids"), sentenceLimits},
		{"derived: rootless, process count missing alone", rootlessCaps(), podman(yes, 2, "cpu", "memory"), sentenceLimits},
		{"derived: rootless, two missing", rootlessCaps(), podman(yes, 2, "pids"), sentenceLimits},
		{"derived: rootless, all three missing", rootlessCaps(), podman(yes, 2, "cpuset", "io"), sentenceLimits},
		{"derived: rootless, a known empty list", rootlessCaps(), podman(yes, 2, []string{}...), sentenceLimits},

		// ── what is fine
		{"measured: rootless with cpu delegated", rootlessCaps(), podman(yes, 2, "cpuset", "cpu", "io", "memory", "pids"), ""},
		{"measured: rootful", rootlessCaps(), podman(no, 2, "cpuset", "cpu", "io", "memory", "hugetlb", "pids", "rdma", "misc"), ""},
		{"rootful with no cpu: the rule is for a regular user", rootlessCaps(), podman(no, 2, "memory", "pids"), ""},
		{"rootful on cgroup v1", rootlessCaps(), podman(no, 1), ""},

		// ── Docker: criterion 6, never greyed by this rule
		{"Docker, a rootless-looking fact set", rootlessCaps(), cluster.HostFacts{Engine: engine.Docker, Rootless: yes, Cgroup: 2, Controllers: []string{"memory"}}, ""},
		{"Docker on cgroup v1", rootlessCaps(), cluster.HostFacts{Engine: engine.Docker, Rootless: yes, Cgroup: 1}, ""},
		{"Docker with nothing known", rootlessCaps(), cluster.HostFacts{Engine: engine.Docker, CPUs: 4, MemTotal: 8 << 30}, ""},
		{"an engine that is not named", rootlessCaps(), cluster.HostFacts{Rootless: yes, Cgroup: 1}, ""},

		// ── D14: a fact that could not be read greys nothing
		{"rootless unknown, no cpu", rootlessCaps(), podman(unknown, 2, "memory", "pids"), ""},
		{"rootless unknown, cgroup v1", rootlessCaps(), podman(unknown, 1), ""},
		{"cgroup version unknown, no cpu", rootlessCaps(), podman(yes, 0, "memory", "pids"), ""},
		{"the list is unknown", rootlessCaps(), podman(yes, 2), ""},
		{"nothing is known", rootlessCaps(), cluster.HostFacts{Engine: engine.Podman}, ""},
		{"the zero value", rootlessCaps(), cluster.HostFacts{}, ""},

		// ── the requirement is the backend's declaration
		{"a backend that declares no requirement, cgroup v1", testedCaps(), podman(yes, 1), ""},
		{"a backend that declares no requirement, no cpu", testedCaps(), podman(yes, 2, "memory"), ""},
		{"only the version is required, cgroup v1", cluster.Capabilities{
			Platforms: rootlessCaps().Platforms, Operations: rootlessCaps().Operations, TestedVersions: []string{"1.0.0"}, RootlessCgroup: 2,
		}, podman(yes, 1), sentenceV1},
		{"only the version is required, no controller asked", cluster.Capabilities{
			Platforms: rootlessCaps().Platforms, Operations: rootlessCaps().Operations, TestedVersions: []string{"1.0.0"}, RootlessCgroup: 2,
		}, podman(yes, 2), ""},
		{"only controllers are required, cgroup v1 is not judged", func() cluster.Capabilities {
			c := testedCaps()
			c.RootlessControllers = []string{"cpu"}
			return c
		}(), podman(yes, 1), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := withHost(tt.caps, tt.host)

			if got := p.CreateReason(); got != tt.want {
				t.Errorf("CreateReason() = %q, want %q", got, tt.want)
			}
			a := cluster.CreateAvailability(&p, "")
			if a.Reason != tt.want || a.Enabled() != (tt.want == "") {
				t.Errorf("CreateAvailability = %+v, want the reason %q (one computation: the header and the handler read it)", a, tt.want)
			}
			// It is a block of the creation ONLY.
			if p.Blocks() || p.Problem != cluster.ProblemNone || p.Reason() != "" || (p.Notice() != cluster.Notice{}) {
				t.Errorf("Blocks() = %v, Problem = %v, Reason() = %q, Notice() = %+v: a rootless block must not block, name a problem or say anything on the status line",
					p.Blocks(), p.Problem, p.Reason(), p.Notice())
			}
			if d := cluster.DeleteAvailability(&p, ""); !d.Enabled() {
				t.Errorf("DeleteAvailability = %+v: a deletion has nothing to do with delegation", d)
			}
		})
	}
}

// The order of CreateAvailability: what blocks, the engine, the rootless block, then a backend that does not create.
func TestTheRootlessReasonHasItsPlaceInTheOrder(t *testing.T) {
	blocked := withHost(rootlessCaps(), podman(cluster.KnownYes, 2, "memory", "pids"))
	noCreate := func() cluster.Capabilities {
		c := rootlessCaps()
		c.Operations = []cluster.Operation{cluster.OpDetect, cluster.OpList, cluster.OpDelete}
		return c
	}
	darwin := cluster.Assess(facts(func(f *cluster.Facts) {
		f.Caps = rootlessCaps()
		f.Platform = cluster.PlatformDarwin
		f.Detected, f.Tool = false, cluster.Tool{}
		f.Host = podman(cluster.KnownYes, 2, "memory", "pids")
	}))

	tests := []struct {
		name       string
		p          cluster.Prerequisites
		engineDown string
		want       string
	}{
		{"the rootless reason alone", blocked, "", sentenceCPU},
		{"what blocks comes first", darwin, "", sentencePlatform},
		{"the engine comes before the rootless reason", blocked, sentenceEngineDown, sentenceEngineDown},
		{"the rootless reason comes before a backend that does not create", withHost(noCreate(), podman(cluster.KnownYes, 2, "memory", "pids")), "", sentenceCPU},
		{"a backend that does not create, nothing rootless", withHost(noCreate(), podman(cluster.KnownNo, 2)), "", sentenceCreate},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cluster.CreateAvailability(&tt.p, tt.engineDown).Reason; got != tt.want {
				t.Errorf("Reason = %q, want %q", got, tt.want)
			}
		})
	}
}

// A tool that did not answer and an untested version block nothing, so the machine's own limit is still said.
func TestTheRootlessReasonLivesNextToTheOtherNotices(t *testing.T) {
	host := podman(cluster.KnownYes, 2, "memory", "pids")
	mute := cluster.Assess(facts(func(f *cluster.Facts) {
		f.Caps, f.Host = rootlessCaps(), host
		f.Tool, f.DetectErr = cluster.Tool{}, detectFailure(cluster.ClassUnknown, "boom")
	}))
	untested := cluster.Assess(facts(func(f *cluster.Facts) {
		f.Caps, f.Host = rootlessCaps(), host
		f.Tool.Version = "0.31.0"
	}))

	if got := cluster.CreateAvailability(&mute, "").Reason; got != sentenceCPU {
		t.Errorf("a tool that did not answer: N says %q, want %q", got, sentenceCPU)
	}
	if n := mute.Notice(); n.Text != sentenceUnanswered || n.Level != cluster.NoticeError {
		t.Errorf("Notice() = %+v, want the tool's own, unchanged", n)
	}
	if got := cluster.CreateAvailability(&untested, "").Reason; got != sentenceCPU {
		t.Errorf("an untested version: N says %q, want %q", got, sentenceCPU)
	}
	if n := untested.Notice(); n.Text != sentenceUntested || n.Level != cluster.NoticeInfo {
		t.Errorf("Notice() = %+v, want the version Info, unchanged", n)
	}
}

// The names follow the capability's order, and a controller the backend does not require is never named.
func TestSeveralMissingControllersAreNamedInTheOrderOfTheCapability(t *testing.T) {
	reversed := rootlessCaps()
	reversed.RootlessControllers = []string{"pids", "memory", "cpu"}
	forward := rootlessCaps()
	forward.RootlessControllers = []string{"cpu", "memory", "pids"}
	host := podman(cluster.KnownYes, 2, "cpuset", "io")

	for name, tt := range map[string]struct {
		caps cluster.Capabilities
		want []string
	}{
		"cpu, memory, process count": {forward, []string{"CPU", "memory", "process count"}},
		"process count, memory, cpu": {reversed, []string{"process count", "memory", "CPU"}},
	} {
		t.Run(name, func(t *testing.T) {
			cause := withHost(tt.caps, host).CreateCause()
			at := -1
			for _, w := range tt.want {
				i := strings.Index(cause, w)
				if i < 0 || i < at {
					t.Fatalf("CreateCause() = %q, want %q named in this order", cause, tt.want)
				}
				at = i
			}
			for _, raw := range []string{"cpuset", "io", "pids", "Pids"} {
				if strings.Contains(cause, raw) {
					t.Errorf("CreateCause() = %q holds the raw word %q: the sentences name the limits, not the engine's words", cause, raw)
				}
			}
		})
	}
}

// ── What the help says: derived from the machine ─────────────────────────────

func TestTheCauseAndTheFixesAreDerivedFromTheMachine(t *testing.T) {
	yes := cluster.KnownYes
	tests := []struct {
		name     string
		p        cluster.Prerequisites
		cause    []string // fragments, in order
		wantFix  []string // each of the fix lines holds all of these
		noFixSay []string
	}{
		{"cpu", withHost(rootlessCaps(), podman(yes, 2, "memory", "pids")),
			[]string{"the engine runs without root", "CPU", "is not delegated to your user"}, []string{"Delegate=yes", "user@.service"}, []string{"unified_cgroup_hierarchy"}},
		{"cgroup v1", withHost(rootlessCaps(), podman(yes, 1)),
			[]string{"the engine runs without root", "cgroup v1"}, []string{"unified_cgroup_hierarchy=1"}, []string{"Delegate=yes"}},
		{"several", withHost(rootlessCaps(), podman(yes, 2, "io")),
			[]string{"the engine runs without root", "CPU", "memory", "process count", "are not delegated to your user"}, []string{"Delegate=yes"}, []string{"unified_cgroup_hierarchy"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cause := tt.p.CreateCause()
			at := 0
			for _, frag := range tt.cause {
				i := strings.Index(cause[at:], frag)
				if i < 0 {
					t.Fatalf("CreateCause() = %q, want %q in order", cause, tt.cause)
				}
				at += i + len(frag)
			}
			fixes := tt.p.CreateFixes()
			if len(fixes) == 0 {
				t.Fatal("CreateFixes() is empty for a machine that is greyed")
			}
			joined := strings.Join(fixes, "\n")
			for _, w := range tt.wantFix {
				if !strings.Contains(joined, w) {
					t.Errorf("CreateFixes() = %q, want it to hold %q", fixes, w)
				}
			}
			for _, w := range tt.noFixSay {
				if strings.Contains(joined, w) {
					t.Errorf("CreateFixes() = %q holds %q, which is the other cause's correction", fixes, w)
				}
			}
		})
	}
}

// The help line is where a limit other than CPU is named, even alone.
func TestTheHelpLineNamesASingleLimitThatIsNotCPU(t *testing.T) {
	for name, tt := range map[string]struct {
		host cluster.HostFacts
		want string
	}{
		"memory":        {podman(cluster.KnownYes, 2, "cpu", "pids"), "memory is not delegated to your user"},
		"process count": {podman(cluster.KnownYes, 2, "cpu", "memory"), "process count is not delegated to your user"},
	} {
		t.Run(name, func(t *testing.T) {
			p := withHost(rootlessCaps(), tt.host)
			if got := p.CreateCause(); !strings.Contains(got, tt.want) || !strings.HasPrefix(got, "the engine runs without root and ") {
				t.Errorf("CreateCause() = %q, want it to say %q", got, tt.want)
			}
		})
	}
}

// Nothing in the way: no cause, no fix. The zero value says nothing either.
func TestNothingInTheWayHasNoCauseAndNoFix(t *testing.T) {
	for name, p := range map[string]cluster.Prerequisites{
		"the zero value":             {},
		"rootful":                    withHost(rootlessCaps(), podman(cluster.KnownNo, 2, "memory")),
		"docker":                     withHost(rootlessCaps(), cluster.HostFacts{Engine: engine.Docker, Rootless: cluster.KnownYes, Cgroup: 1}),
		"unreadable facts":           withHost(rootlessCaps(), cluster.HostFacts{Engine: engine.Podman}),
		"cpu is delegated":           withHost(rootlessCaps(), podman(cluster.KnownYes, 2, "cpuset", "cpu", "io", "memory", "pids")),
		"a platform that is refused": cluster.Assess(facts(func(f *cluster.Facts) { f.Platform = cluster.PlatformDarwin })),
	} {
		t.Run(name, func(t *testing.T) {
			if p.CreateReason() != "" || p.CreateCause() != "" || p.CreateFixes() != nil {
				t.Errorf("(CreateReason, CreateCause, CreateFixes) = (%q, %q, %q), want all empty", p.CreateReason(), p.CreateCause(), p.CreateFixes())
			}
		})
	}
}

// ── Never a path, a user, an identifier, the tool; never a command DevDesk would run ──

var rootlessForbidden = regexp.MustCompile(`(?i)/sys\b|/proc\b|/home\b|user-\d|\buid\b|cgroup\.controllers|systemd-run|\.slice\b`)

func TestTheRootlessSentencesHoldNoPathNoUserNoToolNoScope(t *testing.T) {
	yes := cluster.KnownYes
	for name, p := range map[string]cluster.Prerequisites{
		"cpu":       withHost(rootlessCaps(), podman(yes, 2, "memory", "pids")),
		"v1":        withHost(rootlessCaps(), podman(yes, 1)),
		"several":   withHost(rootlessCaps(), podman(yes, 2)),
		"memory":    withHost(rootlessCaps(), podman(yes, 2, "cpu", "pids")),
		"hostile":   withHost(rootlessCaps(), podman(yes, 2, "canary_ctl", "memory")),
		"all clear": withHost(rootlessCaps(), podman(yes, 2, "cpu", "memory", "pids")),
	} {
		t.Run(name, func(t *testing.T) {
			texts := append([]string{p.CreateReason(), p.CreateCause()}, p.CreateFixes()...)
			for _, text := range texts {
				switch {
				case toolWord.MatchString(text):
					t.Errorf("%q names the cluster tool (guard G10)", text)
				case rootlessForbidden.MatchString(text):
					t.Errorf("%q holds a path, an identifier or the scope command that was removed as unsafe", text)
				case strings.Contains(text, "canary_ctl"):
					t.Errorf("%q repeats a word of the engine's controller list", text)
				}
			}
		})
	}
}

// The footer sentence fits an 80 column footer: 78 cells, the fact first.
func TestTheFooterSentencesFitTheFooterAt80Columns(t *testing.T) {
	for _, s := range []string{sentenceCPU, sentenceV1, sentenceLimits} {
		if n := len([]rune(s)); n > 78 {
			t.Errorf("%q is %d cells, want at most 78", s, n)
		}
		if !strings.HasPrefix(s, "Cannot create a cluster as a regular user: ") {
			t.Errorf("%q does not start with the fact", s)
		}
	}
}

// ── The detection carries the facts ──────────────────────────────────────────

func TestCheckPrerequisitesCarriesTheRootlessFactsToTheVerdict(t *testing.T) {
	f := readyFake()
	f.Caps = rootlessCaps()
	f.Caps.TestedVersions = []string{"1.0.0"}
	read, calls := counting(podman(cluster.KnownYes, 2, "memory", "pids"), nil)

	p, err := cluster.CheckPrerequisites(context.Background(), cluster.PlatformLinux, "", f, nil, read)

	if err != nil {
		t.Fatal(err)
	}
	if *calls != 1 {
		t.Errorf("the engine was read %d times, want 1", *calls)
	}
	if got := p.CreateReason(); got != sentenceCPU {
		t.Errorf("CreateReason() = %q, want %q", got, sentenceCPU)
	}
	if p.Host.Rootless != cluster.KnownYes || p.Host.Cgroup != 2 || !slices.Equal(p.Host.Controllers, []string{"memory", "pids"}) {
		t.Errorf("Host = %+v, want the facts kept as read", p.Host)
	}
	if p.Blocks() || p.Tool.Version != "1.0.0" {
		t.Errorf("Blocks() = %v, Tool = %+v: reading the facts changed the verdict", p.Blocks(), p.Tool)
	}
	if d := cluster.DeleteAvailability(&p, ""); !d.Enabled() {
		t.Errorf("DeleteAvailability = %+v, want D lit", d)
	}
}

// A read that failed, and a machine that read nothing, grey nothing (the existing tests hold the rest).
func TestARootlessMachineWhoseFactsWereNotReadIsNotGreyed(t *testing.T) {
	for name, readErr := range map[string]error{"a failed read": detectFailure(cluster.ClassUnknown, "boom")} {
		t.Run(name, func(t *testing.T) {
			f := readyFake()
			f.Caps = rootlessCaps()
			f.Caps.TestedVersions = []string{"1.0.0"}
			read, _ := counting(podman(cluster.KnownYes, 2, "memory"), readErr)

			p, err := cluster.CheckPrerequisites(context.Background(), cluster.PlatformLinux, "", f, nil, read)

			if err != nil {
				t.Fatal(err)
			}
			if p.CreateReason() != "" || !cluster.CreateAvailability(&p, "").Enabled() {
				t.Errorf("CreateReason() = %q after a failed read, want N lit", p.CreateReason())
			}
		})
	}
	p, err := cluster.CheckPrerequisites(context.Background(), cluster.PlatformLinux, "", readyFake(), nil, nil)
	if err != nil || p.CreateReason() != "" {
		t.Errorf("with no reader: (%q, %v), want nothing greyed", p.CreateReason(), err)
	}
}

// A facts value is data the caller keeps: the verdict does not share its list with the next read.
func TestTheVerdictDoesNotShareTheControllerListWithTheCaller(t *testing.T) {
	list := []string{"memory", "pids"}
	host := cluster.HostFacts{Engine: engine.Podman, Rootless: cluster.KnownYes, Cgroup: 2, Controllers: list}
	p := withHost(rootlessCaps(), host)
	before := p.CreateReason()

	list[0] = "cpu"
	list[1] = "memory"

	if got := p.CreateReason(); got != before || got != sentenceCPU {
		t.Errorf("CreateReason() = %q after the caller changed its slice, was %q: the verdict must keep its own copy", got, before)
	}
	if !slices.Equal(p.Host.Controllers, []string{"memory", "pids"}) {
		t.Errorf("Host.Controllers = %v after the caller changed its slice, want the list that was read", p.Host.Controllers)
	}
}
