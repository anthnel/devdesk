package gitread

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// SubmoduleRecursion reports whether the user's own configuration asks git to recurse into the
// submodules (`submodule.recurse` true in the system, global, local or worktree scope, includes
// followed). Every profile of the executor sets `submodule.recurse=false` in the environment and
// forces `--no-recurse-submodules` where git accepts it, so the setting never takes effect in a
// command of DevDesk: this tells the view that it was set aside, which the footer says
// ("Submodules are not updated by DevDesk"). The `command` scope, which is where the executor's
// own value lives, is ignored: it would hide the one thing being asked.
//
// One `config --get-regexp` of the Read profile, which reads references and settings and no
// file of the work tree. A value that is not a boolean or a number is not a request.
func SubmoduleRecursion(ctx context.Context, repo string) (bool, error) {
	v, err := doRecursion(ctx, repo)
	return v, fail("submodule recursion", err)
}

func doRecursion(ctx context.Context, repo string) (bool, error) {
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "config",
		Opts: []string{"--get-regexp", "--show-scope", "-z"}, Revs: []string{`^submodule\.recurse$`}, MaxOut: maxConfigOutput,
	})
	if exitCode(err) == 1 { // not set anywhere
		return false, nil
	}
	if err != nil && !errors.Is(err, gitexec.ErrOutputTooLarge) {
		return false, err
	}
	return lastRecurse(res.Stdout), nil
}

// lastRecurse reads the output of `config --get-regexp --show-scope -z`: for each entry a scope, a
// NUL, the key, a line feed and the value (no line feed and no value for a key written with no `=`),
// a NUL. Git takes the last value, in the order it read the files: the last entry that is not of the
// `command` scope decides.
func lastRecurse(out string) bool {
	fields := strings.Split(out, "\x00")
	fields = fields[:len(fields)-1] // what follows the final NUL is not a whole entry
	result := false
	for i := 0; i+1 < len(fields); i += 2 {
		if fields[i] == "command" {
			continue
		}
		_, value, hasValue := strings.Cut(fields[i+1], "\n")
		result = !hasValue || configTrue(value)
	}
	return result
}

// configTrue reads a boolean of git's configuration, a number other than zero included.
func configTrue(v string) bool {
	if isTrue(v) {
		return true
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	return err == nil && n != 0
}
