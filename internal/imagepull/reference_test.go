package imagepull

import (
	"errors"
	"strings"
	"testing"
	"unicode"
)

// OC-48 (DEVDESK-859), criterion 2: the reference rule of a pull typed by hand
// (`:pull <ref>`) or asked for by an agent (image_pull_start). It runs BEFORE any argv is
// built, so a reference can never be read by the engine as an option: nothing that starts
// with a dash, holds a space or any control character gets through. The rule is about the
// SHAPE of what is typed, not about whether the image exists (that is the registry's).
//
// The refusal is a fixed English sentence per class, never the value: a reference with an
// escape sequence in it must not reach a footer, a log line or an MCP client through the
// error text (Rules 128, 129).

const digest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestAcceptedReferences(t *testing.T) {
	for _, ref := range []string{
		"nginx:1.27",
		"nginx", // the engine reads it as :latest; whether DevDesk rewrites it is open (not tested)
		"library/nginx:1.27",
		"ghcr.io/org/app:v1",
		"registry.example.com:5000/team/app:v1", // a registry host with a port
		"localhost:5000/app",
		"nginx@" + digest,
		"nginx:1.27@" + digest,
		"registry.example.com/api:v1",
	} {
		t.Run(ref, func(t *testing.T) {
			if err := ValidateReference(ref); err != nil {
				t.Errorf("ValidateReference(%q) = %v, want it accepted", ref, err)
			}
		})
	}
}

func TestRefusedReferences(t *testing.T) {
	for name, ref := range map[string]string{
		"empty":                "",
		"only a space":         " ",
		"only spaces":          "   ",
		"inner space":          "nginx 1.27",
		"leading space":        " nginx:1.27",
		"trailing space":       "nginx:1.27 ",
		"tab":                  "nginx\t1.27",
		"newline":              "nginx:1.27\n",
		"carriage return":      "nginx:1.27\r",
		"leading dash":         "-nginx",
		"long option":          "--all-tags",
		"long option and ref":  "--all-tags nginx",
		"option that is a ref": "--rm",
		"single dash":          "-",
		"double dash":          "--",
		"dash then a registry": "-registry.example.com/app:v1",
		"nul":                  "nginx\x00",
		"escape sequence":      "nginx\x1b[31m:1.27",
		"bell":                 "nginx\a",
		"delete":               "nginx\x7f",
		"bidi override":        "nginx\u202e:1.27",
		"line separator":       "nginx :1.27",
		"no-break space":       "nginx :1.27",
	} {
		t.Run(name, func(t *testing.T) {
			err := ValidateReference(ref)
			if err == nil {
				t.Fatalf("ValidateReference(%q) accepted it, want a refusal", ref)
			}
			if !errors.Is(err, ErrInvalidReference) {
				t.Errorf("error %v does not wrap ErrInvalidReference", err)
			}
		})
	}
}

// The sentence is fixed: it never carries the value, and it is safe to draw as it is.
func TestTheRefusalNeverRepeatsTheValue(t *testing.T) {
	for _, ref := range []string{
		"nginx\x1b[2J:1.27",
		"nginx\u202e:1.27",
		"nginx 1.27 hidden-canary",
		"--hidden-canary",
		"-hidden-canary",
	} {
		err := ValidateReference(ref)
		if err == nil {
			t.Errorf("ValidateReference(%q) accepted it", ref)
			continue
		}
		text := err.Error()
		if text == "" {
			t.Errorf("the refusal of %q has no text", ref)
		}
		for _, fragment := range []string{"canary", "\x1b", "\u202e", "1.27", "nginx"} {
			if strings.Contains(text, fragment) {
				t.Errorf("the refusal of %q repeats %q: %q", ref, fragment, text)
			}
		}
		for _, r := range text {
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
				t.Errorf("the refusal of %q holds the non-printable %U: %q", ref, r, text)
			}
		}
		if strings.Contains(text, "\n") {
			t.Errorf("the refusal of %q is not one line: %q", ref, text)
		}
	}
}

// "Says why": an empty reference, a space and a leading dash are three different
// problems and read as three different sentences.
func TestTheThreeClassesOfRefusalReadDifferently(t *testing.T) {
	empty, space, dash := ValidateReference(""), ValidateReference("nginx 1.27"), ValidateReference("--all-tags")
	if empty == nil || space == nil || dash == nil {
		t.Fatalf("a refusal is missing: empty=%v space=%v dash=%v", empty, space, dash)
	}
	seen := map[string]string{}
	for class, err := range map[string]error{"empty": empty, "space": space, "dash": dash} {
		if prev, dup := seen[err.Error()]; dup {
			t.Errorf("%s and %s are refused with the same sentence %q", prev, class, err.Error())
		}
		seen[err.Error()] = class
	}
}

// The rule reads the string it is given and nothing else: no engine, no registry, no file.
func TestValidationIsPure(t *testing.T) {
	for i := 0; i < 3; i++ {
		if err := ValidateReference("nginx:1.27"); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		if err := ValidateReference("-x"); err == nil {
			t.Fatalf("call %d: accepted -x", i)
		}
	}
}
