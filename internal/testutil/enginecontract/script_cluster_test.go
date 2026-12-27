package enginecontract_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The cluster suite of tools/engine-vms/contract.sh: the same script, the same gate, the same VMs, run
// on the contracts of the cluster tool instead of the engine's.
//
//	contract.sh [--suite engine|cluster] verify|record <tool> <n|n1> [options]
//
// --suite comes first (the mise tasks put it there, and the user's arguments follow) and defaults to
// engine, which is the script as it was: <tool> is docker or podman. With --suite cluster, <tool> is
// kind, the engine is --engine docker|podman (without it the line is passed on Docker, then on rootless
// Podman), --mode takes what the VMs have (docker rootful, podman rootless: rootful Podman was never
// measured and is refused with the usage code), and --no-reset, --keep-out and the deny list keep their
// meaning. Exit codes, the gate and the order "gate, then arguments, then the VM" are the engine suite's.
//
// What the cluster suite does in the VM, besides what the engine suite does:
//
//	node image    reads the node image of its line (KIND_N_NODE or KIND_N1_NODE of versions.env), checks its
//	              shape (kindest/node:v<version>@sha256:<64 hex>) BEFORE any remote call, and pulls it by digest
//	              through vm_as_mode after the reset and before the contracts: the one other image the script
//	              pulls, and the Go code never pulls (G8). It is $node_image.
//	list first    runs -test.run '^TestContractClusterListEmpty$' alone, BEFORE the node sentinel exists: it is
//	              the only moment the list of the tool is empty. Then it creates the node sentinel, then runs
//	              every other contract: -test.run '^TestContract' -test.skip '^TestContractClusterListEmpty$'.
//	node sentinel a container of CONTRACT_IMAGE that carries the labels the cluster tool puts on a node
//	              (io.x-k8s.kind.cluster=ddc-sentinel-$run, io.x-k8s.kind.role=control-plane) and not the label
//	              of the run: for the tool it is a cluster that is not the run's. It is $node_sentinel, started
//	              through vm_as_mode, and after the contracts, pass or fail, the script checks it still exists and
//	              still runs, says "the cleanup touched a cluster outside the run" when it does not, and removes
//	              it by id. Nothing between the first contract and that check can leave the script.
//	environment   DEVDESK_CLUSTER_CONTRACT_TOOL=kind next to the engine's variables; the engine suite never
//	              passes it, so a contract of the cluster package skips there too.
//	packages      the engine suite builds the packages that hold contracts EXCEPT internal/kind; the cluster suite
//	              builds internal/kind alone.
//
// The script is never run here (it needs the Incus host): these tests run it up to its argument checks, and read
// its text as script_sentinel_test.go does. What the lab checks and these cannot: that the node sentinel survives a
// real deletion on the four configurations, and that the empty list is really empty on a restored VM.

const clusterSuite = "--suite"

func clusterEnv(kv ...string) []string {
	return scriptEnv(append([]string{"DEVDESK_ENGINE_CONTRACT=1"}, kv...)...)
}

func TestTheClusterSuiteIsSkippedWithoutTheVariableAndSaysWhichTaskToUse(t *testing.T) {
	out, code := runScript(t, scriptEnv(), clusterSuite, "cluster", "verify", "kind", "n")

	if code != 0 || !strings.Contains(out, "skipped") {
		t.Errorf("exit code = %d, want 0 and a skip message\n%s", code, out)
	}
	if !strings.Contains(out, "cluster-contract") {
		t.Errorf("the skip message does not name the task of the cluster suite:\n%s", out)
	}
	noRemoteTrace(t, out)
}

func TestTheClusterSuiteRefusesEveryCIMarkerEvenWithTheVariable(t *testing.T) {
	for _, marker := range ciMarkerNames {
		t.Run(marker, func(t *testing.T) {
			out, code := runScript(t, clusterEnv(marker+"=true"), clusterSuite, "cluster", "verify", "kind", "n")

			if code != 1 || !strings.Contains(out, "refused") || !strings.Contains(out, marker) {
				t.Errorf("exit code = %d, want 1 and a refusal that names %s\n%s", code, marker, out)
			}
			noRemoteTrace(t, out)
		})
	}
}

