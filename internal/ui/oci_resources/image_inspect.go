package ociresources

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/inspectmask"
	"github.com/anthnel/devdesk/internal/secretenv"
	uiviewer "github.com/anthnel/devdesk/internal/ui/viewer"
	"github.com/anthnel/devdesk/internal/viewer"
)

// OC-42 (DEVDESK-853): `enter` on the Layers level opens the JSON of the image itself (`image
// inspect`) in the document viewer. The image is the one the level was opened on (m.layers.id),
// whatever row the cursor is on and whatever the table of images has become since. Update asks
// the engine nothing (Rule 110): the viewer calls Load, which reads it, once per opening.
//
// The document is Maskable, like the inspect of a container (OC-13, S9): Config.Env and
// ContainerConfig.Env, and the instructions of the build it repeats (History[].created_by,
// ContainerConfig.Cmd, Config.OnBuild), with the rules of the layers. Labels, Config.Cmd and
// Config.Entrypoint are not read: a value can sit there, and nothing says which.

// imageInspectTimeout bounds the one `image inspect` of an opening: a stuck engine ends the
// viewer's load with an error.
const imageInspectTimeout = 60 * time.Second

// imageInspectSource is `image inspect` for one image, as the viewer's source.
type imageInspectSource struct {
	// ID is the image as the level froze it; Image is how the title calls it (already printable).
	ID    string
	Image string
}

func (s imageInspectSource) Name() string { return "inspect · " + s.Image }

func (s imageInspectSource) Kind() viewer.Kind { return viewer.KindJSON }

func (s imageInspectSource) Load() ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), imageInspectTimeout)
	defer cancel()
	return docker.InspectImageContext(ctx, s.ID)
}

// Mask makes the document Maskable: the viewer keeps the bytes of Load and shows what this
// returns.
func (s imageInspectSource) Mask(raw []byte, matcher *secretenv.Matcher) ([]byte, int, error) {
	return inspectmask.Image(raw, matcher, maskInstruction)
}

// nopMarker starts the elements of a legacy build container's Cmd (`#(nop) ENV A=b`).
const nopMarker = "#(nop)"

// maskInstruction is maskLayerCommand for a text that repeats an instruction: the
// `/bin/sh -c #(nop) ...` of the history, or the bare `#(nop) ...` element of a Cmd array, which
// only lacks the shell words in front of it.
func maskInstruction(text string, matcher *secretenv.Matcher) (string, int) {
	if !strings.HasPrefix(text, nopMarker) {
		return maskLayerCommand(text, matcher)
	}
	masked, n := maskLayerCommand("/bin/sh -c "+text, matcher)
	return strings.TrimPrefix(masked, "/bin/sh -c "), n
}

// inspectLayersImage opens the inspect of the level's image in the viewer. A reveal of the
// layers ends here, as it ends when the view is left (Leave): the viewer is another screen, and
// the router keeps this view as it was.
func (m Model) inspectLayersImage() (tea.Model, tea.Cmd) {
	if m.layers.revealed {
		m.layers.revealed = false
		m.layers.rebuild(m.sensitiveMatcher())
	}
	source := imageInspectSource{ID: m.layers.id, Image: m.layers.name}
	return m, func() tea.Msg { return uiviewer.OpenRequestMsg{Source: source} }
}
