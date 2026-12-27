package gitread

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// UntrackedMode says how the untracked files are listed.
type UntrackedMode int

const (
	// UntrackedNormal lists an untracked directory as one entry ("dir/"), git's default.
	UntrackedNormal UntrackedMode = iota
	// UntrackedAll lists every untracked file.
	UntrackedAll
	// UntrackedNo lists none.
	UntrackedNo
)

// FileKind is the kind of record of a status.
type FileKind int

const (
	// FileOrdinary is a file changed in the index, the work tree or both.
	FileOrdinary FileKind = iota + 1
	// FileRenamed is a file renamed or copied; From is its old path.
	FileRenamed
	// FileUnmerged is a file in conflict; Index and Worktree hold the two letters of the
	// conflict ("UU", "AA", "DU"...).
	FileUnmerged
	// FileUntracked is a file git does not track.
	FileUntracked
	// FileIgnored is an ignored file (never asked for today).
	FileIgnored
)

// StatusFile is one entry of a status.
type StatusFile struct {
	Kind FileKind
	// Index and Worktree are the two letters of the status, the state in the index and the
	// state in the work tree: 'M' modified, 'T' type changed, 'A' added, 'D' deleted, 'R'
	// renamed, 'C' copied, '.' unchanged; for FileUnmerged the letters of the conflict
	// ('U' is "unmerged"); 0 for an untracked or ignored file.
	Index, Worktree byte
	// Path is the path as git printed it, relative to the top of the work tree and not
	// quoted (the output is NUL-separated). It may hold any byte but NUL.
	Path string
	// From is the old path of a renamed or copied file.
	From string
	// Score is the similarity of a rename or a copy, 0 to 100; 0 when not a rename or a copy.
	Score int
	// Submodule describes the entry when it is a submodule.
	Submodule Submodule
	// IndexID is the object name the index holds for the file (hI of the porcelain v2 format), so a
	// file staged again with other content is another entry although its letters are the same; for a
	// conflict it is the three names of the stages, comma separated. Empty for an untracked or an
	// ignored file. WorktreeMode is the mode of the file in the work tree (mW, six octal digits), "000000"
	// when there is none. Both come with the status, at no process more.
	IndexID      string
	WorktreeMode string
}

// Submodule says what changed in a submodule entry. The status never looks inside a
// submodule (its configuration is not audited): only the commit it points at is compared, so
// ModifiedContent and Untracked stay false.
type Submodule struct {
	Is              bool
	CommitChanged   bool
	ModifiedContent bool
	Untracked       bool
}

// Staged reports whether the file has a change in the index.
func (f StatusFile) Staged() bool {
	return (f.Kind == FileOrdinary || f.Kind == FileRenamed) && f.Index != '.' && f.Index != 0
}

// Unstaged reports whether the file has a change in the work tree.
func (f StatusFile) Unstaged() bool {
	return (f.Kind == FileOrdinary || f.Kind == FileRenamed) && f.Worktree != '.' && f.Worktree != 0
}

// Conflicted reports whether the file is in conflict.
func (f StatusFile) Conflicted() bool { return f.Kind == FileUnmerged }

// BranchStatus is the header of a status.
type BranchStatus struct {
	// Commit is the hash HEAD points at; empty when the branch is unborn.
	Commit string
	// Head is the name of the current branch; empty when HEAD is detached.
	Head string
	// Detached says HEAD points at a commit and no branch.
	Detached bool
	// Unborn says the current branch has no commit yet.
	Unborn bool
	// Upstream is the name of the upstream branch ("origin/main"); empty when there is none.
	Upstream string
	// HasCounts says Ahead and Behind were printed (an upstream that exists, on a git and a
	// configuration that count).
	HasCounts bool
	// Ahead and Behind are the commits ahead of and behind the upstream.
	Ahead, Behind int
}

// Status is what `git status` says of a work tree.
type Status struct {
	Branch BranchStatus
	// Files are the first MaxFiles entries, in the order git printed them.
	Files []StatusFile
	// Total is the number of entries git printed; a lower bound when Truncated.
	Total int
	// Truncated says git was stopped at the cap on its output: Total and Files are what was
	// read before it, and the status is not complete.
	Truncated bool
	// Skipped is the number of records of a kind this package does not know, left out.
	Skipped int
	// Unreadable are the first MaxUnreadable folders git said it could not open while it looked for
	// changes (`warning: could not open directory '<path>': <reason>` on its standard error, an exit
	// of 0): a folder it cannot list, for want of the right or because its path is too long for the
	// system (core.longpaths=false on Windows), is left out of Files with nothing in the output, so
	// the status is not the whole of the work tree. The paths are git's own text, kept raw, relative
	// to the work tree; UnreadableTotal counts every such line, past the cap too.
	Unreadable      []string
	UnreadableTotal int
	// StderrCut says git wrote more on its standard error than the executor keeps (gitexec.Result.StderrDropped): a
	// warning of a folder it could not open may be in the part that was dropped, so the status is not known to be whole.
	StderrCut bool
}

