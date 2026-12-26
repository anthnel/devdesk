package gitexec

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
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
	r, ok := rules[s.Profile][sub]
	if !ok {
		return invalid("%q is not a subcommand of the %s profile", sub, s.Profile)
	}
	given := map[string]bool{}
	for i, o := range s.Opts {
		name, err := checkOpt(r, o)
		if err != nil {
			return invalid("Opts[%d] of %q: %v", i, sub, err)
		}
		given[name] = true
	}
	if len(r.needOne) > 0 && !slices.ContainsFunc(r.needOne, func(n string) bool { return given[n] }) {
		return invalid("%q needs one of %s", sub, strings.Join(r.needOne, ", "))
	}
	if len(s.Revs) < r.minRevs || (r.maxRevs >= 0 && len(s.Revs) > r.maxRevs) {
		return invalid("%q takes %d to %d revisions, %d given", sub, r.minRevs, r.maxRevs, len(s.Revs))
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
	if bareRevs[sub] && len(s.Paths) > 0 {
		return invalid("%q takes no path", sub)
	}
	if sub == "check-attr" && len(s.Revs) > 0 {
		// names go bare (bareRevs): only with --stdin, where every bare word is an attribute and the paths come on the
		// input, and never with -a/--all, after which git reads a bare word as a path
		if !slices.Contains(s.Opts, "--stdin") || slices.Contains(s.Opts, "-a") || slices.Contains(s.Opts, "--all") {
			return invalid("%q with attribute names takes --stdin and neither -a nor --all", sub)
		}
		if err := checkAttrNames(s.Revs); err != nil {
			return err
		}
	}
	if s.Profile == WriteLocal && sub == "switch" {
		if err := checkSwitch(s); err != nil {
			return err
		}
	}
	if s.Profile == WriteLocal && sub == "branch" {
		if err := checkBranch(s); err != nil {
			return err
		}
	}
	if s.Profile == WriteLocal && sub == "stash push" {
		if err := checkStashPush(s); err != nil {
			return err
		}
	}
	if s.Profile == WriteLocal && sub == "stash apply" {
		if err := checkStashApply(s); err != nil {
			return err
		}
	}
	if s.Profile == WriteLocal && sub == "stash drop" {
		if err := checkStashDrop(s); err != nil {
			return err
		}
	}
	if s.Profile == Commit && sub == "commit" {
		if err := checkCommit(s); err != nil {
			return err
		}
	} else if s.Message != "" {
		return invalid("a message is for a commit of the %s profile only", Commit)
	}
	if s.Profile == WriteLocal {
		if err := checkStageForm(sub, s); err != nil {
			return err
		}
	}
	if s.Timeout < 0 || s.MaxOut < 0 {
		return invalid("Timeout and MaxOut cannot be negative")
	}
	if s.Token != "" {
		if s.Profile != Network || (sub != "fetch" && sub != "ls-remote") {
			return invalid("a token is for a fetch or an ls-remote of the %s profile only", Network)
		}
		if len(s.Revs) == 0 {
			return invalid("a token needs the remote it is for")
		}
		if _, ok := originOf(s.TokenOrigin); !ok {
			return invalid("a token needs the http(s) origin it was chosen for")
		}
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

// checkOpt judges one option against the rule of its subcommand and returns the name it
// is known by. Only the exact names of the rule pass: an abbreviation, a short form or a
// bundle of short options that git would resolve is refused.
func checkOpt(r subRule, o string) (string, error) {
	switch {
	case len(o) < 2 || o[0] != '-':
		return "", fmt.Errorf("%q does not start with a dash", o)
	case o == "--" || o == "--end-of-options":
		return "", fmt.Errorf("%q ends the options", o)
	case strings.ContainsRune(o, 0):
		return "", fmt.Errorf("holds a NUL")
	}
	name := optName(o)
	if refusedOpt(name) {
		return "", fmt.Errorf("%q is refused: it runs a program, reaches a remote, signs or writes a file", name)
	}
	numeric := false
	for _, n := range numericOpt {
		if n.re.MatchString(o) {
			name, numeric = n.token, true
		}
	}
	spec, ok := r.opts[name]
	if !ok {
		return "", fmt.Errorf("%q is not an option this command takes here", name)
	}
	glued := strings.Contains(o, "=")
	switch {
	case numeric:
		// a count is the whole option
	case spec.kind == optFlag && glued:
		return "", fmt.Errorf("%q takes no value", name)
	case spec.kind == optValued && !glued:
		return "", fmt.Errorf("%q takes a value, written %s=<value> in the same element", name, name)
	case name == "--unified" && !countValue.MatchString(strings.TrimPrefix(o, name+"=")):
		return "", fmt.Errorf("%q takes a count of at most seven digits", name)
	case spec.values != nil && !slices.Contains(spec.values, strings.TrimPrefix(o, name+"=")):
		return "", fmt.Errorf("%q takes one of %s", name, strings.Join(spec.values, ", "))
	}
	return name, nil
}

// buildArgv is the argument list after "git": the subcommand, the options the executor
// forces, the caller's options, --end-of-options and the revisions, then "--" and the
// paths. Each delimiter is there only when something follows it, bar the "--" that closes
// the revisions of a command in closesRevs. A command in bareRevs gets neither delimiter. The
// Spec is validated.
func buildArgv(s Spec) []string {
	sub, _ := cleanSub(s.Sub)
	args := strings.Split(sub, " ")
	args = append(args, forcedOpts(s.Profile, sub)...)
	args = append(args, s.Opts...)
	if bareRevs[sub] {
		return append(args, s.Revs...)
	}
	if len(s.Revs) > 0 {
		args = append(args, "--end-of-options")
		args = append(args, s.Revs...)
	}
	if len(s.Paths) > 0 {
		args = append(args, "--")
		args = append(args, s.Paths...)
	} else if len(s.Revs) > 0 && closesRevs[sub] {
		args = append(args, "--")
	}
	return args
}

// closesRevs are the commands that read a revision or a path from the same position: git
// refuses `log HEAD` as ambiguous ("both revision and filename") when the work tree holds a
// file called HEAD, whatever --end-of-options came before, so a repository that carries such
// a file would make every read fail. A "--" after the revisions says that none of them is a
// path; it is added even when the caller gave no path. `reflog` is one of them: a work tree that holds a file named
// like the reference (`refs/stash`) would otherwise make `reflog refs/stash` ambiguous.
var closesRevs = set("log", "show", "diff", "diff-tree", "rev-list", "reflog")

// bareRevs are the commands that take their revisions as bare words: `git check-ref-format --branch <name>` is
// accepted with exactly three words and git ends 129 on `--end-of-options` or `--` (measured on git 2.47.3). The
// name is read literally all the same: with three words git reads `-foo` as a name and refuses it. What git does
// with `@{-1}`, which it expands, is the caller's to check (the output is not the name).
//
// `check-attr` is one of them (DEVDESK-1057): its revisions are attribute names, and git before 2.43 does not take
// `--end-of-options` in a command that keeps `--` (check-attr is one): `git check-attr -z --stdin --end-of-options
// filter` ends 255 on git 2.32.7 ("--end-of-options: not a valid attribute name"), so every read of the filters
// failed on the minimum git. An attribute name cannot be an option: checkAttrNames holds each to git's own rule (no
// leading `-`), so a bare word is read as a name on every git.
var bareRevs = set("check-ref-format", "check-attr")

// attrNameRune is a character an attribute name may hold.
func attrNameRune(c rune) bool {
	return c == '-' || c == '.' || c == '_' || ('0' <= c && c <= '9') || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

// checkAttrNames holds the attribute names of a check-attr to the rule git applies (attr.c, attr_name_valid): one or
// more of `-`, `.`, `_`, a digit or an ASCII letter, never starting with `-`. They go bare on the command line
// (bareRevs), so a name that could read as an option is refused here.
func checkAttrNames(names []string) error {
	for i, n := range names {
		if n == "" || n[0] == '-' {
			return invalid("Revs[%d] of \"check-attr\" is not an attribute name", i)
		}
		if strings.TrimFunc(n, attrNameRune) != "" {
			return invalid("Revs[%d] of \"check-attr\" is not an attribute name", i)
		}
	}
	return nil
}

// checkStageForm hands an add, a restore or an rm to the judgement of its one shape (stage.go).
func checkStageForm(sub string, s Spec) error {
	switch sub {
	case "add":
		return checkAdd(s)
	case "restore":
		return checkRestore(s)
	case "rm":
		return checkRm(s)
	}
	return nil
}