func TestTheClusterSuiteRefusesInvalidArgumentsBeforeTheVM(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string // a word the message must contain, "" for none
	}{
		{"an unknown suite", []string{"--suite", "other", "verify", "docker", "n"}, "suite"},
		{"a suite with no name", []string{"--suite"}, ""},
		{"the cluster suite takes the tool, not an engine", []string{"--suite", "cluster", "verify", "docker", "n"}, ""},
		{"the engine suite takes an engine, not the tool", []string{"--suite", "engine", "verify", "kind", "n"}, ""},
		{"a line that is not n or n1", []string{"--suite", "cluster", "verify", "kind", "n2"}, ""},
		{"no line", []string{"--suite", "cluster", "verify", "kind"}, ""},
		{"an engine that is not docker or podman", []string{"--suite", "cluster", "verify", "kind", "n", "--engine", "kind"}, ""},
		{"--engine without a value", []string{"--suite", "cluster", "verify", "kind", "n", "--engine"}, ""},
		{"rootless docker: the docker VM is rootful", []string{"--suite", "cluster", "verify", "kind", "n", "--engine", "docker", "--mode", "rootless"}, "rootless"},
		{"rootful podman was never measured", []string{"--suite", "cluster", "verify", "kind", "n", "--engine", "podman", "--mode", "rootful"}, "rootful"},
		{"rootful podman by default of the line", []string{"--suite", "cluster", "verify", "kind", "n1", "--engine", "podman", "--mode", "rootful"}, "rootful"},
		{"a mode that is neither", []string{"--suite", "cluster", "verify", "kind", "n", "--engine", "podman", "--mode", "sideways"}, ""},
		{"--no-reset with record", []string{"--suite", "cluster", "record", "kind", "n", "--no-reset"}, "--no-reset"},
		{"--keep-out with verify", []string{"--suite", "cluster", "verify", "kind", "n", "--keep-out", "/tmp/ddc-keep"}, ""},
		{"--keep-out that is not absolute", []string{"--suite", "cluster", "record", "kind", "n", "--keep-out", "keep"}, "absolute"},
		{"an unknown option", []string{"--suite", "cluster", "verify", "kind", "n", "--frobnicate"}, ""},
		{"an unknown action", []string{"--suite", "cluster", "frobnicate", "kind", "n"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, code := runScript(t, clusterEnv(), tt.args...)

			if code != 2 {
				t.Errorf("exit code = %d, want 2 (usage)\n%s", code, out)
			}
			if tt.want != "" && !strings.Contains(out, tt.want) {
				t.Errorf("the message does not say why (%q):\n%s", tt.want, out)
			}
			noRemoteTrace(t, out)
		})
	}
}

// A valid command line gets past the arguments: the proof, without a VM, is that the run goes on to the next
// check, the deny list of a recording, which comes after the arguments and before the first remote call.
func TestTheClusterSuiteAcceptsTheConfigurationsOfTheLab(t *testing.T) {
	tests := [][]string{
		{"--suite", "cluster", "record", "kind", "n", "--engine", "docker"},
		{"--suite", "cluster", "record", "kind", "n1", "--engine", "docker", "--mode", "rootful"},
		{"--suite", "cluster", "record", "kind", "n", "--engine", "podman"},
		{"--suite", "cluster", "record", "kind", "n1", "--engine", "podman", "--mode", "rootless"},
		{"--suite", "cluster", "record", "kind", "n", "--engine", "podman", "--keep-out", "/tmp/ddc-keep"},
		{"--suite", "cluster", "record", "kind", "n"},
		{"--suite", "engine", "record", "podman", "n"},
	}
	for _, args := range tests {
		t.Run(strings.Join(args[1:], " "), func(t *testing.T) {
			out, code := runScript(t, clusterEnv(), args...)

			if code != 1 || !strings.Contains(out, "deny list") {
				t.Errorf("exit code = %d, want 1 and the refusal for the missing deny list, which proves the arguments were accepted\n%s", code, out)
			}
			noRemoteTrace(t, out)
		})
	}
}

