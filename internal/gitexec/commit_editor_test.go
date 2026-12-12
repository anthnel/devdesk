package gitexec

import (
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// GG-32 (DEVDESK-933): the message of a commit goes by file, so git never asks for an editor, and the editors and the pager
// the user's configuration and environment name stay silent. There is no vector of the harness for an editor (the matrix
// cannot hold the row), so this is its own test, with the same shape: the raw `git commit` with no message starts the
// editor on a twin repository (the control), and Run leaves it silent on the other.
func TestACommitNeverStartsTheEditorOfTheUser(t *testing.T) {
	control, prog := gitrepo.NewSentinel(t), gitrepo.NewSentinel(t)
	script := prog.Script()
	useGlobalConfig(t, "[user]\n\tname = DevDesk Test\n\temail = devdesk-test@example.invalid\n"+
		"[core]\n\teditor = \""+script+"\"\n\tpager = \""+script+"\"\n[sequence]\n\teditor = \""+script+"\"\n")
	for _, k := range []string{"GIT_EDITOR", "EDITOR", "VISUAL", "GIT_PAGER", "PAGER", "GIT_SEQUENCE_EDITOR"} {
		t.Setenv(k, script)
	}

	twin := newRepo(t)
	twin.SetConfig("core.editor", control.Script())
	twin.WriteFile("commit-staged.txt", "staged\n")
	twin.Git("add", "--", "commit-staged.txt")
	twin.TryWith(append(twin.Env(), "GIT_EDITOR="+control.Script()), "commit", "-q") // no message: git opens the editor
	control.SentinelExists(t)

	r := newRepo(t)
	res, err := Run(t.Context(), stagedCommitting(r, "no editor"))
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, res.Stderr)
	}
	prog.NoSentinel(t)
}
