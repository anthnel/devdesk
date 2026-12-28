package cluster_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-61a (DEVDESK-877), steps 61a.2: Assess is pure (what is found in, a verdict out), and
// CreateAvailability is the ONE computation of `N` (Rule 130) that the header and the handler of the
// view read. Every sentence is the one the story fixes, written out here on purpose.

const (
	sentencePlatform   = "Clusters are supported on Linux, WSL2 and Windows for now"
	sentenceToolAbsent = "No cluster tool found on this machine — see the Clusters page of the documentation"
	sentenceNotLinked  = "This build of DevDesk has no cluster backend"
	sentenceCreate     = "Creating a cluster is not available yet"
	sentenceUntested   = "The cluster tool version is not among the tested versions — everything stays available"
	sentenceUnanswered = "The cluster tool did not answer when asked for its version — check logs"
	sentenceEngineDown = "Cannot reach the Docker daemon — is it running?"
)

// testedCaps is what a backend that detects, lists, creates and deletes on Linux and WSL2 declares.
func testedCaps(ops ...cluster.Operation) cluster.Capabilities {
	if ops == nil {
		ops = []cluster.Operation{cluster.OpDetect, cluster.OpList, cluster.OpCreate, cluster.OpDelete}
	}
	return cluster.Capabilities{
		Platforms:      []cluster.Platform{cluster.PlatformLinux, cluster.PlatformWSL2},
		Operations:     ops,
		TestedVersions: []string{"1.0.0"},
	}
}

func detectFailure(class cluster.Class, cause string) error {
	return cluster.NewError(class, cluster.OpDetect, cluster.Name{}, cause, errors.New("exit status 1"))
}

// facts is a machine where everything is fine, for a table row to spoil.
func facts(edit func(*cluster.Facts)) cluster.Facts {
	f := cluster.Facts{
		Platform: cluster.PlatformLinux,
		Caps:     testedCaps(),
		Detected: true,
		Tool:     cluster.Tool{Path: "/usr/local/bin/x", Version: "1.0.0"},
	}
	if edit != nil {
		edit(&f)
	}
	return f
}