// MaxUnreadable is how many unreadable folders a Status names; the others are only counted.
const MaxUnreadable = 16

// Whole says the status lists every change of the work tree: nothing cut at a cap, no record left
// out, no folder git could not read and no standard error cut short.
func (s Status) Whole() bool {
	return !s.Truncated && s.Skipped == 0 && s.Hidden() == 0 && s.UnreadableTotal == 0 && !s.StderrCut
}

// Hidden is the number of entries that were read and are not in Files ("and n more").
func (s Status) Hidden() int { return s.Total - len(s.Files) }

// StatusRequest asks for a status.
type StatusRequest struct {
	// Untracked is how the untracked files are listed; the zero value is UntrackedNormal.
	Untracked UntrackedMode
	// MaxFiles lowers MaxFiles; zero is MaxFiles.
	MaxFiles int
}

// ReadStatus reads the status of the work tree at repo. The command is
// `status --porcelain=v2 -z --branch --renames --untracked-files=<mode>`: a stable format,
// NUL-separated so that any file name is exact, with every option spelled out so that the
// user's `status.*` settings and the repository's change nothing. `--ignore-submodules=dirty`
// is imposed by the executor: a submodule is compared by the commit it points at and never
// asked for its own status, which would run the filters of a configuration nobody audited.
// The index is not refreshed on disk and its lock is not taken (GIT_OPTIONAL_LOCKS=0), so a
// status can be read while another git command holds the lock.
//
// Its command goes before the others when it waits for a slot (see MaxInFlight): it starts when
// the state has answered, behind every read that started with the opening, and the Changes level
// waits for it.
func ReadStatus(ctx context.Context, repo string, req StatusRequest) (Status, error) {
	v, err := doStatus(gatingReads(ctx), repo, req)
	return v, fail("status", err)
}

func doStatus(ctx context.Context, repo string, req StatusRequest) (Status, error) {
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "status",
		Opts:   []string{"--porcelain=v2", "-z", "--branch", "--renames", "--untracked-files=" + req.Untracked.option()},
		MaxOut: maxStatusOutput,
	})
	var st Status
	switch {
	case err == nil:
		st = parseStatus(res.Stdout, capOr(req.MaxFiles, MaxFiles), false)
	case errors.Is(err, gitexec.ErrOutputTooLarge):
		st = parseStatus(res.Stdout, capOr(req.MaxFiles, MaxFiles), true)
	default:
		return Status{}, err
	}
	st.Unreadable, st.UnreadableTotal = unreadableFolders(res.Stderr)
	st.StderrCut = res.StderrDropped > 0
	return st, nil
}

// The line git prints (dir.c, warning_errno) for a folder it cannot open while it reads the work tree. Every command
// runs with LC_ALL=C, so the text is git's English one. The reason after the path is the C library's (`Permission
// denied`, `Filename too long` on Windows) and is not read: the folder was not listed, whatever the cause.
const (
	unreadablePrefix = "warning: could not open directory '"
	unreadableSep    = "': "
)

// unreadableFolders reads the folders git could not open from its standard error: the first MaxUnreadable paths and
// how many lines there were. A path is cut at the last `': ` of its line, so a name that holds the separator keeps
// it; a line with no separator, or an empty path, is counted and not named.
func unreadableFolders(stderr string) (paths []string, total int) {
	for line := range strings.Lines(stderr) {
		rest, ok := strings.CutPrefix(strings.TrimRight(line, "\r\n"), unreadablePrefix)
		if !ok {
			continue
		}
		total++
		i := strings.LastIndex(rest, unreadableSep)
		if i <= 0 || len(paths) >= MaxUnreadable {
			continue
		}
		paths = append(paths, rest[:i])
	}
	return paths, total
}

func (m UntrackedMode) option() string {
	switch m {
	case UntrackedAll:
		return "all"
	case UntrackedNo:
		return "no"
	}
	return "normal"
}

