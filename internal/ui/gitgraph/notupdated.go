package gitgraph

import (
	"strings"

	"github.com/anthnel/devdesk/internal/gitread"
)

// NotUpdated says which of the files a switch writes are still not in the work tree after it ran: the paths of the
// set the switch was to change (gitread.ReadPathsChangedBetween, read before git) that the status read after it
// reports. Before the switch no changed file overlapped the set (SwitchOverlap refused otherwise), so a path of the
// set the status names is one git did not write: a file that is modified against the branch it moved to, a file the
// branch removed that is left behind (untracked now), a file under an untracked folder (the status must have been
// read with every untracked file, or a folder is one entry and only its own path can match).
//
// The comparison is the status's own: what git says about a file after its filters, its line endings and its modes,
// never a comparison of bytes made here. A path is counted once, in the order of the set. A submodule is left out
// (a switch does not touch the work tree of one that stays a submodule, and a path that was one is the set's
// Gitlinks, which the status cannot judge: its files are no part of it), and so is an ignored file.
//
// The answer is unknown (false, no path) when either input is not whole: a status cut at its cap, with records left
// out or shown in part, or a set cut at its cap. A count is never guessed. A file git could not create (a name too
// long to exist) is not in the status at all: it is named by the line git said it on, which this does not see.
func NotUpdated(status gitread.Status, set gitread.ChangedSet) ([]string, bool) {
	if status.Truncated || status.Skipped > 0 || status.Hidden() != 0 || set.Truncated {
		return nil, false
	}
	reported := map[string]bool{}
	var folders []string // untracked folders, with their trailing slash
	for _, f := range status.Files {
		switch {
		case f.Submodule.Is || f.Kind == gitread.FileIgnored:
			continue
		case f.Kind == gitread.FileUntracked && strings.HasSuffix(f.Path, "/"):
			folders = append(folders, f.Path)
			continue
		}
		reported[f.Path] = true
		if f.From != "" {
			reported[f.From] = true
		}
	}
	gitlinks := make(map[string]bool, len(set.Gitlinks))
	for _, p := range set.Gitlinks {
		gitlinks[p] = true
	}
	var out []string
	seen := map[string]bool{}
	for _, p := range set.Paths {
		if p == "" || seen[p] || gitlinks[p] {
			continue
		}
		if reported[p] || underAny(p, folders) {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out, true
}

// underAny reports whether p is inside one of the folders (each with its trailing slash).
func underAny(p string, folders []string) bool {
	for _, d := range folders {
		if strings.HasPrefix(p, d) {
			return true
		}
	}
	return false
}
