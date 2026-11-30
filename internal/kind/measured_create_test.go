package kind

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
)

// OC-59b3a (DEVDESK-970, plan step A7): the texts of a CREATION, as entries of the dated table of
// measured_test.go. Same rules: an entry is a text somebody measured, copied byte for byte (the
// emoji, its variation selector, the trailing spaces) from the measurement ("the measurement",
// docs/measurements/2026-11-30-cluster-kind.md, File "") or from the complementary probe ("the
// probe", probeFile), with test values where the document writes a placeholder (<name> is dev, or
// the name the document itself uses when its anchor needs it: pr, probe, w5; a port is 18081; an
// address is 172.18.0.2; an identifier is 64 hex; <file> is /home/fixture-user/.kube/
// devdesk-dev.yaml). TestMeasuredTextsAreInTheMeasurement looks every anchor up in its document.
//
// What is NOT a measured byte for byte is said where it is, and 59b3b's classes must not rest on
// it: an ASSEMBLED text puts lines the documents give next to each other (an `ERROR:` line the
// document names but does not reproduce is written in the shape of its neighbours, its argv
// elided); a FILLER is there to make a buffer or a line long and says "filler, not measured".
// The closing line of a successful creation is random and carries no information (measurement,
// section 1): this table uses one of them.
//
// The classification of 59b3b reads these texts (classifyCreate over an outcome built from Stderr
// and Exit), and so does the table of the steps (stepsIn): that is why they are here, in 59b3a, so
// 59b3b has only to read them.

const (
	bullet = "•" // •
	tick   = "✓" // ✓
	cross  = "✗" // ✗

	emojiImage    = "\U0001f5bc️" // 🖼️ (0.32 prints it without the selector)
	emojiNodes    = "\U0001f4e6"  // 📦
	emojiConfig   = "\U0001f4dc"  // 📜
	emojiStart    = "\U0001f579️" // 🕹️
	emojiCNI      = "\U0001f50c"  // 🔌
	emojiStorage  = "\U0001f4be"  // 💾
	emojiWait     = "⏳"           // ⏳
	emojiWarning  = "⚠️"          // ⚠️ (0.32: no selector)
	emojiBalancer = "⚖️"          // ⚖️ (E2 9A 96 EF B8 8F)
)

// measuredDockerProviderLine is what the tool writes first under Docker when
// KIND_EXPERIMENTAL_PROVIDER=docker (probe section 8: one line, no "enabling" line).
const measuredDockerProviderLine = "using docker due to KIND_EXPERIMENTAL_PROVIDER\n"

// measuredSteps033 are the twelve step lines of a successful creation, kind 0.33.0 (measurement
// section 1, the block with the trailing spaces the tool prints), after `Creating cluster "<name>" ...`.
const measuredSteps033 = " " + bullet + " Ensuring node image (kindest/node:v1.37.0) " + emojiImage + "  ...\n" +
	" " + tick + " Ensuring node image (kindest/node:v1.37.0) " + emojiImage + "\n" +
	" " + bullet + " Preparing nodes " + emojiNodes + "   ...\n" +
	" " + tick + " Preparing nodes " + emojiNodes + " \n" +
	" " + bullet + " Writing configuration " + emojiConfig + "  ...\n" +
	" " + tick + " Writing configuration " + emojiConfig + "\n" +
	" " + bullet + " Starting control-plane " + emojiStart + "  ...\n" +
	" " + tick + " Starting control-plane " + emojiStart + "\n" +
	" " + bullet + " Installing CNI " + emojiCNI + "  ...\n" +
	" " + tick + " Installing CNI " + emojiCNI + "\n" +
	" " + bullet + " Installing StorageClass " + emojiStorage + "  ...\n" +
	" " + tick + " Installing StorageClass " + emojiStorage + "\n"

