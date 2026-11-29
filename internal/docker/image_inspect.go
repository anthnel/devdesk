package docker

import (
	"context"
	"fmt"
	"strings"
)

// InspectImageContext returns the `<engine> image inspect <id>` JSON of one image (OC-42,
// DEVDESK-853): the engine's own document, one command per opening of the viewer.
//
// The ID is validated (IsImageID) before any argv is built, so a malformed one never reaches
// the engine nor an option position; the `sha256:` prefix is removed as image_history.go
// does. There is no --format: the viewer shows what the engine says. The result is stdout
// only, so a warning on stderr never lands in the document. A failure returns no byte and an
// error whose Error() holds no word of the engine and none of the document, since the document
// carries Config.Env; a classified unavailability is typed (OC-24).
func InspectImageContext(ctx context.Context, id string) ([]byte, error) {
	label := cmdLabel("image inspect")
	if !IsImageID(id) {
		return nil, fmt.Errorf("%s: %q is not an image ID: %w", label, id, ErrInvalidImageID)
	}
	if err := engineAvailable(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, wrapErr(label, err)
	}
	out, err := runner.Run(dockerCmd{
		Args: []string{"image", "inspect", strings.TrimPrefix(id, "sha256:")},
		Ctx:  ctx,
	})
	if err != nil {
		// An engine that could not be asked is typed (OC-24) and may log its redacted cause.
		// Any other failure keeps no line of the engine at all, not even in LogText: its stderr
		// can repeat what the document holds (Config.Env), and the viewer logs LogText.
		if ClassifyUnavailable(err) != UnavailabilityUnknown {
			return nil, readFailure(label, err)
		}
		return nil, wrapErr(label, err)
	}
	return out, nil
}
