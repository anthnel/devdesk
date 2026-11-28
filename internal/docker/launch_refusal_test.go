package docker

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/enginefixture"
)

// OC-26 (DEVDESK-824), criterion 3, steps 2 and 3 of the plan: when the engine
// refuses a launch because the name or a host port is taken, DevDesk says one
// fixed sentence that holds the value the launch ASKED for (never a word of the
// engine); any other text, or a code it does not read, stays the generic message.
//
// The classes come from the versioned fixtures of the campaign `launch`
// (name-taken and port-taken, docker 29.10.1 and 28.5.2 rootful, podman 6.2.1 and
// 5.8.11 rootless), replayed byte for byte. The seams (the runner, the current
// engine) are global: none of these tests calls t.Parallel.

const (
	nameTakenPhrase = "Name 'ddc-fixture-run-c1' is already used by another container"
	portTakenPhrase = "Port 18080 is already in use on this machine"
)

// launchConfigs are the four recorded configurations.
var launchConfigs = []struct {
	tool    enginefixture.Tool
	version string
	mode    enginefixture.Mode
}{
	{enginefixture.Docker, "29.10.1", enginefixture.Rootful},
	{enginefixture.Docker, "28.5.2", enginefixture.Rootful},
	{enginefixture.Podman, "6.2.1", enginefixture.Rootless},
	{enginefixture.Podman, "5.8.11", enginefixture.Rootless},
}

