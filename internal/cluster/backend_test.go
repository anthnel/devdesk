package cluster_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/engine"
)

// The tests of the registry swap the openers and restore them: global state, no t.Parallel.
func isolateOpeners(t *testing.T, openers map[string]cluster.Opener) {
	t.Helper()
	if openers == nil {
		openers = map[string]cluster.Opener{}
	}
	prev := cluster.SwapOpenersForTest(openers)
	t.Cleanup(func() { cluster.SwapOpenersForTest(prev) })
}

func openerOf(b cluster.Backend, seen *cluster.Env) cluster.Opener {
	return func(env cluster.Env) (cluster.Backend, error) {
		if seen != nil {
			*seen = env
		}
		return b, nil
	}
}

func TestTheDefaultBackendIsTheCurrentOne(t *testing.T) {
	// The value is data (D25): written here, in a test file, which guard G10 does not read.
	if cluster.DefaultBackend != "kind" {
		t.Errorf("DefaultBackend = %q, want %q", cluster.DefaultBackend, "kind")
	}
	if got, want := cluster.Backends(), []string{"kind"}; !slices.Equal(got, want) {
		t.Errorf("Backends() = %q, want %q", got, want)
	}
}

func TestBackendsAreSortedAndHoldTheDefault(t *testing.T) {
	got := cluster.Backends()
	if len(got) == 0 {
		t.Fatal("Backends() is empty")
	}
	if !slices.IsSorted(got) {
		t.Errorf("Backends() = %q, want it sorted", got)
	}
	if !slices.Contains(got, cluster.DefaultBackend) {
		t.Errorf("Backends() = %q does not hold DefaultBackend %q", got, cluster.DefaultBackend)
	}
	got[0] = "changed" // a copy: the registry is not exposed
	if cluster.Backends()[0] == "changed" {
		t.Error("Backends() returns the slice of the registry itself")
	}
}

func TestValidateBackendAccepts(t *testing.T) {
	values := append([]string{"", cluster.DefaultBackend, "kind"}, cluster.Backends()...)
	for _, v := range values {
		if err := cluster.ValidateBackend(v); err != nil {
			t.Errorf("ValidateBackend(%q) = %v, want nil", v, err)
		}
	}
}

func TestValidateBackendQuotesWhatTheUserWrote(t *testing.T) {
	err := cluster.ValidateBackend("k3d")
	if err == nil {
		t.Fatal("ValidateBackend(k3d) = nil, want an error")
	}
	var be *cluster.BackendError
	if !errors.As(err, &be) {
		t.Fatalf("error %T is not a *BackendError", err)
	}
	if !errors.Is(err, cluster.ErrUnknownBackend) || errors.Is(err, cluster.ErrBackendNotLinked) {
		t.Errorf("error %v: want it to match ErrUnknownBackend only", err)
	}
	if be.Value != "k3d" || !slices.Equal(be.Accepted, cluster.Backends()) {
		t.Errorf("BackendError = {%q, %q}, want {k3d, %q}", be.Value, be.Accepted, cluster.Backends())
	}
	want := fmt.Sprintf(`kubernetes.backend: unknown value "k3d" (accepted: %s)`, strings.Join(cluster.Backends(), ", "))
	if err.Error() != want {
		t.Errorf("Error() = %q, want %q", err.Error(), want)
	}
}

func TestValidateBackendCutsAndPrintsALongValue(t *testing.T) {
	value := "k" + "\x1b[31m\x00" + strings.Repeat("x", 200)
	err := cluster.ValidateBackend(value)
	if err == nil {
		t.Fatal("ValidateBackend accepted a value of 200 bytes")
	}
	msg := err.Error()
	if !strings.HasPrefix(msg, "kubernetes.backend: unknown value \"k") || !strings.Contains(msg, "(accepted: ") {
		t.Errorf("Error() = %q, want the field, the quoted value and the accepted list", msg)
	}
	if len(msg) > 200 {
		t.Errorf("Error() is %d bytes, want the value cut (64 bytes) so that the message stays short", len(msg))
	}
	for _, r := range msg {
		if r < 0x20 || r == 0x7f {
			t.Errorf("Error() = %q holds the control character %U", msg, r)
		}
	}
}

