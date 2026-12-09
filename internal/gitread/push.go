package gitread

import (
	"context"
	"runtime"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// What a push asks of the repository right before it runs (GG-24a): the branch as it is now, the kind of
// address the remote's push URL has, and whether the remote is a mirror. Three commands of the Read
// profile, in the Cmd of the push, so the view decides on what git says at that moment and not on what it
// displayed when the key was pressed.

// PushURLKind says what kind of address the push URL of a remote is. The URL itself is never returned: it
// may carry a credential, and nothing needs it but this classification.
type PushURLKind uint8

const (
	// PushURLUnknown is an address that could not be read or is empty.
	PushURLUnknown PushURLKind = iota
	// PushURLNetwork is an address on another machine: http(s), ssh, git, or the scp-like `host:path`.
	PushURLNetwork
	// PushURLLocal is a folder on this machine: a path, or `file://`. A push to it runs the hooks of the
	// repository it names here, on this machine, with the settings of the executor not reaching them.
	PushURLLocal
	// PushURLOther is a scheme or a helper DevDesk does not push through (`ext::`, `ftp://`, a remote helper).
	PushURLOther
)

// PushTarget is what ReadPushTarget found.
type PushTarget struct {
	// Branch is the local branch as `for-each-ref` reads it now; the zero Ref (Full empty) when it is gone.
	Branch Ref
	// Configured says the remote exists: `remote get-url --push` answered.
	Configured bool
	// Addresses is how many addresses a push of the remote goes to: git pushes to EVERY `pushurl` of a
	// remote, or every `url` when it has no `pushurl`, so a first address that is another machine's says
	// nothing of the second.
	Addresses int
	// URL is the kind of the addresses the remote pushes to, rewrites (`url.<base>.insteadOf`,
	// `pushInsteadOf`, `pushurl`) applied: PushURLNetwork only when every one of them is, else the kind of
	// the first that is not.
	URL PushURLKind
	// Mirror says `remote.<name>.mirror` is on.
	Mirror bool
}

// ReadPushTarget reads the branch, the push address of the remote and its mirror setting. branch and
// remote must already be names a command may take (the view checks them); a branch that does not exist
// or a remote that is not configured is a result, not an error.
func ReadPushTarget(ctx context.Context, repo, branch, remote string) (PushTarget, error) {
	t, err := doPushTarget(ctx, repo, branch, remote)
	return t, fail("push target", err)
}

// ReadLocalBranch reads the local branch `name` as `for-each-ref` reads it now: found is false (and the Ref zero) when
// it is gone. It is the first command of ReadPushTarget, so the two cannot drift (GG-30). The name must be one a
// reference can have; `for-each-ref refs/heads/x` also lists `refs/heads/x/y`, so only the reference whose full name
// is exactly the one asked for counts.
func ReadLocalBranch(ctx context.Context, repo, name string) (Ref, bool, error) {
	if !gitexec.ValidBranchRef("refs/heads/" + name) {
		return Ref{}, false, fail("local branch", ErrInvalidRequest)
	}
	r, found, err := doLocalBranch(ctx, repo, name)
	return r, found, fail("local branch", err)
}

func doLocalBranch(ctx context.Context, repo, branch string) (Ref, bool, error) {
	full := "refs/heads/" + branch
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "for-each-ref", Opts: []string{refsFormat},
		Revs: []string{full}, MaxOut: maxConfigOutput,
	})
	if err != nil {
		return Ref{}, false, err
	}
	records, err := splitRefs(res.Stdout, false)
	if err != nil {
		return Ref{}, false, err
	}
	for _, f := range records {
		if r, ok := refOf(RefBranch, f); ok && r.Full == full {
			return r, true, nil
		}
	}
	return Ref{}, false, nil
}

