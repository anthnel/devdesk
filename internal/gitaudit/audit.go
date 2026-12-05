// Package gitaudit reads the configuration a repository carries in itself and says whether
// DevDesk may write to it. The repository's own configuration (.git/config, config.worktree
// and every file they include) is the one a hostile repository controls: a key there can
// name a program git starts, move the work tree or redirect the network. The user's global
// and system files are the user's own and are not audited.
//
// The audit reads through gitexec (profile Read, one `git config --list` of the closed
// forms that profile admits) and starts nothing else; the verdict it returns holds no value,
// no path and no name taken from the repository, so it can be logged as it is. See
// docs/architecture/git-graph.md ("Config audit").
//
// The audit is a snapshot. A key written between the read and the command is not seen: the
// caller of a write reads again right before it, and the settings of the executor's profile
// stay the second line.
package gitaudit

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// Origin says which file of the repository's own configuration an entry came from. It
// carries no path.
type Origin uint8

const (
	// OriginLocal is the repository's own file, .git/config.
	OriginLocal Origin = iota + 1
	// OriginWorktree is config.worktree, which git reads when extensions.worktreeConfig is on.
	OriginWorktree
	// OriginIncluded is a file one of them includes (include.path, includeIf): git follows
	// it, so what it sets applies as if it were written in the repository.
	OriginIncluded
)

func (o Origin) String() string {
	switch o {
	case OriginLocal:
		return ".git/config"
	case OriginWorktree:
		return "config.worktree"
	case OriginIncluded:
		return "an included file"
	}
	return "the configuration"
}

// Finding is a setting that is not safe: refused, or unknown. Key is the key's shape
// (`merge.<name>.driver`): the subsection, which is the repository's own text (a path, a
// URL that may carry a password), is never kept. Count is how many entries have that
// shape, class, reason and origin.
type Finding struct {
	Key    string
	Class  Class
	Reason Reason
	Origin Origin
	Count  int
}

// Message is the sentence a refusal shows. It names the key's shape and a fixed reason, so
// it is fit for the footer and for the log.
func (f Finding) Message() string {
	where := f.Origin.String()
	switch {
	case f.Reason == ReasonUnreadable:
		return "The configuration of this repository could not be read"
	case f.Class == Unknown && f.Origin == OriginIncluded:
		return "Unknown setting in a file this repository's .git/config includes: " + f.Key
	case f.Class == Unknown:
		return "Unknown setting in this repository's " + where + ": " + f.Key
	case f.Origin == OriginIncluded:
		return "A file this repository's .git/config includes sets " + f.Key + ", which " + string(f.Reason)
	}
	return "This repository's " + where + " sets " + f.Key + ", which " + string(f.Reason)
}

// maxFindings bounds the distinct findings a verdict keeps.
const maxFindings = 64

// Verdict is what the audit found. The zero value is a verdict that was never read, and
// refuses.
type Verdict struct {
	// Entries is how many settings of the repository's own configuration were judged, and
	// the four counts split them by class.
	Entries                             int
	Safe, Neutralized, Refused, Unknown int
	// Includes counts the include.path and includeIf entries git followed: the entries of
	// the files they name are among the ones judged, with OriginIncluded. An includeIf
	// whose condition does not hold now is not followed by git and is not seen.
	Includes int
	// HooksInRepo is set when a local core.hooksPath stays inside the repository, which
	// the audit accepts: whoever runs hooks (a commit) resolves and announces the folder.
	HooksInRepo bool
	// Findings are the refused settings, then the unknown ones, each in the order of the
	// listing, without the safe and the neutralized ones, at most 64 shapes of each kind.
	// Truncated says a bound was hit; the counts above stay exact and Refusal reads them.
	Findings  []Finding
	Truncated bool

	read bool
}

// Policy says which findings refuse a write.
type Policy uint8

const (
	// RefuseProgramKeys refuses a write when a setting is in the refused list: the policy
	// today. An unknown setting is reported in the verdict and does not refuse.
	RefuseProgramKeys Policy = iota
	// RefuseUnknownKeys also refuses a write on a setting the table does not list: the
	// strict audit, switched on once a sample of real repositories shows it would refuse
	// few of them.
	RefuseUnknownKeys
)

// Refusal returns the setting that refuses a write under the policy, if any: a refused
// setting first, then, under RefuseUnknownKeys, an unknown one. A verdict that was never
// read refuses.
func (v Verdict) Refusal(p Policy) (Finding, bool) {
	if !v.read {
		return Finding{Class: Refused, Reason: ReasonUnreadable}, true
	}
	// The counts are exact and the list is bounded, so the counts decide: a list that lost
	// its refused finding to the bound still refuses.
	if v.Refused > 0 {
		for _, f := range v.Findings {
			if f.Class == Refused {
				return f, true
			}
		}
		return Finding{Key: "<not listed>", Class: Refused, Reason: ReasonUnreadable}, true
	}
	if p == RefuseUnknownKeys && v.Unknown > 0 {
		for _, f := range v.Findings {
			if f.Class == Unknown {
				return f, true
			}
		}
		return Finding{Key: "<not listed>", Class: Unknown, Reason: ReasonUnknown}, true
	}
	return Finding{}, false
}

// Accepted reports whether a write is allowed under the policy.
func (v Verdict) Accepted(p Policy) bool {
	_, refused := v.Refusal(p)
	return !refused
}

