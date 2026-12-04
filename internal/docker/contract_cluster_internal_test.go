package docker

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/enginefixture"
	"github.com/anthnel/devdesk/internal/testutil/enginecontract"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// The two contracts the cluster controls need, containers/ps-node-label and
// system/info-cluster-host, with no engine: the argv rule that lets the node label through and
// nothing else, the helpers the contracts call, and what they record, on a fakecli engine of
// each kind. The names of these tests do not start with "TestContract" (guard G5, R3).

// ---- The rule: the node label is the one label besides the run's. ----

func TestTheNodeLabelIsTheOneExtraLabelTheRuleAllows(t *testing.T) {
	const extra = "--label " + contractNodeLabel + " "
	runRuleCases(t, []ruleCase{
		{"the argv of c.nodeContainer", ruleBase + "--name " + ruleName + " " + extra + "img sleep 600", ""},
		{"the node label first", "run -d --pull=never --label " + contractNodeLabel + " --label " + ruleLabel + " img sleep 1", ""},
		{"--label=", ruleBase + "--label=" + contractNodeLabel + " img sleep 1", ""},
		{"-l", ruleBase + "-l " + contractNodeLabel + " img sleep 1", ""},
		{"the node label of a create", "create --pull=never --label " + ruleLabel + " " + extra + "img", ""},
		{"the node label alone is no label of the run", "run -d --pull=never " + extra + "img sleep 1", "without the label"},
		{"another key", ruleBase + "--label other=x img sleep 1", "no other label"},
		{"the node key with another value", ruleBase + "--label " + contractNodeLabelKey + "=other img sleep 1", "no other label"},
		{"the node key with no value", ruleBase + "--label " + contractNodeLabelKey + " img sleep 1", "no other label"},
		{"a longer value", ruleBase + "--label " + contractNodeLabel + "0 img sleep 1", "no other label"},
		{"the label of another run", ruleBase + "--label " + labelOf(foreignRunID) + " img sleep 1", "label of another run"},
		{"the label of the run twice", ruleBase + "--label " + ruleLabel + " img sleep 1", ""},
		{"a node label does not hide a refused option", ruleBase + extra + "--privileged img sleep 1", "--privileged"},
	})
}

// The key is the contract's own, not the run's (the cleanup filters on the run's), and it is a key
// DevDesk may put in a template: the contract proves the template of any valid key, not one key.
func TestTheNodeLabelKeyIsValidAndIsNotTheKeyOfTheRun(t *testing.T) {
	if !engine.ValidLabelKey(contractNodeLabelKey) {
		t.Errorf("engine.ValidLabelKey(%q) = false: ListContainersWith would refuse it", contractNodeLabelKey)
	}
	if contractNodeLabelKey == enginecontract.LabelKey || strings.HasPrefix(contractNodeLabelKey, enginecontract.LabelKey+".") {
		t.Errorf("the node label key %q reads as the key of the run, %q", contractNodeLabelKey, enginecontract.LabelKey)
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		template, ok := shape.Templates.PSWithNodeLabel(contractNodeLabelKey)
		if !ok || !strings.Contains(template, `"`+contractNodeLabelKey+`"`) {
			t.Errorf("PSWithNodeLabel(%q) = %q, %v on %s, want a template that reads the label", contractNodeLabelKey, template, ok, shape.Name)
		}
	})
}

// ---- nodeContainer. ----

func nodeArgv(role string) []string {
	return []string{"run", "-d", "--pull=never", "--label", labelOf(labRunID), "--name", ctrNameOf(role),
		"--label", contractNodeLabel, contractImage, "sleep", "600"}
}

func TestNodeContainerStartsAContainerWithTheNodeLabelThroughItsOwnRule(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		c, ct, fake := startOnFake(t, shape, replyTo(fakecli.Reply{Stdout: idA + "\n"}, nodeArgv("n1")...))
		var id string

		mustReachTheEnd(t, ct, func() { id = c.nodeContainer("n1") })

		if id != idA || c.ours[idA] != "n1" || c.ours[ctrNameOf("n1")] != "n1" {
			t.Errorf("nodeContainer = %q, ours = %v, want the id the engine printed, registered by id and by name", id, c.ours)
		}
		if got := invokedArgs(fake); !sameArgvs(got, [][]string{nodeArgv("n1")}) {
			t.Errorf("engine calls = %q, want %q", got, nodeArgv("n1"))
		}
		if len(ct.errs) != 0 {
			t.Errorf("reports = %q: the rule refused what the helper sends", ct.errs)
		}
	})
}

