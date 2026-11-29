package engine

import (
	"strings"
	"testing"
)

// OC-51 (DEVDESK-866): the Project column reads the Compose label out of the `ps` DevDesk already
// runs, so the one change allowed is one more tab-separated field at the END of the template. The
// seven fields before it stay as they were: an old output of seven fields (a recorded fixture, an
// older engine) must still parse.
//
// The label is `com.docker.compose.project`, the one H8 measured on every container with both Compose
// providers under Podman 6.2.1 and 5.8.11 (docs/measurements/2026-11-27-compose-providers.md): the
// label `io.podman.compose.project` is absent when `docker-compose` is the provider, so it is never read.

// legacyPS is the template of the seven fields, as it was before OC-51.
const legacyPS = "{{.ID}}\t{{.Names}}\t{{.Image}}\t{{.State}}\t{{.Status}}\t{{.CreatedAt}}\t{{.Ports}}"

const composeProjectLabel = "com.docker.compose.project"

// projectField is what a template adds after the seven fields it had, "" when it adds nothing.
func projectField(ps string) (field string, ok bool) {
	field, ok = strings.CutPrefix(ps, legacyPS+"\t")
	if !ok {
		return "", false
	}
	return field, true
}

func TestThePSTemplateAddsOneFieldAtTheEndForTheComposeProject(t *testing.T) {
	for _, name := range Names() {
		t.Run(name, func(t *testing.T) {
			ps := ShapeFor(name).Templates.PS
			field, ok := projectField(ps)
			if !ok {
				t.Fatalf("PS = %q, want the seven fields of before (%q) followed by a tab and one more field", ps, legacyPS)
			}
			if strings.ContainsAny(field, "\t\n") {
				t.Errorf("the added field %q holds a tab or a newline: it must be exactly one field, the last", field)
			}
			if !strings.Contains(field, composeProjectLabel) {
				t.Errorf("the added field %q does not read the label %s", field, composeProjectLabel)
			}
		})
	}
}

// Both engines read the same label, and neither reads the Podman-only one (absent with docker-compose).
func TestNoPSTemplateReadsThePodmanOnlyProjectLabel(t *testing.T) {
	for _, name := range Names() {
		ps := ShapeFor(name).Templates.PS
		if strings.Contains(ps, "io.podman.compose") {
			t.Errorf("%s PS template = %q, it reads a label that docker-compose does not set under Podman (H8)", name, ps)
		}
		if !strings.Contains(ps, composeProjectLabel) {
			t.Errorf("%s PS template = %q, it does not read %s", name, ps, composeProjectLabel)
		}
	}
}

// PROPOSED, not measured: a label value is free text from the container, and a newline in it would start
// a second line the parser reads as a second container. The field is therefore written through the
// engines' `json` template function (already used by ImageInspect), which escapes the newline and the tab,
// and the parser decodes it. Drop this test if the story chooses another way to keep a value from forging a row.
func TestTheProjectFieldIsJSONEncodedSoAValueCannotForgeARow(t *testing.T) {
	for _, name := range Names() {
		field, _ := projectField(ShapeFor(name).Templates.PS)
		if !strings.Contains(field, "json") {
			t.Errorf("%s: the project field %q is not passed through json: a newline in the label value would add a row", name, field)
		}
	}
}

// What counts the containers asks for the state alone: the label has no place in it.
func TestThePSStateTemplateIsUnchangedByTheProject(t *testing.T) {
	for _, name := range Names() {
		if got := ShapeFor(name).Templates.PSState; got != "{{.State}}" {
			t.Errorf("%s PSState = %q, want {{.State}}", name, got)
		}
	}
}
