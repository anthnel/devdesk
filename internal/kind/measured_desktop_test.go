package kind

import (
	"strings"

	"github.com/anthnel/devdesk/internal/engine"
)

// The texts the cluster tool printed on native Windows with Docker Desktop, as entries of the dated
// table of measured_test.go (OC-87h, DEVDESK-987). The document is the Windows measurement
// (windowsFile): sections 1 (a host port that is held) and 6 (engine states). Same rules as the rest
// of the table: an entry is a text somebody measured, byte for byte, and what is not is said where it
// is. The identifiers of 64 hexadecimal characters of the document (a container, an endpoint, the
// digest of the node image) are one test value in the text the classifier reads (withTestIDs) and the
// anchors are the pieces of the document around them. The long JSON line of the engine information
// (section 6, `kind create`, engine stopped) is a FILLER, NOT MEASURED, as in measuredDockerInfoLine:
// the measurement holds paths of the machine and a URL in it, and only its beginning and its end are
// anchors.

const windowsFile = "../../docs/measurements/2026-12-02-cluster-windows.md"

const (
	// measuredWindowsEngineStopped is the engine's line when Docker Desktop is stopped (section 6,
	// "The engine's line": always the same, exact). The end is a message of Windows in the language
	// of the system, French here: it is kept as measured, and nothing may rest on it.
	measuredWindowsEngineStopped = "failed to connect to the docker API at npipe:////./pipe/dockerDesktopLinuxEngine; " +
		"check if the path is correct and if the daemon is running: " +
		"open //./pipe/dockerDesktopLinuxEngine: Le fichier spécifié est introuvable."

	// measuredWindowsEngineStoppedPrefix is the stable start of that line (section 6, "Stable markers").
	measuredWindowsEngineStoppedPrefix = "failed to connect to the docker API at "

	measuredWindowsListError  = "ERROR: failed to list clusters: command \"docker ps -a --filter label=io.x-k8s.kind.cluster --format '{{.Label \"io.x-k8s.kind.cluster\"}}'\" failed with error: exit status 1\n"
	measuredWindowsListAbsent = "ERROR: failed to list clusters: command \"docker ps -a --filter label=io.x-k8s.kind.cluster --format '{{.Label \"io.x-k8s.kind.cluster\"}}'\" failed with error: exec: \"docker\": executable file not found in %PATH%\n"

	measuredWindowsDeleteError = "Deleting cluster \"ddmeasure-s\" ...\n" +
		"ERROR: failed to delete cluster \"ddmeasure-s\": error listing nodes: failed to list nodes: command \"docker ps -a --filter label=io.x-k8s.kind.cluster=ddmeasure-s --format '{{.Names}}'\" failed with error: exit status 1\n"

	measuredWindowsCreateInfoAbsent = "ERROR: failed to create cluster: failed to get docker info: command \"docker info --format '{{json .}}'\" failed with error: exec: \"docker\": executable file not found in %PATH%\n"

	// measuredWindowsPortLocalized is the end of the refusal of a host port held by a Windows
	// process: a message of Windows in the language of the system (French here), kept as measured.
	measuredWindowsPortLocalized = "Une seule utilisation de chaque adresse de socket (protocole/adresse réseau/port) est habituellement autorisée."
)

// windowsPortTail ends the stderr of a creation the engine refused (section 1).
const windowsPortTail = "\n\nRun 'docker run --help' for more information\n"

// windowsPortEntry builds the entry of a creation of cluster `name` that asks for `hostPort` and
// whose refusal is `words` (the engine's line with its `docker: ` prefix, `<64hex>` where the
// document has an identifier): the document's own lines, the identifier on the `Command Output:`
// line and the digest of the image being the same test value.
func windowsPortEntry(id, source, name, hostPort, apiPort, words string) measuredText {
	head := measuredDockerProviderLine + "Creating cluster \"" + name + "\" ...\n" +
		" " + bullet + " Ensuring node image (kindest/node:v1.37.0) " + emojiImage + "  ...\n" +
		" " + tick + " Ensuring node image (kindest/node:v1.37.0) " + emojiImage + "\n" +
		" " + bullet + " Preparing nodes " + emojiNodes + "   ...\n" +
		" " + cross + " Preparing nodes " + emojiNodes + " \n" +
		"Deleted nodes: [\"" + name + "-control-plane\"]\n" +
		"ERROR: failed to create cluster: command \"docker run --name " + name + "-control-plane --hostname " + name + "-control-plane " +
		"--label io.x-k8s.kind.role=control-plane --privileged --security-opt seccomp=unconfined --security-opt apparmor=unconfined " +
		"--tmpfs /tmp --tmpfs /run --volume /var --volume /lib/modules:/lib/modules:ro -e KIND_EXPERIMENTAL_CONTAINERD_SNAPSHOTTER " +
		"--detach --tty --label io.x-k8s.kind.cluster=" + name + " --net kind --restart=on-failure:1 --init=false --cgroupns=private " +
		"--publish=127.0.0.1:" + hostPort + ":30080/TCP --publish=127.0.0.1:" + apiPort + ":6443/TCP " +
		"-e KUBECONFIG=/etc/kubernetes/admin.conf kindest/node:v1.37.0@sha256:"
	const mid = "\" failed with error: exit status 125\n\nCommand Output: "
	pieces := strings.Split(words, "<64hex>")
	anchors := []string{head, mid}
	pieces[0] = "\n" + pieces[0]
	pieces[len(pieces)-1] += windowsPortTail
	anchors = append(anchors, pieces...)
	return measuredText{
		ID: id, Source: source, Engine: engine.Docker, File: windowsFile, Exit: 1, Anchors: anchors,
		Stderr: head + measuredPortHeldHex + mid + measuredPortHeldHex + "\n" + withTestIDs(words) + windowsPortTail,
	}
}