func TestTheClusterSuiteRecordNeedsTheDenyListBeforeTheVM(t *testing.T) {
	out, code := runScript(t, clusterEnv(), clusterSuite, "cluster", "record", "kind", "n", "--engine", "podman")

	if code != 1 || !strings.Contains(out, "deny list") {
		t.Errorf("exit code = %d, want 1 and a refusal that says a deny list is needed\n%s", code, out)
	}
	noRemoteTrace(t, out)
}

func TestTheUsageNamesTheSuiteOption(t *testing.T) {
	out, code := runScript(t, clusterEnv(), "verify")

	if code != 2 || !strings.Contains(out, clusterSuite) || !strings.Contains(out, "cluster") {
		t.Errorf("exit %d, output:\n%s\nwant usage (2) that names %s and the cluster suite", code, out, clusterSuite)
	}
}

// ---- The text of the script. ----

func scriptText(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	for _, l := range scriptCode(t) {
		b.WriteString(l.text + "\n")
	}
	return b.String()
}

var (
	reFirstClusterContract = regexp.MustCompile(`-test\.run\S*\s*['"]?\^TestContractClusterListEmpty\$`)
	reSkipListEmpty        = regexp.MustCompile(`-test\.skip\S*\s*['"]?\^TestContractClusterListEmpty\$`)
	reNodeSentinelCreate   = regexp.MustCompile(`io\.x-k8s\.kind\.cluster=ddc-sentinel-\$\{?run\}?`)
	reNodeImageShape       = regexp.MustCompile(`=~.*node_image.*kindest/node:.*sha256:\\?\[0-9a-f\\?\]\\?\{64\\?\}|node_image.*=~.*kindest/node:.*sha256:\\?\[0-9a-f\\?\]\\?\{64\\?\}`)
)

// The engine suite does not run what takes minutes, and the cluster suite runs nothing but that.
func TestScriptEngineSuiteLeavesTheClusterPackageOut(t *testing.T) {
	lines := scriptCode(t)
	discover := first(lines, regexp.MustCompile(`ls-files.*_contract_test\.go`), 0)
	end := first(lines, regexp.MustCompile(`\$\{#packages\[@\]\}`), discover)
	if discover < 0 || end < 0 {
		t.Fatalf("contract.sh lacks the discovery of the packages (ls-files at %d, the check that one was found at %d)", discover, end)
	}
	var span strings.Builder
	for i := discover; i <= end+1 && i < len(lines); i++ {
		span.WriteString(lines[i].text + "\n")
	}
	// The engine suite must EXCLUDE the package (a negative filter: grep -v, !=), not merely mention it.
	if !regexp.MustCompile(`(grep\s+-[a-zA-Z]*v|!=|!~)[^\n]*internal/kind|internal/kind[^\n]*(!=|!~)`).MatchString(span.String()) {
		t.Errorf("the discovery of the packages (contract.sh:%d-%d) has no negative filter on internal/kind (grep -v, !=): the engine suite would build and run the contracts of the cluster tool:\n%s",
			lines[discover].n, lines[end].n, span.String())
	}
	for _, want := range []string{"internal/kind", "suite"} {
		if !strings.Contains(span.String(), want) {
			t.Errorf("the discovery of the packages (contract.sh:%d-%d) never mentions %q: the engine suite would build and run the contracts of the cluster tool, which take minutes and create clusters:\n%s",
				lines[discover].n, lines[end].n, want, span.String())
		}
	}
}

