package gitexec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

// Profile says what a command is allowed to do and what is switched off around it. Each
// action of the git view has one; the zero value is not a profile.
type Profile int

const (
	// Read looks at a repository and changes nothing: everything that could run a program
	// of the repository is switched off, no index lock is taken, no lazy fetch is made.
	Read Profile = iota + 1
	// WriteLocal changes the repository and never the network: the locks are taken, hooks
	// and the other programs of the repository stay switched off.
	WriteLocal
	// Network talks to a remote: WriteLocal's switches, plus the credential helpers and the
	// transport programs of the repository switched off, the ones of the user's own
	// configuration kept.
	Network
	// Commit is the one profile where the hooks of the repository run, because a commit
	// that skips them is not the commit the user asked for; the rest is switched off.
	Commit
)

func (p Profile) String() string {
	switch p {
	case Read:
		return "read"
	case WriteLocal:
		return "write-local"
	case Network:
		return "network"
	case Commit:
		return "commit"
	}
	return "invalid"
}

// Spec describes one git command. The argv is built from it by structure, never by
// concatenation: git <Sub> <forced options> <Opts> --end-of-options <Revs> -- <Paths>
// (the delimiters only when there is something after them), with the configuration of
// the profile carried by the environment.
type Spec struct {
	// Repo is the absolute path of the work tree (the git directory of a bare
	// repository). The command is refused unless `git rev-parse --show-toplevel` answers
	// that very directory: never a parent, a neighbour or a repository GIT_DIR names.
	Repo string
	// Profile is what the command may do.
	Profile Profile
	// Sub is the subcommand, written by the code: "log", or "stash push" for a
	// subcommand of a subcommand. It must be one the profile lists.
	Sub string
	// Opts are options, written by the code. Each starts with "-" and carries its value
	// in the same element ("--format=%H"), so none can be taken for the value of the
	// previous one. A few options that run a program or write a file are refused.
	Opts []string
	// Revs are what git reads as revisions, references, remotes or URLs, whatever their
	// source: they go after --end-of-options and are never options.
	Revs []string
	// Paths are file names: after "--", with GIT_LITERAL_PATHSPECS=1 so a name that looks
	// like a pathspec magic or a glob is read literally.
	Paths []string
	// Stdin is the standard input of the command, or nil for none.
	Stdin io.Reader
	// Timeout bounds the whole of Run. Zero is the profile's default (DefaultTimeout).
	Timeout time.Duration
	// MaxOut caps the standard output; the command is stopped past it. Zero is
	// DefaultMaxOut.
	MaxOut int64
	// Message is the message of a commit (Commit, `commit` only; refused anywhere else): a datum and never an option.
	// Run writes it to a private file outside the repository for the length of the command and gives git its
	// path; it is never in the argument list, the environment or the standard input.
	Message string
	// Token is a forge access token for the remote the command names (Network, `fetch` and
	// `ls-remote`, which then name a remote as their first Rev). It is offered as a Basic
	// authorization header of the environment, scoped to the origin it was chosen for
	// (`http.<origin>/.extraHeader`) and never in the argument list, and only when the URL git
	// would contact for that remote (every rewrite applied) is an http(s) URL of the origin
	// TokenOrigin names, and the repository's own configuration neither rewrites that URL
	// (url.<base>.insteadOf, pushInsteadOf) nor holds a setting that shapes the connection (a
	// proxy, a name resolved elsewhere, a certificate store, a verification off, a header or a
	// cookie). Otherwise no token is sent and, for an http(s) remote, Result.TokenWithheld says so.
	Token string
	// TokenOrigin is the origin (or any URL of it: scheme, host and port count, a path does
	// not) the token was chosen for: the forge's URL. It is required with a Token.
	TokenOrigin string
}

