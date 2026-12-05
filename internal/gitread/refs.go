package gitread

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// RefKind is the namespace of a reference.
type RefKind int

const (
	// RefBranch is a local branch (refs/heads/).
	RefBranch RefKind = iota + 1
	// RefRemote is a remote-tracking branch (refs/remotes/).
	RefRemote
	// RefTag is a tag (refs/tags/).
	RefTag
)

// Ref is one reference.
type Ref struct {
	Kind RefKind
	// Name is the name without its namespace ("main", "origin/main", "v1.0"), as git has it.
	Name string
	// Full is the whole name ("refs/heads/main").
	Full string
	// Target is the object the reference names: the commit of a branch, the tag object of
	// an annotated tag.
	Target string
	// Commit is the commit the reference ends at: Target, or the object an annotated tag
	// points at when that is a commit; empty when it is not one (a tag of a tree, a tag of a
	// tag).
	Commit string
	// Annotated says the reference is an annotated tag.
	Annotated bool
	// Symbolic is what a symbolic reference points at (refs/remotes/origin/HEAD), else empty.
	Symbolic string
	// Current says the local branch is the one checked out in this work tree.
	Current bool
	// Worktree is the path of another worktree that has the branch checked out; empty if none.
	Worktree string
	// Upstream is the name of the branch a local branch tracks ("origin/main"), else empty.
	Upstream string
	// Track is how far the branch is from its upstream; meaningful when Upstream is not empty.
	Track Track
}

// Track is `%(upstream:track)`.
type Track struct {
	// Ahead and Behind are the commits the branch is ahead of and behind its upstream.
	Ahead, Behind int
	// Gone says the upstream no longer exists.
	Gone bool
}

// RefList is the references of a repository, grouped.
type RefList struct {
	Branches, Remotes, Tags []Ref
	// Total is the number of references of each kind that exist (an exact count unless
	// TotalExact is false), so that the view says "and n more".
	TotalBranches, TotalRemotes, TotalTags int
	// TotalExact says the totals were counted in full; false when even counting stopped at
	// the cap on the output.
	TotalExact bool
	// Skipped is the number of records that were not a reference of the namespace asked for.
	Skipped int
}

// Hidden is the number of references of each kind that were not kept.
func (l RefList) Hidden() (branches, remotes, tags int) {
	return l.TotalBranches - len(l.Branches), l.TotalRemotes - len(l.Remotes), l.TotalTags - len(l.Tags)
}

// ByCommit groups the references by the commit they end at, in the order branches, remote
// branches and tags, for the labels of a commit list. A reference that ends at no commit is
// left out.
func (l RefList) ByCommit() map[string][]Ref {
	out := map[string][]Ref{}
	for _, group := range [][]Ref{l.Branches, l.Remotes, l.Tags} {
		for _, r := range group {
			if r.Commit != "" {
				out[r.Commit] = append(out[r.Commit], r)
			}
		}
	}
	return out
}

// RefsRequest asks for the references.
type RefsRequest struct {
	// MaxPerKind lowers MaxRefs; zero is MaxRefs.
	MaxPerKind int
}

// refsFormat is the record of a reference: ten fields, each ended by a NUL (for-each-ref adds
// a line feed after the record). The references of a commit list come from here and not from
// `%D` of `log`, which prints names in a form that cannot be told apart from one another.
const refsFormat = "--format=%(refname)%00%(objectname)%00%(objecttype)%00%(*objectname)%00%(*objecttype)%00" +
	"%(upstream)%00%(upstream:track)%00%(HEAD)%00%(symref)%00%(worktreepath)%00"

const refFields = 10

// namespace is the prefix of the references of a kind.
func (k RefKind) namespace() string {
	switch k {
	case RefBranch:
		return "refs/heads/"
	case RefRemote:
		return "refs/remotes/"
	}
	return "refs/tags/"
}

// ReadRefs reads the local branches, the remote branches and the tags, each kind with its own
// `for-each-ref` over its own namespace (never `--all`: the references of other tools, such
// as refs/pull/ or refs/stash, are not read), the three started together. Each kind keeps at most MaxPerKind references,
// sorted by name; when a kind has more, one more command counts them, so the view can say
// "and n more" even for a repository with a hundred thousand branches.
func ReadRefs(ctx context.Context, repo string, req RefsRequest) (RefList, error) {
	v, err := doRefs(ctx, repo, req)
	return v, fail("references", err)
}

func doRefs(ctx context.Context, repo string, req RefsRequest) (RefList, error) {
	keep := capOr(req.MaxPerKind, MaxRefs)
	kinds := []RefKind{RefBranch, RefRemote, RefTag}
	type kindRead struct {
		refs    []Ref
		total   int
		exact   bool
		skipped int
		err     error
	}
	reads := make([]kindRead, len(kinds))
	fns := make([]func(), len(kinds))
	for i, kind := range kinds {
		fns[i] = func() {
			r := &reads[i]
			r.refs, r.total, r.exact, r.skipped, r.err = readKind(ctx, repo, kind, keep)
		}
	}
	together(fns...)

	var l RefList
	l.TotalExact = true
	for i, kind := range kinds {
		r := reads[i]
		if r.err != nil {
			return RefList{}, r.err
		}
		l.Skipped += r.skipped
		l.TotalExact = l.TotalExact && r.exact
		switch kind {
		case RefBranch:
			l.Branches, l.TotalBranches = r.refs, r.total
		case RefRemote:
			l.Remotes, l.TotalRemotes = r.refs, r.total
		default:
			l.Tags, l.TotalTags = r.refs, r.total
		}
	}
	return l, nil
}