// recordedLaunch returns the fixture of one scenario of the campaign `launch` for a
// configuration; there must be exactly one.
func recordedLaunch(t *testing.T, scenario string, tool enginefixture.Tool, version string, mode enginefixture.Mode) enginefixture.Fixture {
	t.Helper()
	all, err := enginefixture.Load("launch")
	if err != nil {
		t.Fatalf("loading the recorded launch fixtures: %v", err)
	}
	var found []enginefixture.Fixture
	for _, f := range enginefixture.ForConfig(all, tool, version, mode) {
		if f.Scenario == scenario {
			found = append(found, f)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d fixtures of %q for %s %s %s, want exactly one", len(found), scenario, tool, version, mode)
	}
	return found[0]
}

// launchOptsOf rebuilds the options a fixture was recorded with from its argv:
// run --pull=never -d --name N [-p P] IMAGE.
func launchOptsOf(t *testing.T, f enginefixture.Fixture) ContainerLaunchOptions {
	t.Helper()
	argv := f.Exchange.Argv
	opts := ContainerLaunchOptions{Image: argv[len(argv)-1]}
	for i := 0; i < len(argv)-1; i++ {
		switch argv[i] {
		case "-d":
			opts.Detach = true
		case "--name":
			opts.Name = argv[i+1]
		case "-p":
			opts.Ports = append(opts.Ports, argv[i+1])
		}
	}
	return opts
}

// replayLaunch replays one fixture under its engine and runs the launch it was
// recorded for; the refusal is what LaunchContainer returns.
func replayLaunch(t *testing.T, f enginefixture.Fixture, opts ContainerLaunchOptions) error {
	t.Helper()
	usingEngine(t, string(f.Meta.Tool))
	useFixtures(t, f)
	id, err := LaunchContainer(opts)
	if err == nil {
		t.Fatalf("the recorded refusal came back as a launch, id %q", id)
	}
	var le *LaunchError
	if !errors.As(err, &le) {
		t.Fatalf("LaunchContainer returned %T, want a *LaunchError", err)
	}
	if code, ok := exitCodeOf(err); !ok || code != f.Exchange.Exit {
		t.Fatalf("exit code = %d (read %v), want the recorded %d", code, ok, f.Exchange.Exit)
	}
	return err
}

func TestClassifyLaunchReadsTheRecordedNameRefusals(t *testing.T) {
	for _, c := range launchConfigs {
		t.Run(fmt.Sprintf("%s %s", c.tool, c.version), func(t *testing.T) {
			f := recordedLaunch(t, "name-taken", c.tool, c.version, c.mode)
			opts := launchOptsOf(t, f)
			if opts.Name != "ddc-fixture-run-c1" {
				t.Fatalf("the fixture was recorded with the name %q, want ddc-fixture-run-c1", opts.Name)
			}

			err := replayLaunch(t, f, opts)

			got := ClassifyLaunch(err)
			want := LaunchRefusal{Reason: LaunchNameTaken, Name: "ddc-fixture-run-c1"}
			if got != want {
				t.Fatalf("ClassifyLaunch = %+v, want %+v", got, want)
			}
			if text, ok := got.UserMessage(); !ok || text != nameTakenPhrase {
				t.Errorf("UserMessage() = %q, %v, want %q, true", text, ok, nameTakenPhrase)
			}
			if text := NameTakenMessage("ddc-fixture-run-c1"); text != nameTakenPhrase {
				t.Errorf("NameTakenMessage = %q, want %q (the one source of the sentence)", text, nameTakenPhrase)
			}
		})
	}
}

func TestClassifyLaunchReadsTheRecordedPortRefusals(t *testing.T) {
	for _, c := range launchConfigs {
		t.Run(fmt.Sprintf("%s %s", c.tool, c.version), func(t *testing.T) {
			f := recordedLaunch(t, "port-taken", c.tool, c.version, c.mode)
			opts := launchOptsOf(t, f)
			if opts.Name != "ddc-fixture-run-c2" || len(opts.Ports) != 1 || opts.Ports[0] != "127.0.0.1:18080:80" {
				t.Fatalf("the fixture was recorded with %+v, want ddc-fixture-run-c2 and 127.0.0.1:18080:80", opts)
			}
			// The form hands the launcher the spec as typed; LoopbackPort gives the argv.
			opts.Ports = []string{"18080:80"}

			err := replayLaunch(t, f, opts)

			got := ClassifyLaunch(err)
			want := LaunchRefusal{Reason: LaunchPortTaken, Port: 18080}
			if got != want {
				t.Fatalf("ClassifyLaunch = %+v, want %+v", got, want)
			}
			if text, ok := got.UserMessage(); !ok || text != portTakenPhrase {
				t.Errorf("UserMessage() = %q, %v, want %q, true", text, ok, portTakenPhrase)
			}
			if text := PortTakenMessage(18080); text != portTakenPhrase {
				t.Errorf("PortTakenMessage = %q, want %q (the one source of the sentence)", text, portTakenPhrase)
			}
		})
	}
}

// The classification reads through wrappers: the view may wrap the error.
func TestClassifyLaunchSeesThroughAWrappedError(t *testing.T) {
	f := recordedLaunch(t, "name-taken", enginefixture.Docker, "29.10.1", enginefixture.Rootful)
	err := replayLaunch(t, f, launchOptsOf(t, f))

	got := ClassifyLaunch(fmt.Errorf("launching: %w", err))

	if want := (LaunchRefusal{Reason: LaunchNameTaken, Name: "ddc-fixture-run-c1"}); got != want {
		t.Errorf("ClassifyLaunch(wrapped) = %+v, want %+v", got, want)
	}
}

// Fixed sentences: neither the sentence nor its source holds a word of the engine
// (its ids, its wording, its address), on the eight recorded answers.
func TestALaunchRefusalSentenceHoldsNoWordOfTheEngine(t *testing.T) {
	engineWords := []string{
		"c6fb2d45", "822651da", "df7c2de9", "Conflict", "conflict", "pasta", "allocated", "Address in use",
		"127.0.0.1", "daemon", "Bind for", "Error", "docker:", "podman", "rename", "replace", "storage", "Couldn't",
	}
	for _, scenario := range []string{"name-taken", "port-taken"} {
		for _, c := range launchConfigs {
			t.Run(fmt.Sprintf("%s %s %s", scenario, c.tool, c.version), func(t *testing.T) {
				f := recordedLaunch(t, scenario, c.tool, c.version, c.mode)
				opts := launchOptsOf(t, f)
				if scenario == "port-taken" {
					opts.Ports = []string{"18080:80"}
				}
				text, ok := ClassifyLaunch(replayLaunch(t, f, opts)).UserMessage()
				if !ok {
					t.Fatal("the recorded refusal was not classified")
				}
				want := nameTakenPhrase
				if scenario == "port-taken" {
					want = portTakenPhrase
				}
				if text != want {
					t.Errorf("sentence = %q, want %q", text, want)
				}
				for _, word := range engineWords {
					if strings.Contains(text, word) {
						t.Errorf("the sentence %q holds %q, a word of the engine", text, word)
					}
				}
			})
		}
	}
}

// The log of a refusal is the summary: the engine and the exit code, no name, no
// output (it is unchanged by OC-26).
func TestLaunchLogTextOfARefusalHoldsNoNameAndNoOutput(t *testing.T) {
	for _, scenario := range []string{"name-taken", "port-taken"} {
		for _, c := range launchConfigs {
			t.Run(fmt.Sprintf("%s %s %s", scenario, c.tool, c.version), func(t *testing.T) {
				f := recordedLaunch(t, scenario, c.tool, c.version, c.mode)
				opts := launchOptsOf(t, f)
				if scenario == "port-taken" {
					opts.Ports = []string{"18080:80"}
				}

				log := LaunchLogText(replayLaunch(t, f, opts))

				if !strings.HasPrefix(log, string(c.tool)+" run failed (") {
					t.Errorf("LaunchLogText = %q, want the summary of the engine's run", log)
				}
				for _, leak := range []string{"ddc-fixture", "c6fb2d45", "822651da", "Conflict", "pasta", "18080", "already"} {
					if strings.Contains(log, leak) {
						t.Errorf("LaunchLogText = %q, holds %q", log, leak)
					}
				}
			})
		}
	}
}

// The wording of the engine for each class, as the fixtures hold it (the ids are
// the redacted ones). The table below changes one thing at a time.
const (
	dockerNameText = "docker: Error response from daemon: Conflict. The container name \"/web\" is already in use by container " +
		"\"c6fb2d45647efd80cdf694c554e07f5eafee91aaedbeb2b654fba8c4f27cd66f\". You have to remove (or rename) that container to be able to reuse that name.\n\n" +
		"Run 'docker run --help' for more information\n"
	podmanNameText = "Error: creating container storage: the container name \"web\" is already in use by " +
		"c6fb2d45647efd80cdf694c554e07f5eafee91aaedbeb2b654fba8c4f27cd66f. You have to remove that container to be able to reuse that name: " +
		"that name is already in use, or use --replace to instruct Podman to do so.\n"
	dockerPortText = "df7c2de949f55489024060621b410d3db130bc4889305b484a27ee4e2e519e00\n" +
		"docker: Error response from daemon: failed to set up container networking: driver failed programming external connectivity on endpoint web " +
		"(822651da65109dc1d20be1818e91c30227be6f181a4045afafec952bc2edf276): Bind for 127.0.0.1:18080 failed: port is already allocated\n\n" +
		"Run 'docker run --help' for more information\n"
	pastaPortText = "Error: pasta failed with exit code 1:\nListen failed for HOST TCP port 127.0.0.1/18080: Address in use\nCouldn't listen on requested ports\n"
)

func TestClassifyLaunchReadsTheTextAndTheCodeAndTheRequestedValue(t *testing.T) {
	web := ContainerLaunchOptions{Name: "web", Image: "img", Detach: true}
	port := ContainerLaunchOptions{Name: "web", Image: "img", Detach: true, Ports: []string{"18080:80"}}
	withPorts := func(ports ...string) ContainerLaunchOptions {
		o := port
		o.Ports = ports
		return o
	}
	named := func(name string) ContainerLaunchOptions {
		o := web
		o.Name = name
		return o
	}
	nameWith := func(quoted string) string {
		return strings.Replace(dockerNameText, "\"/web\"", "\""+quoted+"\"", 1)
	}
	exit := func(code int) error { return &fixtureExit{code: code} }

	tests := []struct {
		name string
		opts ContainerLaunchOptions
		out  string
		err  error
		want LaunchRefusal
	}{
		// What is recognised (the controls of the rows that follow).
		{"docker name, exit 125", web, dockerNameText, exit(125), LaunchRefusal{Reason: LaunchNameTaken, Name: "web"}},
		{"podman name, exit 125", web, podmanNameText, exit(125), LaunchRefusal{Reason: LaunchNameTaken, Name: "web"}},
		{"docker port, exit 125", port, dockerPortText, exit(125), LaunchRefusal{Reason: LaunchPortTaken, Port: 18080}},
		{"pasta port, exit 126", port, pastaPortText, exit(126), LaunchRefusal{Reason: LaunchPortTaken, Port: 18080}},
		{"the decisive line is the fourth non empty line", web, "a\nb\nc\n" + dockerNameText, exit(125), LaunchRefusal{Reason: LaunchNameTaken, Name: "web"}},
		{"one of several requested ports", withPorts("9090:90", "18080:80"), dockerPortText, exit(125), LaunchRefusal{Reason: LaunchPortTaken, Port: 18080}},

		// The exit code.
		{"the name text with exit 1", web, dockerNameText, exit(1), LaunchRefusal{}},
		{"the port text with exit 1", port, dockerPortText, exit(1), LaunchRefusal{}},
		{"the name text with exit 2", web, dockerNameText, exit(2), LaunchRefusal{}},
		{"the name text with no exit code at all", web, dockerNameText, errors.New("exit status 125"), LaunchRefusal{}},
		{"a process that did not start", web, dockerNameText, errors.New("fork/exec docker: no such file or directory"), LaunchRefusal{}},

		// Anchoring: the engine's line starts the line, within the first four.
		{"the name text after a prefix on its line", web, "container says: " + dockerNameText, exit(125), LaunchRefusal{}},
		{"the pasta text after a prefix on its line", port, "container says: " + pastaPortText, exit(126), LaunchRefusal{}},
		{"the port text after a prefix on its line", port, "ID\nnote: " + dockerPortText, exit(125), LaunchRefusal{}},
		{"the name text on the fifth non empty line", web, "a\nb\nc\nd\n" + dockerNameText, exit(125), LaunchRefusal{}},
		{"the name text after an Error prefix", web, "Error: " + dockerNameText, exit(125), LaunchRefusal{}},

		// The value is the requested one, confirmed by the engine's text.
		{"the quoted name is not the requested one", web, nameWith("/other"), exit(125), LaunchRefusal{}},
		{"the quoted name differs in case", named("Web"), dockerNameText, exit(125), LaunchRefusal{}},
		{"no name was requested", named(""), dockerNameText, exit(125), LaunchRefusal{}},
		{"the requested name is not an engine name", named("web\x1b[31m"), nameWith("/web\x1b[31m"), exit(125), LaunchRefusal{}},
		{"the requested name has a space", named("we b"), nameWith("/we b"), exit(125), LaunchRefusal{}},
		{"the port read was not requested", port, strings.Replace(dockerPortText, "18080", "18081", 1), exit(125), LaunchRefusal{}},
		{"no port was requested", web, dockerPortText, exit(125), LaunchRefusal{}},
		{"only a container port was requested", withPorts("18080"), dockerPortText, exit(125), LaunchRefusal{}},
		{"the port requested is a container port of another mapping", withPorts("9090:18080"), dockerPortText, exit(125), LaunchRefusal{}},
		{"the requested port spec cannot be read", withPorts("18080\x1b:80"), dockerPortText, exit(125), LaunchRefusal{}},
		{"the port read is not a number", port, strings.Replace(dockerPortText, "18080", "abc", 1), exit(125), LaunchRefusal{}},
		{"the port read is above 65535", port, strings.Replace(dockerPortText, "18080", "70000", 1), exit(125), LaunchRefusal{}},
		{"the protocol read is not the one requested", port, strings.Replace(pastaPortText, "TCP", "UDP", 1), exit(126), LaunchRefusal{}},

		// Anything not recorded stays generic.
		{"an image that is not there", web, "Unable to find image 'img:latest' locally\ndocker: Error response from daemon: pull access denied for img\n", exit(125), LaunchRefusal{}},
		{"a runtime error", web, "docker: Error response from daemon: OCI runtime create failed: unable to start container process\n", exit(126), LaunchRefusal{}},
		{"no text at all", web, "", exit(125), LaunchRefusal{}},
		{"a name text that names no container", web, "docker: Error response from daemon: Conflict. The container name is already in use.\n", exit(125), LaunchRefusal{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubStrict(t, reply{argv: buildLaunchArgs(tt.opts), out: tt.out, err: tt.err})

			_, err := LaunchContainer(tt.opts)

			if err == nil {
				t.Fatal("the launch did not fail")
			}
			got := ClassifyLaunch(err)
			if got != tt.want {
				t.Errorf("ClassifyLaunch = %+v, want %+v", got, tt.want)
			}
			_, ok := got.UserMessage()
			if wantOK := tt.want.Reason != LaunchRefusalUnknown; ok != wantOK {
				t.Errorf("UserMessage() ok = %v, want %v", ok, wantOK)
			}
		})
	}
}

// A launch that went through is not a refusal, whatever the engine printed.
func TestAnEngineThatPrintsTheRefusalAndExitsZeroIsNotARefusal(t *testing.T) {
	opts := ContainerLaunchOptions{Name: "web", Image: "img", Detach: true}
	stubStrict(t, reply{argv: buildLaunchArgs(opts), out: dockerNameText})

	id, err := LaunchContainer(opts)

	if err != nil {
		t.Fatalf("a launch the engine accepted returned %v", err)
	}
	if id == "" {
		t.Error("the launch returned no output")
	}
	if got := ClassifyLaunch(err); got != (LaunchRefusal{}) {
		t.Errorf("ClassifyLaunch(nil) = %+v, want the unknown refusal", got)
	}
}

// What is not a refusal of the engine is never one.
func TestClassifyLaunchLeavesWhatIsNotARefusalUnknown(t *testing.T) {
	typed := &UnavailableError{Reason: EngineUnreachable, Engine: engine.Docker}
	tests := []struct {
		name string
		err  error
	}{
		{"nil", nil},
		{"a plain error", errors.New("docker run failed: " + dockerNameText)},
		{"an invalid launch option", ErrInvalidLaunchOption},
		{"an invalid environment", ErrInvalidLaunchEnv},
		{"an unavailable engine", typed},
		{"a wrapped unavailable engine", fmt.Errorf("launch: %w", typed)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ClassifyLaunch(tt.err); got != (LaunchRefusal{}) {
				t.Errorf("ClassifyLaunch = %+v, want the unknown refusal", got)
			}
		})
	}
}

