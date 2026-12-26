package gitgraph

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/ui/components"
)

// What the view says while a commit runs, when esc stops it, and when a hook asks for a terminal it does not have (GG-33b,
// DEVDESK-938, D244). All of it is pure, like commit_hooks.go: the view copies facts and shows what these functions return.
// A commit has no time limit: the one minute of gitexec.WarnAfter(gitexec.Commit) only turns the derived line to Warn.

// NeedsTerminal says git's standard error holds a whole line in which a hook tried the terminal it does not have: the token
// /dev/tty and the ENXIO phrase, case aside. The phrase is the C library's: "no such device or address" on Linux (dash,
// bash, zsh, busybox, python and node write it that way under a session with no controlling terminal, measured on git
// 2.47.3 with LC_ALL=C) and "device not configured" on macOS, whose libc names ENXIO so (bash on macos-26, the CI run of
// 2026-12-26, DEVDESK-1057). CRLF is read as LF. A hook can print the line on purpose, so it decides a sentence and never
// whether a commit was made.
func NeedsTerminal(stderr string) bool {
	for line := range strings.SplitSeq(strings.ReplaceAll(stderr, "\r\n", "\n"), "\n") {
		l := strings.ToLower(line)
		if strings.Contains(l, "/dev/tty") && slices.ContainsFunc(enxioPhrases, func(p string) bool { return strings.Contains(l, p) }) {
			return true
		}
	}
	return false
}

// enxioPhrases are the texts of ENXIO, in lower case, of the C libraries a hook runs under: glibc and musl, then macOS.
var enxioPhrases = []string{"no such device or address", "device not configured"}

// CommitProgressFacts are the facts CommitProgress reads, all copied by the view.
type CommitProgressFacts struct {
	// Elapsed is the time since the operation began.
	Elapsed time.Duration
	// Stopping says esc was pressed, and SinceStop is the time since.
	Stopping  bool
	SinceStop time.Duration
	// Announced says the field named hooks.
	Announced bool
	// WarnAfter is gitexec.WarnAfter(gitexec.Commit); zero is no warning.
	WarnAfter time.Duration
}

// CommitProgress is the derived line of the footer while a commit runs (never a registry reason, never a timer): what it is
// doing, how long, and that esc stops it; Warn once Elapsed reaches WarnAfter, which is a warning and never a stop. After
// esc it says the commit is being stopped, with the time since. Times are written as theme.CompactDuration writes them, at
// most six cells.
func CommitProgress(p CommitProgressFacts) (text string, level components.Level) {
	if p.Stopping {
		return "Stopping the commit — " + compactDuration(p.SinceStop), components.LevelInfo
	}
	late := p.WarnAfter > 0 && p.Elapsed >= p.WarnAfter
	elapsed := compactDuration(p.Elapsed)
	switch {
	case p.Announced && late:
		return "Commit hooks still running — " + elapsed + " · esc stops them", components.LevelWarning
	case p.Announced:
		return "Running commit hooks — " + elapsed + " · esc stops them", components.LevelInfo
	case late:
		return "Commit still running — " + elapsed + " · esc stops it", components.LevelWarning
	}
	return "Committing — " + elapsed + " · esc stops it", components.LevelInfo
}

// compactDuration is theme.CompactDuration: 12s, 1m12s, 1h05m, 2d03h, >99d, and 0s for a clock that went back. This package
// imports no style (TestTheRegistryDrawsNothing), so the formatting is written here and
// TestCompactDurationIsThemesCompactDuration holds the two equal.
func compactDuration(d time.Duration) string {
	switch {
	case d < time.Second:
		return "0s"
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%dm%02ds", int(d/time.Minute), int(d%time.Minute/time.Second))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh%02dm", int(d/time.Hour), int(d%time.Hour/time.Minute))
	case d < 100*24*time.Hour:
		return fmt.Sprintf("%dd%02dh", int(d/(24*time.Hour)), int(d%(24*time.Hour)/time.Hour))
	}
	return ">99d"
}

// maxLockPath bounds a lock name the view says: a longer one is said as `a lock file`.
const maxLockPath = 1024

// What a lock found after a stop blocks, in the two closed ends of its sentence. The lock of a reference stops the writes to
// that reference only; the others (the index, HEAD, the packed references, the configuration) stop every write that needs
// them. Neither says who made the lock: the probe saw none before the command, but another git of the user can have taken it
// since, and DevDesk never removes one.
const (
	lockTailRepository = "writes that need it fail until removed"
	lockTailReference  = "writes to that reference fail until removed"
)

// lockLeftRefusal is the Warn for a lock found under the git directory after a stop: `Lock found: index.lock — writes that
// need it fail until removed`. It accuses nobody (see above). A name that is not a clean relative path ending in `.lock` (a
// hostile reference name) is said as `a lock file`; a long one is cut at its front, so that `.lock` and the end of the sentence
// stay whole in the 80 cells of the footer.
func lockLeftRefusal(rel string) Refusal {
	name, tail := aLockFile, lockTailRepository
	if validLockPath(rel) {
		tail = lockTailOf(rel)
		e, _ := Lookup(CodeCommitStoppedLockLeft)
		name = cutFront(rel, maxFooterCells-ansi.StringWidth(strings.Replace(e.Format, "%s", "", 2))-ansi.StringWidth(tail))
	}
	return build(CodeCommitStoppedLockLeft, name, tail)
}

// lockTailOf is the end of the sentence for a lock: the reference's own when it lies under refs/.
func lockTailOf(rel string) string {
	if strings.HasPrefix(rel, "refs/") {
		return lockTailReference
	}
	return lockTailRepository
}

// lockFoundText is the sentence of the registry, for Refusal.Checked: the lock, then one of the two ends.
var lockFoundText = regexp.MustCompile(`^Lock found: (.+) — (` + regexp.QuoteMeta(lockTailRepository) + `|` + regexp.QuoteMeta(lockTailReference) + `)$`)

// lockFound is the closed form of the two subjects of that sentence: the lock is `a lock file`, or a relative lock path
// possibly cut at its front by lockLeftRefusal (a leading `…`, then a first element that may be partial), and the end is the
// one that lock gets (a cut path may be either: its beginning is gone).
func lockFound(s []string) bool {
	name, tail := s[0], s[1]
	switch {
	case name == aLockFile:
		return tail == lockTailRepository
	case strings.HasPrefix(name, "…"):
		return validLockPath("x" + strings.TrimPrefix(name, "…"))
	}
	return validLockPath(name) && tail == lockTailOf(name)
}

// validLockPath says s is a lock git could have left below its directory: relative, clean, drawable, ending in `.lock`, with
// no space, backslash or colon.
func validLockPath(s string) bool {
	if s == "" || len(s) > maxLockPath || !strings.HasSuffix(s, ".lock") || strings.HasPrefix(s, "/") {
		return false
	}
	if components.Printable(s) != s || strings.ContainsAny(s, `\:`) || strings.ContainsFunc(s, unicode.IsSpace) {
		return false
	}
	for el := range strings.SplitSeq(s, "/") {
		if el == "" || el == "." || el == ".." {
			return false
		}
	}
	return true
}

// cutFront cuts s to at most width cells from its front, with a `…` in front of what is kept.
func cutFront(s string, width int) string {
	if ansi.StringWidth(s) <= width {
		return s
	}
	rs := []rune(s)
	used, i := ansi.StringWidth("…"), len(rs)
	for i > 0 {
		w := ansi.StringWidth(string(rs[i-1]))
		if used+w > width {
			break
		}
		used += w
		i--
	}
	return "…" + string(rs[i:])
}