func TestAssess(t *testing.T) {
	backendErr := &cluster.BackendError{Value: "k3d", Accepted: []string{"kind"}}
	tests := []struct {
		name       string
		facts      cluster.Facts
		problem    cluster.Problem
		reason     string // exact; "" means Reason() must be empty
		reasonHas  []string
		blocks     bool
		notice     cluster.Notice
		loggedText bool // LogText() is not empty
	}{
		{
			name:    "everything is fine",
			facts:   facts(nil),
			problem: cluster.ProblemNone,
		},
		{
			// Criterion 7: the reason quotes the value written and the accepted ones, and it wins over
			// the platform (a darwin user with a bad backend sees the backend first, 61a-D6).
			name: "kubernetes.backend is not a known value",
			facts: facts(func(f *cluster.Facts) {
				f.Platform = cluster.PlatformDarwin
				f.OpenErr = backendErr
				f.Detected = false
			}),
			problem:   cluster.ProblemBackend,
			reason:    backendErr.Error(),
			reasonHas: []string{`"k3d"`, "accepted:"},
			blocks:    true,
			notice:    cluster.Notice{Text: backendErr.Error(), Level: cluster.NoticeError},
		},
		{
			name: "no backend linked into this build",
			facts: facts(func(f *cluster.Facts) {
				f.OpenErr = cluster.ErrBackendNotLinked
				f.Detected = false
			}),
			problem: cluster.ProblemNotLinked,
			reason:  sentenceNotLinked,
			blocks:  true,
			notice:  cluster.Notice{Text: sentenceNotLinked, Level: cluster.NoticeError},
		},
		{
			name: "an engine the tool cannot use, refused when the backend is opened",
			facts: facts(func(f *cluster.Facts) {
				f.OpenErr = cluster.NewError(cluster.ClassEngineNotSupported, "", cluster.Name{}, "x", nil)
				f.Detected = false
			}),
			problem: cluster.ProblemEngineNotSupported,
			reason:  cluster.MsgEngineNotSupported,
			blocks:  true,
			notice:  cluster.Notice{Text: cluster.MsgEngineNotSupported, Level: cluster.NoticeError},
		},
		{
			name: "an engine that is neither docker nor podman",
			facts: facts(func(f *cluster.Facts) {
				f.OpenErr = cluster.ErrInvalidEngine
				f.Detected = false
			}),
			problem: cluster.ProblemEngineNotSupported,
			reason:  cluster.MsgEngineNotSupported,
			blocks:  true,
			notice:  cluster.Notice{Text: cluster.MsgEngineNotSupported, Level: cluster.NoticeError},
		},
		{
			name: "an engine the tool cannot use, refused by Detect",
			facts: facts(func(f *cluster.Facts) {
				f.Tool = cluster.Tool{}
				f.DetectErr = detectFailure(cluster.ClassEngineNotSupported, "x")
			}),
			problem: cluster.ProblemEngineNotSupported,
			reason:  cluster.MsgEngineNotSupported,
			blocks:  true,
			notice:  cluster.Notice{Text: cluster.MsgEngineNotSupported, Level: cluster.NoticeError},
		},
		{
			name: "no tool on PATH, on Linux",
			facts: facts(func(f *cluster.Facts) {
				f.Tool = cluster.Tool{}
				f.DetectErr = detectFailure(cluster.ClassToolNotFound, "executable file not found in $PATH")
			}),
			problem: cluster.ProblemToolNotFound,
			reason:  sentenceToolAbsent,
			blocks:  true,
			notice:  cluster.Notice{Text: sentenceToolAbsent, Level: cluster.NoticeError},
		},
		{
			name: "no tool on PATH, on WSL2",
			facts: facts(func(f *cluster.Facts) {
				f.Platform = cluster.PlatformWSL2
				f.Tool = cluster.Tool{}
				f.DetectErr = detectFailure(cluster.ClassToolNotFound, "")
			}),
			problem: cluster.ProblemToolNotFound,
			reason:  sentenceToolAbsent,
			blocks:  true,
			notice:  cluster.Notice{Text: sentenceToolAbsent, Level: cluster.NoticeError},
		},
		{
			// 61a-D11: not knowing is not knowing it is a no; something failed, so the line is an Error.
			name: "a tool that did not answer: unknown failure",
			facts: facts(func(f *cluster.Facts) {
				f.Tool = cluster.Tool{}
				f.DetectErr = detectFailure(cluster.ClassUnknown, "boom")
			}),
			problem:    cluster.ProblemToolUnanswered,
			notice:     cluster.Notice{Text: sentenceUnanswered, Level: cluster.NoticeError},
			loggedText: true,
		},
		{
			name: "a tool that did not answer: deadline",
			facts: facts(func(f *cluster.Facts) {
				f.Tool = cluster.Tool{}
				f.DetectErr = detectFailure(cluster.ClassTimeout, "")
			}),
			problem:    cluster.ProblemToolUnanswered,
			notice:     cluster.Notice{Text: sentenceUnanswered, Level: cluster.NoticeError},
			loggedText: true,
		},
		{
			name: "a tool that did not answer: engine unavailable",
			facts: facts(func(f *cluster.Facts) {
				f.Tool = cluster.Tool{}
				f.DetectErr = detectFailure(cluster.ClassEngineUnavailable, "")
			}),
			problem:    cluster.ProblemToolUnanswered,
			notice:     cluster.Notice{Text: sentenceUnanswered, Level: cluster.NoticeError},
			loggedText: true,
		},
		{
			name: "a tool that did not answer: an error that is not classified",
			facts: facts(func(f *cluster.Facts) {
				f.Tool = cluster.Tool{}
				f.DetectErr = errors.New("boom")
			}),
			problem:    cluster.ProblemToolUnanswered,
			notice:     cluster.Notice{Text: sentenceUnanswered, Level: cluster.NoticeError},
			loggedText: true,
		},
		{
			// Criterion 4 / D14: an untested version greys nothing and says so at level Info.
			name: "a version outside N and N-1",
			facts: facts(func(f *cluster.Facts) {
				f.Tool = cluster.Tool{Path: "/usr/local/bin/x", Version: "0.31.0"}
			}),
			problem: cluster.ProblemNone,
			notice:  cluster.Notice{Text: sentenceUntested, Level: cluster.NoticeInfo},
		},
		{
			name: "a version that could not be read",
			facts: facts(func(f *cluster.Facts) {
				f.Tool = cluster.Tool{Path: "/x", Version: ""}
			}),
			problem: cluster.ProblemNone,
			notice:  cluster.Notice{Text: sentenceUntested, Level: cluster.NoticeInfo},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := cluster.Assess(tt.facts)
			if p.Problem != tt.problem {
				t.Fatalf("Problem = %v, want %v", p.Problem, tt.problem)
			}
			if got := p.Blocks(); got != tt.blocks {
				t.Errorf("Blocks() = %v, want %v", got, tt.blocks)
			}
			if tt.reason != "" && p.Reason() != tt.reason {
				t.Errorf("Reason() = %q, want %q", p.Reason(), tt.reason)
			}
			for _, want := range tt.reasonHas {
				if !strings.Contains(p.Reason(), want) {
					t.Errorf("Reason() = %q, want it to hold %q", p.Reason(), want)
				}
			}
			if tt.problem == cluster.ProblemNone && p.Reason() != "" {
				t.Errorf("Reason() = %q, want none (nothing is in the way)", p.Reason())
			}
			if got := p.Notice(); got != tt.notice {
				t.Errorf("Notice() = %+v, want %+v", got, tt.notice)
			}
			if tt.loggedText && p.LogText() == "" {
				t.Errorf("LogText() is empty: a tool that did not answer is logged, never silent")
			}
			if tt.problem == cluster.ProblemNone && p.LogText() != "" {
				t.Errorf("LogText() = %q, want none when nothing is in the way", p.LogText())
			}
			if p.Platform != tt.facts.Platform {
				t.Errorf("Platform = %q, want the one judged: %q", p.Platform, tt.facts.Platform)
			}
		})
	}
}