// ---- What a list must say. ----

func rowOf(id, nodeLabel, project string) Container {
	return Container{ID: id[:12], NodeLabel: nodeLabel, Project: project}
}

func TestNodeLabelProblems(t *testing.T) {
	node, plain, sentinel := rowOf(idA, contractNodeLabelValue, ""), rowOf(idB, "", ""), rowOf(sentinelID, "", "")
	tests := []struct {
		name string
		list ContainerList
		want []string // substrings, one per problem, in order; nil for none
	}{
		{"the node, the plain container and the sentinel", ContainerList{Containers: []Container{node, plain, sentinel}, LabelsRead: true}, nil},
		{"the order of the rows does not matter", ContainerList{Containers: []Container{sentinel, plain, node}, LabelsRead: true}, nil},
		{"the labels were not read", ContainerList{Containers: []Container{node, plain, sentinel}}, []string{"LabelsRead = false"}},
		{"the node reads no value", ContainerList{Containers: []Container{rowOf(idA, "", ""), plain}, LabelsRead: true}, []string{"reads NodeLabel"}},
		{"the node reads another value", ContainerList{Containers: []Container{rowOf(idA, "other", ""), plain}, LabelsRead: true}, []string{"reads NodeLabel"}},
		{"the plain container reads a value", ContainerList{Containers: []Container{node, rowOf(idB, "<no value>", "")}, LabelsRead: true}, []string{"carries no node label"}},
		{"the sentinel reads a value", ContainerList{Containers: []Container{node, plain, rowOf(sentinelID, contractNodeLabelValue, "")}, LabelsRead: true}, []string{"carries no node label"}},
		{"the ninth field slid into the eighth", ContainerList{Containers: []Container{rowOf(idA, contractNodeLabelValue, contractNodeLabelValue), plain}, LabelsRead: true}, []string{"reads Project"}},
		{"the node is not listed", ContainerList{Containers: []Container{plain}, LabelsRead: true}, []string{"none is the node container"}},
		{"the plain container is not listed", ContainerList{Containers: []Container{node}, LabelsRead: true}, []string{"none is the plain container"}},
		{"an empty list", ContainerList{LabelsRead: true}, []string{"none is the node container", "none is the plain container"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := nodeLabelProblems(tt.list, idA, idB)
			if len(got) != len(tt.want) {
				t.Fatalf("nodeLabelProblems = %q, want %d problem(s) naming %q", got, len(tt.want), tt.want)
			}
			for i, want := range tt.want {
				if !strings.Contains(got[i], want) {
					t.Errorf("problem %d = %q, want it to name %q", i, got[i], want)
				}
			}
		})
	}
}

// ---- The host facts. ----

func engineOf(tool enginefixture.Tool, mode enginefixture.Mode) enginecontract.Engine {
	return enginecontract.Engine{Tool: tool, Version: "6.2.1", Mode: mode}
}

