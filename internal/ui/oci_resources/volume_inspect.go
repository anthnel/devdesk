package ociresources

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/secretenv"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	uiviewer "github.com/anthnel/devdesk/internal/ui/viewer"
	"github.com/anthnel/devdesk/internal/viewer"
)

// OC-44 (DEVDESK-855): `enter` on a volume of the Volumes tab opens its `volume inspect` in
// the document viewer, and `esc` comes back to the tab. The view changes nothing: no
// modal, no form, no tab switch; the viewer is the router's screen.
//
// A volume's inspect is not free of secrets: `Options` holds what `volume create --opt` was
// given, and a `local` volume mounted over CIFS carries `o: "username=u,password=..."`. The
// source is therefore Maskable, with its own masker (maskVolumeOptions), and `m` reveals.

// volumeMaskedValue replaces the value of a sensitive option: one length whatever the
// secret's, the same text as the container inspect (OC-13).
const volumeMaskedValue = "********"

// errVolumeInspectFailed is what a failed read of an inspect says, for the footer and the
// log alike: the engine's own line is left out of both, as in the layers (OC-41), since an
// engine that half-answered may repeat part of the document.
var errVolumeInspectFailed = errors.New("volume inspect failed")

// errVolumeInspectUnreadable is the refusal of a document the masker could not read to its
// end. It carries nothing of the document: a syntax error would name a character of it.
var errVolumeInspectUnreadable = errors.New("the volume inspect is not a readable JSON document")

// volumeInspectSource is `volume inspect` for one volume. Volume is the full name, the one
// the engine is asked for; an anonymous volume is drawn shortened in the title only.
type volumeInspectSource struct {
	Volume string
}

func (s volumeInspectSource) Name() string {
	return "inspect · " + sharedcomponents.Printable(volumePreviewLabel(s.Volume))
}

func (s volumeInspectSource) Kind() viewer.Kind { return viewer.KindJSON }

// Load reads the document once. A failure that says something the user can act on (an engine
// that cannot be asked) keeps its typed error; any other is one constant sentence.
func (s volumeInspectSource) Load() ([]byte, error) {
	out, err := docker.InspectVolume(s.Volume)
	if err != nil {
		if _, ok := docker.UnavailableMessage(err); ok {
			return nil, err
		}
		return nil, errVolumeInspectFailed
	}
	return out, nil
}

// Mask makes the inspect Maskable.
func (s volumeInspectSource) Mask(raw []byte, matcher *secretenv.Matcher) ([]byte, int, error) {
	return maskVolumeOptions(raw, matcher)
}

// MaskLabels tells the viewer what the hidden values are called: they are options, not
// environment variables.
func (s volumeInspectSource) MaskLabels() (header, noun string) { return "Options", "option" }

// inspectSelectedVolume answers enter on the Volumes tab: it asks the router to open the
// inspect of the selected volume. The engine is not asked here but by the viewer, once, when
// it loads the source (Rule 110).
func (m Model) inspectSelectedVolume() (tea.Model, tea.Cmd) {
	if act := m.volumeInspect(); !act.Enabled() {
		return m, m.footer.Warn(act.Reason)
	}
	vol := m.getSelectedVolume()
	if !docker.IsVolumeName(vol.Name) {
		log.Printf("ERROR [oci/volumes] inspect: rejected malformed volume name %q", vol.Name)
		return m, m.footer.Error("Cannot inspect — invalid volume name")
	}
	source := volumeInspectSource{Volume: vol.Name}
	return m, func() tea.Msg { return uiviewer.OpenRequestMsg{Source: source} }
}

// volJSONFrame is one open object or array of the document being walked.
type volJSONFrame struct {
	object    bool
	key       string // the key whose value is being read, for an object
	expectKey bool   // the next string of an object is a key
}

// volTextEdit replaces raw[start:end].
type volTextEdit struct {
	start, end  int
	replacement string
}