// measuredStepsAfterImage is the same block from the second step on, which is the same in 0.32.0
// ("the same steps and wording"; only the first step differs, in its emoji).
const measuredStepsAfterImage = " " + bullet + " Preparing nodes " + emojiNodes + "   ...\n" +
	" " + tick + " Preparing nodes " + emojiNodes + " \n" +
	" " + bullet + " Writing configuration " + emojiConfig + "  ...\n" +
	" " + tick + " Writing configuration " + emojiConfig + "\n" +
	" " + bullet + " Starting control-plane " + emojiStart + "  ...\n" +
	" " + tick + " Starting control-plane " + emojiStart + "\n" +
	" " + bullet + " Installing CNI " + emojiCNI + "  ...\n" +
	" " + tick + " Installing CNI " + emojiCNI + "\n" +
	" " + bullet + " Installing StorageClass " + emojiStorage + "  ...\n" +
	" " + tick + " Installing StorageClass " + emojiStorage + "\n"

// measuredSteps032: the first step of 0.32.0 reads `Ensuring node image (kindest/node:v1.36.1) 🖼  ...`
// with the emoji WITHOUT its variation selector (measurement section 1, row kind 0.32.0). The start
// line is the measured one; the end line is ASSEMBLED (the measurement says the end-of-line spaces
// differ and does not give them): nothing may rely on its trailing bytes.
const measuredSteps032 = " " + bullet + " Ensuring node image (kindest/node:v1.36.1) \U0001f5bc  ...\n" +
	" " + tick + " Ensuring node image (kindest/node:v1.36.1) \U0001f5bc\n" + measuredStepsAfterImage

// measuredFooter is what a creation prints at the end (measurement section 1), for the cluster dev,
// with the closing line the tool draws at random (one of the four of the measurement).
const measuredFooter = "Set kubectl context to \"kind-dev\"\n" +
	"You can now use your cluster with:\n" +
	"\n" +
	"kubectl cluster-info --context kind-dev --kubeconfig /home/fixture-user/.kube/devdesk-dev.yaml\n" +
	"\n" +
	"Thanks for using kind! \U0001f60a\n"

// measuredCreating is the first line of a creation of cluster dev.
const measuredCreating = "Creating cluster \"dev\" ...\n"

// measuredPullLines are the three lines before the error of a creation whose node image cannot be
// pulled (probe section 2): the opening line, the start of the step, its end with the failure mark.
// The name is the probe's own: probe.
const measuredPullLines = "Creating cluster \"probe\" ...\n" +
	" " + bullet + " Ensuring node image (kindest/node:v0.0.0-probe) " + emojiImage + "  ...\n" +
	" " + cross + " Ensuring node image (kindest/node:v0.0.0-probe) " + emojiImage + "\n"

const (
	measuredPullDocker = "ERROR: failed to create cluster: failed to pull image \"kindest/node:v0.0.0-probe\": command \"docker pull kindest/node:v0.0.0-probe\" failed with error: exit status 1\n" +
		"\n" +
		"Command Output: Error response from daemon: manifest for kindest/node:v0.0.0-probe not found: manifest unknown: manifest unknown\n"
	measuredPullPodman = "ERROR: failed to create cluster: failed to pull image \"docker.io/kindest/node:v0.0.0-probe\": command \"podman pull docker.io/kindest/node:v0.0.0-probe\" failed with error: exit status 125\n" +
		"\n" +
		"Command Output: Trying to pull docker.io/kindest/node:v0.0.0-probe...\n" +
		"Error: unable to copy from source docker://kindest/node:v0.0.0-probe: initializing source docker://kindest/node:v0.0.0-probe: reading manifest v0.0.0-probe in docker.io/kindest/node: manifest unknown\n"
)

// measuredWait is what follows `Installing StorageClass` when `--wait 5s` expires (probe section 5):
// the exit code is 0, the cluster and its kubeconfig stay, and the only trace is the warning line.
// The footer is the normal one. warning is the 0.33.0 form (with the selector) or the 0.32.0 one
// (without).
func measuredWait(warningEmoji string) string {
	return " " + bullet + " Waiting ≤ 5s for control-plane = Ready " + emojiWait + "  ...\n" +
		" " + cross + " Waiting ≤ 5s for control-plane = Ready " + emojiWait + "\n" +
		" " + bullet + " WARNING: Timed out waiting for Ready " + warningEmoji + "\n"
}

