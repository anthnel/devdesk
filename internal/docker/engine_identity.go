package docker

import (
	"context"
	"fmt"
	"strings"

	"github.com/anthnel/devdesk/internal/engine"
)

// Identity is what the engine in use says about itself.
type Identity struct {
	// Version is the client version; for Docker it is the server's too, the two having to agree.
	Version  string
	Rootless bool
}

// EngineIdentity asks the engine in use two questions, its version and whether it runs rootless, and
// nothing else. It reads stdout only and does not change which engine is in use. The contracts of the
// engine and of the cluster tool both read the engine through it, so the questions are spelled once and
// a package that must not spell an engine argv (guards G2 and G3) can still ask them. It is reserved for the
// contracts: no production code calls it. A failure is built like the one of any read (readFailure): an engine
// that could not be asked is a *UnavailableError, and what the engine printed on stderr is in LogText() only,
// never in Error().
func EngineIdentity(ctx context.Context) (Identity, error) {
	if err := ctx.Err(); err != nil {
		return Identity{}, err
	}
	name := engine.Current().Name
	versionArgs, modeArgs := identityArgs(name)
	out, err := runner.Run(dockerCmd{Args: versionArgs, Ctx: ctx})
	if err != nil {
		return Identity{}, readFailure(cmdLabel("version"), err)
	}
	version, err := identityVersion(name, string(out))
	if err != nil {
		return Identity{}, err
	}
	out, err = runner.Run(dockerCmd{Args: modeArgs, Ctx: ctx})
	if err != nil {
		return Identity{}, readFailure(cmdLabel("info"), err)
	}
	rootless, err := identityRootless(name, string(out))
	if err != nil {
		return Identity{}, err
	}
	return Identity{Version: version, Rootless: rootless}, nil
}

// identityArgs are the two questions, in the form of the engine called name.
func identityArgs(name string) (version, mode []string) {
	if name == engine.Docker {
		return []string{"version", "--format", "{{.Client.Version}} {{.Server.Version}}"},
			[]string{"info", "--format", "{{json .SecurityOptions}}"}
	}
	return []string{"version", "--format", "{{.Client.Version}}"},
		[]string{"info", "--format", "{{.Host.Security.Rootless}}"}
}

// identityVersion reads the answer to the version question: Docker's client and server versions, which
// must be equal, or Podman's single version.
func identityVersion(name, out string) (string, error) {
	fields := strings.Fields(out)
	if name == engine.Docker {
		if len(fields) != 2 {
			return "", fmt.Errorf("docker version output %q: want the client and the server version", out)
		}
		if fields[0] != fields[1] {
			return "", fmt.Errorf("docker client and server differ: %s and %s", fields[0], fields[1])
		}
		return fields[0], nil
	}
	if len(fields) != 1 {
		return "", fmt.Errorf("%s version output %q: want one version", name, out)
	}
	return fields[0], nil
}

// identityRootless reads the answer to the mode question: Docker lists name=rootless among its security
// options when it runs rootless, Podman says true or false.
func identityRootless(name, out string) (bool, error) {
	out = strings.TrimSpace(out)
	if name == engine.Docker {
		return strings.Contains(out, "name=rootless"), nil
	}
	switch out {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, fmt.Errorf("%s info output %q: want true or false", name, out)
}