// Result is what a command did.
type Result struct {
	Stdout string
	// Stderr has the credentials of every URL it names masked.
	Stderr   string
	ExitCode int
	// Elapsed is the time Run took, the checks of the repository included.
	Elapsed time.Duration
	// PipesHeld is true when git exited with success but a process it started (a hook, an
	// ssh) kept the output open past a short delay: Stdout and Stderr hold what had been
	// written by then and may be cut. The process is not stopped.
	PipesHeld bool
	// TokenWithheld is true when the Spec carried a Token and none was sent although the remote
	// is an http(s) one: it is of another origin than the token was chosen for, or the
	// configuration of the repository rewrites its URL or shapes the connection.
	TokenWithheld bool
	// TokenRedirected is true when the Spec's Token was sent, the command failed, and git says the forge
	// answered with a redirect it did not follow (redirect.go): a token never follows one (DEVDESK-1031), so the
	// remote's URL must be the final one. Never set for a command that was sent no token.
	TokenRedirected bool
	// WindowsHelper is true when a Network command ran with a credential helper of the user's own
	// (system or global configuration) that is a Windows executable, which opens a window of its
	// own where git's terminal prompt is off. A heuristic on the helper's value (".exe"), never a
	// path or a name: it lets a message say a window may have opened.
	WindowsHelper bool
	// Processes is the number of git processes the Run started for the repository: the check
	// that the folder is its top, the reading of its configuration (a Read form that cannot
	// start a filter driver does not read it, noFilterForms), the question about a remote's URL
	// and the one about http.followRedirects when a token is sent (token.go), and the command. The probe of the version of git is not counted: it
	// is shared and kept. It is what a caller counts a read in, and it is set when Run fails too.
	Processes int
	// StderrDropped is the number of bytes of standard error that were read and kept in neither the head nor the
	// tail of Stderr, 32 KiB each (GG-33a).
	StderrDropped int64
	// Hooks are the hooks git reported through trace2 for a commit, in the order they started; empty for every other
	// profile (GG-33a, indicative only: a hook can write to the trace file).
	Hooks []HookRun
	// HooksIncomplete says the trace could not be read in full: its file was not the regular file git made (a hook swapped it
	// for a FIFO or a link, or removed it) or it is longer than the cap, so a hook may have run that Hooks does not show.
	HooksIncomplete bool
	// CommandStarted says the process of the command itself was started: false for everything Run refused or failed before
	// it (a refused Spec, a repository that is not the top, a git too old, a program that could not be run). A caller that
	// reads what the command did to the repository (HEAD after a commit) does so only when it is true.
	CommandStarted bool
}

var (
	// ErrInvalidSpec wraps every refusal of a Spec: nothing was started.
	ErrInvalidSpec = errors.New("gitexec: invalid spec")
	// ErrWrongRepository is returned when the directory is not the top of a work tree (or
	// the git directory of a bare repository): nothing of the command was run.
	ErrWrongRepository = errors.New("gitexec: not the top of a repository")
	// ErrOutputTooLarge is returned when the command wrote more than MaxOut.
	ErrOutputTooLarge = errors.New("gitexec: output is larger than allowed")
	// ErrTimeout is returned when the timeout of the Spec ran out; it is also
	// context.DeadlineExceeded.
	ErrTimeout = timeoutError{}
)

type timeoutError struct{}

func (timeoutError) Error() string        { return "gitexec: the command timed out" }
func (timeoutError) Is(target error) bool { return target == context.DeadlineExceeded }

// ExitError is the error of a command that ran and failed. Detail is the last line git
// wrote to its standard error, with the credentials of any URL in it masked and the
// control characters dropped; Result.Stderr has the whole text, masked.
type ExitError struct {
	Sub    string
	Code   int
	Detail string
	// Signal says, in the words of the standard library ("broken pipe", "terminated"), which
	// signal ended the command when one did (Code is then -1). It is never a word of git's.
	Signal string
	// TokenRedirected is Result.TokenRedirected, so a caller that kept only the error can tell it
	// (TokenRedirected).
	TokenRedirected bool
}

func (e *ExitError) Error() string {
	if e.Signal != "" {
		return fmt.Sprintf("git %s was ended by a signal (%s)", e.Sub, e.Signal)
	}
	if e.Detail == "" {
		return fmt.Sprintf("git %s failed (exit %d)", e.Sub, e.Code)
	}
	return fmt.Sprintf("git %s failed (exit %d): %s", e.Sub, e.Code, e.Detail)
}
