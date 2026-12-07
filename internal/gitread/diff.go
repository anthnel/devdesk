package gitread

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// DiffTarget says what is compared.
type DiffTarget int

const (
	// DiffWorktree is the work tree against the index.
	DiffWorktree DiffTarget = iota + 1
	// DiffStaged is the index against HEAD.
	DiffStaged
	// DiffCommit is a commit against its first parent (against nothing for a root).
	DiffCommit
)

// DiffRequest asks for the text of a diff.
type DiffRequest struct {
	Target DiffTarget
	// Commit is the full hash of the commit, for DiffCommit.
	Commit string
	// Path limits the diff to one path, taken as a file name; empty is every path.
	Path string
	// From is the previous name of a renamed or copied path, taken as a file name too. With
	// Path it makes the diff show both halves of the rename (the diff has no rename
	// detection, so it is the removal of From and the addition of Path); it needs a Path.
	From string
	// Context is the number of lines of context, at most 1000; zero is git's default of 3.
	Context int
	// WholeFile asks for every line of each file in the diff, the unchanged ones included, as
	// one hunk per file: the context is WholeFileContext lines, whatever Context says. The read
	// stays bounded by the same caps, so a file longer than them is cut like any diff (Truncated).
	WholeFile bool
	// MaxBytes and MaxLines lower MaxDiffBytes and MaxDiffLines; zero is the cap.
	MaxBytes int64
	MaxLines int
	// LazyFetchRisk is LazyFetchRisk of the state and the version the caller knows; a diff
	// that would fetch is refused with ErrWouldFetch.
	LazyFetchRisk bool
}

// Diff is the text of a diff.
type Diff struct {
	// Text is the diff as git printed it, cut at a whole line when Truncated. It is raw:
	// it may hold escape sequences and bytes that are not UTF-8.
	Text string
	// Lines is the number of lines of Text.
	Lines int
	// Truncated says the diff is longer than what Text holds.
	Truncated bool
}

// maxContext bounds the lines of context a request may ask for.
const maxContext = 1000

// WholeFileContext is the context of a WholeFile read. It is a fixed number and never one the caller
// types: more than any file the caps let through (MaxDiffLines is 20 000), and far under what git can
// hold in an int, whose overflow prints a diff of no content instead of failing. The executor refuses
// a -U of more than seven digits for the same reason.
const WholeFileContext = 1_000_000

// ReadDiff reads a diff as text, bounded and raw. The command is `diff -p` (work tree against
// the index, or with --cached the index against HEAD) or `show -p -m --first-parent` (a commit
// against its first parent; `-U` with WholeFileContext lines for a whole-file read) with no color, no rename detection, no header for a commit, and the
// path given as a file name. The executor adds `--no-ext-diff --no-textconv` and
// `--ignore-submodules=dirty`, so no `diff.external`, no diff driver and no textconv runs: the
// diff is the one of the raw content (the view says so), and a submodule shows as the commit it
// points at. An untracked file has no diff. A partial clone that would download an object is
// refused before anything starts (LazyFetchRisk), and on a git that has GIT_NO_LAZY_FETCH the
// read fails instead of fetching.
func ReadDiff(ctx context.Context, repo string, req DiffRequest) (Diff, error) {
	v, err := doDiff(ctx, repo, req)
	return v, fail("diff", err)
}

func doDiff(ctx context.Context, repo string, req DiffRequest) (Diff, error) {
	spec, err := diffSpec(repo, req)
	if err != nil {
		return Diff{}, err
	}
	if req.LazyFetchRisk {
		return Diff{}, ErrWouldFetch
	}
	maxBytes, maxLines := int64(MaxDiffBytes), capOr(req.MaxLines, MaxDiffLines)
	if req.MaxBytes > 0 && req.MaxBytes < maxBytes {
		maxBytes = req.MaxBytes
	}
	spec.MaxOut = maxBytes + 1 // one byte more than the cap tells a diff that is exactly the cap from a longer one
	res, err := run(ctx, spec)
	cut := errors.Is(err, gitexec.ErrOutputTooLarge)
	if err != nil && !cut {
		return Diff{}, err
	}
	return boundDiff(res.Stdout, maxBytes, maxLines, cut), nil
}

func diffSpec(repo string, req DiffRequest) (gitexec.Spec, error) {
	spec := gitexec.Spec{Repo: repo, Profile: gitexec.Read}
	opts := []string{"-p", "--no-color", "--no-renames"}
	switch {
	case req.WholeFile:
		opts = append(opts, "-U"+strconv.Itoa(WholeFileContext))
	case req.Context > 0:
		opts = append(opts, "-U"+strconv.Itoa(min(req.Context, maxContext)))
	}
	switch {
	case req.Path == "" && req.From != "":
		return spec, ErrInvalidRequest
	case req.Path != "" && req.From != "" && req.From != req.Path:
		spec.Paths = []string{req.From, req.Path}
	case req.Path != "":
		spec.Paths = []string{req.Path}
	}
	switch req.Target {
	case DiffWorktree, DiffStaged:
		if req.Commit != "" {
			return spec, ErrInvalidRequest
		}
		spec.Sub = "diff"
		if req.Target == DiffStaged {
			opts = append(opts, "--cached")
		}
	case DiffCommit:
		if !isHash(req.Commit) {
			return spec, ErrInvalidRequest
		}
		spec.Sub = "show"
		opts = append(opts, "--format=", "-m", "--first-parent")
		spec.Revs = []string{req.Commit}
	default:
		return spec, ErrInvalidRequest
	}
	spec.Opts = opts
	return spec, nil
}

// boundDiff cuts the text of a diff at the caps, on a whole line, and counts its lines.
// cut says git was stopped at the cap on its output, so that the text is a prefix.
func boundDiff(out string, maxBytes int64, maxLines int, cut bool) Diff {
	d := Diff{Truncated: cut}
	if int64(len(out)) > maxBytes {
		out, d.Truncated = out[:maxBytes], true
		out = wholeLines(out)
	}
	if n := strings.Count(out, "\n"); n > maxLines {
		d.Truncated = true
		i := 0
		for k := 0; k < maxLines; k++ {
			i += strings.IndexByte(out[i:], '\n') + 1
		}
		out = out[:i]
	}
	d.Text = out
	d.Lines = strings.Count(out, "\n")
	if out != "" && !strings.HasSuffix(out, "\n") {
		d.Lines++
	}
	return d
}

// wholeLines drops what follows the last line feed of a text that was cut; a text with no line
// feed at all (one very long line) is cut at the last character instead, never inside one.
func wholeLines(s string) string {
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[:i+1]
	}
	for len(s) > 0 {
		if r, size := utf8.DecodeLastRuneInString(s); r == utf8.RuneError && size == 1 {
			s = s[:len(s)-1] // half a character, or a byte that was never one
			continue
		}
		break
	}
	return s
}
