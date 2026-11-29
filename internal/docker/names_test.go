package docker

import (
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
)

// A scan cached under the short ID of its image (one a container asked for, OC-46) is not stale
// while that image is here: ImageNames names every image by its tag and by its short ID, whether
// the engine prints the ID with its sha256: prefix or without it.
func TestImageNamesAlsoNamesEachImageByItsShortID(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		const full = "sha256:abc123456789ffffffffffffffffffffffffffffffffffffffffffffffffffff"
		replies := []reply{
			{
				argv: []string{"image", "ls", "--format", shape.Templates.ImageLS},
				out: full + "\tnginx\t1.25\t140MB\t2026-08-01 10:00:00\n" +
					"def123456789\t<none>\t<none>\t400MB\t2026-07-30 10:00:00\n",
			},
			{argv: []string{"image", "inspect", "--format", shape.Templates.ImageInspect, full, "def123456789"}},
		}
		if shape.ParsesSystemDFVerbose() {
			replies = append(replies, reply{argv: []string{"system", "df", "-v"}})
		}
		stubStrict(t, replies...)

		names, known := ImageNames()

		if !known {
			t.Fatal("the enumeration is reported as failed")
		}
		for _, want := range []string{"nginx:1.25", "abc123456789", "def123456789"} {
			if _, ok := names[want]; !ok {
				t.Errorf("ImageNames lacks %q: %v", want, names)
			}
		}
		if _, ok := names["sha256:abc123456789"]; ok {
			t.Error("a short ID kept its sha256: prefix")
		}
	})
}

func TestShortImageID(t *testing.T) {
	for in, want := range map[string]string{
		"sha256:" + "abc123456789" + "ffff": "abc123456789",
		"abc123456789ffff":                  "abc123456789",
		"abc123456789":                      "abc123456789",
		"abc12345678":                       "",
		"--format":                          "",
		"":                                  "",
	} {
		if got := ShortImageID(in); got != want {
			t.Errorf("ShortImageID(%q) = %q, want %q", in, got, want)
		}
	}
}
