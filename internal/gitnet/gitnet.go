// Package gitnet names why a network operation of git failed. It reads the standard error of a
// failed fetch or push and answers with a class out of a closed list, and, for the one class that
// has a reason, a reason out of another closed list. It is a pure function of the text: it starts
// nothing, touches nothing and imports no UI.
//
// git's messages are the only evidence there is, so recognition is deliberately narrow. Every
// pattern is anchored at the start and the end of one line, was measured on a real git (the dated
// table in measured_test.go says which), and is English: the executor runs git with LC_ALL=C. A
// text no pattern knows is not guessed at; it is the fallback class, which carries the first line
// of git's own error after the credentials of any URL in it are masked and what a terminal would act
// on is dropped. The patterns are fragile by nature (a newer git, curl or ssh may word a line
// otherwise, and then the fallback says what git said); a class is therefore only ever a better
// sentence for the same failure, never a decision anything else depends on.
//
// The text is hostile: it holds what a remote, a repository or a server chose to print (an ssh
// banner, a remote's own error, a URL). Nothing of it reaches a sentence but the fallback line,
// and that line is cleaned here.
package gitnet

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/logredact"
)

// Operation is the network operation that failed.
type Operation string

const (
	Fetch Operation = "fetch"
	Push  Operation = "push"
)

// Valid reports whether the operation is one of the two.
func (o Operation) Valid() bool { return o == Fetch || o == Push }

// Word is the operation as the start of a sentence: "Fetch", "Push".
func (o Operation) Word() string {
	switch o {
	case Fetch:
		return "Fetch"
	case Push:
		return "Push"
	}
	return "Operation"
}

// Class is what a failure was recognized as.
type Class uint8

const (
	// ClassOther is a failure no pattern knows: the fallback, with the first line of git's error.
	ClassOther Class = iota
	// ClassCannotReach is a remote that did not answer; Reason says how.
	ClassCannotReach
	// ClassSSHKey is an ssh server that accepted no key (`Permission denied (publickey)`).
	ClassSSHKey
	// ClassInteraction is a credential git could only get by asking in a terminal.
	ClassInteraction
	// ClassTimeout is an operation that ran out of its time.
	ClassTimeout
)

// Reason says how a remote could not be reached. The list is closed: each is one measured text of
// git, curl or ssh.
type Reason uint8

const (
	ReasonNone Reason = iota
	// ReasonResolve is a host name that did not resolve.
	ReasonResolve
	// ReasonRefused is a host that refused the connection.
	ReasonRefused
	// ReasonConnect is a connection curl could not make.
	ReasonConnect
	// ReasonUnreachable is a network with no route to the host.
	ReasonUnreachable
	// ReasonTimedOut is a connection that got no answer.
	ReasonTimedOut
	// ReasonTooSlow is a transfer git itself stopped for its low-speed limit.
	ReasonTooSlow
	// ReasonNotFound is a repository the remote does not have, or a path that is none.
	ReasonNotFound
)

var reasonText = map[Reason]string{
	ReasonResolve:     "could not resolve host",
	ReasonRefused:     "connection refused",
	ReasonConnect:     "could not connect",
	ReasonUnreachable: "network is unreachable",
	ReasonTimedOut:    "connection timed out",
	ReasonTooSlow:     "transfer too slow",
	ReasonNotFound:    "repository not found",
}

// Text is the short reason, as it ends `Cannot reach <remote>: <reason>`.
func (r Reason) Text() string { return reasonText[r] }

// Reasons are the texts of every reason, for a caller that checks a sentence it is handed.
func Reasons() []string {
	out := make([]string, 0, len(reasonText))
	for r := ReasonResolve; r <= ReasonNotFound; r++ {
		out = append(out, r.Text())
	}
	return out
}

// Input is a failed network operation.
type Input struct {
	// Stderr is the standard error of the command. The executor has masked the credentials of the
	// URLs it knows; Classify masks again, so a caller that passes raw text is safe.
	Stderr string
	// TimedOut is true when the command was ended by its own time limit.
	TimedOut bool
}

// Failure is what Classify made of an Input.
type Failure struct {
	Class  Class
	Reason Reason
	// Line is set for ClassOther only: the first line of git's error, with URL credentials masked,
	// what a terminal would act on dropped and at most MaxLine bytes. It is never empty there.
	Line string
}

// MaxLine bounds the line of the fallback.
const MaxLine = logredact.MaxBytes

// noMessage stands for a failure git said nothing about.
const noMessage = "git printed no error"

// maxLines bounds what is read: git's own errors are a few lines, and a hostile remote or hook may
// print without end. A line is never cut before it is masked (the stderr the executor keeps is
// itself capped), so a cut cannot leave the start of a password that no mask would recognize.
const maxLines = 40

// pattern is one measured line of git, curl or ssh.
type pattern struct {
	re     *regexp.Regexp
	class  Class
	reason Reason
}

func line(expr string) *regexp.Regexp { return regexp.MustCompile("^" + expr + "$") }

// the host and port of an ssh or curl message: no white space, bounded by what follows
const (
	tok  = `[^\s]+`
	port = `\d{1,5}`
)

