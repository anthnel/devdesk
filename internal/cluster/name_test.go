package cluster_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

func TestTheNameReasonsAreTheDocumentedSentences(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{cluster.ReasonNameEmpty, "Name is required"},
		{cluster.ReasonNameStart, "Name must start with a lowercase letter"},
		{cluster.ReasonNameCharacters, "Name may only hold lowercase letters, digits and -"},
		{cluster.ReasonNameEnd, "Name cannot end with -"},
		{cluster.ReasonNameTooLong, "Name is longer than 50 characters"},
		{cluster.ReasonNameUnsafe, "This cluster's name cannot be passed to the cluster tool safely"},
	} {
		if c.got != c.want {
			t.Errorf("reason %q, want %q", c.got, c.want)
		}
	}
	if cluster.MaxNameLength != 50 {
		t.Errorf("MaxNameLength = %d, want 50 (provisional until OC-58)", cluster.MaxNameLength)
	}
	if cluster.DefaultNameBase != "dev" {
		t.Errorf("DefaultNameBase = %q, want dev", cluster.DefaultNameBase)
	}
}

func TestParseNewNameAccepts(t *testing.T) {
	for _, s := range []string{
		"dev", "a", "dev-2", "a-b-c", "a0", "a1b2", "k8s-1",
		strings.Repeat("a", 50),
		"a" + strings.Repeat("b", 48) + "9",
	} {
		t.Run(s, func(t *testing.T) {
			n, err := cluster.ParseNewName(s)
			if err != nil {
				t.Fatalf("ParseNewName(%q) = %v, want it accepted", s, err)
			}
			if n.String() != s || n.IsZero() {
				t.Errorf("name = %q (zero %v), want %q", n.String(), n.IsZero(), s)
			}
		})
	}
}

func TestParseNewNameRefuses(t *testing.T) {
	tests := []struct {
		name   string
		in     string
		reason string
	}{
		{"empty", "", cluster.ReasonNameEmpty},
		{"51 characters", strings.Repeat("a", 51), cluster.ReasonNameTooLong},
		{"an upper case letter first", "Dev", cluster.ReasonNameStart},
		{"a digit first", "2dev", cluster.ReasonNameStart},
		{"a dash first", "-dev", cluster.ReasonNameStart},
		{"a dash last", "dev-", cluster.ReasonNameEnd},
		{"a dot", "dev.x", cluster.ReasonNameCharacters},
		{"an underscore", "dev_x", cluster.ReasonNameCharacters},
		{"a space", "dev x", cluster.ReasonNameCharacters},
		{"an accent", "dév", cluster.ReasonNameCharacters},
		{"an escape sequence", "dev\x1b[31m", cluster.ReasonNameCharacters},
		{"a slash", "dev/x", cluster.ReasonNameCharacters},
		{"an upper case letter inside", "deV", cluster.ReasonNameCharacters},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, err := cluster.ParseNewName(tt.in)
			if err == nil {
				t.Fatalf("ParseNewName(%q) = %q, want an error", tt.in, n)
			}
			if !n.IsZero() {
				t.Errorf("name = %q with an error, want the zero Name", n)
			}
			if !errors.Is(err, cluster.ErrInvalidName) {
				t.Errorf("error %v does not match ErrInvalidName", err)
			}
			var ne *cluster.NameError
			if !errors.As(err, &ne) {
				t.Fatalf("error %T is not a *NameError", err)
			}
			if ne.Reason != tt.reason {
				t.Errorf("Reason = %q, want %q", ne.Reason, tt.reason)
			}
		})
	}
}

func TestANameErrorHoldsNothingThatCanReorderTheTerminal(t *testing.T) {
	long := "dev\x1b[31m\x00\u202e" + strings.Repeat("é", 100)
	for _, parse := range []func(string) (cluster.Name, error){cluster.ParseNewName, cluster.ParseName} {
		_, err := parse(long)
		var ne *cluster.NameError
		if !errors.As(err, &ne) {
			t.Fatalf("error %v is not a *NameError", err)
		}
		if len(ne.Value) > 64 {
			t.Errorf("Value is %d bytes, want at most 64", len(ne.Value))
		}
		for _, s := range []string{ne.Value, ne.Error()} {
			for _, r := range s {
				if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || (r >= 0x202a && r <= 0x202e) {
					t.Errorf("%q holds the control character %U", s, r)
				}
			}
		}
		if ne.Error() == "" {
			t.Error("Error() is empty")
		}
	}
}

