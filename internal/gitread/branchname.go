package gitread

import (
	"context"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// The two reads that come before the creation of a branch (GG-28): whether git accepts the name, and whether the
// commit the branch will be made at is one this repository holds. Both are of the Read profile, both start 2
// processes (neither command reads a listing of the configuration), and neither changes anything under .git.

// CheckBranchName asks git whether name is a branch name: ONE `check-ref-format --branch <name>`. It is true only
// when git answers 0 AND what it printed is the name: with the three words git accepts, it EXPANDS `@{-1}` into the
// name of the previous branch and answers 0, and a name git rewrites is not a name to create. A refusal of git (exit
// 128, or 129 for a name it reads as an option) is (false, nil). A name no Spec can carry (empty, holding a NUL, or
// the lone `--`) is (false, nil) and starts nothing. Every other failure is an error and false, never true by default.
func CheckBranchName(ctx context.Context, repo, name string) (bool, error) {
	ok, err := doCheckBranchName(ctx, repo, name)
	return ok, fail("branch name", err)
}

func doCheckBranchName(ctx context.Context, repo, name string) (bool, error) {
	if name == "" || name == "--" || strings.ContainsRune(name, 0) {
		return false, nil
	}
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "check-ref-format",
		Opts: []string{"--branch"}, Revs: []string{name}, MaxOut: maxConfigOutput,
	})
	if code := exitCode(err); code == 128 || code == 129 {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return res.Stdout == name+"\n", nil
}

// ReadCommitExists asks whether hash, a full object name, is a commit this repository holds (an annotated tag
// peels to the commit it names): `rev-parse --verify --quiet <hash>^{commit}`. Anything else than 40 or 64
// lower-case hexadecimal digits is ErrInvalidRequest and starts nothing. An object that is absent or is not a
// commit is (false, nil); a read that fails is an error, never "does not exist" guessed.
func ReadCommitExists(ctx context.Context, repo, hash string) (bool, error) {
	ok, err := doCommitExists(ctx, repo, hash)
	return ok, fail("commit exists", err)
}

func doCommitExists(ctx context.Context, repo, hash string) (bool, error) {
	if !isHash(hash) {
		return false, ErrInvalidRequest
	}
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "rev-parse",
		Opts: []string{"--verify", "--quiet"}, Revs: []string{hash + "^{commit}"}, MaxOut: maxConfigOutput,
	})
	if exitCode(err) == 1 {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !isHash(strings.TrimRight(res.Stdout, "\n")) {
		return false, ErrUnexpectedOutput
	}
	return true, nil
}