// An error of Open that is none of the known ones still blocks with a sentence, even when
// UserMessage has none for it (a bare cancellation): a Blocks() without a reason would grey nothing.
func TestAnUnknownOpenErrorBlocksWithTheGenericSentence(t *testing.T) {
	for name, err := range map[string]error{
		"a bare cancellation": context.Canceled,
		"an unclassified one": errors.New("boom"),
	} {
		t.Run(name, func(t *testing.T) {
			p := cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, OpenErr: err})
			if !p.Blocks() || p.Reason() != cluster.MsgFailed {
				t.Fatalf("Blocks() = %v, Reason() = %q, want a blocking problem with %q", p.Blocks(), p.Reason(), cluster.MsgFailed)
			}
			if a := cluster.CreateAvailability(&p, ""); a.Enabled() || a.Reason != cluster.MsgFailed {
				t.Errorf("CreateAvailability = %+v, want N greyed with %q", a, cluster.MsgFailed)
			}
			if got := p.Notice(); got.Text != cluster.MsgFailed || got.Level != cluster.NoticeError {
				t.Errorf("Notice() = %+v, want an Error with %q", got, cluster.MsgFailed)
			}
		})
	}
}

// A backend error that travelled through a wrap is still the backend's, and still quotes the value.
func TestAWrappedBackendErrorIsStillTheBackends(t *testing.T) {
	p := cluster.Assess(facts(func(f *cluster.Facts) {
		f.OpenErr = fmt.Errorf("opening: %w", &cluster.BackendError{Value: "k3d", Accepted: []string{"kind"}})
		f.Detected = false
	}))
	if p.Problem != cluster.ProblemBackend || !p.Blocks() || !strings.Contains(p.Reason(), `"k3d"`) {
		t.Errorf("Problem = %v, Blocks() = %v, Reason() = %q, want the backend problem quoting k3d", p.Problem, p.Blocks(), p.Reason())
	}
}

