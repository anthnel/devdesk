package docker

import "fmt"

// InspectVolume returns the `volume inspect` JSON of one volume, exactly as the engine
// printed it (OC-44, DEVDESK-855): no --format, so the viewer shows the engine's own
// document, and stdout only, so a warning on stderr never lands inside it.
//
// The name is validated before any argv is built, and an anonymous volume's 64 digits go
// to the engine whole. The document is never part of a failure: Options may hold a
// password (a CIFS volume), and an engine that printed it before failing must not have it
// repeated in an error, a footer or a log. An engine that cannot be asked comes back as an
// *UnavailableError (OC-24); any other failure keeps the engine's first stderr line, never
// its stdout.
func InspectVolume(name string) ([]byte, error) {
	label := cmdLabel("volume inspect")
	if !IsVolumeName(name) {
		return nil, fmt.Errorf("%s: %q is not a volume name: %w", label, name, ErrInvalidVolumeName)
	}
	if err := engineAvailable(); err != nil {
		return nil, err
	}
	out, err := dockerOutput("volume", "inspect", name)
	if err != nil {
		return nil, readFailure(label, err)
	}
	return out, nil
}
