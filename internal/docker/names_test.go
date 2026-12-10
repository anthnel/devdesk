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
		for want, id := range map[string]string{
			"nginx:1.25":   full,
			"abc123456789": full,
			"def123456789": "def123456789",
		} {
			got := names[want]
			if len(got) != 1 || !SameImageID(got[0], id) {
				t.Errorf("ImageNames[%q] = %v, want the one image %s", want, got, id)
			}
		}
		if _, ok := names["sha256:abc123456789"]; ok {
			t.Error("a short ID kept its sha256: prefix")
		}
	})
}

// DEVDESK-975: a name is no longer a bare "present". The index says WHICH image each key names, so
// a reader can tell the scan of the image a tag named before from the scan of the one it names now.
// A tag names one image; `<none>` is shared by every untagged image, and an image with two tags
// is the same image under both, listed once under its short ID.
func TestImageNamesIndexesEveryImageANameCovers(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		const (
			a = "sha256:aaaaaaaaaaaa6789ffffffffffffffffffffffffffffffffffffffffffffffff"
			b = "bbbbbbbbbbbb"
			c = "cccccccccccc"
		)
		replies := []reply{
			{
				argv: []string{"image", "ls", "--format", shape.Templates.ImageLS},
				out: a + "\tnginx\t1.25\t140MB\t2026-08-01 10:00:00\n" +
					a + "\tnginx\tlatest\t140MB\t2026-08-01 10:00:00\n" +
					b + "\t<none>\t<none>\t400MB\t2026-07-30 10:00:00\n" +
					c + "\t<none>\t<none>\t300MB\t2026-07-29 10:00:00\n",
			},
			{argv: []string{"image", "inspect", "--format", shape.Templates.ImageInspect, a, a, b, c}},
		}
		if shape.ParsesSystemDFVerbose() {
			replies = append(replies, reply{argv: []string{"system", "df", "-v"}})
		}
		stubStrict(t, replies...)

		index, known := ImageNames()

		if !known {
			t.Fatal("the enumeration is reported as failed")
		}
		sameSet := func(got []string, want ...string) bool {
			if len(got) != len(want) {
				return false
			}
			for _, w := range want {
				found := false
				for _, g := range got {
					found = found || SameImageID(g, w)
				}
				if !found {
					return false
				}
			}
			return true
		}
		for key, want := range map[string][]string{
			"nginx:1.25":   {a},
			"nginx:latest": {a},
			"aaaaaaaaaaaa": {a}, // two tags of one image: the short ID names it once, not twice
			"bbbbbbbbbbbb": {b},
			"cccccccccccc": {c},
			"<none>":       {b, c}, // untagged images share the key: every one of them is covered
		} {
			if got := index[key]; !sameSet(got, want...) {
				t.Errorf("ImageNames[%q] = %v, want exactly the IDs %v", key, got, want)
			}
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