func TestParseName(t *testing.T) {
	accepted := []string{"my.cluster", "1test", "a", "dev", "a-b.c", strings.Repeat("a", 128), "9"}
	for _, s := range accepted {
		t.Run("accepts "+s[:min(len(s), 20)], func(t *testing.T) {
			n, err := cluster.ParseName(s)
			if err != nil || n.String() != s {
				t.Errorf("ParseName(%q) = (%q, %v), want it accepted", s, n, err)
			}
		})
	}
	refused := []struct {
		name, in, reason string
	}{
		{"a dash first", "-x", cluster.ReasonNameUnsafe},
		{"a dot first", ".x", cluster.ReasonNameUnsafe},
		{"two dots", "a..b", cluster.ReasonNameUnsafe},
		{"a slash", "a/b", cluster.ReasonNameUnsafe},
		{"a backslash", `a\b`, cluster.ReasonNameUnsafe},
		{"129 characters", strings.Repeat("a", 129), cluster.ReasonNameUnsafe},
		{"an upper case letter", "Dev", cluster.ReasonNameUnsafe},
		{"a space", "a b", cluster.ReasonNameUnsafe},
		{"a control character", "a\x1bb", cluster.ReasonNameUnsafe},
		{"empty", "", cluster.ReasonNameEmpty},
	}
	for _, tt := range refused {
		t.Run("refuses "+tt.name, func(t *testing.T) {
			n, err := cluster.ParseName(tt.in)
			if err == nil {
				t.Fatalf("ParseName(%q) = %q, want an error", tt.in, n)
			}
			var ne *cluster.NameError
			if !errors.Is(err, cluster.ErrInvalidName) || !errors.As(err, &ne) || ne.Reason != tt.reason {
				t.Errorf("error = %v, want a *NameError with %q matching ErrInvalidName", err, tt.reason)
			}
			if !n.IsZero() {
				t.Errorf("name = %q with an error, want the zero Name", n)
			}
		})
	}
}

func TestTheZeroNameIsNoName(t *testing.T) {
	var n cluster.Name
	if !n.IsZero() || n.String() != "" {
		t.Errorf("zero Name = %q (zero %v)", n.String(), n.IsZero())
	}
}

