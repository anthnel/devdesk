package cluster_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-59b2, step 2.1 (DEVDESK-970, plan decision D28): ClassKubeconfigUnsafe, the class of "the
// dedicated kubeconfig file is not a private regular file of the user" (a link, a directory, a
// file of another mode or another owner). It goes after ClassEngineNotSupported, so the values of
// the existing classes do not move.

// msgKubeconfigUnsafeDev is the sentence of plan section 4.1 for cluster dev, written out so a
// change of the wording is a visible change of this test (Q4: the techwriter validates it).
const msgKubeconfigUnsafeDev = "The kubeconfig of cluster 'dev' is not private to you — DevDesk left it as it was"

func TestTheClassesBeforeKubeconfigUnsafeKeepTheirValues(t *testing.T) {
	for want, c := range []cluster.Class{
		cluster.ClassUnknown, cluster.ClassToolNotFound, cluster.ClassEngineUnavailable, cluster.ClassRootlessDelegation,
		cluster.ClassNameTaken, cluster.ClassPortTaken, cluster.ClassImagePull, cluster.ClassTimeout, cluster.ClassEngineNotSupported,
	} {
		if int(c) != want {
			t.Errorf("class %q has the value %d, want %d: values are stable, new classes go at the end", c, int(c), want)
		}
	}
	if int(cluster.ClassKubeconfigUnsafe) != 9 {
		t.Errorf("the class after ClassEngineNotSupported has the value %d, want 9", int(cluster.ClassKubeconfigUnsafe))
	}
}

func TestKubeconfigUnsafeHasItsLogWords(t *testing.T) {
	if got := cluster.ClassKubeconfigUnsafe.String(); got != "kubeconfig unsafe" {
		t.Errorf("String() = %q, want %q", got, "kubeconfig unsafe")
	}
	e := cluster.NewError(cluster.ClassKubeconfigUnsafe, cluster.OpDelete, mustName(t, "dev"), "", nil)
	if got, want := e.Error(), "cluster delete failed: kubeconfig unsafe"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	// Distinct from the words of every other class (a view tells them apart in a log).
	for _, c := range append(append([]cluster.Class{}, allClasses...), cluster.ClassEngineNotSupported) {
		if c.String() == cluster.ClassKubeconfigUnsafe.String() {
			t.Errorf("class %d shares the log words %q", int(c), c.String())
		}
	}
}

func TestKubeconfigUnsafeHasItsSentence(t *testing.T) {
	dev := mustName(t, "dev")
	e := cluster.NewError(cluster.ClassKubeconfigUnsafe, cluster.OpDelete, dev, "the file is a symbolic link", nil)
	if got := e.UserMessage(); got != msgKubeconfigUnsafeDev {
		t.Errorf("UserMessage() = %q, want %q", got, msgKubeconfigUnsafeDev)
	}
	if got := cluster.UserMessage(fmt.Errorf("deleting: %w", e)); got != msgKubeconfigUnsafeDev {
		t.Errorf("UserMessage(wrapped) = %q, want %q", got, msgKubeconfigUnsafeDev)
	}
	if got := cluster.ClassOf(e); got != cluster.ClassKubeconfigUnsafe {
		t.Errorf("ClassOf = %d, want %d", int(got), int(cluster.ClassKubeconfigUnsafe))
	}
	// The sentence carries the name of the cluster and nothing of the cause or the path.
	other := cluster.NewError(cluster.ClassKubeconfigUnsafe, cluster.OpCreate, mustName(t, "staging"), "x", nil)
	if got, want := other.UserMessage(), strings.Replace(msgKubeconfigUnsafeDev, "'dev'", "'staging'", 1); got != want {
		t.Errorf("UserMessage() for staging = %q, want %q", got, want)
	}
	for _, leak := range []string{"symbolic", "/"} {
		if strings.Contains(e.UserMessage(), leak) {
			t.Errorf("UserMessage() = %q holds %q of the cause or of a path", e.UserMessage(), leak)
		}
	}
}

// A failure that names no cluster (the zero name) still has a sentence: no empty quotes.
func TestKubeconfigUnsafeWithNoNameHasASentence(t *testing.T) {
	e := cluster.NewError(cluster.ClassKubeconfigUnsafe, cluster.OpDelete, cluster.Name{}, "", nil)
	got := e.UserMessage()
	if got == "" || strings.Contains(got, "''") {
		t.Errorf("UserMessage() with no name = %q, want a sentence without empty quotes", got)
	}
	if got == cluster.MsgFailed {
		t.Errorf("UserMessage() with no name is the generic failure sentence: the class has its own")
	}
}

// OC-59b3a (lot 5, point 4): the class covers the directory and its ancestors too, so the sentence
// no longer says "file", and the variant with no name is the same sentence without it.
func TestKubeconfigUnsafeWithNoNameHasTheFinalAnonymousSentence(t *testing.T) {
	const want = "The kubeconfig of the cluster is not private to you — DevDesk left it as it was"
	e := cluster.NewError(cluster.ClassKubeconfigUnsafe, cluster.OpCreate, cluster.Name{}, "a parent is shared", nil)
	if got := e.UserMessage(); got != want {
		t.Errorf("UserMessage() with no name = %q, want %q", got, want)
	}
	if got := cluster.KubeconfigUnsafeMessage(cluster.Name{}); got != want {
		t.Errorf("KubeconfigUnsafeMessage(zero) = %q, want %q", got, want)
	}
	if got := cluster.UserMessage(fmt.Errorf("creating: %w", e)); got != want {
		t.Errorf("UserMessage(wrapped) = %q, want %q", got, want)
	}
	// No name, no empty quotes, no word of the old wording.
	for _, old := range []string{"file", "untouched", "yours"} {
		if strings.Contains(want, old) || strings.Contains(msgKubeconfigUnsafeDev, old) {
			t.Errorf("a sentence still holds %q: the class covers directories too, and the wording is final", old)
		}
	}
}

// The sentence is a fixed one of the package guarded by G10: it names DevDesk, never the tool,
// and the cause (a path, a mode, an owner) stays in the log.
func TestKubeconfigUnsafeNamesNoToolAndTheCauseStaysInTheLog(t *testing.T) {
	dev := mustName(t, "dev")
	e := cluster.NewError(cluster.ClassKubeconfigUnsafe, cluster.OpDelete, dev, "/home/u/.kube/devdesk-dev.yaml is a symbolic link", nil)
	for name, text := range map[string]string{"Error()": e.Error(), "UserMessage()": e.UserMessage(), "String()": cluster.ClassKubeconfigUnsafe.String()} {
		if text == "" || toolWord.MatchString(text) {
			t.Errorf("%s = %q is empty or names the tool", name, text)
		}
	}
	if strings.Contains(e.Error(), "/home/u") {
		t.Errorf("Error() = %q holds the path of the file", e.Error())
	}
	if got, want := e.LogText(), e.Error()+": /home/u/.kube/devdesk-dev.yaml is a symbolic link"; got != want {
		t.Errorf("LogText() = %q, want %q", got, want)
	}
}

// ErrKubeconfigPath (the wrong path) and the new class (the wrong file) are two different
// things: the first is a sentinel of CheckKubeconfig, not a class, and does not match the second.
func TestKubeconfigUnsafeIsNotKubeconfigPath(t *testing.T) {
	e := cluster.NewError(cluster.ClassKubeconfigUnsafe, cluster.OpDelete, mustName(t, "dev"), "", nil)
	if errors.Is(e, cluster.ErrKubeconfigPath) {
		t.Error("an error of the unsafe-file class matches ErrKubeconfigPath: the path was right, the file was not")
	}
}