// The sentences are the plan's, written once.
func TestTheRefusalSentencesAreWrittenOnce(t *testing.T) {
	tests := []struct {
		name string
		got  string
		want string
	}{
		{"a name", NameTakenMessage("web"), "Name 'web' is already used by another container"},
		{"a name with dots", NameTakenMessage("a.b_c-1"), "Name 'a.b_c-1' is already used by another container"},
		{"a port", PortTakenMessage(8080), "Port 8080 is already in use on this machine"},
		{"the lowest port", PortTakenMessage(1), "Port 1 is already in use on this machine"},
		{"the highest port", PortTakenMessage(65535), "Port 65535 is already in use on this machine"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("sentence = %q, want %q", tt.got, tt.want)
			}
		})
	}
}

// UserMessage speaks only for a value it could have been given by the classifier;
// a refusal built by hand with a value that is not a name or a port says nothing,
// so no control character or terminal sequence can reach a screen through it.
func TestUserMessageOfARefusalSpeaksOnlyForAValueItCanSay(t *testing.T) {
	tests := []struct {
		name     string
		refusal  LaunchRefusal
		want     string
		wantSays bool
	}{
		{"the unknown refusal", LaunchRefusal{}, "", false},
		{"a name", LaunchRefusal{Reason: LaunchNameTaken, Name: "web"}, "Name 'web' is already used by another container", true},
		{"a port", LaunchRefusal{Reason: LaunchPortTaken, Port: 8080}, "Port 8080 is already in use on this machine", true},
		{"no name", LaunchRefusal{Reason: LaunchNameTaken}, "", false},
		{"no port", LaunchRefusal{Reason: LaunchPortTaken}, "", false},
		{"a name with a terminal sequence", LaunchRefusal{Reason: LaunchNameTaken, Name: "web\x1b[31m"}, "", false},
		{"a name with a control character", LaunchRefusal{Reason: LaunchNameTaken, Name: "we\nb"}, "", false},
		{"a name with a bidirectional mark", LaunchRefusal{Reason: LaunchNameTaken, Name: "we\u202eb"}, "", false},
		{"a reason that is not one", LaunchRefusal{Reason: LaunchRefusalReason(99), Name: "web", Port: 8080}, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, says := tt.refusal.UserMessage()
			if got != tt.want || says != tt.wantSays {
				t.Errorf("UserMessage() = %q, %v, want %q, %v", got, says, tt.want, tt.wantSays)
			}
		})
	}
}