// measuredDockerInfoLine is the LONG line of the engine's information that the tool prints when the
// engine is down under Docker (probe section 4: `Command Output: {"ID":"","Containers":0,...}`, "one
// very long line"). The measurement gives its beginning and says it is long; the rest is FILLER, NOT
// MEASURED, made long on purpose (>= 4 KiB): the tool's own line must never be taken for the cause.
func measuredDockerInfoLine() string {
	return "Command Output: {\"ID\":\"\",\"Containers\":0," + strings.Repeat("\"filler\":0,", 600) + "\"filler, not measured\":0}\n"
}

// measuredKubeadm is the failure of kubeadm (measurement section 1, "stderr of a failed creation"),
// with the engine word of the command it ran, one of the three causes the measurement saw, and a
// few lines of FILLER (the real output is about 200 lines, not reproduced by the measurement).
func measuredKubeadm(engineName, cause string) string {
	return " " + bullet + " Starting control-plane " + emojiStart + "  ...\n" +
		" " + cross + " Starting control-plane " + emojiStart + "\n" +
		"Deleted nodes: [\"dev-control-plane\"]\n" +
		"ERROR: failed to create cluster: failed to init node with kubeadm: command \"" + engineName + " exec --privileged dev-control-plane kubeadm init --config=/kind/kubeadm.conf --skip-token-print --v=6\" failed with error: exit status 1\n" +
		"\n" +
		"Command Output: I1130 12:00:00.000000     123 filler, not measured\n" +
		"I1130 12:00:01.000000     123 filler, not measured\n" +
		"error: error execution phase wait-control-plane: cannot obtain client without bootstrap: could not bootstrap the admin user in file admin.conf: unable to create ClusterRoleBinding: " + cause + "\n" +
		"filler, not measured: the Go stack trace the measurement says ends this output\n"
}

const (
	measuredKubeadmCauseDeadline = "context deadline exceeded"
	measuredKubeadmCauseRate     = "client rate limiter Wait returned an error: rate: Wait(n=1) would exceed context deadline"
)

// measuredKubeadmCauseRefused is the third cause, with the node address of the bridge network of the
// engine (172.18.0.2 under Docker, 10.89.0.2 under rootless Podman, probe section 12).
func measuredKubeadmCauseRefused(nodeAddress string) string {
	return "Post \"https://" + nodeAddress + ":6443/apis/rbac.authorization.k8s.io/v1/clusterrolebindings?timeout=10s\": dial tcp " + nodeAddress + ":6443: connect: connection refused"
}

// measuredPortTaken is the failure of a creation whose host port is taken (measurement section 6,
// "Same hostPort in two configurations"): the step line and the deleted node are measured, the
// ERROR line is ASSEMBLED in the shape the measurement gives (the argv of `run` elided with `...`
// as the measurement writes it), and the engine's words are the measured ones. cluster is the
// measurement's own, r.
func measuredPortTaken(engineName, engineWords string) string {
	return " " + bullet + " Preparing nodes " + emojiNodes + "   ...\n" +
		" " + cross + " Preparing nodes " + emojiNodes + "\n" +
		"Deleted nodes: [\"r-control-plane\"]\n" +
		"ERROR: failed to create cluster: command \"" + engineName + " run --name r-control-plane ... --publish=127.0.0.1:18081:30080/TCP ...\" failed with error: exit status 125\n" +
		"\n" +
		"Command Output: " + engineWords + "\n"
}

