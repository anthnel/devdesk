package docker

import (
	"context"
	"strings"

	"github.com/anthnel/devdesk/internal/engine"
)

// EngineOS is the operating system of the containers an engine runs. On Docker Desktop for Windows it
// is the mode the engine is in (Linux or Windows containers). Not knowing is not a no: the zero value
// is EngineOSUnknown, and nothing is refused for it.
type EngineOS int

const (
	EngineOSUnknown EngineOS = iota
	EngineOSLinux
	EngineOSWindows
	EngineOSOther // an answer that is neither: kept as "other", never as text
)

// dockerOSTypeTemplate is the one field Docker reports the operating system of its containers in
// (`{{.OSType}}`, measured: `linux` on Docker Desktop in Linux containers mode). It is a constant of this
// file and not a field of engine.Templates: Podman has no such template (its field is nested under `.Host`
// and was never measured for this), Podman is not supported for clusters on Windows, and the table of
// templates requires one per engine.
const dockerOSTypeTemplate = "{{.OSType}}"

// ReadEngineOS asks the engine ONE `info --format {{.OSType}}`, under ctx, and keeps nothing of the
// answer but which of the four values it is: an answer that is not exactly one word (a longer text,
// several lines) is EngineOSOther, an empty one (the engine is stopped and prints the zero value) is
// unknown. Only Docker's operating system is read: for Podman the read asks nothing and answers unknown. An engine that cannot be asked is a typed
// *UnavailableError (OC-24).
func ReadEngineOS(ctx context.Context) (EngineOS, error) {
	// The engine is read once, as ReadClusterHost does: the template and the parser are one engine's.
	shape := engine.Current()
	if shape.Name != engine.Docker {
		return EngineOSUnknown, nil
	}
	if err := engineAvailable(); err != nil {
		return EngineOSUnknown, err
	}
	if err := ctx.Err(); err != nil {
		return EngineOSUnknown, wrapErr(cmdLabel("info"), err)
	}
	out, err := runner.Run(dockerCmd{Args: []string{"info", "--format", dockerOSTypeTemplate}, Ctx: ctx})
	if err != nil {
		return EngineOSUnknown, readFailure(cmdLabel("info"), err)
	}
	return parseEngineOS(string(out)), nil
}

func parseEngineOS(out string) EngineOS {
	text := strings.TrimSpace(out)
	switch {
	case text == "":
		return EngineOSUnknown
	case strings.EqualFold(text, "linux"):
		return EngineOSLinux
	case strings.EqualFold(text, "windows"):
		return EngineOSWindows
	}
	return EngineOSOther
}