func TestHostFactsProblems(t *testing.T) {
	podmanRootless := ClusterHost{CPUs: 2, MemTotal: 3027984384, Rootless: RootlessYes, Cgroup: 2, Controllers: []string{"cpuset", "cpu", "io", "memory", "pids"}}
	podmanRootful := ClusterHost{CPUs: 2, MemTotal: 3027984384, Rootless: RootlessNo, Cgroup: 2, Controllers: []string{"cpuset", "cpu", "io", "memory", "hugetlb", "pids", "rdma", "misc"}}
	dockerHost := ClusterHost{CPUs: 2, MemTotal: 3027984384}
	tests := []struct {
		name   string
		engine enginecontract.Engine
		host   ClusterHost
		want   []string
	}{
		{"podman rootless", engineOf(enginefixture.Podman, enginefixture.Rootless), podmanRootless, nil},
		{"podman rootful", engineOf(enginefixture.Podman, enginefixture.Rootful), podmanRootful, nil},
		{"docker reads two fields", engineOf(enginefixture.Docker, enginefixture.Rootful), dockerHost, nil},
		{"podman rootless reads rootful", engineOf(enginefixture.Podman, enginefixture.Rootless), podmanRootful, []string{"Rootless = "}},
		{"podman rootful reads rootless", engineOf(enginefixture.Podman, enginefixture.Rootful), podmanRootless, []string{"Rootless = "}},
		{"podman rootless state unknown", engineOf(enginefixture.Podman, enginefixture.Rootless), ClusterHost{CPUs: 2, MemTotal: 1, Cgroup: 2, Controllers: []string{"cpu"}}, []string{"Rootless = "}},
		{"podman cgroup unknown", engineOf(enginefixture.Podman, enginefixture.Rootless), ClusterHost{CPUs: 2, MemTotal: 1, Rootless: RootlessYes, Controllers: []string{"cpu"}}, []string{"Cgroup = 0"}},
		{"podman controllers unread", engineOf(enginefixture.Podman, enginefixture.Rootless), ClusterHost{CPUs: 2, MemTotal: 1, Rootless: RootlessYes, Cgroup: 2}, []string{"Controllers = nil"}},
		{"podman controllers read and empty", engineOf(enginefixture.Podman, enginefixture.Rootless), ClusterHost{CPUs: 2, MemTotal: 1, Rootless: RootlessYes, Cgroup: 2, Controllers: []string{}}, nil},
		{"no figure", engineOf(enginefixture.Docker, enginefixture.Rootful), ClusterHost{}, []string{"CPUs = 0", "MemTotal = 0"}},
		{"docker with a podman fact", engineOf(enginefixture.Docker, enginefixture.Rootful), ClusterHost{CPUs: 1, MemTotal: 1, Cgroup: 2}, []string{"docker reads two fields"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := hostFactsProblems(tt.engine, tt.host)
			if len(got) != len(tt.want) {
				t.Fatalf("hostFactsProblems = %q, want %d problem(s) naming %q", got, len(tt.want), tt.want)
			}
			for i, want := range tt.want {
				if !strings.Contains(got[i], want) {
					t.Errorf("problem %d = %q, want it to name %q", i, got[i], want)
				}
			}
		})
	}
}

// ---- The comparer of system/info-cluster-host. ----

func TestSameUpToHostFigures(t *testing.T) {
	const (
		rootless = "2\t3027984384\ttrue\tv2\t[cpuset cpu io memory pids]\n"
		rootful  = "2\t3027984384\tfalse\tv2\t[cpuset cpu io memory hugetlb pids rdma misc]\n"
	)
	out := func(stdout string) enginefixture.Exchange { return enginefixture.Exchange{Stdout: []byte(stdout)} }
	tests := []struct {
		name          string
		recorded, got enginefixture.Exchange
		wantErr       string // "" when the exchanges must be judged equal
	}{
		{"the same answer", out(rootless), out(rootless), ""},
		{"another machine", out(rootless), out("8\t16777216000\ttrue\tv2\t[cpuset cpu io memory pids]\n"), ""},
		{"docker, two fields", out("2\t3027984384\n"), out("4\t8000000000\n"), ""},
		{"rootless against rootful", out(rootless), out(rootful), "beyond the CPU count"},
		{"another cgroup version", out(rootless), out("2\t3027984384\ttrue\tv1\t[cpuset cpu io memory pids]\n"), "beyond the CPU count"},
		{"a controller less", out(rootless), out("2\t3027984384\ttrue\tv2\t[cpuset io memory pids]\n"), "beyond the CPU count"},
		{"a field less", out(rootless), out("2\t3027984384\ttrue\tv2\n"), "beyond the CPU count"},
		{"no line end", out(rootless), out(strings.TrimSuffix(rootless, "\n")), "beyond the CPU count"},
		{"the count is not a number", out(rootless), out("two\t3027984384\ttrue\tv2\t[cpuset cpu io memory pids]\n"), "CPU count is not a positive integer"},
		{"the memory is zero", out(rootless), out("2\t0\ttrue\tv2\t[cpuset cpu io memory pids]\n"), "memory is not a positive integer"},
		{"a negative memory", out(rootless), out("2\t-1\ttrue\tv2\t[cpuset cpu io memory pids]\n"), "memory is not a positive integer"},
		{"one field", out(rootless), out("2\n"), "1 field(s)"},
		{"nothing", out(rootless), out(""), "1 field(s)"},
		{"a recorded answer that is no host line", out("garbage\n"), out(rootless), "the recorded stdout"},
		{"stderr", out(rootless), enginefixture.Exchange{Stdout: []byte(rootless), Stderr: []byte("warning\n")}, "stderr is 8 bytes, recorded 0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := sameUpToHostFigures()(tt.recorded, tt.got)
			switch {
			case tt.wantErr == "" && err != nil:
				t.Errorf("comparer = %v, want the exchanges equal", err)
			case tt.wantErr != "" && err == nil:
				t.Errorf("comparer = nil, want a difference naming %q", tt.wantErr)
			case tt.wantErr != "" && !strings.Contains(err.Error(), tt.wantErr):
				t.Errorf("comparer = %q, want it to name %q", err, tt.wantErr)
			}
		})
	}
}