const (
	measuredPortTakenDocker      = "docker: Error response from daemon: failed to set up container networking: driver failed programming external connectivity on endpoint r-control-plane (0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef): Bind for 127.0.0.1:18081 failed: port is already allocated"
	measuredPortTakenPodman      = "Error: rootlessport listen tcp 127.0.0.1:18081: bind: address already in use"
	measuredPortTakenPodmanTcp4  = "Error: rootlessport listen tcp4 0.0.0.0:18081: bind: address already in use"
	measuredNetworkRaceLine      = "ERROR: failed to create cluster: failed to ensure podman network: command \"podman network create -d=bridge --ipv6 --subnet fc00:f853:ccd:e793::/64 kind\" failed with error: exit status 125\n\n"
	measuredNetworkRaceNetavark  = "Command Output: Error: netavark: network already exists kind\n"
	measuredNetworkRaceAlreadyIn = "Command Output: Error: network name kind already used: network already exists\n"
)

// measuredBalancerRefused: a creation of 49 characters with two control planes under Docker (probe
// section 10): `✗ Preparing nodes`, exit 1 at once, NO `Deleted nodes:` line, and the engine's words
// about the hostname of the balancer. The step lines and the engine's words are measured; the ERROR
// line between them is ASSEMBLED (the probe says the whole `run` argv is printed there and does not
// reproduce it).
func measuredBalancerRefused() string {
	name := strings.Repeat("a", 49)
	return "Creating cluster \"" + name + "\" ...\n" +
		" " + cross + " Preparing nodes " + emojiNodes + " " + emojiNodes + " " + emojiNodes + "\n" +
		"ERROR: failed to create cluster: command \"docker run --name " + name + "-external-load-balancer ...\" failed with error: exit status 125\n" +
		"\n" +
		"Command Output: docker: Error response from daemon: hostname \"" + name + "-external-load-balancer\" is too long (maximum 64 bytes)\n"
}

const measuredPodmanAbsent = "ERROR: failed to check podman version: command \"podman --version\" failed with error: exec: \"podman\": executable file not found in $PATH\n" +
	"Command Output: \n"

// measuredDockerAbsent: the engine binary is not there and the provider variable names it (probe
// section 4, last paragraph, and section 8, row `docker` on the Podman VM). The command is the one
// of `get clusters`, measured with the engine stopped; the `exec` error replaces its exit status as
// the probe says. ASSEMBLED.
const measuredDockerAbsent = "ERROR: failed to list clusters: command \"docker ps -a --filter label=io.x-k8s.kind.cluster --format '{{.Label \"io.x-k8s.kind.cluster\"}}'\" failed with error: exec: \"docker\": executable file not found in $PATH\n" +
	"Command Output: \n"

const measuredPodmanDown = "ERROR: failed to create cluster: failed to get podman info (podman info --format json): \"OS: linux/amd64\\nprovider: qemu\\nversion: 6.2.1\\n\\n\": command \"podman info --format json\" failed with error: exit status 125\n" +
	"\n" +
	"Command Output: Cannot connect to Podman. Please verify your connection to the Linux system using `podman system connection list`, or try `podman machine init` and `podman machine start` to manage a new Linux VM\n" +
	"Error: unable to connect to Podman socket: Get \"http://d/v6.2.1/libpod/_ping\": dial unix /nonexistent.sock: connect: no such file or directory\n" +
	"OS: linux/amd64\n" +
	"provider: qemu\n" +
	"version: 6.2.1\n"

const measuredDockerDownError = "ERROR: failed to create cluster: failed to get docker info: command \"docker info --format '{{json .}}'\" failed with error: exit status 1\n"

func measuredDockerDown() string {
	return measuredDockerDownError + "\n" + measuredDockerInfoLine() +
		"Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?\n"
}

