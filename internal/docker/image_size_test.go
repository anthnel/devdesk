package docker

import (
	"errors"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
)

// OC-27 (DEVDESK-825): the "up to N" of the bilan of `P` on images is the sum of
// Image.Size, so what ListImages puts in Size is what the criterion rests on. It is the
// `Size` of `image inspect` (an integer number of bytes, the same unit on docker 29.10.1
// and 28.5.2 and podman 6.2.1 and 5.8.11, docs/measurements/2026-11-28-image-size-vs-freed.md)
// and nothing else: the `Size` of `image ls` is a string rounded to three digits whose
// format changes with the engine, and it feeds UniqueSize only.
//
// Fail closed: a size that was not read is 0, never a guess, so the view (which counts a
// size only when it is above zero for every image it removed) leaves the sum out.
//
// The engine is the strict stub of this package (argv exact, none declared left unrun), on
// both engines (forEachEngine). No test here calls t.Parallel (the seams are global).

const (
	sizeImgA = "d1d1d1d1d1d1"
	sizeImgB = "d2d2d2d2d2d2"
)

// listSizes runs ListImages against an `image ls` of the two dangling images (whose own
// size column is a rounded string a careless reader would take) and the given reply to the
// one grouped `image inspect`.
func listSizes(t *testing.T, shape engine.Shape, inspect reply) []Image {
	t.Helper()
	inspect.argv = []string{"image", "inspect", "--format", shape.Templates.ImageInspect, sizeImgA, sizeImgB}
	replies := []reply{
		{
			argv: []string{"image", "ls", "--format", shape.Templates.ImageLS},
			out: sizeImgA + "\t<none>\t<none>\t100MB\t2026-08-01 10:00:00\n" +
				sizeImgB + "\t<none>\t<none>\t50.3MB\t2026-08-02 10:00:00\n",
		},
		inspect,
	}
	if shape.ParsesSystemDFVerbose() {
		replies = append(replies, reply{argv: []string{"system", "df", "-v"}})
	}
	stubStrict(t, replies...)

	got, err := ListImages()
	if err != nil {
		t.Fatalf("ListImages() error = %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("ListImages() returned %d images, want 2", len(got))
	}
	return got
}

// Size is the exact integer of `image inspect`, whatever the form of the ID it prints
// (the whole `sha256:` ID or the short one), and not the rounded string of `image ls`.
func TestListImagesReadsTheContentSizeFromInspectInBytes(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		got := listSizes(t, shape, reply{out: "sha256:" + sizeImgA + "0000000000000000000000000000000000000000000000000000\t100000001\t[]\n" +
			sizeImgB + "\t50300002\t[]\n"})

		if got[0].Size != 100_000_001 || got[1].Size != 50_300_002 {
			t.Errorf("Size = %d and %d, want exactly 100000001 and 50300002 (the bytes of `image inspect`, not the rounded `image ls` column)",
				got[0].Size, got[1].Size)
		}
	})
}

// The engine cannot say: every Size is 0 and the list is still returned. The rounded
// column of `image ls` is not a stand-in.
func TestListImagesLeavesTheSizeAtZeroWhenInspectFails(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		got := listSizes(t, shape, reply{err: errors.New("exit status 1")})

		for _, img := range got {
			if img.Size != 0 {
				t.Errorf("image %s: Size = %d, want 0 when `image inspect` failed", img.ID, img.Size)
			}
		}
	})
}

// An image the inspect did not print has no size; its neighbour keeps its own. One
// missing line is never spread to the other image or filled with something.
func TestListImagesLeavesTheSizeAtZeroForAnImageInspectDidNotPrint(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		got := listSizes(t, shape, reply{out: sizeImgA + "\t100000001\t[]\n"})

		if got[0].Size != 100_000_001 {
			t.Errorf("the printed image: Size = %d, want 100000001", got[0].Size)
		}
		if got[1].Size != 0 {
			t.Errorf("the image inspect did not print: Size = %d, want 0", got[1].Size)
		}
	})
}

// A size that is not an integer number of bytes is not read: 0, never a prefix of it, a
// rounded value or a unit guessed.
func TestListImagesLeavesTheSizeAtZeroForAValueThatIsNotBytes(t *testing.T) {
	for name, value := range map[string]string{
		"not available":                "N/A",
		"empty":                        "",
		"a rounded string with a unit": "100MB",
		"a decimal":                    "1.5",
		"text after the digits":        "100000001abc",
	} {
		t.Run(name, func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				got := listSizes(t, shape, reply{out: sizeImgA + "\t" + value + "\t[]\n" + sizeImgB + "\t50300002\t[]\n"})

				if got[0].Size != 0 {
					t.Errorf("Size of %q = %d, want 0", value, got[0].Size)
				}
				if got[1].Size != 50_300_002 {
					t.Errorf("the other image: Size = %d, want 50300002", got[1].Size)
				}
			})
		})
	}
}
