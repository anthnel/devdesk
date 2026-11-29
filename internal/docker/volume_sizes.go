package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/anthnel/devdesk/internal/engine"
)

// OC-45 (DEVDESK-856): the size of each volume, read from ONE `system df -v`.
//
// `volume ls` and `volume inspect` carry no size. `system df -v` does, for every volume at
// once, but it walks the volumes' directories and can take a long time on a big machine, so it
// is read apart from the list (ListVolumes never waits for it and never fails with it) and
// under a deadline of its own.
//
// The JSON form (`--format {{json .}}`) is asked for, not the `Volumes space usage:` table:
// the table is fixed-width and would be read by offsets taken from a header. The shape read here
// is the documented one of docker/cli (an object with a `Volumes` array of `{Name, Size, ...}`,
// Size a human string such as `1.5MB`, `0B` or `N/A`); it is NOT RECORDED (no engine was
// reachable, DEVDESK-966).
//
// Podman: `podman system df -v` was never measured (OC-01), so the read says unsupported and
// asks the engine nothing.

// VolumeSizes is the size, in bytes, of the volumes `system df -v` could measure, by name. A
// volume that is not in the map has an unknown size: never zero. `0B` is a known size, present
// at 0 (the volume is really empty).
type VolumeSizes map[string]int64

// ErrVolumeSizeUnsupported is what ListVolumeSizes returns, with no engine call, for an engine
// whose per-volume size is not known to be readable (podman until OC-01 measures it).
var ErrVolumeSizeUnsupported = errors.New("volume size is not available with this engine")

// volumeSizesDeadline bounds ListVolumeSizes. A variable so a test can shorten it.
var volumeSizesDeadline = 5 * time.Second

// ListVolumeSizes reads the size of the volumes with ONE `system df -v` under a deadline of its own.
func ListVolumeSizes() (VolumeSizes, error) {
	return ListVolumeSizesContext(context.Background())
}

// ListVolumeSizesContext is ListVolumeSizes that also stops when ctx ends. The error of a read
// that ended with its context wraps context.DeadlineExceeded or context.Canceled (a killed
// process says neither), so a caller tells a slow engine from a failing one. An engine that
// cannot be asked is an *UnavailableError; a read that answered something unreadable is an
// error with no word of the engine in it.
func ListVolumeSizesContext(ctx context.Context) (VolumeSizes, error) {
	if engine.Current().Name == engine.Podman {
		return nil, ErrVolumeSizeUnsupported
	}
	if err := engineAvailable(); err != nil {
		return nil, err
	}
	label := cmdLabel("system df")
	ctx, cancel := context.WithTimeout(ctx, volumeSizesDeadline)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, wrapErr(label, err)
	}
	out, err := runner.Run(dockerCmd{Args: []string{"system", "df", "-v", "--format", "{{json .}}"}, Ctx: ctx})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, wrapErr(label, ctxErr)
		}
		return nil, readFailure(label, err)
	}
	return parseVolumeSizes(out, label)
}

// parseVolumeSizes reads the `Volumes` array of the `system df -v` object. An element that is
// not a volume with a name, or whose size is not readable, is skipped; the others are read.
// Anything that is not the object, or a `Volumes` that is not an array, is an error that does
// not quote the output.
func parseVolumeSizes(out []byte, label string) (VolumeSizes, error) {
	unreadable := fmt.Errorf("%s: unreadable output", label)
	if !bytes.HasPrefix(bytes.TrimSpace(out), []byte("{")) {
		return nil, unreadable
	}
	var df struct {
		Volumes json.RawMessage `json:"Volumes"`
	}
	if err := json.Unmarshal(out, &df); err != nil {
		return nil, unreadable
	}
	sizes := VolumeSizes{}
	volumes := bytes.TrimSpace(df.Volumes)
	if len(volumes) == 0 || bytes.Equal(volumes, []byte("null")) {
		return sizes, nil
	}
	var elements []json.RawMessage
	if volumes[0] != '[' || json.Unmarshal(volumes, &elements) != nil {
		return nil, unreadable
	}
	for _, element := range elements {
		if name, size, ok := readVolumeSize(element); ok {
			sizes[name] = size
		}
	}
	return sizes, nil
}

// readVolumeSize reads one element of the `Volumes` array: ok is false for anything but an
// object with a non-empty string Name and a readable Size.
func readVolumeSize(element json.RawMessage) (name string, size int64, ok bool) {
	var v struct {
		Name json.RawMessage `json:"Name"`
		Size json.RawMessage `json:"Size"`
	}
	var text string
	if json.Unmarshal(element, &v) != nil || json.Unmarshal(v.Name, &name) != nil || name == "" {
		return "", 0, false
	}
	if json.Unmarshal(v.Size, &text) != nil {
		return "", 0, false
	}
	size, ok = parseKnownSize(text)
	return name, size, ok
}

// parseKnownSize reads a human-readable size such as `1.5MB` or `0B`. Unlike parseSize, whose
// 0 for an unreadable text is a fallback, ok is false for `N/A`, a negative size, a text with
// no unit, a number that is not a plain decimal and a size beyond int64: those are unknown.
func parseKnownSize(s string) (int64, bool) {
	s = strings.TrimSpace(s)
	for _, unit := range sizeUnits {
		number, found := strings.CutSuffix(s, unit.suffix)
		if !found {
			continue
		}
		if number == "" || strings.Trim(number, "0123456789.") != "" {
			return 0, false
		}
		n, err := strconv.ParseFloat(number, 64)
		if err != nil {
			return 0, false
		}
		total := math.Round(n * unit.mult)
		if total < 0 || total >= math.MaxInt64 {
			return 0, false
		}
		return int64(total), true
	}
	return 0, false
}
