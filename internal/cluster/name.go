package cluster

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/anthnel/devdesk/internal/logredact"
)

// MaxNameLength is the longest name ParseNewName accepts: <name>-control-plane must
// fit a 63-byte host name, so a name of 50 characters fails late and 49 succeeds
// (measured by OC-58, docs/measurements/2026-11-30-cluster-kind.md, section 4).
const MaxNameLength = 49

// maxReportedNameLength is the longest name ParseName accepts (hypothesis, to be
// confirmed by OC-59b).
const maxReportedNameLength = 128

// DefaultNameBase is the first name FirstFreeName proposes.
const DefaultNameBase = "dev"

// maxNameSuffix is the last number FirstFreeName tries: base-999.
const maxNameSuffix = 999

// maxErrorValueBytes bounds the value a NameError quotes.
const maxErrorValueBytes = 64

// Name is a cluster name that passed one of the two rules. The zero value is no name.
type Name struct{ s string }

// String returns the name.
func (n Name) String() string { return n.s }

// IsZero reports whether n is no name.
func (n Name) IsZero() bool { return n.s == "" }

// JobTarget is the identity a cluster has in the jobs registry and in the row activity of a view:
// `cluster:<name>`. The zero name has none ("" would match no row, "cluster:" could match any).
func (n Name) JobTarget() string {
	if n.IsZero() {
		return ""
	}
	return "cluster:" + n.s
}

// JobDisplay is what `:jobs` and the footers call the cluster: `cluster '<name>'`.
func (n Name) JobDisplay() string {
	if n.IsZero() {
		return ""
	}
	return "cluster '" + n.s + "'"
}

// ParseNewName applies the rule for a cluster DevDesk creates: one to
// MaxNameLength characters, a lowercase letter first, then lowercase letters,
// digits and "-", not ending with "-".
func ParseNewName(s string) (Name, error) {
	switch {
	case s == "":
		return Name{}, newNameError(s, ReasonNameEmpty)
	case !isLower(s[0]):
		return Name{}, newNameError(s, ReasonNameStart)
	case !allBytes(s, func(c byte) bool { return isLower(c) || isDigit(c) || c == '-' }):
		return Name{}, newNameError(s, ReasonNameCharacters)
	case len(s) > MaxNameLength:
		return Name{}, newNameError(s, ReasonNameTooLong)
	case s[len(s)-1] == '-':
		return Name{}, newNameError(s, ReasonNameEnd)
	}
	return Name{s: s}, nil
}

// ParseName accepts a name a backend reported for an existing cluster: safe as one
// argv word and in a file name, looser than ParseNewName so that a cluster created
// elsewhere can still be deleted (D17). It never starts with "-" or ".", holds no
// "/" and no "..".
func ParseName(s string) (Name, error) {
	switch {
	case s == "":
		return Name{}, newNameError(s, ReasonNameEmpty)
	case len(s) > maxReportedNameLength,
		!isLower(s[0]) && !isDigit(s[0]),
		!allBytes(s, func(c byte) bool { return isLower(c) || isDigit(c) || c == '-' || c == '.' }),
		strings.Contains(s, ".."):
		return Name{}, newNameError(s, ReasonNameUnsafe)
	}
	return Name{s: s}, nil
}

func isLower(c byte) bool { return c >= 'a' && c <= 'z' }
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func allBytes(s string, ok func(byte) bool) bool {
	for i := range len(s) {
		if !ok(s[i]) {
			return false
		}
	}
	return true
}

// ErrInvalidName is matched by every *NameError.
var ErrInvalidName = errors.New("invalid cluster name")

// NameError says why a name was refused. Reason is one of the ReasonName*
// constants (UI text, Rule 140).
type NameError struct {
	Value  string // the refused value as written (URLs reduced), cut at 64 bytes; Error() quotes it
	Reason string
}

func newNameError(value, reason string) *NameError {
	return &NameError{Value: cut(value, maxErrorValueBytes), Reason: reason}
}

func (e *NameError) Error() string {
	return ErrInvalidName.Error() + " " + strconv.Quote(e.Value) + ": " + e.Reason
}

// Is matches ErrInvalidName.
func (e *NameError) Is(target error) bool { return target == ErrInvalidName }

