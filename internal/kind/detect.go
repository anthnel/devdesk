package kind

import (
	"context"
	"path/filepath"
	"regexp"

	"github.com/anthnel/devdesk/internal/cluster"
)

// versionPattern reads a v?MAJOR.MINOR.PATCH that does not follow a letter or a digit
// ("go1.25.1" is not a version of the tool).
var versionPattern = regexp.MustCompile(`(?:^|[^0-9A-Za-z.])v?(\d{1,4}\.\d{1,4}\.\d{1,4})`)

// parseVersion reads the first version of the output of `version`, "0.33.0", or "" when it
// holds none. The exact output is not measured (OC-58 left it for the probe of Q1): no class
// and no decision rests on more than a version somewhere in stdout.
func parseVersion(stdout []byte) string {
	if m := versionPattern.FindSubmatch(stdout); m != nil {
		return string(m[1])
	}
	return ""
}

// Detect finds the tool on PATH and reads its version with one `version`. It downloads
// nothing and checks no sum. A version it cannot read is a tool that is not tested, never a
// refusal: Tool{Path, Version: ""} and no error.
func (b *Backend) Detect(ctx context.Context) (cluster.Tool, error) {
	const op = cluster.OpDetect
	if err := endedError(ctx, op, cluster.Name{}); err != nil {
		return cluster.Tool{}, err
	}
	if err := b.preflight(op, cluster.Name{}); err != nil {
		return cluster.Tool{}, err
	}
	path, err := findTool(op)
	if err != nil {
		return cluster.Tool{}, err
	}
	out, err := b.run(ctx, invocation{Op: op, Args: versionArgv()}, cluster.Name{})
	if err != nil {
		return cluster.Tool{}, err
	}
	return cluster.Tool{Path: path, Version: parseVersion(out.Stdout)}, nil
}

// findTool is the absolute path of the tool on PATH, or ClassToolNotFound.
func findTool(op cluster.Operation) (string, error) {
	path, err := runner.LookPath()
	if err == nil {
		path, err = filepath.Abs(path)
	}
	if err != nil {
		return "", cluster.NewError(cluster.ClassToolNotFound, op, cluster.Name{}, err.Error(), err)
	}
	return path, nil
}
