package gitread

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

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
	// UpstreamRemote is the remote the upstream lives on, as `branch.<name>.remote` says it
	// (`%(upstream:remotename)`: "origin", "." for an upstream that is a local branch); empty when
	// the branch has no upstream. It is the repository's own text, never checked here.
	UpstreamRemote string
	// UpstreamFull is the whole name of the upstream as git has it ("refs/remotes/origin/main", or
	// "refs/heads/dev" for a local branch), the one the remote-tracking update of a push is made on.
	UpstreamFull string
	// UpstreamRef is the reference the upstream names ON THE REMOTE (`%(upstream:remoteref)`, the
	// `branch.<name>.merge` value: "refs/heads/main"): where a push of the branch goes. The
	// repository's own text, never checked here.
	UpstreamRef string
	// PushRemote is the remote a plain `git push` of the branch would use (`%(push:remotename)`:
	// `branch.<name>.pushRemote`, else `remote.pushDefault`, else the upstream's remote); empty when
	// git names none.
	PushRemote string
	// Subject is the first line of the commit the branch is on, raw and cut at MaxSubjectBytes, for a
	// local branch only.
	Subject string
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

// refsFormat is the record of a reference: eleven fields, each ended by a NUL (for-each-ref adds
// a line feed after the record). The references of a commit list come from here and not from
// `%D` of `log`, which prints names in a form that cannot be told apart from one another.
const refsFormat = "--format=%(refname)%00%(objectname)%00%(objecttype)%00%(*objectname)%00%(*objecttype)%00" +
	"%(upstream)%00%(upstream:track)%00%(HEAD)%00%(symref)%00%(worktreepath)%00%(upstream:remotename)%00" +
	"%(upstream:remoteref)%00%(push:remotename)%00%(contents:subject)%00"

const refFields = 14

// MaxSubjectBytes bounds the subject of a branch tip a reference carries.
const MaxSubjectBytes = 200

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

// ReadRefs reads the local branches, the remote branches and the tags with ONE `for-each-ref` over
// the three namespaces (never `--all`: the references of other tools, such as refs/pull/ or
// refs/stash, are not read), the kind of each reference read from the namespace its name starts
// with. Each kind keeps at most MaxPerKind references, sorted by name.
//
// The one command is not enough when a kind has more than it keeps, when the references are more
// than the command was asked for, or when its output was cut by the cap: then each kind is read with
// a `for-each-ref` of its own, started together, and a kind with more than MaxPerKind has one more
// command that counts them, so the view can say "and n more" even for a repository with a hundred
// thousand branches. A repository that is under the caps, which is nearly every repository, costs
// one command and not three.
func ReadRefs(ctx context.Context, repo string, req RefsRequest) (RefList, error) {
	v, err := doRefs(ctx, repo, req)
	return v, fail("references", err)
}

// refKinds is the order the kinds are listed in, which is the order their namespaces sort in:
// `--sort=refname` over the three at once puts the branches first, then the remote branches, then
// the tags, and each kind in the order its own command would give.
var refKinds = []RefKind{RefBranch, RefRemote, RefTag}

func doRefs(ctx context.Context, repo string, req RefsRequest) (RefList, error) {
	keep := capOr(req.MaxPerKind, MaxRefs)
	if l, whole, err := readAllKinds(ctx, repo, keep); err != nil {
		return RefList{}, err
	} else if whole {
		return l, nil
	}
	return readEachKind(ctx, repo, keep)
}

