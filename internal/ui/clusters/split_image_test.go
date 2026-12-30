package clusters

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// DEVDESK-1094: splitImage(ref, suffix, room) is the lines of one image of the summary.

func TestSplitImage(t *testing.T) {
	hex := strings.Repeat("a", 64)
	digest := "@sha256:" + hex // 72 cells
	const name, suffix = "kindest/node:v1.37.0", "  (4 nodes)"

	for _, tc := range []struct {
		label, ref, suffix string
		room               int
		want               []string
	}{
		{"fits one line", "n:1", "", 74, []string{"n:1"}},
		{"fits one line with its suffix", "n:1", suffix, 14, []string{"n:1" + suffix}},
		{"cut before the digest", name + digest, suffix, 74, []string{name + suffix, digest}},
		{"cut before the digest, no suffix", name + digest, "", 74, []string{name, digest}},
		{"exactly the room", name + digest, "", len(name + digest), []string{name + digest}},
		{"the digest is cut at the column", name + digest, "", 40, []string{name, digest[:40], digest[40:]}},
		{"no digest is cut at the column", strings.Repeat("x", 25), "", 10, []string{"xxxxxxxxxx", "xxxxxxxxxx", "xxxxx"}},
		{"the suffix does not fit after the name", "n:1", suffix, 13, []string{"n:1", "(4 nodes)"}},
		{"the suffix does not fit before the digest", name + digest, suffix, 25, []string{name, "(4 nodes)", digest[:25], digest[25:50], digest[50:]}},
		{"the suffix goes after the last chunk of the name", strings.Repeat("x", 25), suffix, 20, []string{strings.Repeat("x", 20), "xxxxx" + suffix}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			if got := splitImage(tc.ref, tc.suffix, tc.room); !slices.Equal(got, tc.want) {
				t.Errorf("splitImage(%q, %q, %d) = %q, want %q", tc.ref, tc.suffix, tc.room, got, tc.want)
			}
		})
	}
}

// Removing the suffix, the lines put back together are the reference, and no line is over the room.
func TestSplitImageLosesNothing(t *testing.T) {
	hex := strings.Repeat("0123456789abcdef", 4)
	refs := []string{"n:1", "kindest/node:v1.37.0@sha256:" + hex, "registry.example.com/" + strings.Repeat("team-", 20) + "node:1@sha256:" + hex, strings.Repeat("x", 90)}
	const suffix = "  (12 nodes)"
	for _, ref := range refs {
		for _, s := range []string{"", suffix} {
			for room := 12; room <= 100; room++ {
				lines := splitImage(ref, s, room)
				for _, l := range lines {
					if w := ansi.StringWidth(l); w > room {
						t.Fatalf("splitImage(%q, %q, %d): a line is %d cells: %q", ref, s, room, w, l)
					}
				}
				joined := strings.Join(lines, "")
				if s != "" {
					// The suffix may itself be cut in a narrow room: compare without spaces.
					joined = strings.Replace(unspacedText(joined), unspacedText(s), "", 1)
				}
				if joined != ref {
					t.Fatalf("splitImage(%q, %q, %d) = %q: without the suffix it reads %q", ref, s, room, lines, joined)
				}
			}
		}
	}
}
