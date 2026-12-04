package engine

import (
	"strings"
	"testing"
)

// OC-86 (DEVDESK-973), PR A, step 1: the Containers view recognizes the nodes of a local cluster
// from ONE more field of the `ps` it already runs, never from a second engine call. The field is
// the value of a label whose key the cluster backend provides, so the template is built from a
// key: that is a text that must not be able to break the template.
//
// Contracts these tests fix (what the code must provide in internal/engine):
//
//	func ValidLabelKey(key string) bool
//	func (t Templates) PSBase() string
//	func (t Templates) PSWithNodeLabel(key string) (string, bool)
//
//   - ValidLabelKey is the rule internal/docker already applies to the key of a labeled read
//     (a DNS-like key with an optional "/name" part, at most 253 bytes, no "=", quote, brace,
//     backslash or space, never a leading "-"); the rule moves here because the template is built
//     in this package, which cannot import internal/docker. docker.validLabelKey delegates.
//   - PSWithNodeLabel is PS (eight fields, unchanged) plus a ninth: both engines read a label with
//     .Label, always through json (Podman 6.2.1 made .Labels a string, so indexing it fails; .Label
//     answers the same on Docker 29.10.1 and 28.5.2 and Podman 6.2.1 and 5.8.11). The form is read
//     from the project field PS ends with, so a Templates whose PS is not that shape gives ("", false).
//   - PSBase is the seven-field template with neither label field: the one fallback when an
//     engine refuses a label field. PSWithoutProject stays as it was (the callers do not change).
//   - PS itself stays at eight fields: the argv of a list asked with no recognizer does not change.
//
// No test here calls t.Parallel.

// labelKeyCases is the table of the labeled read (internal/docker/labeled_test.go), plus the
// characters that could break a template.
var labelKeyCases = []struct {
	key  string
	want bool
}{
	{"devdesk.test/cluster", true},
	{"a", true},
	{"com.docker.compose.project", true},
	{"example.com/key_1.x-y", true},
	{"9a", true},
	{strings.Repeat("a", 253), true},

	{"", false},
	{"-x", false},
	{"-a", false},
	{"a=b", false},
	{"a b", false},
	{"a\nb", false},
	{"a\tb", false},
	{"x/", false},
	{"/x", false},
	{".x", false},
	{strings.Repeat("a", 254), false},
	{`a"b`, false},
	{`a}}{{`, false},
	{`a{b`, false},
	{`a\b`, false},
	{"a'b", false},
	{"a`b", false},
	{`x/a"b`, false},
	{"é", false},
}

func TestValidLabelKeyIsTheRuleOfTheLabeledRead(t *testing.T) {
	for _, tc := range labelKeyCases {
		if got := ValidLabelKey(tc.key); got != tc.want {
			t.Errorf("ValidLabelKey(%.30q) = %v, want %v", tc.key, got, tc.want)
		}
	}
}

// The ninth field, the same form on both engines. The key sits between quotes in the template, so
// the whole text is compared: a key that is not escaped, or a field in another form, fails.
func TestPSWithNodeLabelAddsANinthFieldInTheFormOfEachEngine(t *testing.T) {
	const key = "devdesk.test/cluster"
	want := map[string]string{
		Docker: legacyPS + "\t{{json (.Label \"com.docker.compose.project\")}}" + "\t{{json (.Label \"" + key + "\")}}",
		Podman: legacyPS + "\t{{json (.Label \"com.docker.compose.project\")}}" + "\t{{json (.Label \"" + key + "\")}}",
	}
	for _, name := range Names() {
		t.Run(name, func(t *testing.T) {
			got, ok := ShapeFor(name).Templates.PSWithNodeLabel(key)
			if !ok {
				t.Fatalf("PSWithNodeLabel(%q) = (%q, false), want the nine-field template", key, got)
			}
			if got != want[name] {
				t.Errorf("PSWithNodeLabel(%q) = %q, want %q", key, got, want[name])
			}
			if strings.Count(got, "\t") != 8 {
				t.Errorf("the template holds %d tabs, want 8 (nine fields)", strings.Count(got, "\t"))
			}
		})
	}
}

