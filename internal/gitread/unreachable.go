package gitread

import (
	"context"
	"strconv"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// The commits a switch from a detached HEAD would leave on no branch (GG-27): the commits reachable from
// the commit HEAD is on that no local branch, tag, remote branch or stash carries, so that only the reflog
// could find them again.

// MaxUnreachable is the count past which the read stops. The sentence of the question says "More than 1000
// commits", so the number is part of what the user reads.
const MaxUnreachable = 1000

// unreachableCap is the cap in force, a variable so that a test lowers it instead of filling it.
var unreachableCap = MaxUnreachable

// Unreachable is the commits no reference carries.
type Unreachable struct {
	// Count is the number of commits on no reference. When Capped it is the cap, a lower bound.
	Count int
	// Capped says there are more than the cap.
	Capped bool
	// Subject is the subject of the commit asked about, as git printed it (raw: the view makes it
	// drawable). It is empty when Count is 0.
	Subject string
}

// ReadUnreachable counts the commits reachable from commit, a full hash, that no branch, tag, remote branch
// or stash carries. The command is `rev-list --count --max-count=<cap+1> --not --branches --tags --remotes
// --not <commit> ^<stash>...`: the namespaces sit between the two toggles, so what they reach is excluded,
// and the commit and the negated stash commits come after the second one. `--all` is never asked for: it
// names HEAD, and the HEAD of every work tree, so nothing would ever be left behind. A stash entry keeps the
// commits it was made on, so the stash list is read here, fresh, and never taken from the list a view shows.
// A subject is read (`log`) only when something is left behind.
//
// Git follows a symbolic reference when it walks a namespace, so a `ref: HEAD` under refs/heads, refs/tags or
// refs/remotes would make the commits made on the detached HEAD "carried" and the answer a false zero. The
// symbolic references of the three namespaces are therefore read first (`for-each-ref`, see readSymrefs), and
// one that leads anywhere but to a reference of those namespaces (HEAD, the HEAD of a work tree, ORIG_HEAD,
// refs/worktree/..., refs/stash) is an error: the caller asks the generic question. `origin/HEAD ->
// origin/main`, which a clone makes, leads to a reference of the namespaces and is accepted. Replacement
// objects and grafts, which change the walk too, are not looked at (a known limit, git-graph.md).
//
// Every failure is an error with no number: a count git could not give is never a zero, which would pass
// for "nothing is left behind". A list of stashes that was cut proves nothing either way, so it is refused.
func ReadUnreachable(ctx context.Context, repo, commit string) (Unreachable, error) {
	v, err := doUnreachable(ctx, repo, commit)
	return v, fail("unreachable", err)
}

func doUnreachable(ctx context.Context, repo, commit string) (Unreachable, error) {
	if !isHash(commit) {
		return Unreachable{}, ErrInvalidRequest
	}
	stashes, err := doStashes(ctx, repo)
	if err != nil {
		return Unreachable{}, err
	}
	if stashes.Truncated {
		return Unreachable{}, ErrUnexpectedOutput
	}
	if err := checkSymrefs(ctx, repo); err != nil {
		return Unreachable{}, err
	}
	revs := []string{commit}
	for _, e := range stashes.Entries {
		revs = append(revs, "^"+e.Commit)
	}
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "rev-list",
		Opts: []string{"--count", "--max-count=" + strconv.Itoa(unreachableCap+1),
			"--not", "--branches", "--tags", "--remotes", "--not"},
		Revs: revs, MaxOut: maxConfigOutput,
	})
	if err != nil {
		return Unreachable{}, err
	}
	count, capped, err := parseCount(res.Stdout, unreachableCap)
	if err != nil {
		return Unreachable{}, err
	}
	if count == 0 {
		return Unreachable{}, nil
	}
	res, err = run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "log",
		Opts: []string{"--max-count=1", "--format=%s", "-z"}, Revs: []string{commit}, MaxOut: maxConfigOutput,
	})
	if err != nil {
		return Unreachable{}, err
	}
	subject, ok := strings.CutSuffix(res.Stdout, "\x00")
	if !ok {
		return Unreachable{}, ErrUnexpectedOutput
	}
	return Unreachable{Count: count, Capped: capped, Subject: subject}, nil
}

