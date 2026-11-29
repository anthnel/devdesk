// Package inspectmask hides the values of the sensitive variables in the JSON an engine
// prints for `inspect` (OC-13, OC-42, S9). The document is edited where it stands rather than
// decoded and encoded again: a map would reorder the keys, and the reader is looking at the
// engine's own layout. Only the span of each hidden string changes, so what is left is byte for
// byte the engine's output.
//
// Which strings are hidden depends on the document: Container reads the inspect of a container,
// Image the inspect of an image. Both share Walk.
package inspectmask

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/anthnel/devdesk/internal/secretenv"
)

// MaskedValue replaces the value of a sensitive variable in an inspect (OC-13, S9). It has one
// length whatever the secret's, since a length is a hint, and it is ASCII: a terminal, a
// clipboard and a test all treat it the same way.
const MaskedValue = "********"

// ErrUnreadable is the error of a document that could not be read to its end. It is constant on
// purpose: the syntax error of encoding/json can quote a character of the document, and the
// caller logs the error.
var ErrUnreadable = errors.New("the inspect output could not be read")

// Frame is one open object or array of the document being walked.
type Frame struct {
	// Object is true for an object, false for an array.
	Object bool
	// Key is the key whose value is being read, for an object.
	Key       string
	expectKey bool // the next string of an object is a key
	afterFlag bool // array only: the previous element was -e or --env
	pending   int  // array only: how many elements after a `|N` are still build assignments
}

// Replacer is asked about every string value of the document, and every other scalar of an
// array (isString false, text empty), with the open frames: the last is the one the value is an
// element or a value of. It returns the text that replaces the string and how many values it
// hides; zero leaves the string as it is.
type Replacer func(stack []Frame, text string, isString bool) (replacement string, hidden int)

// textEdit replaces raw[start:end].
type textEdit struct {
	start, end  int
	replacement string
}

// Walk reads raw as one JSON document and returns it with every string the replacer asks to
// change replaced, and how many values were hidden in all. The replacement is encoded again, so
// a text that was written with escapes (é, a surrogate pair) comes back as the characters
// themselves.
//
// A document that cannot be read to its end is refused with an error and no output: handing it
// back unchanged would show the very values this exists to hide.
func Walk(raw []byte, replace Replacer) ([]byte, int, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	var (
		stack  []Frame
		edits  []textEdit
		tokens int
		hidden int
	)
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, 0, ErrUnreadable
		}
		tokens++

		if delim, ok := tok.(json.Delim); ok {
			switch delim {
			case '{', '[':
				stack = append(stack, Frame{Object: delim == '{', expectKey: delim == '{'})
			default:
				stack = stack[:len(stack)-1]
				valueDone(stack)
			}
			continue
		}

		text, isString := tok.(string)
		if n := len(stack); n > 0 && stack[n-1].Object && stack[n-1].expectKey {
			stack[n-1].Key, stack[n-1].expectKey = text, false
			continue
		}
		if replacement, n := replace(stack, text, isString); n > 0 {
			end := int(dec.InputOffset())
			start, ok := stringStart(raw, end)
			if !ok {
				return nil, 0, ErrUnreadable
			}
			literal, err := encodeString(replacement)
			if err != nil {
				return nil, 0, ErrUnreadable
			}
			edits = append(edits, textEdit{start: start, end: end, replacement: literal})
			hidden += n
		}
		valueDone(stack)
	}
	if tokens == 0 {
		return nil, 0, ErrUnreadable
	}
	if len(stack) != 0 {
		return nil, 0, ErrUnreadable
	}

	var out bytes.Buffer
	last := 0
	for _, e := range edits {
		out.Write(raw[last:e.start])
		out.WriteString(e.replacement)
		last = e.end
	}
	out.Write(raw[last:])
	return out.Bytes(), hidden, nil
}

// encodeString is s as a JSON string literal, with no HTML escaping.
func encodeString(s string) (string, error) {
	var literal bytes.Buffer
	enc := json.NewEncoder(&literal)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return "", err
	}
	return strings.TrimSuffix(literal.String(), "\n"), nil
}

// valueDone tells the enclosing object that its current value is complete, so the next string
// it reads is a key.
func valueDone(stack []Frame) {
	if n := len(stack); n > 0 && stack[n-1].Object {
		stack[n-1].expectKey = true
	}
}

// maskEntry hides the value of one NAME=VALUE entry, written after prefix (an option glued to
// it, or nothing), or reports that there is nothing to hide in it. An entry is cut at the first
// "=": one with no "=" has no value to hide and is left as it is. An empty value is masked like
// any other, so the mask says nothing about whether a value exists.
func maskEntry(prefix, entry string, matcher *secretenv.Matcher) (string, int) {
	name, _, hasValue := strings.Cut(entry, "=")
	if !hasValue || !matcher.Sensitive(name) {
		return "", 0
	}
	return prefix + name + "=" + MaskedValue, 1
}

// stringStart finds the opening quote of the string literal that ends at end (just past its
// closing quote). Inside a literal a quote is always escaped, so the first one met going
// backwards with an even run of backslashes before it is the opening one.
func stringStart(raw []byte, end int) (int, bool) {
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
