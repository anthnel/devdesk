package cluster

import (
	"errors"
	"testing"
)

// The sentinel of ClassEngineNotSupported (plan 4.1: ErrEngineNotSupported) is read through the
// unexported class table, so this file compiles before the production change and fails by
// assertion. In-package on purpose: it is the only way to name the sentinel without its symbol.
func TestEngineNotSupportedIsMatchedByItsSentinelOnly(t *testing.T) {
	class := ClassTimeout + 1
	sentinel := sentinels[class]
	if sentinel == nil {
		t.Fatal("ClassEngineNotSupported (the class after ClassTimeout) has no sentinel: ErrEngineNotSupported is missing")
	}
	e := NewError(class, OpList, Name{}, "", nil)
	if !errors.Is(e, sentinel) {
		t.Errorf("errors.Is(error of the class, its sentinel) is false")
	}
	for c, other := range sentinels {
		if c == class {
			continue
		}
		if other == sentinel {
			t.Errorf("the sentinel of the new class is also the sentinel of class %d", int(c))
		}
		if errors.Is(e, other) {
			t.Errorf("an error of the new class matches the sentinel of class %d", int(c))
		}
		if errors.Is(NewError(c, OpList, Name{}, "", nil), sentinel) {
			t.Errorf("an error of class %d matches the sentinel of the new class", int(c))
		}
	}
	if sentinel.Error() == "" || toolWordInternal(sentinel.Error()) {
		t.Errorf("the sentinel text %q is empty or names the tool", sentinel.Error())
	}
}

// toolWordInternal reports the word "kind" standing alone, the same net as toolWord of the
// external tests (guard G10 is the static half).
func toolWordInternal(s string) bool {
	for i := 0; i+4 <= len(s); i++ {
		if s[i:i+4] != "kind" {
			continue
		}
		before := i == 0 || !isWordByte(s[i-1])
		after := i+4 == len(s) || !isWordByte(s[i+4])
		if before && after {
			return true
		}
	}
	return false
}

func isWordByte(c byte) bool {
	return c == '_' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}