// The two rules, checked against their regular expressions over every string of a bounded
// alphabet, and the property that a name DevDesk creates is one the tool accepts and ParseName
// reads back.
func TestTheTwoRulesAgreeWithTheirDefinition(t *testing.T) {
	strict := regexp.MustCompile(`^[a-z]([a-z0-9-]{0,48}[a-z0-9])?$`)
	reported := regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,127}$`)
	tool := regexp.MustCompile(`^[a-z0-9.-]+$`)

	alphabet := []string{"a", "b", "0", "-", ".", "A", "_", "/"}
	var inputs []string
	var gen func(prefix string, depth int)
	gen = func(prefix string, depth int) {
		inputs = append(inputs, prefix)
		if depth == 0 {
			return
		}
		for _, c := range alphabet {
			gen(prefix+c, depth-1)
		}
	}
	gen("", 4)
	for _, n := range []int{48, 49, 50, 51, 52, 127, 128, 129} {
		inputs = append(inputs, strings.Repeat("a", n), "a"+strings.Repeat("-", n-2)+"a", strings.Repeat("a", n-1)+"-")
	}

	for _, s := range inputs {
		newName, newErr := cluster.ParseNewName(s)
		if (newErr == nil) != strict.MatchString(s) {
			t.Errorf("ParseNewName(%q) error = %v, the strict rule says accepted = %v", s, newErr, strict.MatchString(s))
		}
		_, repErr := cluster.ParseName(s)
		wantReported := reported.MatchString(s) && !strings.Contains(s, "..")
		if (repErr == nil) != wantReported {
			t.Errorf("ParseName(%q) error = %v, the reported rule says accepted = %v", s, repErr, wantReported)
		}
		if newErr == nil {
			if repErr != nil {
				t.Errorf("%q passes ParseNewName but not ParseName: %v", s, repErr)
			}
			if !tool.MatchString(newName.String()) {
				t.Errorf("%q passes ParseNewName but the tool's own rule refuses it", s)
			}
		}
	}
}

func TestKubeconfigPath(t *testing.T) {
	dev, err := cluster.ParseNewName("dev")
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()

	got, err := cluster.KubeconfigPath(home, dev)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".kube", "devdesk-dev.yaml"); got != want {
		t.Errorf("KubeconfigPath = %q, want %q", got, want)
	}

	for name, tc := range map[string]struct {
		home string
		n    cluster.Name
	}{
		"a relative home": {"home/u", dev},
		"an empty home":   {"", dev},
		"a zero name":     {home, cluster.Name{}},
	} {
		t.Run(name, func(t *testing.T) {
			if p, err := cluster.KubeconfigPath(tc.home, tc.n); err == nil {
				t.Errorf("KubeconfigPath(%q, %q) = %q, want an error", tc.home, tc.n, p)
			}
		})
	}

	// A name that ParseName accepted but ParseNewName refuses still has a path: D17 lets it be deleted.
	other, err := cluster.ParseName("my.cluster")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := cluster.KubeconfigPath(home, other); err != nil || filepath.Base(got) != "devdesk-my.cluster.yaml" {
		t.Errorf("KubeconfigPath for a reported name = (%q, %v)", got, err)
	}
}

func takenSet(names ...string) func(string) bool {
	return func(n string) bool {
		for _, t := range names {
			if t == n {
				return true
			}
		}
		return false
	}
}

func TestFirstFreeName(t *testing.T) {
	long := strings.Repeat("a", 50)
	dashed := strings.Repeat("a", 47) + "-bb" // 50 characters; cut to 48 it would end with "-"
	tests := []struct {
		name  string
		base  string
		taken func(string) bool
		want  string
	}{
		{"nothing taken", "dev", takenSet(), "dev"},
		{"the base is taken", "dev", takenSet("dev"), "dev-2"},
		{"two are taken", "dev", takenSet("dev", "dev-2"), "dev-3"},
		{"the first free one, not the next after the last", "dev", takenSet("dev", "dev-3"), "dev-2"},
		{"a gap above the base is not used", "dev", takenSet("dev-2"), "dev"},
		{"ten", "dev", func(n string) bool {
			return n == "dev" || (strings.HasPrefix(n, "dev-") && len(n) == len("dev-2"))
		}, "dev-10"},
		{"another base", "prod", takenSet("prod"), "prod-2"},
		{"a base of 50 characters", long, takenSet(long), strings.Repeat("a", 48) + "-2"},
		{"a cut that would leave a dash", dashed, takenSet(dashed), strings.Repeat("a", 47) + "-2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := cluster.FirstFreeName(tt.base, tt.taken)
			if err != nil {
				t.Fatal(err)
			}
			if got.String() != tt.want {
				t.Errorf("FirstFreeName = %q, want %q", got, tt.want)
			}
			if _, err := cluster.ParseNewName(got.String()); err != nil {
				t.Errorf("the proposed name %q is not valid: %v", got, err)
			}
			if len(got.String()) > cluster.MaxNameLength {
				t.Errorf("the proposed name is %d characters, want at most %d", len(got.String()), cluster.MaxNameLength)
			}
		})
	}
}

func TestFirstFreeNameStopsAt999(t *testing.T) {
	t.Run("the last one is proposed", func(t *testing.T) {
		got, err := cluster.FirstFreeName("dev", func(n string) bool { return n != "dev-999" })
		if err != nil || got.String() != "dev-999" {
			t.Errorf("FirstFreeName = (%q, %v), want dev-999", got, err)
		}
	})
	t.Run("everything taken", func(t *testing.T) {
		calls := 0
		got, err := cluster.FirstFreeName("dev", func(string) bool { calls++; return true })
		if err == nil {
			t.Fatalf("FirstFreeName = %q, want an error when dev to dev-999 are taken", got)
		}
		if !got.IsZero() {
			t.Errorf("name = %q with an error, want the zero Name", got)
		}
		if calls > 999 {
			t.Errorf("taken was asked %d times, want at most 999 (dev, dev-2 ... dev-999)", calls)
		}
	})
}

func TestFirstFreeNameRefusesAnInvalidBase(t *testing.T) {
	for _, base := range []string{"", "Dev", "2dev", "dev.x", "dev-", strings.Repeat("a", 51)} {
		t.Run(fmt.Sprintf("%.12q", base), func(t *testing.T) {
			called := false
			got, err := cluster.FirstFreeName(base, func(string) bool { called = true; return false })
			if err == nil {
				t.Fatalf("FirstFreeName(%q) = %q, want an error", base, got)
			}
			var ne *cluster.NameError
			if base != "" && !errors.As(err, &ne) {
				t.Errorf("error %T, want a *NameError", err)
			}
			if called {
				t.Error("taken was asked about a name built from an invalid base")
			}
		})
	}
}
