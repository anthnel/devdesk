package ociresources

import (
	"log"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/imagepull"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-49 (DEVDESK-860): `N` on the Images tab asks what to do with the image, Run container
// (the launch form, unchanged) or Add tag (`tag <image ID> <reference>`, a second name for the
// same image). Nothing here reaches the engine before the user submits a reference: the
// overwrite check reads the list the view holds, and the `tag` itself is a Cmd (Rule 110).

const (
	tagChoiceRun    = 0
	tagChoiceAddTag = 1

	tagRunLabel    = "Run container"
	tagAddTagLabel = "Add tag"

	// tagFieldKey is the validation key of the reference field.
	tagFieldKey = "reference"

	tagDigestRefusal    = "A tag cannot hold a digest"
	tagLowercaseRefusal = "A repository name must be lowercase"
	tagAlreadyText      = "This image already has this tag"
	tagFailedText       = "Failed to add the tag — check logs"

	// tagModalChrome is what the modals take around their text: the border (2) and the padding (4).
	tagModalChrome = 6
)

// tagStage is where the Add tag flow is.
type tagStage int

const (
	tagStageChoose  tagStage = iota // Run container, Add tag or Cancel
	tagStagePrompt                  // the reference field
	tagStageConfirm                 // the reference is a tag another image carries
)

// tagFlow is the flow `N` opens on an image. The image is frozen when `N` is pressed: a
// refresh that moves the cursor while the question or the prompt is open changes nothing
// about what is tagged.
type tagFlow struct {
	stage tagStage
	image docker.Image
	// modal is the question of the first stage, or the overwrite confirmation of the third.
	modal      *sharedcomponents.ChoiceModal
	input      textinput.Model
	validation sharedcomponents.Validation
	marks      sharedcomponents.InvalidMarks
	// note is the Info line of a reference the image already carries, derived on every frame
	// and dropped by the next edit.
	note string
	// ref is the reference held back by the overwrite confirmation, as typed.
	ref string
}

// ImageTagCompleteMsg is the answer of the `tag` an Add tag started. The router hands it to
// this view wherever the user is (DEVDESK-953): it ends no wait of its own, but the list must
// be read again and a failure said, whichever screen the user is on.
type ImageTagCompleteMsg struct {
	Err error
}

// tagImageCmd tags the image off Update (Rule 110): id and ref are plain values copied before.
func tagImageCmd(id, ref string) tea.Cmd {
	return func() tea.Msg {
		return ImageTagCompleteMsg{Err: docker.TagImage(id, ref)}
	}
}

// openImageChoice freezes the selected image and asks what to do with it.
func (m Model) openImageChoice() (tea.Model, tea.Cmd) {
	img := m.getSelectedImage()
	if img == nil {
		return m, nil
	}
	m.tag = &tagFlow{stage: tagStageChoose, image: *img}
	m.tag.modal = newTagChoiceModal(m.tag.image, m.width)
	return m, nil
}

// newTagChoiceModal is the question of `N`: Run container (the focus, it destroys nothing),
// Add tag, Cancel. width is the terminal's; 0 leaves the text as it is.
func newTagChoiceModal(img docker.Image, width int) *sharedcomponents.ChoiceModal {
	text := "What do you want to do with " + sharedcomponents.Printable(imageLabel(img)) + "?"
	return sharedcomponents.NewChoiceModal("Image", wrapText(text, tagWrapLimit(width), 0), tagRunLabel, tagAddTagLabel).Safe()
}

// tagWrapLimit is the width the text of a modal wraps at: 0 (no wrapping) without a width.
func tagWrapLimit(width int) int {
	if width <= 0 {
		return 0
	}
	return max(width-tagModalChrome, 16)
}

// newTagOverwriteModal asks before a tag another image carries moves to this one. Cancel is
// the default (Rule 104): the other image loses the name.
func newTagOverwriteModal(ref string, width int) *sharedcomponents.ChoiceModal {
	limit := tagWrapLimit(width)
	text := wrapPath(sharedcomponents.Printable(ref), limit) + "\n" +
		wrapText("is a tag of another image. It moves to this one, and the other image loses it.", limit, 0)
	return sharedcomponents.NewChoiceModal("Replace tag", text, "Move tag")
}

// handleTagChoicePicked answers the buttons of the question and of the confirmation.
func (m Model) handleTagChoicePicked(msg sharedcomponents.ChoiceModalPickedMsg) (tea.Model, tea.Cmd) {
	t := m.tag
	if t.stage == tagStageConfirm {
		return m.startTag(t.ref)
	}
	if msg.Index == tagChoiceRun {
		m.tag = nil
		return m, fetchImageExposedPortsCmd(launchRef(t.image))
	}
	t.stage = tagStagePrompt
	t.modal = nil
	t.input = newTagInput(m.width)
	// Like the other forms of this view, the cursor is focused and does not blink: the blink
	// command would be one more timer the view has to carry and every test has to wait for.
	_ = t.input.Focus()
	return m, nil
}

// handleTagChoiceCancelled drops the flow: nothing was tagged.
func (m Model) handleTagChoiceCancelled() (tea.Model, tea.Cmd) {
	m.tag = nil
	return m, nil
}

// routeChoicePicked sends a modal answer to the flow that asked: the tag flow when one is
// open, the held launch (OC-20, OC-21) otherwise. The two never coexist.
func (m Model) routeChoicePicked(msg sharedcomponents.ChoiceModalPickedMsg) (tea.Model, tea.Cmd) {
	if m.tag != nil {
		return m.handleTagChoicePicked(msg)
	}
	return m.handleMountChoicePicked()
}

// routeChoiceCancelled is routeChoicePicked for Cancel and esc.
func (m Model) routeChoiceCancelled() (tea.Model, tea.Cmd) {
	if m.tag != nil {
		return m.handleTagChoiceCancelled()
	}
	return m.handleMountChoiceCancelled()
}

// newTagInput is the empty reference field, sized for the terminal.
func newTagInput(width int) textinput.Model {
	in := textinput.New()
	in.CharLimit = 512
	in.Placeholder = "name:tag"
	theme.StyleTextInput(&in)
	if width > 0 {
		in.SetWidth(min(max(width-30, 20), 60))
	}
	return in
}

// handleTagKey gives the keyboard to the flow: the modals take their own keys, and the prompt
// takes every key but enter and esc as text (a shortcut letter is a character in a field, Rule 111).
func (m Model) handleTagKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	t := m.tag
	if t.stage != tagStagePrompt {
		var cmd tea.Cmd
		t.modal, cmd = t.modal.Update(msg)
		return m, cmd
	}
	switch msg.String() {
	case "esc":
		m.tag = nil
		return m, nil
	case "enter":
		return m.submitTag()
	}
	t.edit(msg)
	return m, nil
}