// A key that could close the quote, the action or the template is refused: nothing is built, so
// nothing can be injected into the argv of a list.
func TestPSWithNodeLabelRefusesAKeyThatCouldBreakTheTemplate(t *testing.T) {
	for _, name := range Names() {
		for _, tc := range labelKeyCases {
			if tc.want {
				continue
			}
			got, ok := ShapeFor(name).Templates.PSWithNodeLabel(tc.key)
			if ok || got != "" {
				t.Errorf("%s: PSWithNodeLabel(%.30q) = (%q, %v), want (\"\", false)", name, tc.key, got, ok)
			}
		}
	}
}

// The form is read from the project field PS ends with: a PS that is neither of the two shapes
// (the seven-field one of before OC-51, or something else) is not extended by guesswork.
func TestPSWithNodeLabelRefusesAPSWhoseFormIsNotRecognized(t *testing.T) {
	for name, ps := range map[string]string{
		"the seven fields of before OC-51":   legacyPS,
		"an unrelated template":              "{{.ID}}",
		"an empty template":                  "",
		"a project field of another label":   legacyPS + "\t{{json (.Label \"other.label\")}}",
		"the project field in the middle":    legacyPS + "\t{{json (.Label \"com.docker.compose.project\")}}\t{{.Names}}",
		"a project field read the wrong way": legacyPS + "\t{{.Label \"com.docker.compose.project\"}}",
	} {
		got, ok := Templates{PS: ps}.PSWithNodeLabel("devdesk.test/cluster")
		if ok || got != "" {
			t.Errorf("%s: PSWithNodeLabel = (%q, %v), want (\"\", false)", name, got, ok)
		}
	}
}

// The base is the seven fields, whatever the engine: no project, no node label.
func TestPSBaseIsTheSevenFieldTemplate(t *testing.T) {
	for _, name := range Names() {
		t.Run(name, func(t *testing.T) {
			if got := ShapeFor(name).Templates.PSBase(); got != legacyPS {
				t.Errorf("PSBase() = %q, want the seven fields %q", got, legacyPS)
			}
		})
	}
	// A PS that has no project field is its own base.
	if got := (Templates{PS: legacyPS}).PSBase(); got != legacyPS {
		t.Errorf("PSBase() of a seven-field PS = %q, want it unchanged", got)
	}
	// PSWithoutProject stays what it was, the base and the fact that there was a field to drop.
	for _, name := range Names() {
		base, dropped := ShapeFor(name).Templates.PSWithoutProject()
		if base != legacyPS || !dropped {
			t.Errorf("%s: PSWithoutProject() = (%q, %v), want (%q, true)", name, base, dropped, legacyPS)
		}
	}
	if base, dropped := (Templates{PS: legacyPS}).PSWithoutProject(); base != legacyPS || dropped {
		t.Errorf("PSWithoutProject() of a seven-field PS = (%q, %v), want (%q, false)", base, dropped, legacyPS)
	}
}

// Non-regression: PS is the eight fields it was. The argv of a list asked with no recognizer is
// the one of today, byte for byte (internal/docker holds the same literal at the call).
func TestPSStaysEightFields(t *testing.T) {
	want := map[string]string{
		Docker: legacyPS + "\t{{json (.Label \"com.docker.compose.project\")}}",
		Podman: legacyPS + "\t{{json (.Label \"com.docker.compose.project\")}}",
	}
	for _, name := range Names() {
		if got := ShapeFor(name).Templates.PS; got != want[name] {
			t.Errorf("%s PS = %q, want the eight fields %q", name, got, want[name])
		}
	}
}

// Podman 6.2.1 prints .Labels as a string, so `index .Labels "<key>"` fails there (exit 125): no
// `ps` template indexes the map, on either engine.
func TestNoPSTemplateIndexesTheLabelsMap(t *testing.T) {
	for _, name := range Names() {
		tpl := ShapeFor(name).Templates
		if strings.Contains(tpl.PS, ".Labels") {
			t.Errorf("%s PS = %q, it reads the .Labels map", name, tpl.PS)
		}
		if got, ok := tpl.PSWithNodeLabel("devdesk.test/cluster"); !ok || strings.Contains(got, ".Labels") {
			t.Errorf("%s PSWithNodeLabel = (%q, %v), want the .Label form", name, got, ok)
		}
	}
}