// Criterion 1: macOS, native Windows, WSL1 and any other platform say the same sentence, whatever
// Detect found (it is not even called there, 61a-D7: Detected is ignored).
func TestAnUnsupportedPlatformBlocksWithTheSentenceOfTheStory(t *testing.T) {
	for _, platform := range []cluster.Platform{
		cluster.PlatformDarwin, cluster.PlatformWindows, cluster.PlatformWSL1, cluster.PlatformOther,
	} {
		for _, detected := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/detected=%v", platform, detected), func(t *testing.T) {
				p := cluster.Assess(facts(func(f *cluster.Facts) {
					f.Platform = platform
					f.Detected = detected
					if !detected {
						f.Tool = cluster.Tool{}
					}
				}))
				if p.Problem != cluster.ProblemPlatform || !p.Blocks() {
					t.Fatalf("Problem = %v, Blocks() = %v, want ProblemPlatform that blocks", p.Problem, p.Blocks())
				}
				if p.Reason() != sentencePlatform || cluster.ReasonPlatform != sentencePlatform {
					t.Errorf("Reason() = %q, ReasonPlatform = %q, want %q", p.Reason(), cluster.ReasonPlatform, sentencePlatform)
				}
				if got, want := p.Notice(), (cluster.Notice{Text: sentencePlatform, Level: cluster.NoticeError}); got != want {
					t.Errorf("Notice() = %+v, want %+v", got, want)
				}
				if line := p.ToolLine(); line != "" {
					t.Errorf("ToolLine() = %q, want none on a platform that is refused", line)
				}
			})
		}
	}
}

// 61a-D6: one reason, in a fixed order. The configuration refusals come before the platform, and the
// platform before anything Detect said.
func TestAssessAnswersWithTheFirstProblemInItsOrder(t *testing.T) {
	notFound := detectFailure(cluster.ClassToolNotFound, "")
	engineNo := cluster.NewError(cluster.ClassEngineNotSupported, "", cluster.Name{}, "", nil)
	tests := []struct {
		name  string
		facts cluster.Facts
		want  cluster.Problem
	}{
		{"a bad backend before an unsupported platform", cluster.Facts{
			Platform: cluster.PlatformDarwin, OpenErr: &cluster.BackendError{Value: "k3d"},
		}, cluster.ProblemBackend},
		{"a bad backend before a missing tool", cluster.Facts{
			Platform: cluster.PlatformLinux, OpenErr: &cluster.BackendError{Value: "k3d"}, Detected: true, DetectErr: notFound,
		}, cluster.ProblemBackend},
		{"an unlinked backend before an unsupported platform", cluster.Facts{
			Platform: cluster.PlatformWindows, OpenErr: cluster.ErrBackendNotLinked,
		}, cluster.ProblemNotLinked},
		{"an engine refused at the opening before an unsupported platform", cluster.Facts{
			Platform: cluster.PlatformDarwin, OpenErr: engineNo,
		}, cluster.ProblemEngineNotSupported},
		{"the platform before a missing tool", cluster.Facts{
			Platform: cluster.PlatformDarwin, Caps: testedCaps(), Detected: true, DetectErr: notFound,
		}, cluster.ProblemPlatform},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cluster.Assess(tt.facts).Problem; got != tt.want {
				t.Errorf("Problem = %v, want %v", got, tt.want)
			}
		})
	}
}

// When the backend could not be opened its capabilities are not known: Assess ignores Caps.
func TestAssessIgnoresTheCapabilitiesOfABackendThatDidNotOpen(t *testing.T) {
	p := cluster.Assess(cluster.Facts{
		Platform: cluster.PlatformDarwin, // would be a platform problem if Caps were read
		OpenErr:  cluster.ErrBackendNotLinked,
		Caps:     testedCaps(),
	})
	if p.Problem != cluster.ProblemNotLinked {
		t.Errorf("Problem = %v, want ProblemNotLinked", p.Problem)
	}
}

func TestAssessKeepsWhatItJudged(t *testing.T) {
	caps := testedCaps(cluster.OpDetect)
	tool := cluster.Tool{Path: "/opt/x", Version: "1.0.0"}
	p := cluster.Assess(cluster.Facts{Platform: cluster.PlatformWSL2, Caps: caps, Detected: true, Tool: tool})
	if p.Platform != cluster.PlatformWSL2 || p.Tool != tool {
		t.Errorf("Platform, Tool = %q, %+v, want wsl2 and %+v", p.Platform, p.Tool, tool)
	}
	if !p.Caps.Supports(cluster.OpDetect) || p.Caps.Supports(cluster.OpCreate) || !p.Caps.RunsOn(cluster.PlatformLinux) {
		t.Errorf("Caps = %+v, want the capabilities that were judged", p.Caps)
	}
}