// edit gives a message to the reference field and revalidates once a submit was refused. The
// command the field answers with only restarts its cursor blink, which this prompt does not
// run (see handleTagChoicePicked): dropping it keeps a keystroke from arming a timer.
func (t *tagFlow) edit(msg tea.Msg) {
	t.input, _ = t.input.Update(msg)
	t.note = ""
	t.validation.Revalidate(tagErrors(t.input.Value()))
	t.marks.Sync(tagFieldKey, &t.input, t.validation.Invalid(tagFieldKey))
}

// tagErrors is the one validation of a reference typed in the prompt: the shared rule of
// imagepull, then the one thing a tag cannot be, a digest (the engine would read it as a
// source, not a name).
func tagErrors(ref string) []sharedcomponents.FieldError {
	if err := imagepull.ValidateReference(ref); err != nil {
		return []sharedcomponents.FieldError{{Key: tagFieldKey, Text: err.Error()}}
	}
	if strings.Contains(ref, "@") {
		return []sharedcomponents.FieldError{{Key: tagFieldKey, Text: tagDigestRefusal}}
	}
	// The engine refuses an upper-case repository name; the host and the tag may hold capitals.
	name, _ := splitReferenceTag(ref)
	if _, path := splitHost(name); path != strings.ToLower(path) {
		return []sharedcomponents.FieldError{{Key: tagFieldKey, Text: tagLowercaseRefusal}}
	}
	return nil
}

// submitTag validates the reference, then tags, or asks, or says the image has it already.
func (m Model) submitTag() (tea.Model, tea.Cmd) {
	t := m.tag
	ref := t.input.Value()
	ok := t.validation.Submit(tagErrors(ref))
	t.marks.Sync(tagFieldKey, &t.input, t.validation.Invalid(tagFieldKey))
	if !ok {
		return m, nil
	}
	same, other := m.tagCarriers(t.image.ID, ref)
	switch {
	case same:
		t.note = tagAlreadyText
		return m, nil
	case other:
		t.stage, t.ref = tagStageConfirm, ref
		t.modal = newTagOverwriteModal(ref, m.width)
		return m, nil
	}
	return m.startTag(ref)
}

// startTag closes the flow and runs the tag on the frozen image.
func (m Model) startTag(ref string) (tea.Model, tea.Cmd) {
	id := m.tag.image.ID
	m.tag = nil
	return m, tagImageCmd(id, ref)
}

// handleImageTagComplete says a failure, or reads the list again: the table shows the alias
// as a second row of the same ID. A success is silent (OC-34: creations are).
func (m Model) handleImageTagComplete(msg ImageTagCompleteMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		log.Printf("ERROR [oci_resources] tag image: %s", docker.LogText(msg.Err))
		if text, ok := docker.UnavailableMessage(msg.Err); ok {
			return m, m.footer.Error(text)
		}
		return m, m.footer.Error(tagFailedText)
	}
	return m, fetchImages()
}

