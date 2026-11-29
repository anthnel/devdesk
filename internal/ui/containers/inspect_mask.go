package containers

import (
	"github.com/anthnel/devdesk/internal/inspectmask"
	"github.com/anthnel/devdesk/internal/secretenv"
)

// Mask makes the inspect Maskable: the viewer keeps the bytes of Load and shows
// what this returns (OC-13, S9). The masking itself is shared with the inspect
// of an image (internal/inspectmask).
func (s inspectSource) Mask(raw []byte, matcher *secretenv.Matcher) ([]byte, int, error) {
	return inspectmask.Container(raw, matcher)
}