func TestAnUntestedVersionStillLeavesTheToolLine(t *testing.T) {
	p := cluster.Assess(facts(func(f *cluster.Facts) { f.Tool = cluster.Tool{Path: "/usr/local/bin/x", Version: "0.31.0"} }))
	if got, want := p.ToolLine(), "/usr/local/bin/x 0.31.0"; got != want {
		t.Errorf("ToolLine() = %q, want %q", got, want)
	}
	if p.Blocks() || p.Reason() != "" {
		t.Errorf("an untested version blocks (%v) or gives a reason (%q): everything stays available", p.Blocks(), p.Reason())
	}
}

// A tested version says nothing at all: no Notice, nothing to draw.
func TestATestedVersionHasNoNotice(t *testing.T) {
	for _, platform := range []cluster.Platform{cluster.PlatformLinux, cluster.PlatformWSL2} {
		p := cluster.Assess(facts(func(f *cluster.Facts) { f.Platform = platform }))
		if got := p.Notice(); got != (cluster.Notice{}) {
			t.Errorf("%s: Notice() = %+v, want the zero value", platform, got)
		}
		if p.Notice().Level != cluster.NoticeNone {
			t.Errorf("%s: Notice().Level = %v, want NoticeNone", platform, p.Notice().Level)
		}
	}
}

// The log text is the one of the error that decided (cluster.LogText: the cause is there, redacted),
// never DevDesk's sentence, and never a raw %v.
func TestAToolThatDidNotAnswerIsLoggedThroughTheLogTextOfItsError(t *testing.T) {
	err := detectFailure(cluster.ClassUnknown, "boom")
	p := cluster.Assess(facts(func(f *cluster.Facts) {
		f.Tool = cluster.Tool{}
		f.DetectErr = err
	}))
	if got, want := p.LogText(), cluster.LogText(err); got != want {
		t.Errorf("LogText() = %q, want %q", got, want)
	}
	if !strings.Contains(p.LogText(), "boom") {
		t.Errorf("LogText() = %q, want the cause of the failure", p.LogText())
	}
	// A blocking problem that is a plain refusal has nothing more to log than its sentence: a
	// missing tool is not a failure to look into.
	p = cluster.Assess(facts(func(f *cluster.Facts) {
		f.Tool = cluster.Tool{}
		f.DetectErr = detectFailure(cluster.ClassToolNotFound, "")
	}))
	if strings.Contains(p.LogText(), "boom") {
		t.Errorf("LogText() = %q holds the cause of another failure", p.LogText())
	}
}

func TestToolLine(t *testing.T) {
	tests := []struct {
		name  string
		facts cluster.Facts
		want  string
	}{
		{"path and version", facts(nil), "/usr/local/bin/x 1.0.0"},
		{"a path and no readable version", facts(func(f *cluster.Facts) { f.Tool = cluster.Tool{Path: "/x"} }), "/x (version unknown)"},
		{"no tool found", facts(func(f *cluster.Facts) {
			f.Tool = cluster.Tool{}
			f.DetectErr = detectFailure(cluster.ClassToolNotFound, "")
		}), ""},
		{"a platform that is refused", facts(func(f *cluster.Facts) {
			f.Platform = cluster.PlatformDarwin
			f.Detected = false
			f.Tool = cluster.Tool{}
		}), ""},
		{"a backend that did not open", facts(func(f *cluster.Facts) {
			f.OpenErr = cluster.ErrBackendNotLinked
			f.Detected = false
			f.Tool = cluster.Tool{}
		}), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cluster.Assess(tt.facts).ToolLine(); got != tt.want {
				t.Errorf("ToolLine() = %q, want %q", got, tt.want)
			}
		})
	}
	if cluster.ToolHeaderKey != "Tool" {
		t.Errorf("ToolHeaderKey = %q, want %q", cluster.ToolHeaderKey, "Tool")
	}
}

