package docker

import (
	"fmt"
	"strings"
)

// Volume represents a Docker volume
type Volume struct {
	Name       string
	Driver     string
	Mountpoint string
	// Created is the creation date as the engine's `volume ls` printed it, text the view
	// parses. Empty under Docker, whose `volume ls --format` has no such field (OC-44).
	Created string
}

// ListVolumes returns a list of Docker volumes
func ListVolumes() ([]Volume, error) {
	if err := engineAvailable(); err != nil {
		return nil, err
	}
	output, err := dockerOutput("volume", "ls", "--format", templates().VolumeLS)
	if err != nil && ClassifyUnavailable(err) == UnavailabilityUnknown {
		// The creation date was never measured on podman (OC-44, DEVDESK-963): an engine
		// that refuses the placeholder fails the whole command, which would leave the tab
		// empty. Ask once more without it; Created stays empty. An engine that cannot be
		// asked at all is not asked twice.
		if without, ok := templates().VolumeLSWithoutDate(); ok {
			output, err = dockerOutput("volume", "ls", "--format", without)
		}
	}
	if err != nil {
		return nil, readFailure(cmdLabel("volume ls"), err)
	}

	var volumes []Volume
	for _, line := range splitLines(output) {
		parts := strings.SplitN(line, "\t", 4)
		if len(parts) < 2 {
			continue
		}
		v := Volume{Name: parts[0], Driver: parts[1]}
		if len(parts) > 2 {
			v.Mountpoint = parts[2]
		}
		if len(parts) > 3 {
			v.Created = parts[3]
		}
		volumes = append(volumes, v)
	}
	return volumes, nil
}

// CreateVolume creates a Docker volume with the given name and optional driver
func CreateVolume(name, driver string) error {
	args := []string{"volume", "create"}
	if driver != "" {
		args = append(args, "--driver", driver)
	}
	args = append(args, name)
	return mutate(cmdLabel("volume create"), args...)
}

// RemoveVolume removes a Docker volume by name
func RemoveVolume(name string) error {
	if !IsVolumeName(name) {
		return fmt.Errorf("%s: %q is not a volume name: %w", cmdLabel("volume rm"), name, ErrInvalidVolumeName)
	}
	return mutate(cmdLabel("volume rm"), "volume", "rm", name)
}
