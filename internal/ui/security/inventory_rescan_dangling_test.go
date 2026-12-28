package security

import (
	"errors"
	"testing"

	"github.com/anthnel/devdesk/internal/cache"
)

// DEVDESK-975, DEVDESK-1083. A key with no tag and no digest (`nginx`, `<none>`) is the name an
// untagged image is listed under, shared by every one of them. Neither the scanner nor the engine
// can be given it: both read it as `nginx:latest`, another image. The rescan goes through the ID
// the entry records (inventory_untagged_test.go), and when it records none nothing is scanned and
// nothing is recorded.

func TestARescanOfADanglingKeyThatRecordsNoIDScansAndRecordsNothing(t *testing.T) {
	for _, name := range []string{"nginx", "<none>", "registry.example.com:5000/team/app"} {
		t.Run(name, func(t *testing.T) {
			isolateHome(t)
			installFakeTrivy(t)
			asked := resolvingImageIDs(t, func(string) (string, error) { return rescanImageA, nil })

			finished := rescanImageMsg(t, name)

			if finished.Err == nil {
				t.Error("the rescan of a key that names no single image succeeded")
			}
			if len(*asked) != 0 {
				t.Errorf("the engine was asked what %v names: it would answer for the :latest tag", *asked)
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