// maskVolumeOptions replaces, in the output of `volume inspect`, the values of the sensitive
// entries of `Options`, and returns how many it replaced:
//
//   - an option whose KEY the matcher calls sensitive (`password`, `SECRET`): its whole value;
//   - in the `o` option, a comma-separated list of mount options, every `name=value` whose
//     NAME is sensitive (the matcher's, plus pass, passwd, password2 and pwd): the part after
//     the first "=", whatever case the name is in, up to the next single comma (`,,` is a
//     literal comma, part of the value); and the part after "%" of user= and username=
//     (`username=u%secret`). A run of three commas or more hides the whole option.
//
// An `Options` key that is sensitive is hidden whatever type its value has.
//
// A nil matcher applies the default patterns. Name, Mountpoint, Driver, the labels and the
// other options are left as the engine printed them: the rule is by name only, so a
// password under an ordinary name (`pw=`), or in `device` (`//user:pw@host/share`), is
// shown, and so is a label whose name is sensitive.
//
// The document is edited where it stands, as the container inspect is: only the span of each
// string that changes is rewritten, so the rest is byte for byte the engine's layout. A
// document that cannot be read to its end is refused with an error and no output: handing
// it back would show the very values this exists to hide.
func maskVolumeOptions(raw []byte, matcher *secretenv.Matcher) ([]byte, int, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	var (
		stack  []volJSONFrame
		edits  []volTextEdit
		count  int
		tokens int
	)
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, 0, errVolumeInspectUnreadable
		}
		tokens++

		if delim, ok := tok.(json.Delim); ok {
			switch delim {
			case '{', '[':
				stack = append(stack, volJSONFrame{object: delim == '{', expectKey: delim == '{'})
			default:
				stack = stack[:len(stack)-1]
				volValueDone(stack)
			}
			continue
		}

		text, isString := tok.(string)
		if n := len(stack); n > 0 && stack[n-1].object && stack[n-1].expectKey {
			stack[n-1].key, stack[n-1].expectKey = text, false
			// A sensitive key whose value is not a string (a number, an array, an object) is
			// hidden whole: nothing of it is worth showing, and it fails closed.
			if volInOptions(stack) && matcher.Sensitive(strings.TrimSpace(text)) {
				edit, ok, err := maskNonString(dec, raw)
				if err != nil {
					return nil, 0, errVolumeInspectUnreadable
				}
				if ok {
					edits = append(edits, edit)
					count++
					volValueDone(stack)
				}
			}
			continue
		}
		if isString && volInOptions(stack) {
			masked, hidden := maskOption(stack[len(stack)-1].key, text, matcher)
			if hidden > 0 {
				start, ok := volStringStart(raw, int(dec.InputOffset()))
				if !ok {
					return nil, 0, errVolumeInspectUnreadable
				}
				literal, err := volEncodeString(masked)
				if err != nil {
					return nil, 0, errVolumeInspectUnreadable
				}
				edits = append(edits, volTextEdit{start: start, end: int(dec.InputOffset()), replacement: literal})
				count += hidden
			}
		}
		volValueDone(stack)
	}
	if tokens == 0 || len(stack) != 0 {
		return nil, 0, errVolumeInspectUnreadable
	}

	var out bytes.Buffer
	last := 0
	for _, e := range edits {
		out.Write(raw[last:e.start])
		out.WriteString(e.replacement)
		last = e.end
	}
	out.Write(raw[last:])
	return out.Bytes(), count, nil
}

// volValueDone tells the enclosing object that its current value is complete, so the next
// string it reads is a key.
func volValueDone(stack []volJSONFrame) {
	if n := len(stack); n > 0 && stack[n-1].object {
		stack[n-1].expectKey = true
	}
}

// volInOptions says whether the token being read is a value of the `Options` object of a volume:
// the innermost frame is an object held under the key "Options" of the volume's own object,
// whose parent is the top-level array (or the document itself).
func volInOptions(stack []volJSONFrame) bool {
	n := len(stack)
	if n != 2 && n != 3 {
		return false
	}
	if n == 3 && stack[0].object {
		return false
	}
	return stack[n-1].object && stack[n-2].object && stack[n-2].key == "Options"
}

// maskNonString is called right after the key of an Options entry was read. When the value
// that follows is not a string, it consumes it and returns the edit that replaces it with the
// mask; for a string it reads nothing and says no, and the string path handles it.
func maskNonString(dec *json.Decoder, raw []byte) (volTextEdit, bool, error) {
	start := int(dec.InputOffset())
	for start < len(raw) && (raw[start] == ':' || raw[start] == ' ' || raw[start] == '\t' || raw[start] == '\n' || raw[start] == '\r') {
		start++
	}
	if start >= len(raw) || raw[start] == '"' {
		return volTextEdit{}, false, nil
	}
	var skipped json.RawMessage
	if err := dec.Decode(&skipped); err != nil {
		return volTextEdit{}, false, err
	}
	literal, err := volEncodeString(volumeMaskedValue)
	if err != nil {
		return volTextEdit{}, false, err
	}
	return volTextEdit{start: start, end: int(dec.InputOffset()), replacement: literal}, true, nil
}