func TestScriptClusterSuitePullsTheNodeImageOfItsLine(t *testing.T) {
	lines := scriptCode(t)
	text := scriptText(t)
	for _, key := range []string{"KIND_N_NODE", "KIND_N1_NODE"} {
		if !strings.Contains(text, key) {
			t.Errorf("contract.sh never reads %s: the node image comes from versions.env, by the line asked for", key)
		}
	}
	shape := first(lines, reNodeImageShape, 0)
	if shape < 0 {
		t.Fatal(`contract.sh does not check $node_image against kindest/node:...@sha256:[0-9a-f]{64} (a tag moves, and the node image of the tool must be the one the table of the backend pins)`)
	}
	if stmt := statement(lines, shape); !strings.Contains(stmt, "die") && !strings.Contains(statement(lines, shape+1), "die") {
		t.Errorf("contract.sh:%d: a $node_image of the wrong shape does not stop the script with die", lines[shape].n)
	}
	for _, re := range []*regexp.Regexp{regexp.MustCompile(`\bgo test\b`), regexp.MustCompile(`\breset\.sh\b`), reWordPull, reSentinelCreate} {
		if i := first(lines, re, 0); i >= 0 && i < shape {
			t.Errorf("contract.sh:%d (%s) runs before the check of the shape of $node_image at line %d", lines[i].n, strings.TrimSpace(lines[i].text), lines[shape].n)
		}
	}

	reset := first(lines, regexp.MustCompile(`\breset\.sh\b`), 0)
	pull := first(lines, regexp.MustCompile(`\bpull\b.*\$\{?node_image\}?`), 0)
	run := first(lines, reContractsRun, 0)
	if pull < 0 {
		t.Fatal(`contract.sh never pulls "$node_image": a creation with the node image absent fails 8 times out of 8 (OC-58)`)
	}
	if !strings.Contains(statement(lines, pull), "vm_as_mode") {
		t.Errorf("contract.sh:%d pulls the node image outside vm_as_mode: it would land in a store the contracts do not use", lines[pull].n)
	}
	if reset >= pull || pull >= run {
		t.Errorf("order: reset at line %d, node image pull at %d, contracts at %d; want reset, pull, contracts", lines[reset].n, lines[pull].n, lines[run].n)
	}
}

func TestScriptClusterSuiteRunsTheEmptyListFirst(t *testing.T) {
	lines := scriptCode(t)
	empty := first(lines, reFirstClusterContract, 0)
	create := first(lines, reNodeSentinelCreate, 0)
	skip := first(lines, reSkipListEmpty, 0)
	if empty < 0 || create < 0 || skip < 0 {
		t.Fatalf("contract.sh lacks a step: -test.run of the empty list %d, the node sentinel %d, -test.skip of the empty list %d (indexes of the non-comment lines, -1 for none)", empty, create, skip)
	}
	if empty >= create || create >= skip {
		t.Errorf("order: the empty list at line %d, the node sentinel at %d, the other contracts at %d; want the empty list FIRST: with the sentinel there the list is not empty",
			lines[empty].n, lines[create].n, lines[skip].n)
	}
	if !regexp.MustCompile(`-test\.run\S*\s*['"]?\^TestContract['"]?(\s|$)`).MatchString(lines[skip].text) {
		t.Errorf("contract.sh:%d skips the empty list but does not run the others with -test.run '^TestContract'", lines[skip].n)
	}
	// Like the engine suite's own check of its sentinel: a failed first phase must not leave the script before
	// the sentinels are checked and removed.
	check := first(lines, regexp.MustCompile(`the cleanup touched a cluster outside the run`), 0)
	if check < 0 {
		t.Fatal(`contract.sh has no message "the cleanup touched a cluster outside the run"`)
	}
	for i := empty + 1; i < check; i++ {
		if reLeavesScript.MatchString(lines[i].text) {
			t.Errorf("contract.sh:%d can leave the script between the first contract and the check of the node sentinel: %s", lines[i].n, strings.TrimSpace(lines[i].text))
		}
	}
}