// readAllKinds reads the three namespaces with one command. whole is false when what it read is not
// the whole answer (the output was cut, a kind holds more than keep, or the command stopped at its
// count), and the caller reads each kind on its own.
func readAllKinds(ctx context.Context, repo string, keep int) (l RefList, whole bool, err error) {
	// one more than every kind may keep: reaching it means there may be references the command
	// did not list
	count := len(refKinds)*keep + 1
	opts := []string{refsFormat, "--sort=refname", "--count=" + strconv.Itoa(count)}
	revs := make([]string, len(refKinds))
	for i, k := range refKinds {
		revs[i] = k.namespace()
	}
	res, err := run(ctx, gitexec.Spec{Repo: repo, Profile: gitexec.Read, Sub: "for-each-ref", Opts: opts, Revs: revs, MaxOut: maxRefsOutput})
	if errors.Is(err, gitexec.ErrOutputTooLarge) {
		return RefList{}, false, nil
	}
	if err != nil {
		return RefList{}, false, err
	}
	records, err := splitRefs(res.Stdout, false)
	if err != nil {
		return RefList{}, false, err
	}
	if len(records) >= count {
		return RefList{}, false, nil
	}
	l.TotalExact = true
	for _, f := range records {
		kind, ok := kindOf(f[0])
		if !ok {
			l.Skipped++
			continue
		}
		r, ok := refOf(kind, f)
		if !ok {
			l.Skipped++
			continue
		}
		switch kind {
		case RefBranch:
			l.Branches = append(l.Branches, r)
		case RefRemote:
			l.Remotes = append(l.Remotes, r)
		default:
			l.Tags = append(l.Tags, r)
		}
	}
	if len(l.Branches) > keep || len(l.Remotes) > keep || len(l.Tags) > keep {
		return RefList{}, false, nil
	}
	l.TotalBranches, l.TotalRemotes, l.TotalTags = len(l.Branches), len(l.Remotes), len(l.Tags)
	return l, true, nil
}

// kindOf is the kind of a reference by the namespace its name starts with.
func kindOf(name string) (RefKind, bool) {
	name = strings.TrimPrefix(name, "\n")
	for _, k := range refKinds {
		if strings.HasPrefix(name, k.namespace()) {
			return k, true
		}
	}
	return 0, false
}

// readEachKind reads each kind with a `for-each-ref` over its own namespace, the three started
// together.
func readEachKind(ctx context.Context, repo string, keep int) (RefList, error) {
	type kindRead struct {
		refs    []Ref
		total   int
		exact   bool
		skipped int
		err     error
	}
	reads := make([]kindRead, len(refKinds))
	fns := make([]func(), len(refKinds))
	for i, kind := range refKinds {
		fns[i] = func() {
			r := &reads[i]
			r.refs, r.total, r.exact, r.skipped, r.err = readKind(ctx, repo, kind, keep)
		}
	}
	together(fns...)

	var l RefList
	l.TotalExact = true
	for i, kind := range refKinds {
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

// splitRefs cuts the output of for-each-ref with refsFormat into its records of refFields fields.
// truncated says the output was cut by a cap, so that a record that is not whole is dropped; on an
// output that was not cut, one that is not whole is ErrUnexpectedOutput.
func splitRefs(out string, truncated bool) ([][]string, error) {
	tokens := strings.Split(out, "\x00")
	if rest := tokens[len(tokens)-1]; rest != "" && rest != "\n" && !truncated {
		return nil, ErrUnexpectedOutput
	}
	tokens = tokens[:len(tokens)-1]
	if len(tokens)%refFields != 0 && !truncated {
		return nil, ErrUnexpectedOutput
	}
	var records [][]string
	for i := 0; i+refFields <= len(tokens); i += refFields {
		records = append(records, tokens[i:i+refFields])
	}
	return records, nil
}

// parseRefs reads the output of for-each-ref with refsFormat for the references of one kind. It
// keeps the first `keep` and counts them all in total. A record whose name is not in the
// namespace of the kind, has no name or has no valid object is skipped and counted (see
// splitRefs for what a cut output does).
func parseRefs(out string, kind RefKind, keep int, truncated bool) (refs []Ref, total, skipped int, err error) {
	records, err := splitRefs(out, truncated)
	if err != nil {
		return nil, 0, 0, err
	}
	for _, f := range records {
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
			r.UpstreamRemote = f[10]
			r.UpstreamFull = f[5]
			r.UpstreamRef = f[11]
			r.Track = parseTrack(f[6])
		}
		r.PushRemote = f[12]
		r.Subject = cutSubject(f[13])
	}
	return r, true
}

// cutSubject keeps at most MaxSubjectBytes of a subject, cut at a character boundary.
func cutSubject(s string) string {
	if len(s) <= MaxSubjectBytes {
		return s
	}
	cut := MaxSubjectBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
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