var measuredCreate = func() []measuredText {
	preamble := measuredPodmanPreamble
	docker := func(id, source, stderr string, exit int, anchors ...string) measuredText {
		return measuredText{ID: id, Source: source, Engine: engine.Docker, File: probeFile, Anchors: anchors, Stderr: stderr, Exit: exit}
	}
	podman := func(id, source, stderr string, exit int, anchors ...string) measuredText {
		return measuredText{ID: id, Source: source, Engine: engine.Podman, File: probeFile, Anchors: anchors, Stderr: preamble + stderr, Exit: exit}
	}
	firstDocker := func(id, source, stderr string, exit int, anchors ...string) measuredText {
		m := docker(id, source, stderr, exit, anchors...)
		m.File = ""
		return m
	}
	firstPodman := func(id, source, stderr string, exit int, anchors ...string) measuredText {
		m := podman(id, source, stderr, exit, anchors...)
		m.File = ""
		return m
	}
	const providerRow = "`using podman due to KIND_EXPERIMENTAL_PROVIDER` and `enabling experimental podman provider`"
	okAnchors := []string{
		strings.TrimSuffix(measuredSteps033, "\n"),
		"Thanks for using kind! \U0001f60a",
		"You can now use your cluster with:\n\nkubectl cluster-info --context kind-",
	}
	var table []measuredText

	// ── the version (probe section 6) ───────────────────────────────────────────
	table = append(table,
		measuredText{ID: "version 0.33", Source: "probe section 6", File: probeFile, Stdout: measuredVersion033,
			Anchors: []string{"| 0.33.0 | `kind v0.33.0 go1.26.7 linux/amd64` |"}},
		measuredText{ID: "version 0.32", Source: "probe section 6", File: probeFile, Stdout: measuredVersion032,
			Anchors: []string{"| 0.32.0 | `kind v0.32.0 go1.26.3 linux/amd64` |"}},
	)

	// ── the provider lines (probe section 8) ────────────────────────────────────
	table = append(table,
		measuredText{ID: "docker provider line", Source: "probe section 8, row docker (Docker VM)", Engine: engine.Docker, File: probeFile,
			Anchors: []string{"`using docker due to KIND_EXPERIMENTAL_PROVIDER` then `No kind clusters found.`, exit 0 (**one** provider line, no \"enabling\" line)"},
			Stderr:  measuredDockerProviderLine},
		docker("no clusters, docker", "probe section 8, row docker (Docker VM)", measuredDockerProviderLine+measuredNoClusters+"\n", 0,
			"then `No kind clusters found.`, exit 0"),
		podman("no clusters, podman", "probe section 8, row podman (Podman VM)", measuredNoClusters+"\n", 0,
			"`enabling experimental podman provider`, then `No kind clusters found.`, exit 0"),
		measuredText{ID: "unknown provider value", Source: "probe section 8, row bogus", Engine: engine.Docker, File: probeFile,
			Anchors: []string{"first line `ignoring unknown value \"bogus\" for KIND_EXPERIMENTAL_PROVIDER`"},
			Stderr:  "ignoring unknown value \"bogus\" for KIND_EXPERIMENTAL_PROVIDER\n"},
	)

	// ── a name already taken (probe section 1) ──────────────────────────────────
	taken := "ERROR: failed to create cluster: node(s) already exist for a cluster with the name \"pr\"\n"
	table = append(table,
		docker("name taken, docker", "probe section 1", taken, 1,
			"ERROR: failed to create cluster: node(s) already exist for a cluster with the name \"pr\""),
		podman("name taken, podman", "probe section 1", taken, 1,
			"ERROR: failed to create cluster: node(s) already exist for a cluster with the name \"pr\"",
			"on Podman the two provider lines come first (`using podman due to KIND_EXPERIMENTAL_PROVIDER`,\n`enabling experimental podman provider`), nothing else"),
	)

	// ── a node image that does not exist (probe section 2) ──────────────────────
	table = append(table,
		docker("pull, docker", "probe section 2", measuredPullLines+measuredPullDocker, 1,
			strings.TrimSuffix(measuredPullLines, "\n")+"\nERROR: failed to create cluster: failed to pull image \"kindest/node:v0.0.0-probe\": command \"docker pull kindest/node:v0.0.0-probe\" failed with error: exit status 1\n\nCommand Output: Error response from daemon: manifest for kindest/node:v0.0.0-probe not found: manifest unknown: manifest unknown"),
		podman("pull, podman", "probe section 2", measuredPullLines+measuredPullPodman, 1,
			"ERROR: failed to create cluster: failed to pull image \"docker.io/kindest/node:v0.0.0-probe\": command \"podman pull docker.io/kindest/node:v0.0.0-probe\" failed with error: exit status 125\n\nCommand Output: Trying to pull docker.io/kindest/node:v0.0.0-probe...\nError: unable to copy from source docker://kindest/node:v0.0.0-probe: initializing source docker://kindest/node:v0.0.0-probe: reading manifest v0.0.0-probe in docker.io/kindest/node: manifest unknown",
			"the same three step lines"),
	)

	// ── --wait that expires: exit 0 and a warning line (probe section 5) ────────
	waitAnchors := func(warning string) []string {
		return []string{
			" • Waiting ≤ 5s for control-plane = Ready ⏳  ...\n ✗ Waiting ≤ 5s for control-plane = Ready ⏳\n • WARNING: Timed out waiting for Ready " + warning,
			"Set kubectl context to \"kind-w5\"\nYou can now use your cluster with:\n",
		}
	}
	wait033 := measuredCreating + measuredSteps033 + measuredWait(emojiWarning) + measuredFooter
	wait032 := measuredCreating + measuredSteps032 + measuredWait("⚠") + measuredFooter
	table = append(table,
		docker("wait expired, 0.33, docker", "probe section 5", wait033, 0, waitAnchors("⚠️")...),
		docker("wait expired, 0.32, docker", "probe section 5", wait032, 0,
			append(waitAnchors("⚠"), "**without** it on 0.32.0")...),
		podman("wait expired, 0.33, podman", "probe section 5", wait033, 0, waitAnchors("⚠️")...),
	)

	// ── an engine that cannot be reached, seen by the tool (probe section 4) ────
	table = append(table,
		docker("engine down, create, docker", "probe section 4, row kind create", measuredDockerDown(), 1,
			"`ERROR: failed to create cluster: failed to get docker info: command \"docker info --format '{{json .}}'\" failed with error: exit status 1`",
			"`Command Output: {\"ID\":\"\",\"Containers\":0,",
			"`Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?`"),
		podman("engine down, create, podman", "probe section 4, Podman table, row kind create", measuredPodmanDown, 1,
			"`ERROR: failed to create cluster: failed to get podman info (podman info --format json): \"OS: linux/amd64\\nprovider: qemu\\nversion: 6.2.1\\n\\n\": command \"podman info --format json\" failed with error: exit status 125`",
			"Cannot connect to Podman. Please verify your connection to the Linux system using `podman system connection list`, or try `podman machine init` and `podman machine start` to manage a new Linux VM",
			"`Error: unable to connect to Podman socket: Get \"http://d/v6.2.1/libpod/_ping\": dial unix /nonexistent.sock: connect: no such file or directory`",
			"then three lines `OS: linux/amd64`, `provider: qemu`, `version: 6.2.1`"),
		docker("engine binary absent, docker", "probe section 4 last paragraph and section 8, row docker (Podman VM)", measuredDockerAbsent, 1,
			"`ERROR: failed to list clusters: command \"docker ps -a --filter label=io.x-k8s.kind.cluster --format '{{.Label \"io.x-k8s.kind.cluster\"}}'\" failed with error: exit status 1`",
			"executable file not found in $PATH"),
		podman("engine binary absent, podman", "probe section 4 last paragraph and section 8, row podman (Docker VM)", measuredPodmanAbsent, 1,
			"`ERROR: failed to check podman version: command \"podman --version\" failed with error: exec: \"podman\": executable file not found in $PATH`"),
	)

	// ── a multi-node profile (probe section 10) ─────────────────────────────────
	table = append(table,
		docker("balancer step", "probe section 10", " "+bullet+" Configuring the external load balancer "+emojiBalancer+"  ...\n"+
			" "+tick+" Configuring the external load balancer "+emojiBalancer+"\n", 0,
			"` • Configuring the external load balancer ⚖️  ...` and ` ✓ Configuring the external load balancer ⚖️`"),
		docker("balancer refused, docker", "probe section 10, nodes left behind (ASSEMBLED: the ERROR line is not reproduced by the probe)", measuredBalancerRefused(), 1,
			"kind prints `✗ Preparing nodes` and exits 1 at 0 s, with **no** `Deleted nodes:` line",
			"`Command Output: docker: Error response from daemon: hostname \"<49a>-external-load-balancer\" is too long (maximum 64 bytes)`"),
	)

	// ── what the measurement saw (File "") ──────────────────────────────────────
	for _, cause := range []struct{ id, text string }{
		{"deadline", measuredKubeadmCauseDeadline},
		{"rate limiter", measuredKubeadmCauseRate},
	} {
		table = append(table,
			firstDocker("kubeadm, "+cause.id+", docker", "section 1, stderr of a failed creation", measuredKubeadm("docker", cause.text), 1, kubeadmAnchors(cause.text)...),
			firstPodman("kubeadm, "+cause.id+", podman", "section 1, stderr of a failed creation", measuredKubeadm("podman", cause.text), 1, kubeadmAnchors(cause.text)...),
		)
	}
	table = append(table,
		firstDocker("kubeadm, connection refused, docker", "section 1, stderr of a failed creation", measuredKubeadm("docker", measuredKubeadmCauseRefused("172.18.0.2")), 1, kubeadmAnchors("")...),
		firstPodman("kubeadm, connection refused, podman", "section 1, stderr of a failed creation", measuredKubeadm("podman", measuredKubeadmCauseRefused("10.89.0.2")), 1, kubeadmAnchors("")...),
		firstDocker("port taken, docker", "section 6, same hostPort in two configurations", measuredPortTaken("docker", measuredPortTakenDocker), 1,
			"**Docker** `docker: Error response from daemon: failed to set up container networking: driver failed programming external connectivity on endpoint r-control-plane (<id>): Bind for 127.0.0.1:18081 failed: port is already allocated`",
			"--publish=127.0.0.1:18081:30080/TCP"),
		firstPodman("port taken, podman, tcp", "section 6, same hostPort in two configurations", measuredPortTaken("podman", measuredPortTakenPodman), 1,
			"**Podman** `Error: rootlessport listen tcp 127.0.0.1:18081: bind: address already in use`",
			"--publish=127.0.0.1:18081:30080/TCP"),
		firstPodman("port taken, podman, tcp4", "section 6, same hostPort in two configurations", measuredPortTaken("podman", measuredPortTakenPodmanTcp4), 1,
			"(without `listenAddress`: `rootlessport listen tcp4 0.0.0.0:18081: bind: address already in use`)",
			"--publish=127.0.0.1:18081:30080/TCP"),
		firstPodman("network race, 6.2.1", "section 7, two creations started together", measuredNetworkRaceLine+measuredNetworkRaceNetavark, 1,
			strings.TrimSuffix(measuredNetworkRaceLine, "\n\n")+"\n\nCommand Output: Error: netavark: network already exists kind"),
		firstPodman("network race, 5.8.11", "section 7, two creations started together", measuredNetworkRaceLine+measuredNetworkRaceAlreadyIn, 1,
			"Command Output: Error: network name kind already used: network already exists"),
		firstDocker("success 0.33, docker", "section 1, stderr of a successful creation", measuredCreating+measuredSteps033+measuredFooter, 0, okAnchors...),
		firstDocker("success 0.32, docker", "section 1, row kind 0.32.0 (the first step: ASSEMBLED end line)", measuredCreating+measuredSteps032+measuredFooter, 0,
			"Ensuring node image (kindest/node:v1.36.1) \U0001f5bc  ...",
			strings.TrimSuffix(measuredStepsAfterImage, "\n"),
			"Thanks for using kind! \U0001f60a"),
		firstPodman("success, podman", "section 1, stderr of a successful creation, row Podman (both lines)", measuredCreating+measuredSteps033+measuredFooter, 0,
			append([]string{providerRow}, okAnchors...)...),
	)
	return table
}()

