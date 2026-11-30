package cluster

import (
	"errors"
	"testing"
)

// OC-59b2, step 2.1 (plan decision D28): the sentinel of ClassKubeconfigUnsafe.

func TestKubeconfigUnsafeIsMatchedByItsSentinelOnly(t *testing.T) {
	class := ClassKubeconfigUnsafe
	sentinel := sentinels[class]
	if sentinel == nil || sentinel != ErrKubeconfigUnsafe {
		t.Fatal("ClassKubeconfigUnsafe has no sentinel, or not ErrKubeconfigUnsafe")
	}
	e := NewError(class, OpDelete, Name{}, "", nil)
	if !errors.Is(e, ErrKubeconfigUnsafe) {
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
		if errors.Is(NewError(c, OpDelete, Name{}, "", nil), sentinel) {
			t.Errorf("an error of class %d matches the sentinel of the new class", int(c))
		}
	}
	if sentinel.Error() == "" || toolWordInternal(sentinel.Error()) {
		t.Errorf("the sentinel text %q is empty or names the tool", sentinel.Error())
	}
}

func TestKubeconfigUnsafeMessageNamesTheCluster(t *testing.T) {
	dev, err := ParseNewName("dev")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := KubeconfigUnsafeMessage(dev), "The kubeconfig file of cluster 'dev' is not a private file of yours — DevDesk left it untouched"; got != want {
		t.Errorf("KubeconfigUnsafeMessage = %q, want %q", got, want)
	}
}
