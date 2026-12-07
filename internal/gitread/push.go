package gitread

import (
	"context"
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
	// URL is the kind of address the remote pushes to, rewrites (`url.<base>.insteadOf`, `pushInsteadOf`,
	// `pushurl`) applied.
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

func doPushTarget(ctx context.Context, repo, branch, remote string) (PushTarget, error) {
	var t PushTarget
	full := "refs/heads/" + branch
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "for-each-ref", Opts: []string{refsFormat},
		Revs: []string{full}, MaxOut: maxConfigOutput,
	})
	if err != nil {
		return PushTarget{}, err
	}
	records, err := splitRefs(res.Stdout, false)
	if err != nil {
		return PushTarget{}, err
	}
	for _, f := range records {
		if r, ok := refOf(RefBranch, f); ok && r.Full == full {
			t.Branch = r
		}
	}
	got, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "remote get-url", Opts: []string{"--push"},
		Revs: []string{remote}, MaxOut: maxConfigOutput,
	})
	switch {
	case err == nil:
		t.Configured = true
		t.URL = ClassifyPushURL(strings.TrimSpace(got.Stdout))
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

// isDrivePath reads `C:\dir` and `C:/dir`: a drive letter is no host.
func isDrivePath(u string) bool {
	if len(u) < 2 || u[1] != ':' {
		return false
	}
	c := u[0] | 0x20
	return c >= 'a' && c <= 'z' && (len(u) == 2 || u[2] == '/' || u[2] == '\\')
}