// ---- What the contracts record, on a fake engine of each kind. ----

// stdoutReply is a fake engine answer with an output and nothing else.
func stdoutReply(shape engine.Shape, out string, argv ...string) fakecli.Exchange {
	return fakecli.Exchange{Tool: shape.Binary, Args: argv, Reply: fakecli.Reply{Stdout: out}}
}

func psRow(id, name, nodeLabel string) string {
	return strings.Join([]string{id[:12], name, "img", "running", "Up 5 seconds", "2026-11-27 12:00:00 +0000 UTC", "", `""`, nodeLabel}, "\t") + "\n"
}

// psScene is the three containers a ps-node-label run lists: the node, the plain container and the
// sentinel, each with the value of the label the engine prints (the quoted value, or `""`).
func psScene() string {
	return psRow(idA, ctrNameOf("n1"), `"`+contractNodeLabelValue+`"`) +
		psRow(idB, ctrNameOf("p1"), `""`) +
		psRow(sentinelID, "ddc-sentinel-"+labRunID, `""`)
}

func psNodeScenario(shape engine.Shape, template, rows string) fakecli.Scenario {
	return fakecli.Scenario{
		stdoutReply(shape, imageAnswer(shape, idImg), imageInspectArgv()...),
		stdoutReply(shape, idA+"\n"+idB+"\n"+sentinelID+"\n", "ps", "-a", "-q", "--no-trunc"),
		stdoutReply(shape, rows, "ps", "--all", "--format", template),
	}
}

func TestPsWithNodeLabelRecordsOneFixtureWithTheNinthField(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		t.Setenv(enginecontract.ImageEnv, contractImage)
		template, ok := shape.Templates.PSWithNodeLabel(contractNodeLabelKey)
		if !ok {
			t.Fatalf("no template with the node label on %s", shape.Name)
		}
		c, ct, out := recordingContract(t, shape, psNodeScenario(shape, template, psScene()))
		c.ours[idA], c.ours[ctrNameOf("n1")] = "n1", "n1"
		c.ours[idB], c.ours[ctrNameOf("p1")] = "p1", "p1"
		var list ContainerList

		mustReachTheEnd(t, ct, func() { list = c.psWithNodeLabel("containers", "ps-node-label", "ps reads the node label") })
		ct.runCleanups()

		if problems := nodeLabelProblems(list, idA, idB); len(problems) != 0 {
			t.Errorf("nodeLabelProblems = %q on a list the contract would accept", problems)
		}
		f, data := fixtureFile(t, out, "containers", "ps-node-label", shape)
		if want := []string{"ps", "--all", "--format", template}; !slices.Equal(f.Exchange.Argv, want) {
			t.Errorf("recorded argv = %q, want %q", f.Exchange.Argv, want)
		}
		stdout := string(f.Exchange.Stdout)
		rows := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
		if len(rows) != 3 {
			t.Fatalf("recorded stdout holds %d rows, want the node, the plain container and the sentinel:\n%s", len(rows), stdout)
		}
		if got := strings.Count(stdout, `"`+contractNodeLabelValue+`"`); got != 1 {
			t.Errorf("the value of the label is in the recorded stdout %d times, want once (on the node)", got)
		}
		for _, row := range rows {
			if n := len(strings.Split(row, "\t")); n != 9 {
				t.Errorf("recorded row %q has %d fields, want the nine of the template", row, n)
			}
		}
		if !strings.Contains(stdout, enginefixture.PlaceholderID("n1")[:12]) || strings.Contains(string(data), idA[:12]) {
			t.Errorf("the id of the node is not redacted to its role:\n%s", stdout)
		}
		if strings.Contains(stdout, "2026-11-27") {
			t.Errorf("the timestamp of the recording is in the fixture:\n%s", stdout)
		}
		if leaks := enginefixture.CheckLeaksAs("recorded", data, nil, enginefixture.MachineIdentities()); len(leaks) != 0 {
			t.Errorf("the recorded fixture leaks: %v", leaks)
		}
	})
}