// tagCarriers reports what the list in memory says about ref: whether the image id already
// carries it, and whether another image does. A row with no repository or no tag carries
// nothing (`orphan:<none>` is not `orphan:latest`).
func (m Model) tagCarriers(id, ref string) (same, other bool) {
	engineName := engine.Current().Name
	want := canonicalReference(ref, engineName)
	for _, img := range m.images {
		if img.Repository == "" || img.Repository == "<none>" || img.Tag == "" || img.Tag == "<none>" {
			continue
		}
		if canonicalReference(img.Repository+":"+img.Tag, engineName) != want {
			continue
		}
		if strings.TrimPrefix(img.ID, "sha256:") == strings.TrimPrefix(id, "sha256:") {
			same = true
		} else {
			other = true
		}
	}
	return same, other
}

// splitReferenceTag cuts a reference into its name and its tag, `latest` when none is written (the port
// of a registry host is not a tag).
func splitReferenceTag(ref string) (name, tag string) {
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		return ref[:i], ref[i+1:]
	}
	return ref, "latest"
}

// splitHost cuts a name into its registry host and the repository path. The first segment is
// a host when it holds a dot or a colon, or is `localhost`; otherwise there is none.
func splitHost(name string) (host, path string) {
	first, rest, found := strings.Cut(name, "/")
	if found && (strings.ContainsAny(first, ".:") || first == "localhost") {
		return first, rest
	}
	return "", name
}

// canonicalReference is the form two spellings of one name share on the engine in use: the tag
// `latest` when none is written, the host in lower case, and Docker Hub's `docker.io/library/<x>`,
// `docker.io/<x>` and `library/<x>` as `<x>` (Podman lists `docker.io/library/nginx`).
//
// Podman qualifies a name that has no registry host with `localhost/` (`web:dev` is listed as
// `localhost/web:dev`, the measurement of docs/measurements/2026-11-28-container-usage-shapes.md),
// so on Podman a name with no host gets it, and is no longer Docker Hub's: `nginx` is
// `localhost/nginx`, not `docker.io/library/nginx`. Other aliases of a host (`index.docker.io`,
// `registry-1.docker.io`) are not folded, and neither is Podman's registries.conf: the engine
// decides, and moves the tag without a question.
func canonicalReference(ref, engineName string) string {
	name, tag := splitReferenceTag(ref)
	host, path := splitHost(name)
	switch {
	case host != "":
		name = strings.ToLower(host) + "/" + path
	case engineName == engine.Podman:
		name = "localhost/" + path
	}
	name = strings.TrimPrefix(name, "docker.io/")
	name = strings.TrimPrefix(name, "library/")
	return name + ":" + tag
}

// tagStatus is the footer line while the prompt is open: the error of the reference (Rule 140,
// derived on every frame, no timer), or the note that the image has the tag already.
func (m Model) tagStatus() (sharedcomponents.Status, bool) {
	if m.tag == nil || m.tag.stage != tagStagePrompt {
		return sharedcomponents.Status{}, false
	}
	if st := m.tag.validation.Status(); st.Text != "" {
		return st, true
	}
	if m.tag.note != "" {
		return sharedcomponents.Status{Text: m.tag.note, Level: sharedcomponents.LevelInfo}, true
	}
	return sharedcomponents.Status{}, false
}

// resizeTag wraps the modals again for a new width (the focus goes back to its default) and
// resizes the field.
func (m *Model) resizeTag(width int) {
	t := m.tag
	if t == nil {
		return
	}
	switch t.stage {
	case tagStageChoose:
		t.modal = newTagChoiceModal(t.image, width)
	case tagStageConfirm:
		t.modal = newTagOverwriteModal(t.ref, width)
	case tagStagePrompt:
		t.input.SetWidth(min(max(width-30, 20), 60))
	}
}

// renderTag draws the flow: the question or the confirmation, or the prompt, centered.
func (m Model) renderTag() string {
	t := m.tag
	if t.stage != tagStagePrompt {
		return m.placeModal(t.modal.View())
	}
	limit := tagWrapLimit(m.width)
	var b strings.Builder
	b.WriteString(theme.TitleStyle.Render("Add tag"))
	b.WriteString("\n\n")
	b.WriteString(wrapText("Give "+sharedcomponents.Printable(imageLabel(t.image))+" another name.", limit, 0))
	b.WriteString("\n\n")
	b.WriteString(theme.KeyStyle.Render(theme.IconCircleSmall+" Reference "+theme.IconChevronRight+" ") + t.input.View())
	b.WriteString("\n")
	box := lipgloss.NewStyle().
		Background(theme.ColorBackground).
		Foreground(theme.ColorText).
		Border(lipgloss.NormalBorder()).
		BorderForeground(theme.ColorSecondary).
		BorderBackground(theme.ColorBackground).
		Padding(1, 2).
		Render(b.String())
	return m.placeModal(box)
}