func readKind(ctx context.Context, repo string, kind RefKind, keep int) (refs []Ref, total int, exact bool, skipped int, err error) {
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "for-each-ref",
		Opts:   []string{refsFormat, "--sort=refname", "--count=" + strconv.Itoa(keep+1)},
		Revs:   []string{kind.namespace()},
		MaxOut: maxRefsOutput,
	})
	cut := errors.Is(err, gitexec.ErrOutputTooLarge)
	if err != nil && !cut {
		return nil, 0, false, 0, err
	}
	refs, total, skipped, err = parseRefs(res.Stdout, kind, keep, cut)
	if err != nil {
		return nil, 0, false, 0, err
	}
	if total <= keep && !cut {
		return refs, total, true, skipped, nil
	}
	// more than the cap: count them, which costs two bytes of output a reference
	n, exact, err := countRefs(ctx, repo, kind)
	if err != nil {
		return nil, 0, false, 0, err
	}
	return refs, max(n, total), exact, skipped, nil
}

func countRefs(ctx context.Context, repo string, kind RefKind) (n int, exact bool, err error) {
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "for-each-ref",
		Opts:   []string{"--format=x"},
		Revs:   []string{kind.namespace()},
		MaxOut: maxRefsCountBytes,
	})
	cut := errors.Is(err, gitexec.ErrOutputTooLarge)
	if err != nil && !cut {
		return 0, false, err
	}
	return strings.Count(res.Stdout, "\n"), !cut, nil
}

// parseRefs reads the output of for-each-ref with refsFormat for the references of one kind. It
// keeps the first `keep` and counts them all in total. A record whose name is not in the
// namespace of the kind, has no name or has no valid object is skipped and counted. truncated
// says the output was cut by a cap, so that a record that is not whole is dropped; on an
// output that was not cut, one that is not whole is ErrUnexpectedOutput.
func parseRefs(out string, kind RefKind, keep int, truncated bool) (refs []Ref, total, skipped int, err error) {
	tokens := strings.Split(out, "\x00")
	if rest := tokens[len(tokens)-1]; rest != "" && rest != "\n" && !truncated {
		return nil, 0, 0, ErrUnexpectedOutput
	}
	tokens = tokens[:len(tokens)-1]
	if len(tokens)%refFields != 0 && !truncated {
		return nil, 0, 0, ErrUnexpectedOutput
	}
	for i := 0; i+refFields <= len(tokens); i += refFields {
		f := tokens[i : i+refFields]
		r, ok := refOf(kind, f)
		if !ok {
			skipped++
			continue
		}
		total++
		if len(refs) < keep {
			refs = append(refs, r)
		}
	}
	return refs, total, skipped, nil
}

func refOf(kind RefKind, f []string) (Ref, bool) {
	full := strings.TrimPrefix(f[0], "\n")
	ns := kind.namespace()
	if !strings.HasPrefix(full, ns) || len(full) == len(ns) || !isHash(f[1]) {
		return Ref{}, false
	}
	r := Ref{Kind: kind, Name: full[len(ns):], Full: full, Target: f[1], Symbolic: f[8]}
	switch f[2] {
	case "commit":
		r.Commit = f[1]
	case "tag":
		r.Annotated = true
		if f[4] == "commit" && isHash(f[3]) {
			r.Commit = f[3]
		}
	}
	if kind == RefBranch {
		r.Current = f[7] == "*"
		if !r.Current {
			r.Worktree = f[9]
		}
		if f[5] != "" {
			r.Upstream = strings.TrimPrefix(strings.TrimPrefix(f[5], "refs/remotes/"), "refs/heads/")
			r.Track = parseTrack(f[6])
		}
	}
	return r, true
}

// parseTrack reads `%(upstream:track)`: "", "[ahead 1]", "[behind 2]", "[ahead 1, behind 2]"
// or "[gone]". Anything else is read as in sync.
func parseTrack(s string) Track {
	inner, ok := strings.CutSuffix(strings.TrimPrefix(s, "["), "]")
	if !ok || !strings.HasPrefix(s, "[") {
		return Track{}
	}
	if inner == "gone" {
		return Track{Gone: true}
	}
	var t Track
	for _, part := range strings.Split(inner, ", ") {
		word, n, ok := strings.Cut(part, " ")
		count, err := strconv.Atoi(n)
		if !ok || err != nil || count < 0 {
			return Track{}
		}
		switch word {
		case "ahead":
			t.Ahead = count
		case "behind":
			t.Behind = count
		default:
			return Track{}
		}
	}
	return t
}