// Reasons (UI text, Rule 140).
const (
	ReasonNameEmpty      = "Name is required"
	ReasonNameStart      = "Name must start with a lowercase letter"
	ReasonNameCharacters = "Name may only hold lowercase letters, digits and -"
	ReasonNameEnd        = "Name cannot end with -"
	ReasonNameTooLong    = "Name is longer than 49 characters"
	ReasonNameUnsafe     = "This cluster's name cannot be passed to the cluster tool safely"
)

// cut keeps what a user wrote as it was written, for a message that quotes it with
// strconv.Quote (which escapes control and bidi characters, so nothing is dropped
// silently and nothing trimmed): URLs with their userinfo replaced by ***@ and their query and fragment dropped
// (host and path stay), then at most
// limit bytes, cut on a rune boundary.
func cut(s string, limit int) string {
	s = logredact.URLs(s)
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

// NameLimiter is implemented by a backend whose node names leave a shorter budget than
// MaxNameLength for some profiles (a profile with a load balancer node, for the first backend).
// The number is the backend's data: this package holds no constant that supposes the tool.
type NameLimiter interface {
	// NameLimit is the longest name the profile accepts; zero or a value of MaxNameLength or
	// more says nothing more than ParseNewName.
	NameLimit(p Profile) int
}

// ReasonNameTooLongForProfile is the reason of a name over the limit a profile gives.
func ReasonNameTooLongForProfile(limit int) string {
	return "Name is longer than " + strconv.Itoa(limit) + " characters, the limit for this profile"
}

// CheckNameLimit refuses a name longer than the limit b gives for p. Nil for a backend that is
// no NameLimiter, for a limit that is zero, negative or not tighter than MaxNameLength, and for
// the zero name (ParseNewName judges that one). Request.Validate does not call it: it has no
// backend. The creation of a backend does, and so does the form, at each keystroke.
func CheckNameLimit(b Backend, n Name, p Profile) error {
	limiter, ok := b.(NameLimiter)
	if !ok {
		return nil
	}
	limit := limiter.NameLimit(p)
	if limit <= 0 || limit >= MaxNameLength || len(n.s) <= limit {
		return nil
	}
	return newNameError(n.s, ReasonNameTooLongForProfile(limit))
}

// KubeconfigPath is the dedicated kubeconfig of a cluster:
// <home>/.kube/devdesk-<name>.yaml. home must be absolute and n non-zero.
func KubeconfigPath(home string, n Name) (string, error) {
	if !filepath.IsAbs(home) {
		return "", errors.New("the home directory must be an absolute path")
	}
	if n.IsZero() {
		return "", newNameError("", ReasonNameEmpty)
	}
	return filepath.Join(home, ".kube", "devdesk-"+n.String()+".yaml"), nil
}

// FirstFreeName proposes base, then base-2, base-3 ... up to base-999: the first
// that taken does not claim. base is cut so that the suffix fits MaxNameLength and
// never ends with "-". The caller composes taken (the listed clusters, the
// dedicated kubeconfigs on disk, the creations queued or running).
func FirstFreeName(base string, taken func(name string) bool) (Name, error) {
	first, err := ParseNewName(base)
	if err != nil {
		return Name{}, err
	}
	if !taken(first.String()) {
		return first, nil
	}
	for i := 2; i <= maxNameSuffix; i++ {
		suffix := "-" + strconv.Itoa(i)
		stem := strings.TrimRight(base[:min(len(base), MaxNameLength-len(suffix))], "-")
		if candidate := stem + suffix; !taken(candidate) {
			return ParseNewName(candidate)
		}
	}
	return Name{}, fmt.Errorf("every name from %s to %s-%d is taken", base, base, maxNameSuffix)
}

// ErrKubeconfigPath is matched by the error CheckKubeconfig returns.
var ErrKubeconfigPath = errors.New("kubeconfig path is not the dedicated one")

// CheckKubeconfig accepts only the canonical dedicated path of the cluster:
// <dir>/.kube/devdesk-<name>.yaml, absolute and already clean (so no "..", no "."
// segment, no doubled or trailing separator). Anything else, the user's own
// ~/.kube/config included, is refused with an error that matches ErrKubeconfigPath:
// DevDesk never writes, reads or deletes another file in the name of a cluster.
func CheckKubeconfig(name Name, path string) error {
	if !name.IsZero() && filepath.IsAbs(path) && filepath.Clean(path) == path &&
		filepath.Base(path) == "devdesk-"+name.String()+".yaml" &&
		filepath.Base(filepath.Dir(path)) == ".kube" {
		return nil
	}
	return ErrKubeconfigPath
}