// The header shows the version alone (the path is in the creation form), in the wordings that fit its
// column, longest first: every one of them holds the whole version.
func TestToolVersionWordings(t *testing.T) {
	tool := func(version string) func(*cluster.Facts) {
		return func(f *cluster.Facts) { f.Tool = cluster.Tool{Path: "/x", Version: version} }
	}
	tests := []struct {
		name  string
		facts cluster.Facts
		want  []string
	}{
		{"a tested version", facts(nil), []string{"1.0.0"}},
		{"a version that was not tested", facts(tool("0.31.0")), []string{"0.31.0 (untested)", "0.31.0 untested", "0.31.0 !", "0.31.0"}},
		{"no readable version", facts(tool("")), []string{"version unknown", "unknown"}},
		{"no tool found", facts(func(f *cluster.Facts) {
			f.Tool = cluster.Tool{}
			f.DetectErr = detectFailure(cluster.ClassToolNotFound, "")
		}), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cluster.Assess(tt.facts).ToolVersionWordings(); !slices.Equal(got, tt.want) {
				t.Errorf("ToolVersionWordings() = %q, want %q", got, tt.want)
			}
		})
	}
}

// ── CreateAvailability: the one computation of N (Rule 130) ──────────────────

func TestCreateAvailability(t *testing.T) {
	ok := cluster.Assess(facts(nil))
	untested := cluster.Assess(facts(func(f *cluster.Facts) { f.Tool.Version = "0.31.0" }))
	mute := cluster.Assess(facts(func(f *cluster.Facts) {
		f.Tool = cluster.Tool{}
		f.DetectErr = detectFailure(cluster.ClassUnknown, "boom")
	}))
	darwin := cluster.Assess(facts(func(f *cluster.Facts) {
		f.Platform = cluster.PlatformDarwin
		f.Detected = false
		f.Tool = cluster.Tool{}
	}))
	absent := cluster.Assess(facts(func(f *cluster.Facts) {
		f.Tool = cluster.Tool{}
		f.DetectErr = detectFailure(cluster.ClassToolNotFound, "")
	}))
	badBackend := cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, OpenErr: &cluster.BackendError{Value: "k3d", Accepted: []string{"kind"}}})
	noCreate := func(f *cluster.Facts) { f.Caps = testedCaps(cluster.OpDetect, cluster.OpList, cluster.OpDelete) }
	okNoCreate := cluster.Assess(facts(noCreate))
	darwinNoCreate := cluster.Assess(facts(func(f *cluster.Facts) {
		noCreate(f)
		f.Platform = cluster.PlatformDarwin
		f.Detected = false
		f.Tool = cluster.Tool{}
	}))

	tests := []struct {
		name       string
		p          *cluster.Prerequisites
		engineDown string
		want       string // the Reason; "" is available
	}{
		// Rule 130: not knowing is not knowing it is a no.
		{"not known yet", nil, "", ""},
		// Criterion 6: the sentence of the engine layer, as it is.
		{"not known yet, engine down", nil, sentenceEngineDown, sentenceEngineDown},
		{"everything is fine", &ok, "", ""},
		{"engine down on a machine that is fine", &ok, sentenceEngineDown, sentenceEngineDown},
		// The platform is a refusal that no start of the engine undoes: it comes first.
		{"platform refused and engine down", &darwin, sentenceEngineDown, sentencePlatform},
		{"platform refused", &darwin, "", sentencePlatform},
		{"tool absent", &absent, "", sentenceToolAbsent},
		{"tool absent and engine down", &absent, sentenceEngineDown, sentenceToolAbsent},
		{"invalid backend (criterion 7)", &badBackend, "", badBackend.Reason()},
		{"invalid backend and engine down", &badBackend, sentenceEngineDown, badBackend.Reason()},
		// D14: an untested version greys nothing, the engine down still does.
		{"untested version", &untested, "", ""},
		{"untested version and engine down", &untested, sentenceEngineDown, sentenceEngineDown},
		// D11: a tool that did not answer stays offered, creating will say what fails.
		{"tool that did not answer", &mute, "", ""},
		{"tool that did not answer and engine down", &mute, sentenceEngineDown, sentenceEngineDown},
		// D10: the backend does not declare create yet, in last place.
		{"create not declared", &okNoCreate, "", sentenceCreate},
		{"create not declared and engine down", &okNoCreate, sentenceEngineDown, sentenceEngineDown},
		{"create not declared and platform refused", &darwinNoCreate, "", sentencePlatform},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := cluster.CreateAvailability(tt.p, tt.engineDown)
			if got.Reason != tt.want {
				t.Errorf("Reason = %q, want %q", got.Reason, tt.want)
			}
			if got.Enabled() != (tt.want == "") {
				t.Errorf("Enabled() = %v for the reason %q, want %v", got.Enabled(), got.Reason, tt.want == "")
			}
		})
	}
	if cluster.ReasonCreateNotOffered != sentenceCreate {
		t.Errorf("ReasonCreateNotOffered = %q, want %q", cluster.ReasonCreateNotOffered, sentenceCreate)
	}
}

