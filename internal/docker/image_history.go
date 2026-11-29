package docker

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// ImageLayer is one line of `<engine> image history`.
type ImageLayer struct {
	// ID is the layer's ID as the engine prints it: a hexadecimal ID, or
	// "<missing>" for a layer the engine no longer holds an image for.
	ID string
	// CreatedAt is zero when the engine gave no date or one that cannot be read.
	CreatedAt time.Time
	// Size is the layer's size in bytes; meaningful only when SizeKnown.
	Size int64
	// SizeKnown is false when the engine's size could not be read: an unknown size
	// is not a zero-byte layer.
	SizeKnown bool
	// CreatedBy is the instruction that made the layer, as the engine printed it.
	CreatedBy string
}

// The bounds of what one history may make the view hold: an image has at most about 127
// layers on docker, so 1000 is a safety bound, and an instruction (a RUN with a long script)
// is cut at 16 KiB.
const (
	maxHistoryLayers  = 1000
	maxHistoryCommand = 16 * 1024
)

// errNoReadableLayer is what an output that holds text but no layer is: an engine
// that did not obey --format (the default table, an error on stdout).
var errNoReadableLayer = errors.New("no layer could be read from the output")

// ImageHistoryContext reads the layers of one image with ONE `image history`,
// newest first as the engine prints them (OC-41, DEVDESK-852).
//
// --no-trunc because the engine cuts CreatedBy at 45 characters otherwise, and
// --human=false so the size is a number of bytes a total can add up. The ID is
// validated before any argv is built: a malformed one never reaches the engine
// (ErrInvalidImageID), so it cannot land in an option position.
//
// An output with text and no readable layer is an error rather than "no layers",
// which would say something false about the image; a blank output is no layer and
// no error. Error() holds no word of the engine (readFailure).
func ImageHistoryContext(ctx context.Context, id string) ([]ImageLayer, error) {
	label := cmdLabel("image history")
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
		Args: []string{"image", "history", "--no-trunc", "--human=false", "--format", templates().ImageHistory, strings.TrimPrefix(id, "sha256:")},
		Ctx:  ctx,
	})
	if err != nil {
		return nil, readFailure(label, err)
	}
	layers := ParseImageHistory(out)
	if len(layers) == 0 && strings.TrimSpace(string(out)) != "" {
		return nil, fmt.Errorf("%s: %w", label, errNoReadableLayer)
	}
	return layers, nil
}

// historyDateLayouts are the spellings of a layer's date the parser reads, besides a
// Unix timestamp: RFC 3339 (both engines with --human=false) and Go's own time layout.
var historyDateLayouts = []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999 -0700 MST"}

// ParseImageHistory reads the output of the ImageHistory template: one layer per
// line, four tab-separated fields (ID, created, size, created by), the last one
// being the rest of the line so a tab inside a command shifts nothing. A line that
// is not a layer is left out; a date or a size that cannot be read is absent (a zero
// time, SizeKnown false), never a zero value that says something. The command is
// the engine's text, trimmed at its ends and cut at 16 KiB: cleaning it for the
// screen is the view's job. At most 1000 layers are read.
func ParseImageHistory(out []byte) []ImageLayer {
	var layers []ImageLayer
	rest := string(out)
	for rest != "" && len(layers) < maxHistoryLayers {
		var line string
		line, rest, _ = strings.Cut(rest, "\n")
		fields := strings.SplitN(strings.TrimRight(line, "\r"), "\t", 4)
		if len(fields) < 4 || strings.TrimSpace(fields[0]) == "" {
			continue
		}
		layer := ImageLayer{
			ID:        strings.TrimSpace(fields[0]),
			CreatedAt: parseLayerDate(fields[1]),
			CreatedBy: capCommand(strings.TrimSpace(fields[3])),
		}
		if size, err := strconv.ParseInt(strings.TrimSpace(fields[2]), 10, 64); err == nil && size >= 0 {
			layer.Size, layer.SizeKnown = size, true
		}
		layers = append(layers, layer)
	}
	return layers
}

// capCommand cuts an instruction longer than maxHistoryCommand on a UTF-8 boundary and ends it
// with an ellipsis. The end is what goes: whatever masking the view applies is applied to what
// is left.
func capCommand(s string) string {
	if len(s) <= maxHistoryCommand {
		return s
	}
	cut := maxHistoryCommand
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// parseLayerDate reads one date field, the zero time when it cannot be read.
func parseLayerDate(s string) time.Time {
	s = strings.TrimSpace(s)
	if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 0 {
		return time.Unix(n, 0)
	}
	for _, layout := range historyDateLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}