var measuredWindows = func() []measuredText {
	docker := func(id, source, stderr string, anchors ...string) measuredText {
		return measuredText{ID: id, Source: source, Engine: engine.Docker, File: windowsFile, Anchors: anchors, Stderr: stderr, Exit: 1}
	}
	const providerLine = measuredDockerProviderLine
	table := []measuredText{
		// ── an engine that does not answer (section 6) ──────────────────────────────
		docker("windows, engine stopped, get clusters", "section 6, `kind get clusters`, engine stopped",
			providerLine+measuredWindowsListError+"\nCommand Output: "+measuredWindowsEngineStopped+"\n",
			providerLine+measuredWindowsListError+"\nCommand Output: "+measuredWindowsEngineStopped+"\n"),
		docker("windows, engine stopped, delete", "section 6, `kind delete cluster`, engine stopped (pass 2)",
			providerLine+measuredWindowsDeleteError+"\nCommand Output: "+measuredWindowsEngineStopped+"\n",
			providerLine+measuredWindowsDeleteError+"\nCommand Output: "+measuredWindowsEngineStopped+"\n"),
		docker("windows, engine stopped, create", "section 6, `kind create cluster`, engine stopped (the JSON line is a FILLER, NOT MEASURED)",
			providerLine+measuredDockerDownError+"\n"+measuredDockerInfoLine()+measuredWindowsEngineStopped+"\n",
			providerLine+measuredDockerDownError+"\nCommand Output: {\"ID\":\"\",\"Containers\":0,",
			"\"Warnings\":null}}\n"+measuredWindowsEngineStopped+"\n"),
		docker("windows, engine stopped, alone", "section 6, `docker version` and `docker info`, engine stopped: the line alone on stderr",
			measuredWindowsEngineStopped+"\n",
			"```\n"+measuredWindowsEngineStopped+"\n```"),

		// ── a client that is not there (section 6) ──────────────────────────────────
		docker("windows, client absent, get clusters", "section 6, `kind get clusters`, client absent",
			providerLine+measuredWindowsListAbsent+"\nCommand Output: \n",
			providerLine+measuredWindowsListAbsent+"\nCommand Output: \n"),
		docker("windows, client absent, create", "section 6, `kind create cluster`, client absent",
			providerLine+measuredWindowsCreateInfoAbsent+"\nCommand Output: \n",
			providerLine+measuredWindowsCreateInfoAbsent+"\nCommand Output: \n"),
	}

	// ── a host port that is held (section 1) ────────────────────────────────────────
	table = append(table,
		// Held by another cluster: the Linux words, on the line after the identifier.
		windowsPortEntry("windows, port held by a cluster", "section 1, host port already published by another cluster",
			"ddmeasure-b", "18082", "63385",
			"docker: Error response from daemon: failed to set up container networking: driver failed programming external connectivity on endpoint ddmeasure-b-control-plane (<64hex>): Bind for 127.0.0.1:18082 failed: port is already allocated"),
		// Held by a Windows process: another text, whose end is a message of Windows.
		windowsPortEntry("windows, port held by a process", "section 1, host port held by a Windows process",
			"ddmeasure-l", "18081", "63387",
			"docker: Error response from daemon: ports are not available: exposing port TCP 127.0.0.1:18081 -> 127.0.0.1:0: listen tcp4 127.0.0.1:18081: bind: "+measuredWindowsPortLocalized),
	)
	return table
}()