// A backend that declares create makes the sentence go away without any other change (59b3).
func TestCreateAvailabilityFollowsTheDeclaredOperations(t *testing.T) {
	without := cluster.Assess(facts(func(f *cluster.Facts) { f.Caps = testedCaps(cluster.OpDetect, cluster.OpList) }))
	with := cluster.Assess(facts(nil))
	if got := cluster.CreateAvailability(&without, "").Reason; got != sentenceCreate {
		t.Errorf("without create: Reason = %q, want %q", got, sentenceCreate)
	}
	if got := cluster.CreateAvailability(&with, "").Reason; got != "" {
		t.Errorf("with create: Reason = %q, want available", got)
	}
}

func TestAvailabilityIsEnabledWhenItHasNoReason(t *testing.T) {
	if !(cluster.Availability{}).Enabled() {
		t.Error("the zero Availability is greyed")
	}
	if (cluster.Availability{Reason: "x"}).Enabled() {
		t.Error("an Availability with a reason is enabled")
	}
}

// ── The words ────────────────────────────────────────────────────────────────

// No sentence DevDesk writes names the tool: the page of the documentation does. The one text that
// may is the reason of an invalid kubernetes.backend, which quotes what the user wrote (61a-D14).
func TestNoPrerequisiteSentenceNamesTheTool(t *testing.T) {
	texts := map[string]string{
		"ReasonPlatform": cluster.ReasonPlatform, "ReasonNotLinked": cluster.ReasonNotLinked,
		"ReasonCreateNotOffered": cluster.ReasonCreateNotOffered, "NoticeVersionUntested": cluster.NoticeVersionUntested,
		"NoticeToolUnanswered": cluster.NoticeToolUnanswered, "ToolHeaderKey": cluster.ToolHeaderKey,
		"MsgToolNotFound": cluster.MsgToolNotFound,
	}
	machines := map[string]cluster.Facts{
		"fine":       facts(nil),
		"untested":   facts(func(f *cluster.Facts) { f.Tool.Version = "0.31.0" }),
		"unreadable": facts(func(f *cluster.Facts) { f.Tool.Version = "" }),
		"darwin":     facts(func(f *cluster.Facts) { f.Platform = cluster.PlatformDarwin }),
		"not linked": facts(func(f *cluster.Facts) { f.OpenErr = cluster.ErrBackendNotLinked }),
		"engine at open": facts(func(f *cluster.Facts) {
			f.OpenErr = cluster.NewError(cluster.ClassEngineNotSupported, "", cluster.Name{}, "", nil)
		}),
		"engine at detect": facts(func(f *cluster.Facts) { f.DetectErr = detectFailure(cluster.ClassEngineNotSupported, "") }),
		"absent":           facts(func(f *cluster.Facts) { f.DetectErr = detectFailure(cluster.ClassToolNotFound, "") }),
		"mute":             facts(func(f *cluster.Facts) { f.DetectErr = detectFailure(cluster.ClassUnknown, "boom") }),
		"no create":        facts(func(f *cluster.Facts) { f.Caps = testedCaps(cluster.OpDetect) }),
	}
	for name, f := range machines {
		p := cluster.Assess(f)
		texts[name+": Reason"] = p.Reason()
		texts[name+": Notice"] = p.Notice().Text
		texts[name+": CreateAvailability"] = cluster.CreateAvailability(&p, "").Reason
	}
	checked := 0
	for name, text := range texts {
		if text == "" {
			continue
		}
		checked++
		if toolWord.MatchString(text) {
			t.Errorf("%s = %q names the tool", name, text)
		}
	}
	if checked < 10 {
		t.Errorf("only %d sentences were checked: the table lost its rows", checked)
	}
	// The six fixed sentences exist and are not empty.
	for _, name := range []string{"ReasonPlatform", "ReasonNotLinked", "ReasonCreateNotOffered", "NoticeVersionUntested", "NoticeToolUnanswered", "ToolHeaderKey"} {
		if texts[name] == "" {
			t.Errorf("%s is empty", name)
		}
	}
	for name, want := range map[string]string{
		"NoticeVersionUntested": sentenceUntested, "NoticeToolUnanswered": sentenceUnanswered, "ReasonNotLinked": sentenceNotLinked,
	} {
		if texts[name] != want {
			t.Errorf("%s = %q, want %q", name, texts[name], want)
		}
	}
}

