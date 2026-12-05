package gitrepo

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitversion"
)

func TestParseVersion(t *testing.T) {
	tests := []struct {
		out          string
		major, minor int
		ok           bool
	}{
		{"git version 2.47.3\n", 2, 47, true},
		{"git version 2.32.0", 2, 32, true},
		{"git version 2.45.1.windows.1\n", 2, 45, true},
		{"git version 2.39.5 (Apple Git-154)\n", 2, 39, true},
		{"git version 10.1", 10, 1, true},
		{"git version 2", 0, 0, false},
		{"git version x.y", 0, 0, false},
		{"git version", 0, 0, false},
		{"", 0, 0, false},
		{"something else entirely", 0, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.out, func(t *testing.T) {
			major, minor, ok := parseVersion(tt.out)
			if major != tt.major || minor != tt.minor || ok != tt.ok {
				t.Errorf("parseVersion(%q) = %d, %d, %v; want %d, %d, %v",
					tt.out, major, minor, ok, tt.major, tt.minor, tt.ok)
			}
		})
	}
}

func TestUnusableSaysWhyGitCannotBeUsed(t *testing.T) {
	tests := []struct {
		name string
		out  string
		err  error
		want string // substring of the reason, "" when git is usable
	}{
		{"absent", "", errors.New("executable file not found"), "git is not available"},
		{"too old", "git version 2.31.1\n", nil, "2.32"},
		{"much older", "git version 1.9.0\n", nil, "2.32"},
		{"the minimum", "git version 2.32.0\n", nil, ""},
		{"newer minor", "git version 2.47.3\n", nil, ""},
		{"newer major", "git version 3.0.1\n", nil, ""},
		{"unreadable", "git, but which one", nil, "could not read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := unusable(tt.out, tt.err)
			if tt.want == "" {
				if got != "" {
					t.Errorf("unusable() = %q, want usable", got)
				}
				return
			}
			if !strings.Contains(got, tt.want) {
				t.Errorf("unusable() = %q, want it to contain %q", got, tt.want)
			}
		})
	}
}

// skipper records the reason a test was skipped with, instead of skipping.
type skipper struct {
	testing.TB
	reason string
}

type skipped struct{}

func (s *skipper) Helper() {}

func (s *skipper) Skip(args ...any) {
	var b strings.Builder
	for _, a := range args {
		b.WriteString(a.(string))
	}
	s.reason = b.String()
	panic(skipped{})
}

func TestRequireSkipsWithTheReasonAndNeverFails(t *testing.T) {
	run := func(out string, err error) (reason string) {
		s := &skipper{TB: t}
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(skipped); !ok {
					panic(r)
				}
				reason = s.reason
			}
		}()
		requireWith(s, out, err)
		return ""
	}

	if got := run("git version 2.31.0", nil); !strings.Contains(got, "2.31.0") || !strings.Contains(got, "2.32") {
		t.Errorf("an old git is skipped with a reason naming both versions, got %q", got)
	}
	if got := run("", errors.New("not found")); got == "" {
		t.Error("an absent git must skip with a reason")
	}
	if got := run("git version 2.47.3", nil); got != "" {
		t.Errorf("a usable git must not skip, got %q", got)
	}
}

// The harness and the git view share one minimum: the harness reads gitversion.Minimum, so
// there are not two numbers to keep equal.
func TestTheHarnessMinimumIsTheMinimumOfTheGitView(t *testing.T) {
	min := gitversion.Minimum
	below := fmt.Sprintf("git version %d.%d.9", min.Major, min.Minor-1)
	at := fmt.Sprintf("git version %d.%d.0", min.Major, min.Minor)
	if got := unusable(below, nil); got == "" {
		t.Errorf("%q is below the minimum and the harness accepts it", below)
	}
	if got := unusable(at, nil); got != "" {
		t.Errorf("%q is the minimum and the harness refuses it: %s", at, got)
	}
}
