package gitread

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// CommitFilesRequest asks for the files a commit changed.
type CommitFilesRequest struct {
	// Commit is the full hash of the commit.
	Commit string
	// MaxFiles lowers MaxCommitFiles; zero is MaxCommitFiles.
	MaxFiles int
	// LazyFetchRisk is LazyFetchRisk of the state and the version the caller knows; a list that
	// would fetch is refused with ErrWouldFetch, as a diff is.
	LazyFetchRisk bool
}

// CommitFile is one file a commit changed.
type CommitFile struct {
	// Status is the letter git prints: 'A' added, 'M' modified, 'D' deleted, 'R' renamed, 'C'
	// copied, 'T' type changed (a file that became a link or the other way round).
	Status byte
	// Path is the path as git printed it, relative to the top of the work tree and not quoted
	// (the output is NUL-separated). It may hold any byte but NUL.
	Path string
	// From is the old path of a renamed or copied file.
	From string
	// Score is the similarity of a rename or a copy, 0 to 100; 0 for the other statuses.
	Score int
}

// CommitFiles is the files a commit changed against its first parent.
type CommitFiles struct {
	// Files are the first MaxCommitFiles files, in the order git printed them (by path).
	Files []CommitFile
	// Total is the number of files git printed; a lower bound when Truncated.
	Total int
	// Truncated says git was stopped at the cap on its output: Total and Files are what was read
	// before it, and the list is not complete.
	Truncated bool
}

// Hidden is the number of files that were read and are not in Files ("and n more").
func (c CommitFiles) Hidden() int { return c.Total - len(c.Files) }

// ReadCommitFiles reads the files one commit changed against its first parent (a root commit
// against nothing, a merge against its first parent, whatever log.diffMerges says). The command
// is `log --max-count=1 --format= --diff-merges=first-parent --name-status -z -M --find-copies
// --root <commit>`: names and statuses only, NUL-separated so that any path is exact, with every
// option spelled out so that the `log.*` settings and `diff.renames` change nothing. The setting that
// bounds the quadratic cost of finding copies, `diff.renameLimit`, is not the repository's to choose: the
// Read profile fixes it (400). The command compares two trees and the output holds names and statuses only,
// but the detection of renames and copies reads attributes and, to measure how alike two files are, may read
// the content of a clean file of the work tree instead of its blob (git never does it for a file a filter or
// a line-ending conversion would touch, and no program starts: the executor adds `--no-ext-diff
// --no-textconv` like for every diff). Line counts are not read: `--numstat` cannot
// be asked next to `--name-status`, and the form that can reads the content of every blob, which
// a commit of thousands of files makes slow.
//
// Renames and copies are detected, which reads blobs, so a partial clone that would download one
// is refused before anything starts (LazyFetchRisk), as a diff is.
func ReadCommitFiles(ctx context.Context, repo string, req CommitFilesRequest) (CommitFiles, error) {
	v, err := doCommitFiles(ctx, repo, req)
	return v, fail("commit files", err)
}

func doCommitFiles(ctx context.Context, repo string, req CommitFilesRequest) (CommitFiles, error) {
	if !isHash(req.Commit) {
		return CommitFiles{}, ErrInvalidRequest
	}
	if req.LazyFetchRisk {
		return CommitFiles{}, ErrWouldFetch
	}
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "log",
		Opts: []string{"--max-count=1", "--format=", "--diff-merges=first-parent", "--name-status", "-z",
			"-M", "--find-copies", "--root"},
		Revs:   []string{req.Commit},
		MaxOut: maxCommitFilesOutput,
	})
	cut := errors.Is(err, gitexec.ErrOutputTooLarge)
	if err != nil && !cut {
		return CommitFiles{}, err
	}
	return parseCommitFiles(res.Stdout, capOr(req.MaxFiles, MaxCommitFiles), cut)
}

// parseCommitFiles reads the output of `log --name-status -z --format=`: one record per file, a
// status token ("M", "R088", "C100") then its path, and for a rename or a copy the old path then the
// new one. truncated says the output was cut by a cap: what follows the last NUL is half a record
// and a record that lacks a path is not one, both dropped; on an output that was not cut, any
// departure from the shape is ErrUnexpectedOutput and nothing is returned.
func parseCommitFiles(out string, maxFiles int, truncated bool) (CommitFiles, error) {
	list := CommitFiles{Truncated: truncated}
	tokens := strings.Split(out, "\x00")
	if tokens[len(tokens)-1] != "" && !truncated {
		return CommitFiles{}, ErrUnexpectedOutput
	}
	tokens = tokens[:len(tokens)-1]
	for i := 0; i < len(tokens); {
		f, paths, ok := commitFileStatus(tokens[i])
		if !ok {
			return CommitFiles{}, ErrUnexpectedOutput
		}
		if i+paths > len(tokens)-1 {
			if !truncated {
				return CommitFiles{}, ErrUnexpectedOutput
			}
			break // a record cut before its last path
		}
		if paths == 2 {
			f.From, f.Path = tokens[i+1], tokens[i+2]
		} else {
			f.Path = tokens[i+1]
		}
		if f.Path == "" || (paths == 2 && f.From == "") {
			return CommitFiles{}, ErrUnexpectedOutput
		}
		i += 1 + paths
		list.Total++
		if len(list.Files) < maxFiles {
			list.Files = append(list.Files, f)
		}
	}
	return list, nil
}

// commitFileStatus reads a status token and says how many paths follow it: two for a rename or a
// copy, which carry a score, one for the others.
func commitFileStatus(tok string) (f CommitFile, paths int, ok bool) {
	if tok == "" {
		return f, 0, false
	}
	switch tok[0] {
	case 'A', 'M', 'D', 'T':
		return CommitFile{Status: tok[0]}, 1, len(tok) == 1
	case 'R', 'C':
		digits := tok[1:]
		if len(digits) == 0 || len(digits) > 3 {
			return f, 0, false
		}
		score, err := strconv.Atoi(digits)
		if err != nil || score < 0 || score > 100 || digits[0] == '+' || digits[0] == '-' {
			return f, 0, false
		}
		return CommitFile{Status: tok[0], Score: score}, 2, true
	}
	return f, 0, false
}
