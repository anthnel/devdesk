package gitgraph

import (
	"github.com/anthnel/devdesk/internal/gitversion"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
	"github.com/anthnel/devdesk/internal/wslenv"
)

// Facts is what the availability of the view is judged on. All of it is copied into the view
// by Update and read here without any I/O (Rule 110): the detection of git is the router's,
// run once at start-up and again on request, in a Cmd (scan.Detect, kept in shared.State.Tools),
// and whether the folder of a row is a repository is what ws already read for that row.
type Facts struct {
	// Detected is false until the router's detection has answered. Not knowing is not knowing
	// that not (Rule 130): nothing about git stops the entry before the answer is in.
	Detected bool
	// GitAvailable and GitVersion are the detection's own answers; GitVersion is the text git
	// printed, uncleaned.
	GitAvailable bool
	GitVersion   string
	// IsRepository is whether the folder of the row is a git repository.
	IsRepository bool
	// FolderGone is set by whoever finds that the folder of the row no longer exists (a stat,
	// read off the update loop and handed over). It is not read by FactsOf.
	FolderGone bool
}

// FactsOf copies the detection and the row's own fact. A nil report is a detection that has
// not answered yet.
func FactsOf(tools *scan.Report, isRepository bool) Facts {
	f := Facts{IsRepository: isRepository}
	if tools != nil {
		f.Detected = true
		f.GitAvailable = tools.GitAvailable
		f.GitVersion = tools.GitVersion
	}
	return f
}

// Problem is what stands between this machine and the view: the first one in Assess's order.
type Problem int

const (
	ProblemNone Problem = iota
	ProblemGitAbsent
	ProblemGitTooOld
	ProblemGitVersionUnreadable
	ProblemFolderGone
	ProblemNotARepository
)

// String is the words of the problem in a log, never shown.
func (p Problem) String() string {
	switch p {
	case ProblemGitAbsent:
		return "git absent"
	case ProblemGitTooOld:
		return "git too old"
	case ProblemGitVersionUnreadable:
		return "git version unreadable"
	case ProblemFolderGone:
		return "folder gone"
	case ProblemNotARepository:
		return "not a repository"
	}
	return "none"
}

// Verdict is the judgement of Assess. The header reads it to grey the entry and the handler
// reads it to refuse: it is the only place that decides.
type Verdict struct {
	Problem Problem
	// Version is the version found, set when Problem is ProblemGitTooOld.
	Version gitversion.Version
}

// Assess judges whether the view may be opened on a row, in this order: git is missing, git
// is older than the minimum or its version cannot be read, the folder is gone, the folder is not
// a repository. A version that cannot be read refuses like an old one (D216): the executor the
// view runs on will not start a command on a git it cannot place above the minimum, since the
// settings that keep the programs of a repository from running reach only a git of 2.32 or later.
func Assess(f Facts) Verdict {
	var v Verdict
	if f.Detected {
		if !f.GitAvailable {
			v.Problem = ProblemGitAbsent
			return v
		}
		ver, err := gitversion.Parse(f.GitVersion)
		switch {
		case err != nil:
			v.Problem = ProblemGitVersionUnreadable
			return v
		case ver.TooOld():
			v.Problem = ProblemGitTooOld
			v.Version = ver
			return v
		}
	}
	return v.withRow(f)
}

// withRow adds the one problem of the row itself, when nothing before it blocks.
func (v Verdict) withRow(f Facts) Verdict {
	switch {
	case v.Problem != ProblemNone:
	case f.FolderGone:
		v.Problem = ProblemFolderGone
	case !f.IsRepository:
		v.Problem = ProblemNotARepository
	}
	return v
}

// Blocks reports whether the entry is refused.
func (v Verdict) Blocks() bool { return v.Problem != ProblemNone }

// Refusal is the reason the entry is refused, if it is.
func (v Verdict) Refusal() (Refusal, bool) {
	switch v.Problem {
	case ProblemGitAbsent:
		return ReasonGitAbsent, true
	case ProblemGitTooOld:
		return GitTooOld(v.Version), true
	case ProblemGitVersionUnreadable:
		return ReasonGitVersionUnreadable, true
	case ProblemFolderGone:
		return ReasonFolderGone, true
	case ProblemNotARepository:
		return ReasonNotARepository, true
	}
	return Refusal{}, false
}

// Notice is the status a view derives while it holds: an Info that blocks nothing. Nothing is
// one today (an unreadable git version was, until D216, and is now a refusal); the function
// stays so a view reads one place for both.
func (v Verdict) Notice() (Refusal, bool) { return Refusal{}, false }

// Availability is the verdict as the one field the header and the handler read.
func (v Verdict) Availability() shortcut.Availability {
	if r, blocked := v.Refusal(); blocked {
		return r.Availability()
	}
	return shortcut.Availability{}
}

// EntryAvailability is the availability of the key that opens the view from ws, computed
// from the facts. The header of ws greys the key with it and the key refuses with it.
func EntryAvailability(f Facts) shortcut.Availability { return Assess(f).Availability() }

// WritesAvailability is the availability of every action that changes a repository. The view
// reads everywhere git runs; its writes are available on Linux and on WSL2 only, until the
// runs of the Windows and macOS jobs show no unexplained failure (D211). WSL1 is Linux for
// the operating system and is not measured.
func WritesAvailability(goos string, wsl wslenv.Kind) shortcut.Availability {
	if goos == "linux" && (wsl == wslenv.KindNone || wsl == wslenv.KindWSL2) {
		return shortcut.Availability{}
	}
	return ReasonWritesNeedLinux.Availability()
}