// An engine that refuses the ninth field is asked a second `ps` by ListContainersWith (it
// does that for a view, so that the list does not empty): the contract has two exchanges in its
// window and ends, saying so, instead of recording a list that has no labels.
func TestPsWithNodeLabelEndsWhenTheEngineRefusesTheField(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		t.Setenv(enginecontract.ImageEnv, contractImage)
		template, _ := shape.Templates.PSWithNodeLabel(contractNodeLabelKey)
		scenario := fakecli.Scenario{
			stdoutReply(shape, imageAnswer(shape, idImg), imageInspectArgv()...),
			stdoutReply(shape, idA+"\n"+idB+"\n"+sentinelID+"\n", "ps", "-a", "-q", "--no-trunc"),
			{Tool: shape.Binary, Args: []string{"ps", "--all", "--format", template}, Reply: fakecli.Reply{Exit: 125, Stderr: "Error: template parsing error\n"}},
			stdoutReply(shape, "", "ps", "--all", "--format", shape.Templates.PSBase()),
		}
		c, ct, _ := recordingContract(t, shape, scenario)
		c.ours[idA], c.ours[idB] = "n1", "p1"

		ended := ct.run(func() { c.psWithNodeLabel("containers", "ps-node-label", "ps reads the node label") })

		if !ended || len(ct.fatals) != 1 || !strings.Contains(ct.fatals[0], "2 engine exchanges") {
			t.Errorf("ended = %v, fatals = %q, want the contract to end on 2 engine exchanges", ended, ct.fatals)
		}
	})
}

func hostLine(shape engine.Shape) string {
	if shape.Name == engine.Podman {
		return "2\t3027984384\ttrue\tv2\t[cpuset cpu io memory pids]\n"
	}
	return "2\t3027984384\n"
}

func TestInfoClusterHostRecordsOneFixtureAndReadsTheFacts(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		c, ct, out := recordingContract(t, shape, fakecli.Scenario{
			stdoutReply(shape, hostLine(shape), "info", "--format", shape.Templates.ClusterHost),
		})
		var host ClusterHost

		mustReachTheEnd(t, ct, func() { host = c.infoClusterHost("system", "info-cluster-host", "info reads the host facts") })
		ct.runCleanups()

		if problems := hostFactsProblems(c.s.Engine, host); len(problems) != 0 {
			t.Errorf("hostFactsProblems = %q on an answer the contract would accept (%+v)", problems, host)
		}
		f, data := fixtureFile(t, out, "system", "info-cluster-host", shape)
		if want := []string{"info", "--format", shape.Templates.ClusterHost}; !slices.Equal(f.Exchange.Argv, want) {
			t.Errorf("recorded argv = %q, want %q", f.Exchange.Argv, want)
		}
		if string(f.Exchange.Stdout) != hostLine(shape) {
			t.Errorf("recorded stdout = %q, want the answer of the engine as it is: nothing in it is redacted", f.Exchange.Stdout)
		}
		if f.Meta.Redacted != "none" {
			t.Errorf("redacted = %q, want none", f.Meta.Redacted)
		}
		if leaks := enginefixture.CheckLeaksAs("recorded", data, nil, enginefixture.MachineIdentities()); len(leaks) != 0 {
			t.Errorf("the recorded fixture leaks: %v", leaks)
		}
		// What is recorded is judged equal to the same answer from a bigger machine, and to nothing else.
		recorded := enginefixture.Exchange{Argv: f.Exchange.Argv, Stdout: f.Exchange.Stdout}
		bigger := enginefixture.Exchange{Argv: f.Exchange.Argv, Stdout: []byte(strings.Replace(hostLine(shape), "2\t3027984384", "16\t68719476736", 1))}
		if err := sameUpToHostFigures()(recorded, bigger); err != nil {
			t.Errorf("a machine with other figures: %v", err)
		}
	})
}