// kubeadmAnchors are the pieces of the failed-creation block that hold no placeholder.
func kubeadmAnchors(cause string) []string {
	anchors := []string{
		" ✗ Starting control-plane \U0001f579️",
		"ERROR: failed to create cluster: failed to init node with kubeadm: command \"",
		"kubeadm init --config=/kind/kubeadm.conf --skip-token-print --v=6\" failed with error: exit status 1",
		"error: error execution phase wait-control-plane: cannot obtain client without bootstrap: could not bootstrap the admin user in file admin.conf: unable to create ClusterRoleBinding: ",
	}
	if cause != "" {
		// The measurement wraps the long cause across two lines of its page.
		anchors = append(anchors, strings.Replace(cause, "would exceed", "would\nexceed", 1))
	} else {
		anchors = append(anchors, "dial tcp <node address>:6443: connect: connection refused")
	}
	return anchors
}

// ── Checks of the entries themselves ─────────────────────────────────────────

func TestMeasuredIDsAreUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, m := range measured {
		if seen[m.ID] {
			t.Errorf("the id %q is used twice", m.ID)
		}
		seen[m.ID] = true
	}
}

// Every text under Podman starts with its two provider lines (measurement section 1: on every
// call), and none under Docker starts with the Podman ones.
func TestEveryPodmanTextStartsWithItsPreamble(t *testing.T) {
	for _, m := range measured {
		switch {
		case m.Engine == engine.Podman && m.Stderr != "" && !strings.HasPrefix(m.Stderr, measuredPodmanPreamble):
			t.Errorf("%s: a text of Podman does not start with the provider lines", m.ID)
		case m.Engine == engine.Docker && strings.HasPrefix(m.Stderr, measuredPodmanPreamble):
			t.Errorf("%s: a text of Docker starts with the Podman provider lines", m.ID)
		}
	}
}

