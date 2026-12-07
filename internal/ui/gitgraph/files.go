package gitgraph

import (
	"strconv"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// What a write does to files, and what the view says about it (GG-12). Two things live outside
// what DevDesk runs and reach the files a switch, a fast-forward or a staging writes:
//
//   - Git LFS. A path routed to the `lfs` filter by its attributes is stored and checked out through
//     the user's own filter driver (the executor leaves the user's drivers on a write: emptying one
//     would store a pointer where the content belongs). Where the driver is declared and its program
//     is not on this machine, git cannot convert the file: a checkout writes a pointer or fails
//     half way, a staging stores the content. The action is refused before it starts. Where the
//     program is there, the action may download the files from the LFS server, which the footer says.
//   - Submodules. The executor forces the recursion off on the command line and in the settings,
//     whatever `submodule.recurse` says, so no submodule is ever updated; the footer says so when the
//     user's configuration asked for it.
//
// Everything here is a pure decision over facts a Cmd read (gitread.LFSInUse and
// gitread.SubmoduleRecursion) and the router's detection of tools: no I/O, no style.

// filesTouched are the actions whose commands write the content of files through the filter
// drivers: a checkout (switch, a fast-forward, a stash that resets the tree or applies entries) or a
// staging (add). `restore --staged`, a commit, a branch creation and a push write no file of the
// work tree and convert none (a push is gated on its own, GG-26b).
var filesTouched = map[keymap.GitAction]bool{
	keymap.ActFetch:        true, // the fast-forward
	keymap.ActSwitchBranch: true,
	keymap.ActTrackBranch:  true,
	keymap.ActStage:        true,
	keymap.ActStageAll:     true,
	keymap.ActStash:        true,
	keymap.ActPop:          true,
}

// TouchesFiles reports whether the action converts files through the user's filter drivers, so
// the LFS gate applies to it.
func TouchesFiles(a keymap.GitAction) bool { return filesTouched[a] }

// recursing are the actions that update the work tree of the submodules when `submodule.recurse` is
// on: the ones that start a `switch` or a `fetch` (both carry `--no-recurse-submodules` from the
// executor). A push has its own setting, `push.recurseSubmodules`, which the executor also forces off,
// and `restore --staged` and a staging touch no submodule's work tree.
var recursing = map[keymap.GitAction]bool{
	keymap.ActFetch:        true,
	keymap.ActSwitchBranch: true,
	keymap.ActTrackBranch:  true,
}

// NeedsLFSFacts reports whether the check before the action reads how the repository uses Git LFS: the
// actions that convert files, and a push, which is refused in a repository that routes files to LFS
// (GG-24a).
func NeedsLFSFacts(a keymap.GitAction) bool { return TouchesFiles(a) || a == keymap.ActPublish }

// RecursesSubmodules reports whether the action is one the user's `submodule.recurse` would reach.
func RecursesSubmodules(a keymap.GitAction) bool { return recursing[a] }

// LFSTool is what the router's detection of tools says about the `git-lfs` program. Known is
// false until the detection has answered.
type LFSTool struct {
	Known     bool
	Installed bool
}

// LFSToolOf copies the detection. A nil report is a detection that has not answered.
func LFSToolOf(tools *scan.Report) LFSTool {
	if tools == nil {
		return LFSTool{}
	}
	return LFSTool{Known: true, Installed: tools.GitLFSAvailable}
}

// FilesFacts is what the gate decides on.
type FilesFacts struct {
	// LFS is what gitread.LFSInUse read, Tool what the detection says of `git-lfs`.
	LFS gitread.LFSUse
	// LFSRead says LFS was read: a zero LFSUse is "nothing was examined", not "no file is routed".
	LFSRead bool
	Tool    LFSTool
	// Recursion is gitread.SubmoduleRecursion: the user's configuration asked for it.
	Recursion bool
}

// FilesGate is the verdict: a refusal that ends the action before it starts, or notices the
// result of the action carries. The zero value lets the action through, silently.
type FilesGate struct {
	Refused bool
	Refusal Refusal
	// Notices are said with the result, in this order. They never come with a refusal.
	Notices []Refusal
}

// GateFiles decides what the view does with an action that may touch files:
//
//	not an action that touches files, or LFS not active  → nothing to say about LFS
//	LFS active, the detection not answered               → refused: the check could not be made
//	LFS active, git-lfs absent                           → refused, naming how many files
//	LFS active, git-lfs there                            → a notice that it may download
//
// and, for an action the recursion setting reaches, a notice when the user's configuration asked
// for it. "Active" is gitread.LFSUse.Active: a path is routed to the filter and the filter has a
// program, or the paths were not all examined.
func GateFiles(a keymap.GitAction, f FilesFacts) FilesGate {
	var g FilesGate
	if a == keymap.ActPublish {
		// A push is refused where a path is routed to the lfs filter, whether or not the filter has a
		// program on this machine, and where the paths were not all examined: DevDesk does not run the
		// pre-push hook that uploads the objects, so a push would leave pointers the server cannot resolve.
		// The criterion is LFSUse.InUse, the attributes alone: a hook of `git lfs install` with no path routed
		// to LFS is no reason (GG-24b, D227). The view calls this for the check before the push and, from what a
		// check learned, for the grey of the key, so both say the same. A repository too large to be examined
		// (not Complete) that no examined path routes to LFS says that, and does not claim it uses LFS.
		switch {
		case f.LFSRead && f.LFS.InUse():
			return FilesGate{Refused: true, Refusal: ReasonPushLFS}
		case f.LFSRead && !f.LFS.Complete:
			return FilesGate{Refused: true, Refusal: ReasonPushLFSUnchecked}
		}
		return g
	}
	if TouchesFiles(a) && f.LFS.Active() {
		switch {
		case !f.Tool.Known:
			return FilesGate{Refused: true, Refusal: ReasonCheckFailed}
		case !f.Tool.Installed:
			return FilesGate{Refused: true, Refusal: LFSNotInstalled(f.LFS)}
		}
		g.Notices = append(g.Notices, ReasonLFSMayDownload)
	}
	if f.Recursion && RecursesSubmodules(a) {
		g.Notices = append(g.Notices, ReasonSubmodulesNotUpdated)
	}
	return g
}

// LFSNotInstalled is the refusal of a write on files Git LFS would convert, with no `git-lfs` on
// the machine: "Git LFS is not installed: 3 file(s) would not be restored correctly". When not every
// path was examined the count is not known, and the sentence says "some files" instead of a number
// that would be wrong.
func LFSNotInstalled(u gitread.LFSUse) Refusal {
	if !u.Complete {
		return build(CodeLFSNotInstalled, "some files")
	}
	return build(CodeLFSNotInstalled, strconv.Itoa(u.Files)+" file(s)")
}