// parseStatus reads the output of `status --porcelain=v2 -z --branch`: header records that
// start with "# " and then one record per entry (a rename takes two). truncated says the
// output was cut by a cap: what follows the last NUL is half a record, and a rename whose
// old path is missing is not an entry.
func parseStatus(out string, maxFiles int, truncated bool) Status {
	st := Status{Truncated: truncated}
	tokens := strings.Split(out, "\x00")
	if rest := tokens[len(tokens)-1]; rest != "" && !truncated {
		st.Skipped++
	}
	tokens = tokens[:len(tokens)-1]
	for i := 0; i < len(tokens); i++ {
		rec := tokens[i]
		if strings.HasPrefix(rec, "# ") {
			st.Branch.header(rec[2:])
			continue
		}
		f, wantOld, ok := parseEntry(rec)
		if !ok {
			st.Skipped++
			continue
		}
		if wantOld {
			if i+1 >= len(tokens) || tokens[i+1] == "" {
				if !truncated {
					st.Skipped++
				}
				break
			}
			i++
			f.From = tokens[i]
		}
		st.Total++
		if len(st.Files) < maxFiles {
			st.Files = append(st.Files, f)
		}
	}
	return st
}

// header reads one "# branch.*" line of the header; the others are not read.
func (b *BranchStatus) header(line string) {
	key, value, _ := strings.Cut(line, " ")
	switch key {
	case "branch.oid":
		switch {
		case value == "(initial)":
			b.Unborn = true
		case value != "":
			b.Commit = value
		}
	case "branch.head":
		switch value {
		case "(detached)":
			b.Detached = true
		default:
			b.Head = value
		}
	case "branch.upstream":
		b.Upstream = value
	case "branch.ab":
		plus, minus, ok := strings.Cut(value, " ")
		ahead, errA := strconv.Atoi(strings.TrimPrefix(plus, "+"))
		behind, errB := strconv.Atoi(strings.TrimPrefix(minus, "-"))
		if ok && errA == nil && errB == nil && strings.HasPrefix(plus, "+") && strings.HasPrefix(minus, "-") && ahead >= 0 && behind >= 0 {
			b.HasCounts, b.Ahead, b.Behind = true, ahead, behind
		}
	}
}

// parseEntry reads one entry record; wantOld says a rename or copy, whose old path is the
// next record.
func parseEntry(rec string) (f StatusFile, wantOld, ok bool) {
	if len(rec) < 3 || rec[1] != ' ' {
		return f, false, false
	}
	switch rec[0] {
	case '?', '!':
		f.Kind = FileUntracked
		if rec[0] == '!' {
			f.Kind = FileIgnored
		}
		f.Path = rec[2:]
		return f, false, f.Path != ""
	case '1':
		return entryFields(rec, 9, FileOrdinary)
	case '2':
		return entryFields(rec, 10, FileRenamed)
	case 'u':
		return entryFields(rec, 11, FileUnmerged)
	}
	return f, false, false
}

// entryFields splits a "1", "2" or "u" record in n space-separated fields, the last of which
// is the path and may hold spaces.
func entryFields(rec string, n int, kind FileKind) (f StatusFile, wantOld, ok bool) {
	parts := strings.SplitN(rec, " ", n)
	if len(parts) != n || len(parts[1]) != 2 || parts[n-1] == "" {
		return f, false, false
	}
	f.Kind, f.Index, f.Worktree, f.Path = kind, parts[1][0], parts[1][1], parts[n-1]
	// mW is the sixth field of an ordinary or a renamed entry and the seventh of a conflict, whose
	// hashes are the three that follow it; the others carry hI as their eighth
	mode, ids := parts[5], parts[7:8]
	if kind == FileUnmerged {
		mode, ids = parts[6], parts[7:10]
	}
	if !validMode(mode) {
		return f, false, false
	}
	for _, id := range ids {
		if !validObjectName(id) {
			return f, false, false
		}
	}
	f.WorktreeMode, f.IndexID = mode, strings.Join(ids, ",")
	sub := parts[2]
	switch {
	case len(sub) != 4:
		return f, false, false
	case sub[0] == 'S':
		f.Submodule = Submodule{Is: true, CommitChanged: sub[1] != '.', ModifiedContent: sub[2] != '.', Untracked: sub[3] != '.'}
	case sub[0] != 'N':
		return f, false, false
	}
	if kind == FileRenamed {
		score := parts[8]
		if len(score) < 2 || (score[0] != 'R' && score[0] != 'C') {
			return f, false, false
		}
		pct, err := strconv.Atoi(score[1:])
		if err != nil || pct < 0 || pct > 100 {
			return f, false, false
		}
		f.Score, wantOld = pct, true
	}
	return f, wantOld, true
}

// validMode accepts the mode git prints: six octal digits.
func validMode(m string) bool {
	if len(m) != 6 {
		return false
	}
	for _, c := range []byte(m) {
		if c < '0' || c > '7' {
			return false
		}
	}
	return true
}

// validObjectName accepts the name of an object as git prints it: 40 or 64 lower-case hexadecimal digits
// (all zeros for none).
func validObjectName(id string) bool {
	if len(id) != 40 && len(id) != 64 {
		return false
	}
	for _, c := range []byte(id) {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