func TestTheProviderPreambleOfAnEngine(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		want := measuredDockerProviderLine
		if shape.Name == engine.Podman {
			want = measuredPodmanPreamble
		}
		if got := providerPreamble(shape); got != want {
			t.Errorf("providerPreamble(%s) = %q, want %q", shape.Name, got, want)
		}
	})
}

// The documented hypothesis is gone: `kind version` is what the probe measured, on both lines.
func TestTheMeasuredVersionsAreWhatTheProbeSays(t *testing.T) {
	if measuredVersion033 != "kind v0.33.0 go1.26.7 linux/amd64\n" || measuredVersion032 != "kind v0.32.0 go1.26.3 linux/amd64\n" {
		t.Errorf("versions = %q and %q", measuredVersion033, measuredVersion032)
	}
}

// What a creation prints between the steps and the footer is the same on both engines apart from
// the preamble: the table holds the Docker text and the Podman one as the same text behind it.
func TestThePodmanCreationIsTheDockerOneBehindThePreamble(t *testing.T) {
	var docker, podman string
	for _, m := range measured {
		switch m.ID {
		case "success 0.33, docker":
			docker = m.Stderr
		case "success, podman":
			podman = m.Stderr
		}
	}
	if docker == "" || podman != measuredPodmanPreamble+docker {
		t.Errorf("the Podman success text is not the Docker one behind the preamble:\n%q\n%q", docker, podman)
	}
}

// The long line of the engine's information is long (probe section 4: "one very long line"), so a
// classifier that took the first `Command Output:` line for the cause would show it.
func TestTheDockerInfoLineIsLong(t *testing.T) {
	if got := len(measuredDockerInfoLine()); got < 4096 {
		t.Errorf("the filler line is %d bytes, want >= 4096", got)
	}
}
