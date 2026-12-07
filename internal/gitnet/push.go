package gitnet

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/logredact"
)

// What a push said (GG-24a). `git push --porcelain` prints, on the standard output, one line for
// every reference it was asked about, `<flag> TAB <from>:<to> TAB <summary>`, between a `To <url>`
// line and `Done`. The decision of the view is read from THAT line, never from the exit code (git
// exits 1 for a rejection and for a failure alike, and a push of a branch that is already there
// exits 0), and only for the refspec the view asked for: any other line, or a flag the view never
// asks for (a forced update, a deletion), is an anomaly, which the view reads as a failure.
//
// The text of the summary after a `[remote rejected]` is the SERVER's reason, so it is hostile: it
// is returned cleaned (escape sequences and invisible characters dropped, credentials of any URL
// masked, bounded) and the view shows it behind a fixed phrase that says it is the server's.

// PushResult is what the line of the refspec says.
type PushResult uint8

const (
	// PushNoLine: no line for the refspec was found (the command failed before it, or printed nothing).
	PushNoLine PushResult = iota
	// PushSent: the reference was updated (a fast-forward, or a new branch, which a fast-forward-only
	// push of an upstream never makes but which was sent all the same).
	PushSent
	// PushUpToDate: the remote already had it.
	PushUpToDate
	// PushBehind: the remote has commits the branch lacks (`[rejected] (non-fast-forward)` or `(fetch first)`):
	// nothing was sent.
	PushBehind
	// PushRejected: git itself refused the update for another reason (`[rejected] (stale info)`, a
	// reference that already exists...): nothing was sent.
	PushRejected
	// PushRemoteRefused: the server received the pack and refused to update the reference (a hook, a
	// protected branch): `[remote rejected] (<reason>)`. Reason is the server's.
	PushRemoteRefused
	// PushRemoteFailure: the server failed while it updated the reference: what happened to it is not known.
	PushRemoteFailure
	// PushUnexpected: a line that is not the one asked for, or a flag a push of this kind never asks for.
	PushUnexpected
)

// PushLine is the reading of a porcelain output for one refspec.
type PushLine struct {
	Result PushResult
	// Reason is the server's reason of a PushRemoteRefused, cleaned and bounded; empty otherwise or when it gave none.
	Reason string
}

// MaxPushReason bounds the server's reason a PushLine carries.
const MaxPushReason = 200

// ParsePush reads the standard output of `git push --porcelain` for the refspec src:dst (full
// reference names). It starts nothing and keeps nothing of the text but the closed result and, for a
// refusal of the server, its reason after cleaning.
func ParsePush(stdout, src, dst string) PushLine {
	want := src + ":" + dst
	var out PushLine
	seen := 0
	for _, raw := range strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n") {
		if raw == "" || raw == "Done" || strings.HasPrefix(raw, "To ") {
			continue
		}
		flag, rest, ok := strings.Cut(raw, "\t")
		if !ok || len(flag) != 1 {
			return PushLine{Result: PushUnexpected}
		}
		refs, summary, ok := strings.Cut(rest, "\t")
		if !ok || refs != want {
			return PushLine{Result: PushUnexpected}
		}
		seen++
		if seen > 1 {
			return PushLine{Result: PushUnexpected}
		}
		out = pushLineOf(flag[0], summary)
	}
	return out
}

func pushLineOf(flag byte, summary string) PushLine {
	switch flag {
	case ' ', '*':
		return PushLine{Result: PushSent}
	case '=':
		return PushLine{Result: PushUpToDate}
	case '!':
		return rejection(summary)
	}
	// `+` is a forced update and `-` a deletion: a push of this kind asks for neither
	return PushLine{Result: PushUnexpected}
}

// rejection reads the summary of a `!` line: `[rejected] (<git's reason>)`, `[remote rejected]
// (<the server's reason>)` or `[remote failure] (<...>)`.
func rejection(summary string) PushLine {
	if reason, ok := bracketed(summary, "[rejected]"); ok {
		switch reason {
		case "non-fast-forward", "fetch first":
			return PushLine{Result: PushBehind}
		}
		return PushLine{Result: PushRejected}
	}
	if reason, ok := bracketed(summary, "[remote rejected]"); ok {
		return PushLine{Result: PushRemoteRefused, Reason: cleanReason(reason)}
	}
	if _, ok := bracketed(summary, "[remote failure]"); ok {
		return PushLine{Result: PushRemoteFailure}
	}
	return PushLine{Result: PushRejected}
}

// bracketed reads `<tag> (<reason>)` or `<tag>` alone.
func bracketed(summary, tag string) (reason string, ok bool) {
	rest, ok := strings.CutPrefix(summary, tag)
	if !ok {
		return "", false
	}
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return "", true
	}
	if inner, ok := strings.CutPrefix(rest, "("); ok {
		inner = strings.TrimSuffix(inner, ")")
		return inner, true
	}
	return "", true
}

// cleanReason makes the server's reason fit to be shown: the escape sequences go, then what a
// terminal would act on or what is invisible, then the credentials of every URL, and last the cut,
// so that it never leaves the start of a secret.
func cleanReason(s string) string {
	s = strings.TrimSpace(logredact.Line(dropInvisible(ansi.Strip(s))))
	return cutBytes(s, MaxPushReason)
}