// symref is a symbolic reference of the three namespaces and the full name it points to.
type symref struct{ name, target string }

// symrefNamespaces are the namespaces `--branches`, `--tags` and `--remotes` walk, in the order they are
// asked for.
var symrefNamespaces = []string{"refs/heads/", "refs/tags/", "refs/remotes/"}

// symrefFormat prints, for a symbolic reference only, its name, one space and its target; every reference ends
// its record with a line feed, so a plain one is an empty line. The separator is a space and not a NUL: git 2.32.7
// cuts the text of a `%(then)` at a `%00` (it printed `refs/remotes/origin/HEAD` and a line feed, no target;
// git 2.56 keeps it), so every clone with an origin/HEAD failed the read on the minimum git (DEVDESK-1057). A reference name holds no space (git refuses one, and for-each-ref
// skips a broken name), and a target that holds one is no reference name either: a record has exactly one space.
const symrefFormat = "--format=%(if)%(symref)%(then)%(refname) %(symref)%(end)"

// checkSymrefs is an error when a symbolic reference of the three namespaces leads out of them, or when the
// list cannot be read in full (a cut list proves nothing).
func checkSymrefs(ctx context.Context, repo string) error {
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "for-each-ref",
		Opts: []string{symrefFormat}, Revs: symrefNamespaces, MaxOut: maxRefsCountBytes,
	})
	if err != nil {
		return err
	}
	links, err := parseSymrefs(res.Stdout)
	if err != nil {
		return err
	}
	for _, l := range links {
		if !symrefTargetIsAllowed(l.target) {
			return ErrUnexpectedOutput
		}
	}
	return nil
}

// parseSymrefs reads the output of for-each-ref with symrefFormat: one line a reference, empty for a plain one
// and `<name> <target>` for a symbolic one, each ended by a line feed. A line that has not exactly one space (a target
// holding one is no reference name, and git would not resolve it as the walk does), an empty name or target, a NUL,
// or text after the last line feed is ErrUnexpectedOutput with nothing returned.
func parseSymrefs(out string) ([]symref, error) {
	lines := strings.Split(out, "\n")
	if lines[len(lines)-1] != "" || strings.ContainsRune(out, 0) {
		return nil, ErrUnexpectedOutput
	}
	var links []symref
	for _, line := range lines[:len(lines)-1] {
		if line == "" {
			continue
		}
		name, target, _ := strings.Cut(line, " ")
		if strings.Count(line, " ") != 1 || name == "" || target == "" {
			return nil, ErrUnexpectedOutput
		}
		links = append(links, symref{name: name, target: target})
	}
	return links, nil
}

// symrefTargetIsAllowed says a symbolic reference may be followed by the walk without leaving the
// namespaces: its target is a full reference name under one of them, with no path component git would
// resolve outside it.
func symrefTargetIsAllowed(target string) bool {
	for _, ns := range symrefNamespaces {
		rest, ok := strings.CutPrefix(target, ns)
		if !ok || rest == "" {
			continue
		}
		for _, part := range strings.Split(rest, "/") {
			if part == "" || part == "." || part == ".." {
				return false
			}
		}
		return !strings.ContainsAny(target, "\x00\n")
	}
	return false
}

// parseCount reads the output of `rev-list --count`: one decimal number and its line feed, no sign, no leading
// zero, nothing else. The command was told to stop at limit+1, so a larger number is not what git was asked for
// and is refused; limit+1 is the cap, reported as limit with capped set.
func parseCount(out string, limit int) (count int, capped bool, err error) {
	digits, ok := strings.CutSuffix(out, "\n")
	if !ok || digits == "" || (len(digits) > 1 && digits[0] == '0') {
		return 0, false, ErrUnexpectedOutput
	}
	for _, c := range digits {
		if c < '0' || c > '9' {
			return 0, false, ErrUnexpectedOutput
		}
	}
	n, convErr := strconv.Atoi(digits)
	if convErr != nil || n > limit+1 {
		return 0, false, ErrUnexpectedOutput
	}
	if n > limit {
		return limit, true, nil
	}
	return n, false, nil
}