// mountOptionSecrets are the names of mount options (the `o` option) that carry a secret
// whatever the matcher says: `pass` is the kernel's alias of `password` for CIFS, and
// `passwd`, `password2` (the second password of a CIFS mount) and `pwd` are its spellings
// elsewhere. They are added to the matcher, never replace it.
var mountOptionSecrets = []string{"pass", "passwd", "password2", "pwd"}

// mountOptionUsers are the names of the mount options whose value may carry a password after a
// percent sign (`username=user%password`, which mount.cifs accepts): the name before the `%` is
// shown, the rest is hidden.
var mountOptionUsers = []string{"user", "username"}

// maskOption returns the text of one option's value with its sensitive parts hidden, and how
// many were.
func maskOption(key, value string, matcher *secretenv.Matcher) (string, int) {
	if matcher.Sensitive(strings.TrimSpace(key)) {
		return volumeMaskedValue, 1
	}
	if !strings.EqualFold(key, "o") {
		return value, 0
	}
	return maskMountOptions(value, matcher)
}

// maskMountOptions hides the secrets of a comma-separated list of mount options, as mount.cifs
// reads it: a single comma separates two options, and a doubled one (`,,`) is a literal comma
// that belongs to the value (a password can hold one). A sensitive option's value therefore
// runs up to the next single comma. A run of three commas or more cannot be told from a literal
// comma next to a separator: the list is then hidden whole, since showing a part of it could
// show a part of a password.
func maskMountOptions(value string, matcher *secretenv.Matcher) (string, int) {
	var options []string
	var current strings.Builder
	for i := 0; i < len(value); i++ {
		if value[i] != ',' {
			current.WriteByte(value[i])
			continue
		}
		run := 1
		for i+run < len(value) && value[i+run] == ',' {
			run++
		}
		switch {
		case run >= 3:
			return volumeMaskedValue, 1
		case run == 2:
			current.WriteString(",,")
		default:
			options = append(options, current.String())
			current.Reset()
		}
		i += run - 1
	}
	options = append(options, current.String())

	hidden := 0
	for i, option := range options {
		name, optionValue, hasValue := strings.Cut(option, "=")
		if !hasValue {
			continue
		}
		bare := strings.TrimSpace(name)
		switch {
		case matcher.Sensitive(bare) || slices.ContainsFunc(mountOptionSecrets, func(n string) bool { return strings.EqualFold(n, bare) }):
			options[i] = name + "=" + volumeMaskedValue
			hidden++
		case slices.ContainsFunc(mountOptionUsers, func(n string) bool { return strings.EqualFold(n, bare) }):
			if user, _, hasPassword := strings.Cut(optionValue, "%"); hasPassword {
				options[i] = name + "=" + user + "%" + volumeMaskedValue
				hidden++
			}
		}
	}
	return strings.Join(options, ","), hidden
}

// volEncodeString writes s as a JSON string literal, without escaping HTML characters.
func volEncodeString(s string) (string, error) {
	var literal bytes.Buffer
	enc := json.NewEncoder(&literal)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return "", err
	}
	return strings.TrimSuffix(literal.String(), "\n"), nil
}

// volStringStart finds the opening quote of the string literal that ends at end (just past its
// closing quote). Inside a literal a quote is always escaped, so the first one met going
// backwards with an even run of backslashes before it is the opening one.
func volStringStart(raw []byte, end int) (int, bool) {
	if end < 2 || end > len(raw) || raw[end-1] != '"' {
		return 0, false
	}
	for i := end - 2; i >= 0; i-- {
		if raw[i] != '"' {
			continue
		}
		backslashes := 0
		for j := i - 1; j >= 0 && raw[j] == '\\'; j-- {
			backslashes++
		}
		if backslashes%2 == 0 {
			return i, true
		}
	}
	return 0, false
}
