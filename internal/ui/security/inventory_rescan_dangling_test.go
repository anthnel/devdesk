package security

import (
	"errors"
	"testing"

	"github.com/anthnel/devdesk/internal/cache"
)

// DEVDESK-975. A key with no tag and no digest (`nginx`, `<none>`) is the name a dangling image is
// listed under, shared by every one of them: if its ID cannot be resolved the scan cannot be tied to
// an image, and recording it would store a scan that may describe another. It is not recorded.

func TestARescanOfADanglingKeyWhoseIDCannotBeResolvedRecordsNothing(t *testing.T) {
	for _, name := range []string{"nginx", "<none>", "registry.example.com:5000/team/app"} {
		t.Run(name, func(t *testing.T) {
			isolateHome(t)
			installFakeTrivy(t)
			resolvingImageIDs(t, func(string) (string, error) { return "", errors.New("daemon not running") })

			finished := rescanImage(t, name)

			if finished.Counts.Critical != 1 {
				t.Errorf("the rescan counted %+v: the scan itself must not fail", finished.Counts)
			}
			if entry := diskImageEntry(t, name); entry != nil {
				t.Errorf("the entry %+v was recorded for a key that names no single image", entry)
			}
			if _, err := cache.LoadImageScanResult(name); err == nil {
				t.Error("the full result was stored for a key that names no single image")
			}
		})
	}
}

func TestARescanOfADanglingKeyWhoseIDIsKnownIsRecorded(t *testing.T) {
	isolateHome(t)
	installFakeTrivy(t)
	resolvingImageIDs(t, func(string) (string, error) { return rescanImageA, nil })

	rescanImage(t, "nginx")

	if entry := diskImageEntry(t, "nginx"); entry == nil || entry.ImageID != rescanImageA {
		t.Errorf("the entry is %+v, want it to record %s", entry, rescanImageA)
	}
}

// A tagged name or a digest names one image: unresolved, it is recorded with no ID as before, and a
// port in the registry host is not a tag.
func TestARescanOfANamedImageWhoseIDCannotBeResolvedIsStillRecorded(t *testing.T) {
	for _, name := range []string{"nginx:1.27", "localhost:5000/app:2", "nginx@sha256:" + "a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2"} {
		t.Run(name, func(t *testing.T) {
			isolateHome(t)
			installFakeTrivy(t)
			resolvingImageIDs(t, func(string) (string, error) { return "", errors.New("daemon not running") })

			rescanImage(t, name)

			if entry := diskImageEntry(t, name); entry == nil || entry.ImageID != "" {
				t.Errorf("the entry is %+v, want the counts with no ID", entry)
			}
		})
	}
}