func TestScriptClusterSuiteChecksTheNodeSentinel(t *testing.T) {
	lines := scriptCode(t)
	i := first(lines, reNodeSentinelCreate, 0)
	if i < 0 {
		t.Fatal(`contract.sh never creates a container labelled io.x-k8s.kind.cluster=ddc-sentinel-$run: nothing proves the cleanup of a cluster stays within the run`)
	}
	stmt := statementOf(lines, i)
	flat := " " + strings.ReplaceAll(stmt, "\n", " ") + " "
	if !regexp.MustCompile(`\bnode_sentinel=\$\(`).MatchString(stmt) {
		t.Errorf("contract.sh:%d does not keep the id of the node sentinel in $node_sentinel (node_sentinel=$(...)):\n%s", lines[i].n, stmt)
	}
	for _, want := range []string{" run ", " -d", "--pull=never", "sleep", "io.x-k8s.kind.role=control-plane", "vm_as_mode"} {
		if !strings.Contains(flat, want) {
			t.Errorf("contract.sh:%d: the node sentinel command does not contain %q:\n%s", lines[i].n, want, stmt)
		}
	}
	if !reImageVar.MatchString(stmt) {
		t.Errorf("contract.sh:%d: the node sentinel does not run $CONTRACT_IMAGE, the pinned image already pulled:\n%s", lines[i].n, stmt)
	}
	if strings.Contains(stmt, "devdesk.test") {
		t.Errorf("contract.sh:%d: the node sentinel carries the label of the run, which is the one thing it must not (the cleanup removes what carries it):\n%s", lines[i].n, stmt)
	}
	if !regexp.MustCompile(`\|\|\s*node_sentinel=""`).MatchString(stmt) {
		t.Errorf("contract.sh:%d: a failing creation ends the script on set -e before the removal by name; want `|| node_sentinel=\"\"`:\n%s", lines[i].n, stmt)
	}

	// The check after the contracts: the sentinel is still there, still running, and the message blames the cleanup.
	lastRun := -1
	for j := range lines {
		if reContractsRun.MatchString(lines[j].text) {
			lastRun = j
		}
	}
	inspect := first(lines, regexp.MustCompile(`\binspect\b.*\$\{?node_sentinel\}?`), lastRun)
	gone := first(lines, regexp.MustCompile(`the cleanup touched a cluster outside the run`), 0)
	if inspect < 0 || gone < 0 {
		t.Fatalf(`contract.sh lacks a step after the contracts: "inspect $node_sentinel" %d, the message "the cleanup touched a cluster outside the run" %d`, inspect, gone)
	}
	if !strings.Contains(statement(lines, inspect), "Running") {
		t.Errorf("contract.sh:%d: the node sentinel is inspected without reading its state (State.Running): a stopped one is not left alone, the criterion is that the other cluster stays running:\n%s", lines[inspect].n, statement(lines, inspect))
	}
	if !strings.Contains(statement(lines, inspect), "vm_as_mode") {
		t.Errorf("contract.sh:%d: the node sentinel is inspected outside vm_as_mode:\n%s", lines[inspect].n, statement(lines, inspect))
	}
	for k := lastRun + 1; k < max(inspect, gone); k++ {
		if reLeavesScript.MatchString(lines[k].text) {
			t.Errorf("contract.sh:%d can leave the script between the last contract and the check of the node sentinel: %s", lines[k].n, strings.TrimSpace(lines[k].text))
		}
	}
	rm := first(lines, regexp.MustCompile(`\brm\b.*\$\{?node_sentinel\}?`), max(inspect, gone))
	if rm < 0 {
		t.Error("contract.sh does not remove the node sentinel by its id after the check")
	} else if !strings.Contains(statement(lines, rm), "vm_as_mode") {
		t.Errorf("contract.sh:%d removes the node sentinel outside vm_as_mode", lines[rm].n)
	}
	// The trap removes it too, whatever happened: a script that dies leaves no cluster-looking container behind.
	if !regexp.MustCompile(`(?s)cleanup\s*\(\)\s*\{.*node_sentinel.*\n\}`).MatchString(scriptText(t)) {
		t.Error("the cleanup() of the EXIT trap does not remove $node_sentinel")
	}
}

