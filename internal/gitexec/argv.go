package gitexec

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

var subToken = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidSpec, fmt.Sprintf(format, args...))
}

// validate refuses a Spec before anything starts. A value that came from a repository
// (a Rev, a Path) is never quoted in the message: only its position is.
func (s Spec) validate() error {
	if !s.Profile.valid() {
		return invalid("unknown profile %d", int(s.Profile))
	}
	if !filepath.IsAbs(s.Repo) {
		return invalid("the repository path must be absolute")
	}
	if strings.ContainsRune(s.Repo, 0) {
		return invalid("the repository path holds a NUL")
	}
	sub, err := cleanSub(s.Sub)
	if err != nil {
		return err
	}
	if !allowedSubs[s.Profile][sub] {
		return invalid("%q is not a subcommand of the %s profile", sub, s.Profile)
	}
	for i, o := range s.Opts {
		if err := checkOpt(o); err != nil {
			return invalid("Opts[%d]: %v", i, err)
		}
	}
	for i, r := range s.Revs {
		if r == "" || r == "--" || strings.ContainsRune(r, 0) {
			return invalid("Revs[%d] is empty, \"--\" or holds a NUL", i)
		}
	}
	for i, p := range s.Paths {
		if p == "" || strings.ContainsRune(p, 0) {
			return invalid("Paths[%d] is empty or holds a NUL", i)
		}
	}
	if s.Timeout < 0 || s.MaxOut < 0 {
		return invalid("Timeout and MaxOut cannot be negative")
	}
	return nil
}

// cleanSub returns the subcommand as one space between tokens, each a plain lowercase
// word: no option, no path, no value.
func cleanSub(sub string) (string, error) {
	fields := strings.Split(sub, " ")
	for _, f := range fields {
		if !subToken.MatchString(f) {
			return "", invalid("Sub %q is not a subcommand", sub)
		}
	}
	return strings.Join(fields, " "), nil
}

func checkOpt(o string) error {
	switch {
	case len(o) < 2 || o[0] != '-':
		return fmt.Errorf("%q does not start with a dash", o)
	case o == "--" || o == "--end-of-options":
		return fmt.Errorf("%q ends the options", o)
	case strings.ContainsRune(o, 0):
		return fmt.Errorf("holds a NUL")
	case refusedOpts[optName(o)]:
		return fmt.Errorf("%q is refused: it runs a program, reaches a remote or writes a file", optName(o))
	}
	return nil
}

// buildArgv is the argument list after "git": the subcommand, the options the executor
// forces, the caller's options, --end-of-options and the revisions, then "--" and the
// paths. Each delimiter is there only when something follows it. The Spec is validated.
func buildArgv(s Spec) []string {
	sub, _ := cleanSub(s.Sub)
	args := strings.Split(sub, " ")
	args = append(args, forcedOpts(s.Profile, sub)...)
	args = append(args, s.Opts...)
	if len(s.Revs) > 0 {
		args = append(args, "--end-of-options")
		args = append(args, s.Revs...)
	}
	if len(s.Paths) > 0 {
		args = append(args, "--")
		args = append(args, s.Paths...)
	}
	return args
}
