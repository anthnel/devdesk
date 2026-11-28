package components

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/testutil/canary"
)

// OC-27 (DEVDESK-825), decision Q1: P and D say what they removed in ONE grammar,
// produced by RemovalSummary, and the text is the component's, not the docker
// package's (RemovalReport.Summary is gone). With r removed, k refused, g already gone
// and n = r + k + g:
//
//	r == n          `Removed {n} {noun}`                       [` (up to {size})`]
//	0 < r < n       `Removed {r} of {n} {noun} — {tail}`       [size after the head]
//	r == 0          `{tail}`, the noun after the first number
//	n == 0          `Nothing removed`
//
// where the tail is `{k} could not be removed ({reasons})` then `{g} already gone`,
// joined by `, `, the reasons being `running`, `in use` and `see logs` in that order.
// The levels are OC-22's and do not change: an unexplained refusal is Error, an
// explained one Warning, removed and already gone Info (Rule 128).
//
// Every text is compared for equality, never with Contains: a Contains stays green on a
// sentence that happens to hold the words.

// results builds a report of n results of one shape, with a target an engine could have
// written (a canary), so a test can see that no target ever reaches the sentence.
func results(n int, status docker.RemovalStatus, reason docker.RefusalReason) docker.RemovalReport {
	var out docker.RemovalReport
	for range n {
		out = append(out, docker.RemovalResult{Target: canary.Value, Status: status, Reason: reason})
	}
	return out
}

func removedN(n int) docker.RemovalReport { return results(n, docker.RemovalRemoved, "") }
func goneN(n int) docker.RemovalReport    { return results(n, docker.RemovalGone, "") }
func runningN(n int) docker.RemovalReport {
	return results(n, docker.RemovalRefused, docker.ReasonRunning)
}
func inUseN(n int) docker.RemovalReport { return results(n, docker.RemovalRefused, docker.ReasonInUse) }
func otherN(n int) docker.RemovalReport { return results(n, docker.RemovalRefused, docker.ReasonOther) }

// join concatenates reports, in order.
func join(reports ...docker.RemovalReport) docker.RemovalReport {
	var out docker.RemovalReport
	for _, r := range reports {
		out = append(out, r...)
	}
	return out
}