func TestProblemStrings(t *testing.T) {
	want := map[cluster.Problem]string{
		cluster.ProblemNone:               "none",
		cluster.ProblemBackend:            "backend",
		cluster.ProblemNotLinked:          "not linked",
		cluster.ProblemEngineNotSupported: "engine not supported",
		cluster.ProblemPlatform:           "platform",
		cluster.ProblemToolNotFound:       "tool not found",
		cluster.ProblemToolUnanswered:     "tool unanswered",
	}
	seen := map[string]cluster.Problem{}
	for p, words := range want {
		if got := p.String(); got != words {
			t.Errorf("Problem(%d).String() = %q, want %q", p, got, words)
		}
		if toolWord.MatchString(p.String()) {
			t.Errorf("Problem(%d).String() = %q names the tool", p, p.String())
		}
		if other, dup := seen[words]; dup {
			t.Errorf("problems %d and %d share the words %q", other, p, words)
		}
		seen[words] = p
	}
	// The zero value is "nothing in the way": a Prerequisites nobody filled in blocks nothing.
	if cluster.ProblemNone != 0 {
		t.Errorf("ProblemNone = %d, want the zero value", cluster.ProblemNone)
	}
	var zero cluster.Prerequisites
	if zero.Blocks() || zero.Reason() != "" || zero.Notice() != (cluster.Notice{}) {
		t.Errorf("the zero Prerequisites blocks (%v), has a reason (%q) or a notice (%+v)", zero.Blocks(), zero.Reason(), zero.Notice())
	}
}

// Only a blocking problem is a Blocks(): a tool that did not answer is not (61a-D11).
func TestBlocksIsEveryProblemButNoneAndAToolThatDidNotAnswer(t *testing.T) {
	tests := map[cluster.Problem]bool{
		cluster.ProblemNone:               false,
		cluster.ProblemToolUnanswered:     false,
		cluster.ProblemBackend:            true,
		cluster.ProblemNotLinked:          true,
		cluster.ProblemEngineNotSupported: true,
		cluster.ProblemPlatform:           true,
		cluster.ProblemToolNotFound:       true,
	}
	for problem, want := range tests {
		// A Prerequisites is a verdict; the table reads it through the facts that produce each problem.
		var f cluster.Facts
		switch problem {
		case cluster.ProblemNone:
			f = facts(nil)
		case cluster.ProblemToolUnanswered:
			f = facts(func(f *cluster.Facts) { f.DetectErr = detectFailure(cluster.ClassUnknown, "") })
		case cluster.ProblemBackend:
			f = facts(func(f *cluster.Facts) { f.OpenErr = &cluster.BackendError{Value: "k3d"} })
		case cluster.ProblemNotLinked:
			f = facts(func(f *cluster.Facts) { f.OpenErr = cluster.ErrBackendNotLinked })
		case cluster.ProblemEngineNotSupported:
			f = facts(func(f *cluster.Facts) { f.OpenErr = cluster.ErrInvalidEngine })
		case cluster.ProblemPlatform:
			f = facts(func(f *cluster.Facts) { f.Platform = cluster.PlatformDarwin })
		case cluster.ProblemToolNotFound:
			f = facts(func(f *cluster.Facts) { f.DetectErr = detectFailure(cluster.ClassToolNotFound, "") })
		}
		p := cluster.Assess(f)
		if p.Problem != problem {
			t.Fatalf("the facts of %v gave %v", problem, p.Problem)
		}
		if p.Blocks() != want {
			t.Errorf("%v: Blocks() = %v, want %v", problem, p.Blocks(), want)
		}
	}
}