func TestScriptClusterSuiteGivesTheContractsTheSuiteVariable(t *testing.T) {
	text := scriptText(t)
	if !regexp.MustCompile(`DEVDESK_CLUSTER_CONTRACT_TOOL=\$?\{?[a-z_]*\}?kind|DEVDESK_CLUSTER_CONTRACT_TOOL=\$\{?tool\}?`).MatchString(text) {
		t.Error("the explicit environment of the contracts in contract.sh never gets DEVDESK_CLUSTER_CONTRACT_TOOL=kind: without it every contract of the cluster package skips")
	}
	// The engine's variables stay: the cluster contracts reach the engine through the same gate and the same lab mark.
	for _, want := range []string{"DEVDESK_ENGINE_CONTRACT_TOOL=$engine", "DEVDESK_ENGINE_CONTRACT_RUN=$run", "DEVDESK_ENGINE_VERSIONS="} {
		if !strings.Contains(text, want) {
			t.Errorf("the explicit environment of the contracts lacks %s", want)
		}
	}
	// Nothing of the host's own environment reaches the contracts: the suite variable is written, not passed through.
	if regexp.MustCompile(`\$\{?DEVDESK_CLUSTER_CONTRACT_TOOL`).MatchString(text) {
		t.Error("contract.sh reads DEVDESK_CLUSTER_CONTRACT_TOOL from its own environment: it must write it, like the other variables, so a variable of the shell cannot choose the suite")
	}
}

func TestScriptClusterSuiteCoversBothEnginesByDefault(t *testing.T) {
	lines := scriptCode(t)
	loop := first(lines, regexp.MustCompile(`\bfor\s+\w+\s+in\s+docker\s+podman\b`), 0)
	docker := first(lines, regexp.MustCompile(`--engine[ =]docker\b`), 0)
	podman := first(lines, regexp.MustCompile(`--engine[ =]podman\b`), 0)
	if loop < 0 && (docker < 0 || podman < 0 || docker > podman) {
		t.Errorf("without --engine the cluster suite must pass the line on Docker, then on rootless Podman: found neither `for e in docker podman` (%d) nor `--engine docker` then `--engine podman` (%d, %d)", loop, docker, podman)
	}
}

// The destructive words of the script go only to the two sentinels and to its own directory: the existing rule
// (TestTheScriptRemovesNoContainerButTheSentinelAndPrunesNothing) is widened to $node_sentinel, nothing else; and
// no cluster is ever deleted by the script, the contracts delete what they created by name.
func TestScriptClusterSuiteDeletesNoClusterItself(t *testing.T) {
	for _, l := range scriptCode(t) {
		if regexp.MustCompile(`delete\s+cluster|get\s+clusters|kind\s+delete`).MatchString(l.text) {
			t.Errorf("contract.sh:%d talks to the cluster tool itself: %s: only the contracts do, by exact name, through the backend", l.n, strings.TrimSpace(l.text))
		}
	}
}

// OC-97 (DEVDESK-1058): versions.env holds four node images per line of the cluster tool, the
// default first, each of the shape contract.sh accepts.
func TestVersionsEnvPinsFourNodeImagesPerLine(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(repoRoot(t), "tools", "engine-vms", "versions.env"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"KIND_N", "KIND_N1"} {
		for _, suffix := range []string{"_NODE", "_NODE_2", "_NODE_3", "_NODE_4"} {
			key := line + suffix
			shape := regexp.MustCompile(`(?m)^` + key + `=kindest/node:v[0-9]+\.[0-9]+\.[0-9]+@sha256:[0-9a-f]{64}[ \t]*(#.*)?$`)
			if !shape.Match(data) {
				t.Errorf("tools/engine-vms/versions.env has no line %s=kindest/node:v<version>@sha256:<64 hex>", key)
			}
		}
	}
}