// The patterns, in the order they are tried on a line. Each was measured (measured_test.go); a
// text is added there first.
var patterns = []pattern{
	// credentials git could only get from a terminal; GIT_TERMINAL_PROMPT=0 makes git say so
	{line(`fatal: could not read (?:Username|Password) for '[^']*': terminal prompts disabled`), ClassInteraction, ReasonNone},
	// ssh, with BatchMode: no key was accepted. A passphrase it could not ask for looks the same
	{line(tok + `@` + tok + `: Permission denied \(publickey(?:,[a-z-]+)*\)\.`), ClassSSHKey, ReasonNone},

	{line(`fatal: unable to access '[^']*': Could not resolve host: ` + tok), ClassCannotReach, ReasonResolve},
	{line(`ssh: Could not resolve hostname ` + tok + `: .+`), ClassCannotReach, ReasonResolve},
	{line(`ssh: connect to host ` + tok + ` port ` + port + `: Connection refused`), ClassCannotReach, ReasonRefused},
	{line(`ssh: connect to host ` + tok + ` port ` + port + `: Network is unreachable`), ClassCannotReach, ReasonUnreachable},
	{line(`ssh: connect to host ` + tok + ` port ` + port + `: Connection timed out`), ClassCannotReach, ReasonTimedOut},
	{line(`fatal: unable to access '[^']*': Failed to connect to ` + tok + ` port ` + port + ` after \d+ ms: Could not connect to server`), ClassCannotReach, ReasonConnect},
	// the same failure as the curl of Git for Windows names the address (`host:port`, no ` port `), measured on the
	// windows-2025 runner (DEVDESK-1057)
	{line(`fatal: unable to access '[^']*': Failed to connect to ` + tok + ` after \d+ ms: Could not connect to server`), ClassCannotReach, ReasonConnect},
	// the same failure in the words of the libcurl of macOS (`Couldn't`), measured on the macos-26 runner (DEVDESK-1057)
	{line(`fatal: unable to access '[^']*': Failed to connect to ` + tok + ` port ` + port + ` after \d+ ms: Couldn't connect to server`), ClassCannotReach, ReasonConnect},
	{line(`fatal: unable to access '[^']*': Operation too slow\. Less than \d+ bytes/sec transferred the last \d+ seconds`), ClassCannotReach, ReasonTooSlow},
	{line(`fatal: repository '[^']*' not found`), ClassCannotReach, ReasonNotFound},
	{line(`fatal: '[^']*' does not appear to be a git repository`), ClassCannotReach, ReasonNotFound},
}

// Classify names the failure of a network operation.
func Classify(in Input) Failure {
	if in.TimedOut {
		return Failure{Class: ClassTimeout}
	}
	lines := linesOf(in.Stderr)
	for _, l := range lines {
		for _, p := range patterns {
			if p.re.MatchString(l) {
				return Failure{Class: p.class, Reason: p.reason}
			}
		}
	}
	return Failure{Class: ClassOther, Line: fallbackLine(lines)}
}

// FirstLine is the first line of git's error as the fallback shows it: cleaned, masked, cut. A
// caller that logs what git said, whatever class it was recognized as, uses it.
func FirstLine(stderr string) string { return fallbackLine(linesOf(stderr)) }

// linesOf is the first lines of the text, each trimmed, with the empty ones dropped. ssh ends its
// lines with a carriage return, which is a separator here.
func linesOf(text string) []string {
	var out []string
	for _, l := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' }) {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		out = append(out, l)
		if len(out) == maxLines {
			break
		}
	}
	return out
}

// serverSaid marks a line that is the server's text: over ssh the banner and the standard error of
// the command on the other side reach git's standard error with no label of their own, and a
// hostile server can make them read as an instruction.
const serverSaid = "the server said: "

// ownLine are the unlabelled lines the ssh client itself prints (measured); every other line that
// does not start with git's or ssh's own label is the server's.
var ownLine = []*regexp.Regexp{
	line(`Host key verification failed\.`),
	line(`Connection (?:closed|reset) by ` + tok + ` port ` + port),
	line(`kex_exchange_identification: .+`),
	line(`Bad owner or permissions on .+`),
}

// isOwn says whether a line is one git or the ssh client wrote itself: a label of git's own
// (`fatal:`, `error:`, `warning:`), ssh's (`ssh:`), or one of the measured unlabelled lines. A
// `remote:` line is the server's relayed by git.
func isOwn(l string) bool {
	for _, label := range []string{"fatal: ", "error: ", "warning: ", "ssh: "} {
		if strings.HasPrefix(l, label) {
			return true
		}
	}
	for _, re := range ownLine {
		if re.MatchString(l) {
			return true
		}
	}
	return false
}

// fallbackLine is the first line git or ssh wrote, or, when there is none, the first line there is,
// marked as the server's. It is cleaned: the label dropped, the escape sequences and the characters a
// terminal would act on removed, the credentials of every URL masked, cut, and a final full stop
// dropped. The order is the point: a mask looks for a URL, and an escape sequence or a control
// character put inside the user information splits the URL in two and hides the password from it, so
// what is invisible goes first; and the cut comes last, so it never leaves the start of a secret.
// The text of a server is shown, never trusted: it is bounded and marked so that it reads as what
// someone else said.
func fallbackLine(lines []string) string {
	if len(lines) == 0 {
		return noMessage
	}
	l, own := lines[0], false
	for _, c := range lines {
		if isOwn(c) {
			l, own = c, true
			break
		}
	}
	for _, label := range []string{"fatal: ", "error: ", "remote: "} {
		if rest, ok := strings.CutPrefix(l, label); ok {
			l = rest
			break
		}
	}
	// the sentence this goes into ends without a full stop, as the footer's sentences do
	l = strings.TrimSuffix(logredact.Line(dropInvisible(ansi.Strip(l))), ".")
	if l == "" {
		return noMessage
	}
	if !own {
		l = serverSaid + cutBytes(l, MaxLine-len(serverSaid))
	}
	return l
}

// cutBytes cuts s to at most n bytes, on a character boundary.
func cutBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// dropInvisible removes the control characters and those of the Unicode format class (zero width
// and bidirectional marks): a line that looks the same must not read differently from what it says.
func dropInvisible(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, s)
}