func doPushTarget(ctx context.Context, repo, branch, remote string) (PushTarget, error) {
	var t PushTarget
	branchRef, _, err := doLocalBranch(ctx, repo, branch)
	if err != nil {
		return PushTarget{}, err
	}
	t.Branch = branchRef
	got, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "remote get-url", Opts: []string{"--push", "--all"},
		Revs: []string{remote}, MaxOut: maxConfigOutput,
	})
	switch {
	case err == nil:
		t.Configured = true
		t.Addresses, t.URL = classifyAddresses(got.Stdout)
	case exitCode(err) > 0:
		// git exits 2 for a remote it does not know: not configured, which is a fact and not a failure
	default:
		return PushTarget{}, err
	}
	if !t.Configured {
		return t, nil
	}
	mirror, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "config", Opts: []string{"--get", "--type=bool"},
		Revs: []string{"remote." + remote + ".mirror"}, MaxOut: maxConfigOutput,
	})
	switch {
	case err == nil:
		t.Mirror = strings.TrimSpace(mirror.Stdout) == "true"
	case exitCode(err) == 1:
		// the setting is not there
	default:
		return PushTarget{}, err
	}
	return t, nil
}

// classifyAddresses reads the output of `remote get-url --push --all`, one address a line: how many there
// are and, for the lot, PushURLNetwork when every one is, else the kind of the first that is not (no address
// at all is PushURLUnknown). An address is judged on its own text and never kept.
func classifyAddresses(out string) (int, PushURLKind) {
	var n int
	kind := PushURLNetwork
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		n++
		if k := ClassifyPushURL(line); k != PushURLNetwork && kind == PushURLNetwork {
			kind = k
		}
	}
	if n == 0 {
		return 0, PushURLUnknown
	}
	return n, kind
}

// ClassifyPushURL says what kind of address a remote URL is, from its text alone: nothing is resolved,
// started or read. A scheme or a helper it does not know is PushURLOther, never PushURLNetwork, so the
// only addresses a push goes to are the ones that are plainly on another machine.
func ClassifyPushURL(raw string) PushURLKind {
	u := strings.TrimSpace(raw)
	if u == "" || strings.ContainsAny(u, "\x00\r\n") {
		return PushURLUnknown
	}
	lower := strings.ToLower(u)
	switch {
	case strings.HasPrefix(lower, "file:"):
		return PushURLLocal
	case strings.Contains(u, "::"):
		return PushURLOther // `ext::<command>`, `<helper>::<address>`: a program of the user's PATH
	}
	if scheme, _, ok := strings.Cut(lower, "://"); ok {
		switch scheme {
		case "http", "https", "ssh", "git", "git+ssh", "ssh+git":
			return PushURLNetwork
		}
		return PushURLOther
	}
	switch {
	case strings.HasPrefix(u, "/"), strings.HasPrefix(u, "./"), strings.HasPrefix(u, "../"), strings.HasPrefix(u, "~"),
		strings.HasPrefix(u, `\`), isDrivePath(u):
		return PushURLLocal
	}
	// the scp-like form, `user@host:path`, is an ssh address when its colon comes before any slash
	if colon := strings.Index(u, ":"); colon > 0 && !strings.Contains(u[:colon], "/") {
		return PushURLNetwork
	}
	return PushURLLocal
}

// pushGOOS is the system the classifier reads a drive for: a seam, so that a test stands on Windows.
var pushGOOS = runtime.GOOS

// isDrivePath reads a drive letter followed by a colon as a path. On Windows every such address is a path
// (`C:\dir`, `C:/dir`, and the drive-relative `C:dir` git for Windows resolves on that drive); elsewhere only
// the two forms with a separator are, since `c:dir` is the scp-like address of a host called c.
func isDrivePath(u string) bool {
	if len(u) < 2 || u[1] != ':' {
		return false
	}
	c := u[0] | 0x20
	if c < 'a' || c > 'z' {
		return false
	}
	return pushGOOS == "windows" || len(u) == 2 || u[2] == '/' || u[2] == '\\'
}