// The value the user wrote is quoted as written (strconv.Quote, cut at 64 bytes first): nothing is
// trimmed and no control character is silently dropped.
func TestValidateBackendQuotesTheValueAsWritten(t *testing.T) {
	accepted := strings.Join(cluster.Backends(), ", ")
	tests := []struct {
		name       string
		in         string
		wantQuoted string
	}{
		{"a trailing space", "kind ", `"kind "`},
		{"a leading space", " kind", `" kind"`},
		{"a NUL byte", "ki\x00nd", `"ki\x00nd"`},
		{"an escape character", "ki\x1bnd", `"ki\x1bnd"`},
		{"a bidirectional mark", "ki\u202end", `"ki\u202end"`},
		{"a different case", "KIND", `"KIND"`},
		{"an accent", "kïnd", `"kïnd"`},
		{"a URL is reduced", "https://u:p@h/x?t=1", `"https://***@h/x"`},
		{"cut at 64 bytes", strings.Repeat("x", 200), `"` + strings.Repeat("x", 64) + `"`},
		{"cut on a rune boundary", strings.Repeat("é", 100), `"` + strings.Repeat("é", 32) + `"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := cluster.ValidateBackend(tt.in)
			var be *cluster.BackendError
			if !errors.As(err, &be) {
				t.Fatalf("ValidateBackend(%q) = %v, want a *BackendError", tt.in, err)
			}
			want := fmt.Sprintf("kubernetes.backend: unknown value %s (accepted: %s)", tt.wantQuoted, accepted)
			if err.Error() != want {
				t.Errorf("Error() = %q, want %q", err.Error(), want)
			}
			if len(err.Error()) > 200 {
				t.Errorf("Error() is %d bytes, want at most 200", len(err.Error()))
			}
		})
	}
	t.Run("the value is kept as written for a short one", func(t *testing.T) {
		var be *cluster.BackendError
		if err := cluster.ValidateBackend("kind "); !errors.As(err, &be) || be.Value != "kind " {
			t.Errorf("Value = %v, want %q (no trim)", be, "kind ")
		}
	})
}

func TestResolveBackend(t *testing.T) {
	if got := cluster.ResolveBackend(""); got != cluster.DefaultBackend || got == "" {
		t.Errorf("ResolveBackend(\"\") = %q, want DefaultBackend %q (not empty)", got, cluster.DefaultBackend)
	}
	if got := cluster.ResolveBackend(cluster.DefaultBackend); got != cluster.DefaultBackend {
		t.Errorf("ResolveBackend(DefaultBackend) = %q", got)
	}
	if got := cluster.ResolveBackend("k3d"); got != "k3d" {
		t.Errorf("ResolveBackend(k3d) = %q, want the value unchanged", got)
	}
}

func TestOpenWithoutAProviderIsNotLinked(t *testing.T) {
	isolateOpeners(t, nil)
	for _, value := range []string{"", cluster.DefaultBackend} {
		b, err := cluster.Open(value, cluster.Env{Engine: engine.Docker})
		if !errors.Is(err, cluster.ErrBackendNotLinked) || errors.Is(err, cluster.ErrUnknownBackend) {
			t.Errorf("Open(%q) error = %v, want ErrBackendNotLinked only", value, err)
		}
		if b != nil {
			t.Errorf("Open(%q) returned a backend with an error", value)
		}
	}
}

func TestOpenAnUnknownValue(t *testing.T) {
	isolateOpeners(t, nil)
	b, err := cluster.Open("k3d", cluster.Env{Engine: engine.Docker})
	var be *cluster.BackendError
	if !errors.Is(err, cluster.ErrUnknownBackend) || !errors.As(err, &be) || be.Value != "k3d" {
		t.Errorf("Open(k3d) error = %v, want a *BackendError for k3d", err)
	}
	if b != nil {
		t.Error("Open returned a backend with an error")
	}
}

func TestOpenHandsTheEngineToTheOpener(t *testing.T) {
	for _, eng := range []string{engine.Docker, engine.Podman} {
		for _, value := range []string{"", cluster.DefaultBackend} {
			t.Run(eng+"/"+value, func(t *testing.T) {
				fake := clustertest.New()
				var seen cluster.Env
				isolateOpeners(t, map[string]cluster.Opener{cluster.DefaultBackend: openerOf(fake, &seen)})
				b, err := cluster.Open(value, cluster.Env{Engine: eng})
				if err != nil {
					t.Fatal(err)
				}
				if b != cluster.Backend(fake) {
					t.Errorf("Open returned %v, want the backend of the opener", b)
				}
				if seen.Engine != eng {
					t.Errorf("the opener received Engine %q, want %q", seen.Engine, eng)
				}
			})
		}
	}
}

func TestOpenRefusesAnEngineThatIsNotConfigured(t *testing.T) {
	for _, eng := range []string{"", "lxc", "Docker", "docker "} {
		t.Run(fmt.Sprintf("%q", eng), func(t *testing.T) {
			called := false
			isolateOpeners(t, map[string]cluster.Opener{cluster.DefaultBackend: func(cluster.Env) (cluster.Backend, error) {
				called = true
				return clustertest.New(), nil
			}})
			b, err := cluster.Open("", cluster.Env{Engine: eng})
			if err == nil {
				t.Fatalf("Open with the engine %q succeeded", eng)
			}
			if errors.Is(err, cluster.ErrBackendNotLinked) || errors.Is(err, cluster.ErrUnknownBackend) {
				t.Errorf("error %v is about the backend, want a reason about the engine", err)
			}
			if b != nil || called {
				t.Errorf("a backend was opened (called %v, backend %v) for the engine %q", called, b, eng)
			}
		})
	}
}

func TestOpenReturnsTheErrorOfTheOpener(t *testing.T) {
	boom := errors.New("boom")
	isolateOpeners(t, map[string]cluster.Opener{cluster.DefaultBackend: func(cluster.Env) (cluster.Backend, error) { return nil, boom }})
	if _, err := cluster.Open("", cluster.Env{Engine: engine.Docker}); !errors.Is(err, boom) {
		t.Errorf("Open error = %v, want the error of the opener", err)
	}
}

func TestProvide(t *testing.T) {
	opener := openerOf(clustertest.New(), nil)

	t.Run("a known name is registered and Open finds it", func(t *testing.T) {
		isolateOpeners(t, nil)
		cluster.Provide(cluster.DefaultBackend, opener)
		if _, err := cluster.Open("", cluster.Env{Engine: engine.Docker}); err != nil {
			t.Errorf("Open after Provide = %v", err)
		}
	})
	t.Run("an unknown name panics", func(t *testing.T) {
		isolateOpeners(t, nil)
		mustPanic(t, func() { cluster.Provide("k3d", opener) })
	})
	t.Run("a second registration panics", func(t *testing.T) {
		isolateOpeners(t, nil)
		cluster.Provide(cluster.DefaultBackend, opener)
		mustPanic(t, func() { cluster.Provide(cluster.DefaultBackend, opener) })
	})
}

func mustPanic(t *testing.T, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Error("no panic")
		}
	}()
	f()
}

func TestSwapOpenersForTestReturnsAndRestoresThePrevious(t *testing.T) {
	first := map[string]cluster.Opener{cluster.DefaultBackend: openerOf(clustertest.New(), nil)}
	isolateOpeners(t, first)

	prev := cluster.SwapOpenersForTest(map[string]cluster.Opener{})
	if _, err := cluster.Open("", cluster.Env{Engine: engine.Docker}); !errors.Is(err, cluster.ErrBackendNotLinked) {
		t.Errorf("after swapping in an empty registry, Open = %v, want ErrBackendNotLinked", err)
	}
	if len(prev) != 1 || prev[cluster.DefaultBackend] == nil {
		t.Fatalf("SwapOpenersForTest returned %v, want the previous openers", prev)
	}
	cluster.SwapOpenersForTest(prev)
	if _, err := cluster.Open("", cluster.Env{Engine: engine.Docker}); err != nil {
		t.Errorf("after restoring, Open = %v", err)
	}
}

func TestAnErrorOfTheBackendFieldIsNotAClassifiedFailure(t *testing.T) {
	// A bad configuration value is not a failure of the tool: it never becomes a *cluster.Error.
	var ce *cluster.Error
	if err := cluster.ValidateBackend("k3d"); errors.As(err, &ce) {
		t.Error("a *BackendError must not be a *cluster.Error")
	}
}