// ReadError is the error of an audit that could not read the configuration. Its text is
// fixed (no path, no value, no line of git's own message); the cause is kept for errors.Is
// (gitexec.ErrTimeout, gitexec.ErrWrongRepository, a cancelled context). A write whose audit
// failed is refused: there is no verdict to accept it with.
type ReadError struct{ cause error }

func (e *ReadError) Error() string {
	switch {
	case errors.Is(e.cause, gitexec.ErrTimeout):
		return "gitaudit: reading the configuration timed out"
	case errors.Is(e.cause, gitexec.ErrWrongRepository):
		return "gitaudit: the folder is not the top of a repository"
	case errors.Is(e.cause, context.Canceled):
		return "gitaudit: reading the configuration was cancelled"
	}
	return "gitaudit: the configuration cannot be read"
}

func (e *ReadError) Unwrap() error { return e.cause }

// maxListing caps what `git config --list` may write: a configuration is a few kilobytes,
// and a hostile one is not read further than this.
const maxListing = 1 << 20

type runner func(context.Context, gitexec.Spec) (gitexec.Result, error)

// Audit reads the configuration of the repository (the absolute path of its work tree, or
// the git directory of a bare one, as gitexec wants it) and judges every setting of its own
// files. A non-nil error is a refusal (see ReadError).
func Audit(ctx context.Context, repo string) (Verdict, error) { return audit(ctx, repo, gitexec.Run) }

func audit(ctx context.Context, repo string, run runner) (Verdict, error) {
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "config",
		Opts:   []string{"--list", "--show-scope", "--show-origin", "-z"},
		MaxOut: maxListing,
	})
	if err != nil {
		return Verdict{}, &ReadError{cause: err}
	}
	listed, err := parseListing(res.Stdout)
	if err != nil {
		return Verdict{}, &ReadError{cause: err}
	}
	return judge(repo, listed), nil
}

// listed is one line of `git config --list --show-scope --show-origin -z`.
type listed struct {
	scope, origin string
	entry
}

// errListing is the cause of a listing that does not have the shape git gives it.
var errListing = errors.New("gitaudit: unreadable configuration listing")

// parseListing reads the output: for each setting, the scope, the origin, then the key, a
// newline and the value (no newline when the key has no value), each ended by a NUL.
func parseListing(out string) ([]listed, error) {
	if out == "" {
		return nil, nil
	}
	if !strings.HasSuffix(out, "\x00") {
		return nil, errListing
	}
	fields := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	if len(fields)%3 != 0 {
		return nil, fmt.Errorf("%w (%d fields)", errListing, len(fields))
	}
	items := make([]listed, 0, len(fields)/3)
	for i := 0; i < len(fields); i += 3 {
		key, value, hasValue := strings.Cut(fields[i+2], "\n")
		items = append(items, listed{scope: fields[i], origin: fields[i+1],
			entry: entry{key: key, value: value, hasValue: hasValue}})
	}
	return items, nil
}

// audited says whether a scope is the repository's. The system and global files are the
// user's own, and `command` is what the executor itself puts in the environment; anything
// else (local, worktree, a scope a later git adds) is not trusted.
func audited(scope string) bool {
	switch scope {
	case "system", "global", "command":
		return false
	}
	return true
}

func judge(repo string, items []listed) Verdict {
	v := Verdict{read: true}
	// The first entry of a file is its own: git lists an include's entries right after the
	// include.path entry of the including file, never before it. So the origin of the first
	// local entry is .git/config and the first worktree entry's is config.worktree, and
	// any other origin is a file they included.
	var localOrigin, worktreeOrigin string
	type groupKey struct {
		shape  string
		class  Class
		reason Reason
		origin Origin
	}
	groups := map[groupKey]int{} // index into refused or unknown
	var refused, unknown []Finding
	for _, it := range items {
		if !audited(it.scope) {
			continue
		}
		origin := OriginIncluded
		switch it.scope {
		case "worktree":
			if worktreeOrigin == "" {
				worktreeOrigin = it.origin
			}
			if it.origin == worktreeOrigin {
				origin = OriginWorktree
			}
		default:
			if localOrigin == "" {
				localOrigin = it.origin
			}
			if it.origin == localOrigin {
				origin = OriginLocal
			}
		}
		shape, j := classify(it.entry, repo)
		v.Entries++
		switch j.class {
		case Safe:
			v.Safe++
		case Neutralized:
			v.Neutralized++
		case Refused:
			v.Refused++
		case Unknown:
			v.Unknown++
		}
		if shape == "include.path" || strings.HasPrefix(shape, "includeif.") {
			v.Includes++
		}
		v.HooksInRepo = v.HooksInRepo || j.hooksInRepo
		if j.class != Refused && j.class != Unknown {
			continue
		}
		gk := groupKey{shape, j.class, j.reason, origin}
		list := &unknown
		if j.class == Refused {
			list = &refused
		}
		if i, ok := groups[gk]; ok {
			(*list)[i].Count++
			continue
		}
		if len(*list) >= maxFindings {
			v.Truncated = true
			continue
		}
		groups[gk] = len(*list)
		*list = append(*list, Finding{Key: shape, Class: j.class, Reason: j.reason, Origin: origin, Count: 1})
	}
	// the refused shapes come first, so the bound never costs one of them its place before an
	// unknown one
	v.Findings = append(refused, unknown...)
	return v
}
