//go:build unix

package kind

import (
	"bytes"
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/enginefixture"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// The replay of the fixtures the cluster tool contracts recorded in the test VMs (campaign cluster-tool): what the tool
// really printed, on each of the four recorded configurations, goes through the code of this package instead of a text
// copied by hand. The dated tables of measured_*_test.go stay the reference for the texts measured earlier; these
// tests prove that what a recording holds is read the way those texts are.
//
// What a replay does NOT cover:
//   - the engine half of a list (the `ps` and `inspect` of the nodes) and of a creation (the read of the names): the
//     campaign records no engine exchange, so those are written here, as in list_test.go;
//   - the standard input of the tool, which fakecli does not see: it is compared to the recorded one by a pure test
//     (TestARecordedCreationSendsTheRecordedConfiguration) and by the stub that stands in for the tool where a
//     creation has to write its file (TestRecordedCreationOfOneNode);
//   - the home of the recorded run: the argv carries the placeholder user of the redaction, which a test replaces
//     by its own home (withHome), so a test replays the recorded argv for ITS paths;
//   - anything that moves with the clock or the machine (durations, ports the tool picks, the closing line): the
//     recorder fixed those values.
//
// A replay selects its fixtures by scenario: two scenarios share an argv (`get clusters`), and a replay holds one
// fixture per argv.

// recordedConfig is one configuration the campaign was recorded on: the line of the tool, the engine it ran on and
// the mode of that engine.
type recordedConfig struct {
	toolVersion     string
	provider        enginefixture.Tool
	providerVersion string
	mode            enginefixture.Mode
}

func (c recordedConfig) String() string {
	return "kind " + c.toolVersion + " on " + string(c.provider) + " " + c.providerVersion + " " + string(c.mode)
}

// recordedConfigs are the four configurations of the campaign: N and N-1 of the tool on the engine of its line.
var recordedConfigs = []recordedConfig{
	{"0.33.0", enginefixture.Docker, "29.10.1", enginefixture.Rootful},
	{"0.33.0", enginefixture.Podman, "6.2.1", enginefixture.Rootless},
	{"0.32.0", enginefixture.Docker, "28.5.2", enginefixture.Rootful},
	{"0.32.0", enginefixture.Podman, "5.8.11", enginefixture.Rootless},
}

// recordedScenarios are the scenarios each configuration holds.
var recordedScenarios = []string{
	"tool-version", "list-empty", "list-foreign", "list-one",
	"create-one-node", "create-name-taken", "create-port-taken",
	"delete-one-node", "delete-unknown",
	"create-workers", "list-workers", "delete-workers",
	"create-mirror", "create-gateway", "create-ingress",
}

// recordedSet is the fixtures of one configuration by scenario.
type recordedSet map[string]enginefixture.Fixture

func loadRecorded(t testing.TB) []enginefixture.Fixture {
	t.Helper()
	all, err := enginefixture.All()
	if err != nil {
		t.Fatalf("enginefixture.All: %v", err)
	}
	return all
}

func recordedSetOf(t testing.TB, all []enginefixture.Fixture, c recordedConfig) recordedSet {
	t.Helper()
	set := recordedSet{}
	for _, f := range enginefixture.ForCluster(all, c.toolVersion, c.provider, c.providerVersion, c.mode) {
		if _, twice := set[f.Scenario]; twice {
			t.Fatalf("%s: scenario %q is recorded twice", c, f.Scenario)
		}
		set[f.Scenario] = f
	}
	return set
}

// eachRecorded runs fn once per recorded configuration, with the engine of the configuration in use.
func eachRecorded(t *testing.T, fn func(t *testing.T, shape engine.Shape, c recordedConfig, set recordedSet)) {
	t.Helper()
	all := loadRecorded(t)
	for _, c := range recordedConfigs {
		t.Run(c.String(), func(t *testing.T) {
			shape := useEngine(t, string(c.provider))
			fn(t, shape, c, recordedSetOf(t, all, c))
		})
	}
}

func (s recordedSet) need(t testing.TB, scenario string) enginefixture.Fixture {
	t.Helper()
	f, ok := s[scenario]
	if !ok {
		t.Fatalf("no recorded fixture for scenario %q", scenario)
	}
	return f
}

// withHome is the fixture with the placeholder home of the redaction replaced by home in its argv: the recorded
// command, for the paths of this test. The input is not modified.
func withHome(f enginefixture.Fixture, home string) enginefixture.Fixture {
	argv := slices.Clone(f.Exchange.Argv)
	for i, a := range argv {
		argv[i] = strings.ReplaceAll(a, "/home/"+enginefixture.PlaceholderUser, home)
	}
	f.Exchange.Argv = argv
	return f
}

// argvValue is the word that follows option in the recorded argv.
func argvValue(t testing.TB, f enginefixture.Fixture, option string) string {
	t.Helper()
	i := slices.Index(f.Exchange.Argv, option)
	if i < 0 || i+1 >= len(f.Exchange.Argv) {
		t.Fatalf("%s: no %s in %q", f.Name, option, f.Exchange.Argv)
	}
	return f.Exchange.Argv[i+1]
}

// recordedWorld is a home with the dedicated path of the cluster the recorded run called by f's name.
func recordedWorld(t testing.TB, f enginefixture.Fixture) dedicatedWorld {
	t.Helper()
	return newWorldNamed(t, argvValue(t, f, "--name"))
}

// recordedRequest is the creation the contract made for the fixture: the default profile of the tool under test, plus
// the ports of the scenario.
func recordedRequest(t testing.TB, c recordedConfig, w dedicatedWorld, ports ...cluster.PortMapping) cluster.Request {
	t.Helper()
	profile := cluster.DefaultProfile(capabilities, cluster.Tool{Version: c.toolVersion})
	profile.Ports = ports
	return cluster.Request{Name: w.name, Profile: profile, Kubeconfig: w.path}
}

// the port the contract of a refused creation holds, as it publishes it.
func recordedPort() cluster.PortMapping {
	return cluster.PortMapping{HostPort: 18081, NodePort: 30081, ListenAddress: netip.MustParseAddr("127.0.0.1"), Protocol: "tcp"}
}

// withHomeStdin is the recorded standard input with the placeholder home replaced by home: only a registry
// directory puts the home there.
func withHomeStdin(f enginefixture.Fixture, home string) []byte {
	return bytes.ReplaceAll(f.Exchange.Stdin, []byte("/home/"+enginefixture.PlaceholderUser), []byte(home))
}

// mirrorProfile is the profile of the mirror scenario for a home.
func mirrorProfile(p cluster.Profile, home string) cluster.Profile {
	p = p.WithWorkers(contractWorkers)
	p.Registries = []cluster.Registry{{Host: mirrorHost, ConfigDir: filepath.Join(home, mirrorDirName)}}
	return p
}

// recordedOutcome is what the runner would have returned for the recorded exchange.
func recordedOutcome(f enginefixture.Fixture) outcome {
	return outcome{Stdout: f.Exchange.Stdout, Stderr: f.Exchange.Stderr, ExitCode: f.Exchange.Exit, Started: true}
}

// toolExchanges are the recorded answers of the tool as fakecli exchanges, byte for byte.
func toolExchanges(t testing.TB, fixtures ...enginefixture.Fixture) []fakecli.Exchange {
	t.Helper()
	return fakecli.Fixtures(t, fixtures...).Exchanges()
}

// ── The campaign is whole ────────────────────────────────────────────────────

// Each configuration holds its fifteen scenarios, the four configurations are the whole campaign, and each one is a
// supported pair: a bump of versions.env or a new configuration edits the table above.
func TestTheRecordedCampaignIsWhole(t *testing.T) {
	all := loadRecorded(t)
	var kindFixtures int
	for _, f := range all {
		if f.Meta.Tool == enginefixture.Kind {
			kindFixtures++
		}
	}
	if want := len(recordedConfigs) * len(recordedScenarios); kindFixtures != want {
		t.Errorf("%d fixtures of the cluster tool in the tree, want %d (%d configurations x %d scenarios): the table of recorded_replay_test.go is out of date",
			kindFixtures, want, len(recordedConfigs), len(recordedScenarios))
	}
	for _, c := range recordedConfigs {
		set := recordedSetOf(t, all, c)
		for _, scenario := range recordedScenarios {
			if _, ok := set[scenario]; !ok {
				t.Errorf("%s: no fixture for %q", c, scenario)
			}
		}
		if len(set) != len(recordedScenarios) {
			t.Errorf("%s: %d fixtures, want %d", c, len(set), len(recordedScenarios))
		}
		if !slices.Contains(capabilities.TestedVersions, c.toolVersion) {
			t.Errorf("%s: the version is not one the backend declares tested (%v)", c, capabilities.TestedVersions)
		}
		for _, f := range set {
			if f.Meta.Record != "" && strings.HasPrefix(f.Meta.Record, "pending") {
				t.Errorf("%s is pending", f.Name)
			}
		}
	}
}

// ── What the code sends is what was recorded ─────────────────────────────────

// The creations of the campaign were run with the default profile (and one port, or one worker, with one registry or the ports of Gateway API or Ingress): the argv and the
// configuration on the standard input that the code builds for that request are the recorded ones, up to the home.
// fakecli does not see a standard input; this is where it is compared.
func TestARecordedCreationSendsTheRecordedConfiguration(t *testing.T) {
	eachRecorded(t, func(t *testing.T, _ engine.Shape, c recordedConfig, set recordedSet) {
		for _, scenario := range []string{"create-one-node", "create-name-taken", "create-port-taken", "create-workers", "create-mirror", "create-gateway", "create-ingress"} {
			t.Run(scenario, func(t *testing.T) {
				f := set.need(t, scenario)
				w := recordedWorld(t, f)
				var ports []cluster.PortMapping
				if scenario == "create-port-taken" {
					ports = append(ports, recordedPort())
				}
				req := recordedRequest(t, c, w, ports...)
				if scenario == "create-gateway" {
					req.Profile = req.Profile.WithWorkers(contractWorkers)
					req.Routing = labRouting()
				}
				if scenario == "create-ingress" {
					req.Profile = req.Profile.WithWorkers(contractWorkers)
					req.Routing = ingressLabRouting()
				}
				if scenario == "create-workers" {
					req.Profile = req.Profile.WithWorkers(contractWorkers)
				}

				if scenario == "create-mirror" {
					req.Profile = mirrorProfile(req.Profile, w.home)
				}

				stdin, err := nativeConfig(req)

				if err != nil {
					t.Fatalf("nativeConfig = %v", err)
				}
				if !bytes.Equal(stdin, withHomeStdin(f, w.home)) {
					t.Errorf("the configuration sent differs from the recorded one:\n got: %s\nwant: %s", stdin, f.Exchange.Stdin)
				}
				if got, want := createArgv(req.Name, req.Kubeconfig, waitArg(0)), withHome(f, w.home).Exchange.Argv; !slices.Equal(got, want) {
					t.Errorf("argv = %q, want the recorded %q", got, want)
				}
			})
		}
	})
}

// ── The tool and the lists ───────────────────────────────────────────────────

// `version` answers a version of the line recorded, and the backend reads it.
func TestRecordedToolVersionIsRead(t *testing.T) {
	eachRecorded(t, func(t *testing.T, shape engine.Shape, c recordedConfig, set recordedSet) {
		install(t, shape, toolExchanges(t, set.need(t, "tool-version")))

		tool, err := open(t, shape).Detect(context.Background())

		if err != nil {
			t.Fatalf("Detect() = %v", err)
		}
		if tool.Version != c.toolVersion || !tool.Tested(capabilities) {
			t.Errorf("Detect().Version = %q (tested %v), want %q", tool.Version, tool.Tested(capabilities), c.toolVersion)
		}
	})
}

// The lists the campaign recorded, through List: the names are those the tool printed (the provider lines it
// writes to stderr are no name), the nodes are the engine half, written here.
func TestRecordedListsAreRead(t *testing.T) {
	eachRecorded(t, func(t *testing.T, shape engine.Shape, _ recordedConfig, set recordedSet) {
		const (
			run      = "ddc-fixture-run-a"
			sentinel = "ddc-sentinel-fixture-run"
		)
		sentinelNode := nodeCtr{nodeID(2), sentinel + "-control-plane", "running", sentinel, "control-plane", api("127.0.0.1", "36421")}
		runNode := nodeCtr{nodeID(1), run + "-control-plane", "running", run, "control-plane", api("127.0.0.1", "36331")}
		const workers = "ddc-fixture-run-w" // the cluster of the scenarios with a worker
		workersNodes := []nodeCtr{
			{nodeID(3), workers + "-control-plane", "running", workers, "control-plane", api("127.0.0.1", "36551")},
			{nodeID(4), workers + "-worker", "running", workers, "worker", nil},
		}
		for _, tt := range []struct {
			scenario string
			nodes    []nodeCtr
		}{
			{"list-empty", nil},
			{"list-foreign", []nodeCtr{sentinelNode}},
			{"list-one", []nodeCtr{runNode, sentinelNode}},
			{"list-workers", append([]nodeCtr{sentinelNode}, workersNodes...)},
		} {
			t.Run(tt.scenario, func(t *testing.T) {
				f := set.need(t, tt.scenario)
				install(t, shape, append(engineReads(shape, tt.nodes), toolExchanges(t, f)...))

				got, err := open(t, shape).List(context.Background())

				if err != nil {
					t.Fatalf("List() = %v", err)
				}
				// What the tool printed, one name per line, is what is listed (sorted: List sorts).
				want := slices.Sorted(slices.Values(strings.Fields(string(f.Exchange.Stdout))))
				var names []string
				for _, cl := range got {
					names = append(names, cl.Name)
				}
				if !slices.Equal(names, want) {
					t.Fatalf("List() = %v, want the names of the recorded stdout %v", names, want)
				}
				for _, cl := range got {
					var want, got []string
					for _, n := range tt.nodes {
						if n.cluster == cl.Name {
							want = append(want, n.role)
						}
					}
					for _, n := range cl.Nodes {
						if n.Running {
							got = append(got, string(n.Role))
						}
					}
					slices.Sort(want)
					slices.Sort(got)
					if !slices.Equal(got, want) {
						t.Errorf("%s: nodes = %+v, want the running %v the engine half gave it", cl.Name, cl.Nodes, want)
					}
				}
			})
		}
	})
}

// ── The creations ────────────────────────────────────────────────────────────

// The two refusals of the tool, through the whole of Create: the name is free when read (the recorded empty list),
// the tool is started with the recorded command, and the class is the one of the recorded text. The refusal of a
// name taken is the tool's own (Create answers a listed name before it starts the tool), as in the contract.
func TestRecordedCreationRefusalsAreClassified(t *testing.T) {
	eachRecorded(t, func(t *testing.T, shape engine.Shape, c recordedConfig, set recordedSet) {
		for _, tt := range []struct {
			scenario string
			ports    []cluster.PortMapping
			class    cluster.Class
			message  string
		}{
			{"create-name-taken", nil, cluster.ClassNameTaken, ""},
			{"create-port-taken", []cluster.PortMapping{recordedPort()}, cluster.ClassPortTaken, cluster.MsgPortTaken},
		} {
			t.Run(tt.scenario, func(t *testing.T) {
				f := set.need(t, tt.scenario)
				w := recordedWorld(t, f)
				req := recordedRequest(t, c, w, tt.ports...)
				fake := install(t, shape, append(engineReads(shape, nil), toolExchanges(t, set.need(t, "list-empty"), withHome(f, w.home))...))

				err := open(t, shape).Create(context.Background(), req, nil)

				classified := wantClass(t, err, tt.class, cluster.OpCreate)
				message := tt.message
				if tt.class == cluster.ClassNameTaken {
					message = cluster.NameTakenMessage(w.name)
				}
				if classified.Name != w.name || classified.UserMessage() != message {
					t.Errorf("error = (name %q, user %q), want (%q, %q)", classified.Name, classified.UserMessage(), w.name, message)
				}
				// Both recordings show the tool deleting what it had begun: no node may remain, and no retry.
				if classified.NodesMayRemain {
					t.Error("NodesMayRemain is set: the recorded text says the tool deleted its nodes")
				}
				if n := len(invocationsOf(fake, toolBinary)); n != 2 {
					t.Errorf("%d tool call(s), want `get clusters` and one creation", n)
				}
				if log := classified.LogText(); len(log) > 800 || strings.Contains(log, `"ID":""`) {
					t.Errorf("LogText is %d bytes: it holds the long line of the engine information", len(log))
				}
				wantNoFile(t, w)
				assertNeutral(t, err)
			})
		}
	})
}

// The classification alone, on the recorded outcome, with the value asked for confirming it: the same texts do not
// classify when the request asks for another name or another port, so the class is not read from the words only.
func TestRecordedCreationTextsAreClassifiedOnTheValueAskedFor(t *testing.T) {
	eachRecorded(t, func(t *testing.T, _ engine.Shape, c recordedConfig, set recordedSet) {
		image := capabilities.DefaultImage
		ok := set.need(t, "create-one-node")
		taken := set.need(t, "create-name-taken")
		held := set.need(t, "create-port-taken")
		reqFor := func(f enginefixture.Fixture, ports ...cluster.PortMapping) cluster.Request {
			w := recordedWorld(t, f)
			return recordedRequest(t, c, w, ports...)
		}

		if v, failed := classifyCreate(reqFor(ok), image, recordedOutcome(ok)); failed {
			t.Errorf("create-one-node: classifyCreate = %+v, want a creation that worked", v)
		}
		v, failed := classifyCreate(reqFor(taken), image, recordedOutcome(taken))
		if !failed || v.Class != cluster.ClassNameTaken || v.NodesMayRemain {
			t.Errorf("create-name-taken: classifyCreate = %+v, %v, want a name taken and no node left", v, failed)
		}
		v, failed = classifyCreate(reqFor(held, recordedPort()), image, recordedOutcome(held))
		if !failed || v.Class != cluster.ClassPortTaken || v.NodesMayRemain {
			t.Errorf("create-port-taken: classifyCreate = %+v, %v, want a port taken and no node left", v, failed)
		}

		other := reqFor(taken)
		other.Name = mustNewName(t, "other")
		if v, _ := classifyCreate(other, image, recordedOutcome(taken)); v.Class == cluster.ClassNameTaken {
			t.Error("a name that is not the one asked for was read as taken")
		}
		otherPort := recordedPort()
		otherPort.HostPort = 18082
		if v, _ := classifyCreate(reqFor(held, otherPort), image, recordedOutcome(held)); v.Class == cluster.ClassPortTaken {
			t.Error("a port that is not the one asked for was read as taken")
		}
		if v, _ := classifyCreate(reqFor(held), image, recordedOutcome(held)); v.Class == cluster.ClassPortTaken {
			t.Error("a port nobody asked to publish was read as taken")
		}
	})
}

// The creation that worked, through Create: the tool is the recorded exchange (its standard input compared with the
// recorded one, its file written as the tool writes it, which fakecli cannot do), the engine half is written here.
func TestRecordedCreationOfOneNode(t *testing.T) {
	eachRecorded(t, func(t *testing.T, shape engine.Shape, c recordedConfig, set recordedSet) {
		f := set.need(t, "create-one-node")
		list := set.need(t, "list-empty")
		w := recordedWorld(t, f)
		req := recordedRequest(t, c, w)
		create := withHome(f, w.home)
		engineOnly(t, shape)
		var creations int
		useRunner(t, &stubRunner{fn: func(_ context.Context, _ []string, inv invocation) (outcome, error) {
			switch {
			case slices.Equal(inv.Args, list.Exchange.Argv):
				return recordedOutcome(list), nil
			case slices.Equal(inv.Args, create.Exchange.Argv):
				creations++
				if !bytes.Equal(inv.Stdin, f.Exchange.Stdin) {
					t.Errorf("the configuration on stdin differs from the recorded one:\n got: %s\nwant: %s", inv.Stdin, f.Exchange.Stdin)
				}
				if err := os.WriteFile(w.path, []byte(strings.Repeat("c", 4096)), 0o600); err != nil {
					return outcome{}, err
				}
				return recordedOutcome(f), nil
			}
			t.Errorf("the tool was run with %q, which the campaign did not record", inv.Args)
			return outcome{ExitCode: 1}, nil
		}})

		err := open(t, shape).Create(context.Background(), req, nil)

		if err != nil {
			t.Fatalf("Create() = %v, want the recorded creation to be a success", err)
		}
		if creations != 1 {
			t.Errorf("%d creation(s), want one", creations)
		}
		if got := modeOf(t, w.path); got != 0o600 {
			t.Errorf("the dedicated file has mode %o, want 600", got)
		}
		// The steps of the recording are the ones the code reads.
		steps := stepsIn(f.Exchange.Stderr)
		for _, want := range []cluster.Step{cluster.StepStartingControlPlane, cluster.StepWaiting} {
			if !slices.Contains(steps, want) {
				t.Errorf("stepsIn(recorded stderr) = %v, want %v among them", steps, want)
			}
		}
	})
}

// The creation with a registry directory, through Create: the directory exists (Create refuses a missing one), the
// argv and the standard input are the recorded ones up to the home, and both nodes mount the directory read-only.
func TestRecordedCreationWithARegistryDirectory(t *testing.T) {
	eachRecorded(t, func(t *testing.T, shape engine.Shape, c recordedConfig, set recordedSet) {
		f := set.need(t, "create-mirror")
		list := set.need(t, "list-empty")
		w := recordedWorld(t, f)
		req := recordedRequest(t, c, w)
		req.Profile = mirrorProfile(req.Profile, w.home)
		mkdirMode(t, filepath.Join(w.home, mirrorDirName), 0o700)
		create := withHome(f, w.home)
		stdin := withHomeStdin(f, w.home)
		if got := strings.Count(string(stdin), mirrorNodePath); got != 1+contractWorkers {
			t.Errorf("the recorded configuration mounts %s %d time(s), want one per node", mirrorNodePath, got)
		}
		engineOnly(t, shape)
		var creations int
		useRunner(t, &stubRunner{fn: func(_ context.Context, _ []string, inv invocation) (outcome, error) {
			switch {
			case slices.Equal(inv.Args, list.Exchange.Argv):
				return recordedOutcome(list), nil
			case slices.Equal(inv.Args, create.Exchange.Argv):
				creations++
				if !bytes.Equal(inv.Stdin, stdin) {
					t.Errorf("the configuration on stdin differs from the recorded one:\n got: %s\nwant: %s", inv.Stdin, stdin)
				}
				if err := os.WriteFile(w.path, []byte(strings.Repeat("c", 4096)), 0o600); err != nil {
					return outcome{}, err
				}
				return recordedOutcome(f), nil
			}
			t.Errorf("the tool was run with %q, which the campaign did not record", inv.Args)
			return outcome{ExitCode: 1}, nil
		}})

		if err := open(t, shape).Create(context.Background(), req, nil); err != nil {
			t.Fatalf("Create() = %v, want the recorded creation to be a success", err)
		}
		if creations != 1 {
			t.Errorf("%d creation(s), want one", creations)
		}
	})
}

// ── The deletions ────────────────────────────────────────────────────────────

// The deletions of the campaign, through Delete: the tool is the recorded exchange for the recorded command, the
// file the creation left goes after the exit 0, an absent file is a success, nothing else is run.
func TestRecordedDeletions(t *testing.T) {
	eachRecorded(t, func(t *testing.T, shape engine.Shape, _ recordedConfig, set recordedSet) {
		for _, tt := range []struct{ scenario, file string }{
			{"delete-one-node", strings.Repeat("c", 4096)}, // what the creation left
			{"delete-unknown", ""},                         // a cluster the tool does not know has no file either
			{"delete-workers", strings.Repeat("c", 4096)},
		} {
			t.Run(tt.scenario, func(t *testing.T) {
				f := set.need(t, tt.scenario)
				w := recordedWorld(t, f)
				if tt.file != "" {
					mkdirMode(t, w.dir, 0o700)
					writeMode(t, w.path, tt.file, 0o600)
				}
				recorded := withHome(f, w.home)
				fake := install(t, shape, toolExchanges(t, recorded))

				err := open(t, shape).Delete(context.Background(), w.name, w.path)

				if err != nil {
					t.Fatalf("Delete() = %v, want the recorded deletion to be a success", err)
				}
				calls := invocationsOf(fake, toolBinary)
				if len(calls) != 1 || !slices.Equal(calls[0].Args, recorded.Exchange.Argv) {
					t.Errorf("tool calls = %v, want exactly the recorded %q", calls, recorded.Exchange.Argv)
				}
				if got := toolsRun(fake); len(got) != 1 {
					t.Errorf("tools run = %v, want the cluster tool alone", got)
				}
				if _, err := os.Lstat(w.path); !os.IsNotExist(err) {
					t.Errorf("%s is still there after the deletion: %v", filepath.Base(w.path), err)
				}
				assertNeutral(t, err)
			})
		}
	})
}