func TestRemovalSummary(t *testing.T) {
	tests := []struct {
		name   string
		kind   ItemKind
		report docker.RemovalReport
		upTo   string
		want   string
		level  Level
	}{
		// Everything removed: `Removed N <type>`, singular for one.
		{"three containers", ItemContainer, removedN(3), "", "Removed 3 containers", LevelInfo},
		{"one container", ItemContainer, removedN(1), "", "Removed 1 container", LevelInfo},
		{"three volumes", ItemVolume, removedN(3), "", "Removed 3 volumes", LevelInfo},
		{"one volume", ItemVolume, removedN(1), "", "Removed 1 volume", LevelInfo},
		{"two images", ItemImage, removedN(2), "", "Removed 2 images", LevelInfo},
		{"one image", ItemImage, removedN(1), "", "Removed 1 image", LevelInfo},
		{"one network", ItemNetwork, removedN(1), "", "Removed 1 network", LevelInfo},
		{"two networks", ItemNetwork, removedN(2), "", "Removed 2 networks", LevelInfo},
		{"eleven containers", ItemContainer, removedN(11), "", "Removed 11 containers", LevelInfo},

		// The size, when the caller read it for every image removed.
		{"two images with a size", ItemImage, removedN(2), "150.3 MB", "Removed 2 images (up to 150.3 MB)", LevelInfo},
		{"one image with a size", ItemImage, removedN(1), "75.0 MB", "Removed 1 image (up to 75.0 MB)", LevelInfo},
		{"a size is shown whatever the kind", ItemContainer, removedN(2), "1.0 kB", "Removed 2 containers (up to 1.0 kB)", LevelInfo},

		// Some removed, some not: `Removed r of n <type> — tail`, the reason after the count.
		{"two of three, one running", ItemContainer, join(removedN(2), runningN(1)), "",
			"Removed 2 of 3 containers — 1 could not be removed (running)", LevelWarning},
		{"two of three, the refusal first", ItemContainer, join(runningN(1), removedN(2)), "",
			"Removed 2 of 3 containers — 1 could not be removed (running)", LevelWarning},
		{"one of two images, one in use, with a size", ItemImage, join(removedN(1), inUseN(1)), "75.0 MB",
			"Removed 1 of 2 images (up to 75.0 MB) — 1 could not be removed (in use)", LevelWarning},
		{"two of three, one already gone", ItemContainer, join(removedN(2), goneN(1)), "",
			"Removed 2 of 3 containers — 1 already gone", LevelInfo},
		{"one of three, one running, one gone", ItemContainer, join(removedN(1), runningN(1), goneN(1)), "",
			"Removed 1 of 3 containers — 1 could not be removed (running), 1 already gone", LevelWarning},
		{"one of two, one unexplained", ItemContainer, join(removedN(1), otherN(1)), "",
			"Removed 1 of 2 containers — 1 could not be removed (see logs)", LevelError},
		{"two of five, every reason", ItemVolume, join(removedN(2), runningN(1), inUseN(1), otherN(1)), "",
			"Removed 2 of 5 volumes — 3 could not be removed (running, in use, see logs)", LevelError},
		{"the reasons keep their order whatever the report's", ItemContainer, join(otherN(1), inUseN(1), runningN(1), removedN(1)), "",
			"Removed 1 of 4 containers — 3 could not be removed (running, in use, see logs)", LevelError},
		{"one of three images, two gone, with a size", ItemImage, join(removedN(1), goneN(2)), "9.9 MB",
			"Removed 1 of 3 images (up to 9.9 MB) — 2 already gone", LevelInfo},
		{"the head counts n, not r, for the noun", ItemImage, join(removedN(1), goneN(1)), "",
			"Removed 1 of 2 images — 1 already gone", LevelInfo},
		{"two of four, two refusals of one reason", ItemContainer, join(removedN(2), runningN(2)), "",
			"Removed 2 of 4 containers — 2 could not be removed (running)", LevelWarning},

		// Nothing removed: only the tail, the noun after its first number.
		{"one network in use", ItemNetwork, inUseN(1), "", "1 network could not be removed (in use)", LevelWarning},
		{"one image gone", ItemImage, goneN(1), "", "1 image already gone", LevelInfo},
		{"one container unexplained", ItemContainer, otherN(1), "", "1 container could not be removed (see logs)", LevelError},
		{"one volume unexplained", ItemVolume, otherN(1), "", "1 volume could not be removed (see logs)", LevelError},
		{"one container running", ItemContainer, runningN(1), "", "1 container could not be removed (running)", LevelWarning},
		{"three refused for two reasons", ItemContainer, join(runningN(1), inUseN(2)), "",
			"3 containers could not be removed (running, in use)", LevelWarning},
		{"one running, two gone", ItemContainer, join(runningN(1), goneN(2)), "",
			"1 container could not be removed (running), 2 already gone", LevelWarning},
		{"two gone", ItemContainer, goneN(2), "", "2 containers already gone", LevelInfo},
		{"two images gone, a size is ignored", ItemImage, goneN(2), "150.3 MB", "2 images already gone", LevelInfo},
		{"nothing removed, a size is ignored", ItemImage, inUseN(2), "150.3 MB", "2 images could not be removed (in use)", LevelWarning},
		{"two gone, one unexplained", ItemVolume, join(otherN(1), goneN(2)), "",
			"1 volume could not be removed (see logs), 2 already gone", LevelError},

		// Nothing at all: unreachable from the views (no confirmation opens on an empty list).
		{"an empty report", ItemContainer, nil, "", "Nothing removed", LevelInfo},
		{"an empty report with a size", ItemImage, docker.RemovalReport{}, "1.0 MB", "Nothing removed", LevelInfo},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RemovalSummary(tt.kind, tt.report, tt.upTo); got != tt.want {
				t.Errorf("RemovalSummary() = %q, want %q", got, tt.want)
			}

			var f FooterMessage
			if cmd := f.RemovalUpTo(tt.kind, tt.report, tt.upTo); cmd == nil {
				t.Error("the bilan has no expiry timer")
			}
			if f.Text() != tt.want || f.Level() != tt.level {
				t.Errorf("footer = %q at %v, want %q at %v", f.Text(), f.Level(), tt.want, tt.level)
			}

			// Whatever the report, the sentence holds no word of the engine's target and
			// never the words the criteria forbid: "unused" (images are dangling) and "freed"
			// (the size is an upper bound, never the space the removal frees).
			lower := strings.ToLower(RemovalSummary(tt.kind, tt.report, tt.upTo))
			for _, banned := range []string{strings.ToLower(canary.Value), "unused", "freed", "free "} {
				if strings.Contains(lower, banned) {
					t.Errorf("RemovalSummary() = %q holds %q", lower, banned)
				}
			}
		})
	}
}

// Removal is RemovalUpTo with no size: the two agree on every shape.
func TestRemovalIsRemovalUpToWithoutASize(t *testing.T) {
	reports := []docker.RemovalReport{
		removedN(3),
		join(removedN(2), runningN(1)),
		inUseN(1),
		goneN(2),
		nil,
	}
	for _, report := range reports {
		var a, b FooterMessage
		a.Removal(ItemImage, report)
		b.RemovalUpTo(ItemImage, report, "")
		if a.Text() != b.Text() || a.Level() != b.Level() {
			t.Errorf("Removal = %q at %v, RemovalUpTo(\"\") = %q at %v", a.Text(), a.Level(), b.Text(), b.Level())
		}
	}
}

// A report with no refusal and a size that is not asked for carries no parenthesis, and
// a size never appears next to a refusal-only report.
func TestTheSizeIsOnlyEverAfterSomethingRemoved(t *testing.T) {
	for _, report := range []docker.RemovalReport{goneN(1), inUseN(2), otherN(1), nil} {
		if got := RemovalSummary(ItemImage, report, "150.3 MB"); strings.Contains(got, "up to") {
			t.Errorf("RemovalSummary() = %q, want no size when nothing was removed", got)
		}
	}
}
