package gitexec

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// What a commit may be (GG-32, D242). The Commit profile lists one subcommand, and the form of it is
// one shape, `commit --cleanup=whitespace [--quiet] --file=<message file>`:
//
//   - the message is a datum of the Spec (Spec.Message), never an option: the executor writes it to a file of
//     mode 0600 in a private directory of its own (mode 0700, under the temporary directory, named absolutely and
//     never inside the repository), hands git `--file=<that path>` and removes the directory when Run returns,
//     whatever the outcome. It is never on the command line, in the environment or on the standard input: a hook
//     inherits the last two, and a command line is visible to every process of the machine;
//   - no path (`git commit -- <path>` commits those paths whatever is staged), no revision, no standard input;
//   - no option that skips a hook, amends, signs, adds files, takes a message from another place or allows an empty
//     commit is in the rule (`--quiet` and `-q` are), and the ones a shorter spelling could name are refused by name
//     (refusedOpts); `--allow-empty` cannot be, `--all` of `check-attr` is a prefix of it, so the closed rule keeps it
//     out and checkCommit says why;
//   - `--cleanup=whitespace` is forced (forcedOpts): it beats `commit.cleanup` of the repository, so a message that
//     starts with the comment character is kept.

// MaxCommitMessage is the most bytes a commit message may hold: the view refuses a message of more than a thousand
// characters long before, this is the executor's own bound.
const MaxCommitMessage = 64 << 10

// commitMessageFile is the name of the file the message is written to, in a directory of its own.
const commitMessageFile = "MESSAGE"

// checkCommit refuses a `commit` Spec that is not the one shape: the options are the rule's, this is what a list of
// options cannot say.
func checkCommit(s Spec) error {
	if len(s.Revs) != 0 {
		return invalid("commit of the view takes no revision")
	}
	if len(s.Paths) != 0 {
		return invalid("commit of the view takes no path: it commits what is staged")
	}
	if s.Stdin != nil {
		return invalid("commit of the view takes no standard input: its message goes by file")
	}
	for _, o := range s.Opts {
		if optName(o) == "--allow-empty" {
			return invalid("commit of the view never makes an empty commit")
		}
	}
	return checkMessage(s.Message)
}

// checkMessage judges the message of a commit: some text, UTF-8, no NUL, not past the cap. Its content is never put in
// the error.
func checkMessage(m string) error {
	switch {
	case m == "":
		return invalid("a commit needs a message")
	case len(m) > MaxCommitMessage:
		return invalid("the commit message is longer than %d bytes", MaxCommitMessage)
	case strings.ContainsRune(m, 0):
		return invalid("the commit message holds a NUL")
	case !utf8.ValidString(m):
		return invalid("the commit message is not valid UTF-8")
	}
	return nil
}

// writeMessage writes the message to a file of mode 0600 in a new private directory outside the repository, and
// returns the absolute path of the file and the function that removes the directory. A temporary directory that is
// (or resolves to) a place inside the repository is refused: the file would be one the work tree, its hooks and a
// `git add` of the user could reach.
func writeMessage(repo, message string) (string, func(), error) {
	dir, err := os.MkdirTemp("", "devdesk-commit-")
	if err != nil {
		return "", nil, fmt.Errorf("gitexec: creating the directory of the commit message: %w", err)
	}
	remove := func() { _ = os.RemoveAll(dir) }
	// a relative TMPDIR makes a relative name, which git resolves from the work tree
	abs, err := filepath.Abs(dir)
	if err != nil {
		remove()
		return "", nil, fmt.Errorf("gitexec: naming the directory of the commit message: %w", err)
	}
	if fi, err := os.Lstat(abs); err != nil || !fi.IsDir() || !privateAndOurs(fi) {
		remove()
		return "", nil, fmt.Errorf("gitexec: the directory of the commit message is not private")
	}
	if insideRepo(abs, repo) {
		remove()
		return "", nil, invalid("the temporary directory is inside the repository: the message file would be too")
	}
	path := filepath.Join(abs, commitMessageFile)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		remove()
		return "", nil, fmt.Errorf("gitexec: creating the commit message file: %w", err)
	}
	_, werr := f.WriteString(message)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		remove()
		return "", nil, fmt.Errorf("gitexec: writing the commit message file: %w", werr)
	}
	return path, remove, nil
}

// insideRepo reports whether dir is the repository or below it, by name and by what the names resolve to.
func insideRepo(dir, repo string) bool {
	within := func(d, r string) bool {
		rel, err := filepath.Rel(r, d)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	if within(dir, repo) {
		return true
	}
	d, err1 := filepath.EvalSymlinks(dir)
	r, err2 := filepath.EvalSymlinks(repo)
	return err1 == nil && err2 == nil && within(d, r)
}

// withMessageFile adds the message file to the argument list of a commit, after the options.
func withMessageFile(args []string, path string) []string {
	return append(args, "--file="+path)
}
