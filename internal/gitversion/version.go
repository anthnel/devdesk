// Package gitversion reads the version of git from the answer of `git --version` and says
// whether it is one the git view works with. It starts nothing: the answer is the one
// scan.Detect already read (scan.Report.GitVersion), so there is a single detection of git
// and this package only understands what it said.
package gitversion

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Version is the three numbers that order the releases of git. Whatever follows them in a
// build's name (a platform, a distribution, a release candidate) is not kept.
type Version struct {
	Major, Minor, Patch int
}

// Minimum is the oldest git the git view works with: the first one whose GIT_CONFIG_GLOBAL
// and GIT_CONFIG_SYSTEM cut a command off from the machine's configuration, which the
// executor relies on (D216): the executor refuses to run below it, so the view, `F` of ws and
// the harness all stand on this one value. `F` used to have a minimum of its own (2.17), which
// went with its own way of starting git.
var Minimum = Version{Major: 2, Minor: 32}

// ErrUnreadable is what Parse returns for an answer it cannot read with certainty.
var ErrUnreadable = errors.New("unreadable git version")

// maxDigits bounds a number of a version, so that no answer overflows an int.
const maxDigits = 9

// Parse reads the first line of `git --version`: "git version 2.47.3", the same without its
// preamble ("2.47.3", which is what scan.CleanVersion returns), "git version 2.39.5 (Apple
// Git-154)", "git version 2.51.0.windows.1". The first two numbers must be plain and the
// third may be followed by a suffix that starts with '-' or '+' and is not empty ("0-rc1") or
// by more dotted words, none of them empty; anything else is an error, because a guess would make "2.3x" too old or "2.99" fine.
func Parse(out string) (Version, error) {
	line, _, _ := strings.Cut(out, "\n")
	line = strings.TrimSpace(line)
	if rest, ok := strings.CutPrefix(line, "git version "); ok {
		line = rest
	}
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return Version{}, ErrUnreadable
	}
	parts := strings.Split(fields[0], ".")
	if len(parts) < 2 || slices.Contains(parts, "") {
		return Version{}, ErrUnreadable
	}
	major, ok := plainNumber(parts[0])
	if !ok {
		return Version{}, ErrUnreadable
	}
	minor, ok := plainNumber(parts[1])
	if !ok {
		return Version{}, ErrUnreadable
	}
	v := Version{Major: major, Minor: minor}
	if len(parts) > 2 {
		patch, ok := patchNumber(parts[2])
		if !ok {
			return Version{}, ErrUnreadable
		}
		v.Patch = patch
	}
	return v, nil
}

// plainNumber reads a field made of digits only.
func plainNumber(s string) (int, bool) {
	n, rest, ok := leadingNumber(s)
	return n, ok && rest == ""
}

// patchNumber reads the third field: digits, then nothing or a suffix started by '-' or '+'.
func patchNumber(s string) (int, bool) {
	n, rest, ok := leadingNumber(s)
	if !ok {
		return 0, false
	}
	// A suffix says something: a bare '-' or '+' is a text cut short.
	if rest != "" && (len(rest) < 2 || (rest[0] != '-' && rest[0] != '+')) {
		return 0, false
	}
	return n, true
}

// leadingNumber splits the digits a field starts with from what follows them.
func leadingNumber(s string) (n int, rest string, ok bool) {
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	if end == 0 || end > maxDigits {
		return 0, "", false
	}
	n, err := strconv.Atoi(s[:end])
	if err != nil {
		return 0, "", false
	}
	return n, s[end:], true
}

// Less reports whether v is an older release than w.
func (v Version) Less(w Version) bool {
	if v.Major != w.Major {
		return v.Major < w.Major
	}
	if v.Minor != w.Minor {
		return v.Minor < w.Minor
	}
	return v.Patch < w.Patch
}

// AtLeast reports whether v is the release w or a later one.
func (v Version) AtLeast(w Version) bool { return !v.Less(w) }

// IsZero reports whether v is the zero value, which no git is: it stands for "not known".
func (v Version) IsZero() bool { return v == Version{} }

// TooOld reports whether v is older than Minimum.
func (v Version) TooOld() bool { return v.Less(Minimum) }

// String is the three numbers, "2.47.3".
func (v Version) String() string { return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch) }

// MajorMinor is the two first numbers, "2.32": how a minimum is said.
func (v Version) MajorMinor() string { return fmt.Sprintf("%d.%d", v.Major, v.Minor) }
