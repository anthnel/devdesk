package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// ErrInvalidNodeKubeconfig is returned by the reads inside a node for a kubeconfig path that is not absolute, holds a
// character outside [A-Za-z0-9._/-], starts with a dash or is too long. It never holds the value.
var ErrInvalidNodeKubeconfig = errors.New("invalid node kubeconfig path")

const (
	// probeTimeout bounds one probe: a node that stops answering must not hold the wait for the API server
	// for good. A shorter deadline of the caller wins.
	probeTimeout = 10 * time.Second
	// maxNodeKubeconfigPath is far longer than any path inside a node.
	maxNodeKubeconfigPath = 255
)

// ErrNoAPIServerVersion is returned by ReadAPIServerVersion when the answer holds no release version. It never
// holds the answer.
var ErrNoAPIServerVersion = errors.New("no version in the answer of the API server")

// maxVersionAnswer is far longer than the answer of /version.
const maxVersionAnswer = 16 << 10

// releaseVersionRE is the gitVersion of a release: no pre-release, no build suffix.
var releaseVersionRE = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

// nodeKubeconfigRE is an absolute path of plain characters. A leading "/" means it cannot read as an option.
var nodeKubeconfigRE = regexp.MustCompile(`^/[A-Za-z0-9._/-]*$`)

// ProbeAPIReady asks `get --raw /readyz` of the API server from inside its node (see getFromNode): ready is
// true only for exit 0 with stdout "ok" (after a trim). It runs INSIDE the node, with the client and the
// credentials the node already holds, so nothing leaves it and no port of the host is involved: a connection to
// the published port proves nothing (the engine's proxy accepts it before the API server listens), and a
// handshake from the host needs a CA DevDesk never reads (OC-70).
//
// Any other exit of a command that ran is "not yet" (false, nil): the API server is still starting, and the
// client says so in as many ways as the server has reasons. A malformed ID or kubeconfig builds nothing; an
// engine that cannot be asked returns its *UnavailableError; an ended context returns its error.
func ProbeAPIReady(ctx context.Context, id, kubeconfig string) (ready bool, err error) {
	out, failed, err := getFromNode(ctx, id, kubeconfig, "/readyz")
	if err != nil || failed != nil {
		return false, err
	}
	return strings.TrimSpace(string(out)) == "ok", nil
}

// ReadAPIServerVersion reads the gitVersion ("v1.37.0") of the API server from inside its node (OC-97), with
// the validation, the deadline and the errors of ProbeAPIReady. Unlike it, a command that fails is an error,
// and so is an answer that is too long or holds no release version (ErrNoAPIServerVersion).
func ReadAPIServerVersion(ctx context.Context, id, kubeconfig string) (string, error) {
	out, failed, err := getFromNode(ctx, id, kubeconfig, "/version")
	if err != nil {
		return "", err
	}
	if failed != nil {
		return "", wrapErr(cmdLabel("exec"), failed)
	}
	var answer struct {
		GitVersion string `json:"gitVersion"`
	}
	if len(out) > maxVersionAnswer || json.Unmarshal(out, &answer) != nil || !releaseVersionRE.MatchString(answer.GitVersion) {
		return "", fmt.Errorf("%s: %w", cmdLabel("exec"), ErrNoAPIServerVersion)
	}
	return answer.GitVersion, nil
}

// getFromNode asks `get --raw <path>` of the client of a node (see nodeKubectl for the two errors).
// path is a constant of the caller.
func getFromNode(ctx context.Context, id, kubeconfig, path string) (out []byte, failed, err error) {
	return nodeKubectl(ctx, id, kubeconfig, nil, probeTimeout, "get", "--raw", path)
}