// A failing `info` is the one exchange of the window and ends the contract with the engine's error,
// not a host of zeros.
func TestInfoClusterHostEndsWhenTheEngineFails(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		c, ct, _ := recordingContract(t, shape, fakecli.Scenario{
			{Tool: shape.Binary, Args: []string{"info", "--format", shape.Templates.ClusterHost}, Reply: fakecli.Reply{Exit: 125, Stderr: "Error: boom\n"}},
		})

		ended := ct.run(func() { c.infoClusterHost("system", "info-cluster-host", "info reads the host facts") })

		if !ended || len(ct.fatals) != 1 || !strings.Contains(ct.fatals[0], "ReadClusterHost") {
			t.Errorf("ended = %v, fatals = %q, want the contract to end on the error of ReadClusterHost", ended, ct.fatals)
		}
	})
}

// ---- system/info-os-type (OC-87h, DEVDESK-987): Docker's operating system, ONE `info` of its own. ----

func osTypeScenario(shape engine.Shape, out string) fakecli.Scenario {
	return fakecli.Scenario{stdoutReply(shape, out, "info", "--format", dockerOSTypeTemplate)}
}

func TestInfoEngineOSRecordsOneFixtureAndReadsTheSystem(t *testing.T) {
	shape := engine.ShapeFor(engine.Docker)
	c, ct, out := recordingContract(t, shape, osTypeScenario(shape, "linux\n"))
	var got EngineOS

	mustReachTheEnd(t, ct, func() {
		got = c.infoEngineOS("system", "info-os-type", "info reads the operating system of the containers")
	})
	ct.runCleanups()

	if got != EngineOSLinux {
		t.Errorf("infoEngineOS = %v, want Linux", got)
	}
	f, data := fixtureFile(t, out, "system", "info-os-type", shape)
	if want := []string{"info", "--format", dockerOSTypeTemplate}; !slices.Equal(f.Exchange.Argv, want) {
		t.Errorf("recorded argv = %q, want %q", f.Exchange.Argv, want)
	}
	if string(f.Exchange.Stdout) != "linux\n" {
		t.Errorf("recorded stdout = %q, want the answer of the engine as it is", f.Exchange.Stdout)
	}
	if f.Meta.Redacted != "none" {
		t.Errorf("redacted = %q, want none", f.Meta.Redacted)
	}
	if leaks := enginefixture.CheckLeaksAs("recorded", data, nil, enginefixture.MachineIdentities()); len(leaks) != 0 {
		t.Errorf("the recorded fixture leaks: %v", leaks)
	}
}

// What a lab VM answers other than Linux is a failure of the contract, never a silent pass: the VMs run
// Linux containers, and a recording of anything else would be taken for the measure of the mode.
func TestInfoEngineOSEndsWhenTheAnswerIsNotLinux(t *testing.T) {
	shape := engine.ShapeFor(engine.Docker)
	c, ct, _ := recordingContract(t, shape, osTypeScenario(shape, "windows\n"))

	ended := ct.run(func() { c.infoEngineOS("system", "info-os-type", "info reads the operating system of the containers") })

	if !ended || len(ct.fatals) != 1 || !strings.Contains(ct.fatals[0], "Linux") {
		t.Errorf("ended = %v, fatals = %q, want the contract to end saying the lab answers Linux", ended, ct.fatals)
	}
}

func TestInfoEngineOSEndsWhenTheEngineFails(t *testing.T) {
	shape := engine.ShapeFor(engine.Docker)
	c, ct, _ := recordingContract(t, shape, fakecli.Scenario{
		{Tool: shape.Binary, Args: []string{"info", "--format", dockerOSTypeTemplate}, Reply: fakecli.Reply{Exit: 1, Stderr: "boom\n"}},
	})

	ended := ct.run(func() { c.infoEngineOS("system", "info-os-type", "info reads the operating system of the containers") })

	if !ended || len(ct.fatals) != 1 || !strings.Contains(ct.fatals[0], "ReadEngineOS") {
		t.Errorf("ended = %v, fatals = %q, want the contract to end on the error of ReadEngineOS", ended, ct.fatals)
	}
}
