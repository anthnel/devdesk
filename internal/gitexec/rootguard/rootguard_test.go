package rootguard

import (
	"strings"
	"testing"
)

// useTestBinary makes the package believe it runs in a test binary (it always does here, but
// the seam is also how a test pretends it does not).
func useUnderTest(t *testing.T, v bool) {
	t.Helper()
	old := underTest
	underTest = func() bool { return v }
	t.Cleanup(func() { underTest = old })
}

func panicText(t *testing.T, f func()) (text string) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			text, _ = r.(string)
			if text == "" {
				t.Errorf("the panic value %v is not a string", r)
			}
		}
	}()
	f()
	return ""
}

func TestAPathTheSourceRefusesPanicsWithTheNamedIdentifier(t *testing.T) {
	useUnderTest(t, true)
	restore := SetSource(func(p string) bool { return p == "/allowed" })
	defer restore()

	if got := panicText(t, func() { Check("/allowed") }); got != "" {
		t.Errorf("an allowed path panicked: %s", got)
	}
	got := panicText(t, func() { Check("/devdesk") })
	for _, want := range []string{"DEVDESK-GG", "/devdesk", "gitrepo", "git-graph.md"} {
		if !strings.Contains(got, want) {
			t.Errorf("the panic %q does not mention %q", got, want)
		}
	}
}

// With no source installed, a test binary that runs git has no way to say which repositories
// it made: the guard refuses, it does not let everything through.
func TestNoSourceRefusesEveryPathInATestBinary(t *testing.T) {
	useUnderTest(t, true)
	old := current.Swap(nil)
	t.Cleanup(func() { current.Store(old) })
	if got := panicText(t, func() { Check("/anything") }); !strings.Contains(got, "DEVDESK-GG") {
		t.Errorf("no source installed: the panic is %q, want the named identifier", got)
	}
}

// Outside a test binary the check does nothing, whatever was installed.
func TestOutsideATestBinaryNothingIsChecked(t *testing.T) {
	useUnderTest(t, false)
	old := current.Swap(nil)
	t.Cleanup(func() { current.Store(old) })
	if got := panicText(t, func() { Check("/anything") }); got != "" {
		t.Errorf("a production run was refused: %s", got)
	}
}

// The setter is for tests: in production binary it panics rather than let a path be allowed.
func TestTheSetterIsReservedToTests(t *testing.T) {
	useUnderTest(t, false)
	if got := panicText(t, func() { SetSource(func(string) bool { return true }) }); !strings.Contains(got, "DEVDESK-GG") {
		t.Errorf("SetSource outside a test binary: %q, want a panic that names DEVDESK-GG", got)
	}
}

func TestRestoreGivesTheFormerSourceBack(t *testing.T) {
	useUnderTest(t, true)
	outer := SetSource(func(p string) bool { return p == "/a" })
	defer outer()
	inner := SetSource(func(p string) bool { return p == "/b" })
	inner()
	if got := panicText(t, func() { Check("/a") }); got != "" {
		t.Errorf("the former source was not restored: %s", got)
	}
	if got := panicText(t, func() { Check("/b") }); got == "" {
		t.Error("the inner source is still in force")
	}
}

// A nil registry would be a way to disarm the guard: it is refused, with the named identifier, and
// whatever was installed stays.
func TestANilSourceIsRefused(t *testing.T) {
	useUnderTest(t, true)
	restore := SetSource(func(p string) bool { return p == "/a" })
	defer restore()
	if got := panicText(t, func() { SetSource(nil) }); !strings.Contains(got, "DEVDESK-GG") || !strings.Contains(got, "registry") {
		t.Errorf("SetSource(nil): %q, want a panic that names DEVDESK-GG and the registry", got)
	}
	if got := panicText(t, func() { Check("/a") }); got != "" {
		t.Errorf("the installed source was lost: %s", got)
	}
}