// Canary (criterion 6 of OC-24, kept by OC-26): whatever else the engine wrote on
// the lines around the decisive one, none of it is in the sentence. A path, a URL
// with credentials, a variable and its value, and a container ID are all on the
// engine's lines here.
func TestAClassifiedRefusalShowsNoFragmentOfTheEngineText(t *testing.T) {
	fragments := []string{
		"/home/alice/.ssh/id_rsa", "https://user:hunter2@registry.example.com/v2/", "API_TOKEN=canary",
		"c6fb2d45647efd80cdf694c554e07f5eafee91aaedbeb2b654fba8c4f27cd66f", "hunter2", "canary",
	}
	noise := "\n" + strings.Join(fragments, " ") + "\n"
	tests := []struct {
		name string
		opts ContainerLaunchOptions
		out  string
		code int
		want string
	}{
		{"a name", ContainerLaunchOptions{Name: "web", Image: "img"}, dockerNameText + noise, 125, "Name 'web' is already used by another container"},
		{"a name on podman", ContainerLaunchOptions{Name: "web", Image: "img"}, podmanNameText + noise, 125, "Name 'web' is already used by another container"},
		{"a port", ContainerLaunchOptions{Image: "img", Ports: []string{"18080:80"}}, dockerPortText + noise, 125, "Port 18080 is already in use on this machine"},
		{"a pasta port", ContainerLaunchOptions{Image: "img", Ports: []string{"18080:80"}}, pastaPortText + noise, 126, "Port 18080 is already in use on this machine"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubStrict(t, reply{argv: buildLaunchArgs(tt.opts), out: tt.out, err: &fixtureExit{code: tt.code}})
			_, err := LaunchContainer(tt.opts)

			text, ok := ClassifyLaunch(err).UserMessage()

			if !ok || text != tt.want {
				t.Fatalf("UserMessage() = %q, %v, want %q, true", text, ok, tt.want)
			}
			for _, fragment := range fragments {
				if strings.Contains(text, fragment) {
					t.Errorf("the sentence %q holds %q from the engine's text", text, fragment)
				}
			}
			if strings.Contains(LaunchLogText(err), "canary") || strings.Contains(LaunchLogText(err), "hunter2") {
				t.Errorf("the log text %q holds a fragment of the engine's text", LaunchLogText(err))
			}
		})
	}
}
