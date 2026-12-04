package kind

import (
	"strings"

	"github.com/anthnel/devdesk/internal/engine"
)

// The creation whose host port is held, on the four configurations (docker 29.10.1 and 28.5.2,
// podman 6.2.1 and 5.8.11 rootless; kind 0.33.0 and 0.32.0): the complete stderr, as the dated
// note docs/measurements/2026-12-04-cluster-port-taken.md reproduces it. The identifiers of 64
// hexadecimal characters are the placeholder `<64hex>` in the note and in the templates below, and
// are replaced by one test value in the text the classifier reads (withTestIDs); the anchors keep
// the placeholder, so each one is the whole text of the note, byte for byte.

const portTakenFile = "../../docs/measurements/2026-12-04-cluster-port-taken.md"

// measuredPortHeldHex is the value that stands for every `<64hex>` of the note.
var measuredPortHeldHex = strings.Repeat("0123456789abcdef", 4)

func withTestIDs(template string) string {
	return strings.ReplaceAll(template, "<64hex>", measuredPortHeldHex)
}

const (
	measuredPortHeldDockerN = "Creating cluster \"ddprobe-pt-1\" ...\n" +
		" \u2022 Ensuring node image (kindest/node:v1.37.0) \U0001f5bc\ufe0f  ...\n" +
		" \u2713 Ensuring node image (kindest/node:v1.37.0) \U0001f5bc\ufe0f\n" +
		" \u2022 Preparing nodes \U0001f4e6   ...\n" +
		" \u2717 Preparing nodes \U0001f4e6 \n" +
		"Deleted nodes: [\"ddprobe-pt-1-control-plane\"]\n" +
		"ERROR: failed to create cluster: command \"docker run --name ddprobe-pt-1-control-plane --hostname ddprobe-pt-1-control-plane --label io.x-k8s.kind.role=control-plane --privileged --security-opt seccomp=unconfined --security-opt apparmor=unconfined --tmpfs /tmp --tmpfs /run --volume /var --volume /lib/modules:/lib/modules:ro -e KIND_EXPERIMENTAL_CONTAINERD_SNAPSHOTTER --detach --tty --label io.x-k8s.kind.cluster=ddprobe-pt-1 --net kind --restart=on-failure:1 --init=false --cgroupns=private --publish=127.0.0.1:18081:30081/TCP --publish=127.0.0.1:45445:6443/TCP -e KUBECONFIG=/etc/kubernetes/admin.conf kindest/node:v1.37.0@sha256:<64hex>\" failed with error: exit status 125\n" +
		"\n" +
		"Command Output: <64hex>\n" +
		"docker: Error response from daemon: failed to set up container networking: driver failed programming external connectivity on endpoint ddprobe-pt-1-control-plane (<64hex>): failed to bind host port 127.0.0.1:18081/tcp: address already in use\n" +
		"\n" +
		"Run 'docker run --help' for more information\n"

	measuredPortHeldDockerN1 = "Creating cluster \"ddprobe-pt-1\" ...\n" +
		" \u2022 Ensuring node image (kindest/node:v1.36.1) \U0001f5bc  ...\n" +
		" \u2713 Ensuring node image (kindest/node:v1.36.1) \U0001f5bc\n" +
		" \u2022 Preparing nodes \U0001f4e6   ...\n" +
		" \u2717 Preparing nodes \U0001f4e6 \n" +
		"Deleted nodes: [\"ddprobe-pt-1-control-plane\"]\n" +
		"ERROR: failed to create cluster: command \"docker run --name ddprobe-pt-1-control-plane --hostname ddprobe-pt-1-control-plane --label io.x-k8s.kind.role=control-plane --privileged --security-opt seccomp=unconfined --security-opt apparmor=unconfined --tmpfs /tmp --tmpfs /run --volume /var --volume /lib/modules:/lib/modules:ro -e KIND_EXPERIMENTAL_CONTAINERD_SNAPSHOTTER --detach --tty --label io.x-k8s.kind.cluster=ddprobe-pt-1 --net kind --restart=on-failure:1 --init=false --cgroupns=private --publish=127.0.0.1:18081:30081/TCP --publish=127.0.0.1:38831:6443/TCP -e KUBECONFIG=/etc/kubernetes/admin.conf kindest/node:v1.36.1@sha256:<64hex>\" failed with error: exit status 125\n" +
		"\n" +
		"Command Output: <64hex>\n" +
		"docker: Error response from daemon: failed to set up container networking: driver failed programming external connectivity on endpoint ddprobe-pt-1-control-plane (<64hex>): failed to bind host port for 127.0.0.1:18081:172.18.0.2:30081/tcp: address already in use\n" +
		"\n" +
		"Run 'docker run --help' for more information\n"

	measuredPortHeldPodmanN = "Creating cluster \"ddprobe-pt-1\" ...\n" +
		" \u2022 Ensuring node image (kindest/node:v1.37.0) \U0001f5bc\ufe0f  ...\n" +
		" \u2713 Ensuring node image (kindest/node:v1.37.0) \U0001f5bc\ufe0f\n" +
		" \u2022 Preparing nodes \U0001f4e6   ...\n" +
		" \u2717 Preparing nodes \U0001f4e6 \n" +
		"Deleted nodes: [\"ddprobe-pt-1-control-plane\"]\n" +
		"ERROR: failed to create cluster: command \"podman run --name ddprobe-pt-1-control-plane --hostname ddprobe-pt-1-control-plane --label io.x-k8s.kind.role=control-plane --privileged --tmpfs /tmp --tmpfs /run --volume <64hex>:/var:suid,exec,dev --volume /lib/modules:/lib/modules:ro -e KIND_EXPERIMENTAL_CONTAINERD_SNAPSHOTTER --detach --tty --net kind --label io.x-k8s.kind.cluster=ddprobe-pt-1 -e container=podman --cgroupns=private --device /dev/fuse --publish=127.0.0.1:18081:30081/tcp --publish=127.0.0.1:34469:6443/tcp -e KUBECONFIG=/etc/kubernetes/admin.conf docker.io/kindest/node@sha256:<64hex>\" failed with error: exit status 126\n" +
		"\n" +
		"Command Output: Error: rootlessport listen tcp 127.0.0.1:18081: bind: address already in use\n"

	measuredPortHeldPodmanN1 = "Creating cluster \"ddprobe-pt-1\" ...\n" +
		" \u2022 Ensuring node image (kindest/node:v1.36.1) \U0001f5bc  ...\n" +
		" \u2713 Ensuring node image (kindest/node:v1.36.1) \U0001f5bc\n" +
		" \u2022 Preparing nodes \U0001f4e6   ...\n" +
		" \u2717 Preparing nodes \U0001f4e6 \n" +
		"Deleted nodes: [\"ddprobe-pt-1-control-plane\"]\n" +
		"ERROR: failed to create cluster: command \"podman run --name ddprobe-pt-1-control-plane --hostname ddprobe-pt-1-control-plane --label io.x-k8s.kind.role=control-plane --privileged --tmpfs /tmp --tmpfs /run --volume <64hex>:/var:suid,exec,dev --volume /lib/modules:/lib/modules:ro -e KIND_EXPERIMENTAL_CONTAINERD_SNAPSHOTTER --detach --tty --net kind --label io.x-k8s.kind.cluster=ddprobe-pt-1 -e container=podman --cgroupns=private --device /dev/fuse --publish=127.0.0.1:18081:30081/tcp --publish=127.0.0.1:42763:6443/tcp -e KUBECONFIG=/etc/kubernetes/admin.conf docker.io/kindest/node@sha256:<64hex>\" failed with error: exit status 126\n" +
		"\n" +
		"Command Output: Error: rootlessport listen tcp 127.0.0.1:18081: bind: address already in use\n"
)

// measuredPortHeld are the four texts. Docker prints the identifier of the container it created on
// the `Command Output:` line and its refusal on the next line; Podman prints its refusal on the
// `Command Output:` line.
var measuredPortHeld = func() []measuredText {
	entry := func(id, engineName, preamble, template, section string) measuredText {
		return measuredText{
			ID: id, Source: "2026-12-04 note, " + section, Engine: engineName, File: portTakenFile,
			Anchors: []string{preamble + template},
			Stderr:  preamble + withTestIDs(template), Exit: 1,
		}
	}
	return []measuredText{
		entry("port held, docker 29.10.1", engine.Docker, measuredDockerProviderLine, measuredPortHeldDockerN, "Docker"),
		entry("port held, docker 28.5.2", engine.Docker, measuredDockerProviderLine, measuredPortHeldDockerN1, "Docker"),
		entry("port held, podman 6.2.1", engine.Podman, measuredPodmanPreamble, measuredPortHeldPodmanN, "Podman"),
		entry("port held, podman 5.8.11", engine.Podman, measuredPodmanPreamble, measuredPortHeldPodmanN1, "Podman"),
	}
}()
