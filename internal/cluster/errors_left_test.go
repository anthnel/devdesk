package cluster_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-63a2 (DEVDESK-880), step 11 of the amended plan (.claude/plans/2026-12-01-oc-63a-create-from-the-view-plan.md,
// "PR 63a2"): the classes and sentences the creation form and its bilan need. What the production code
// must provide for this package to compile:
//
//	errors.go
//	  const ClassKubeconfigLeft Class = 10          // after ClassKubeconfigUnsafe (9); String() "kubeconfig left"
//	  var ErrKubeconfigLeft                         // errors.Is target of the class; the class also answers ErrNameTaken
//	  func KubeconfigLeftMessage(n Name) string     // named, and an anonymous variant for the zero name
//	  func NameBeingCreatedMessage(n Name) string   // "A cluster named 'dev' is already being created"
//	  const MsgTimeoutLeft                          // "The cluster did not become ready in time; it was left in place"
//	  type Error struct { ...; ClusterLeft bool }   // set by the backend only, for a wait that expired with the cluster in place
//	  func ClusterLeft(err error) bool              // a *Error in the chain with ClusterLeft set
//	  (*Error).UserMessage() says MsgTimeoutLeft for ClassTimeout with ClusterLeft, MsgTimeout otherwise

const (
	wantKubeconfigLeft  = "Cluster 'dev' is not listed, but a kubeconfig of that name is still on this machine — DevDesk left it as it was; choose another name"
	wantKubeconfigLeftA = "A kubeconfig of this cluster name is still on this machine — DevDesk left it as it was; choose another name"
	wantBeingCreated    = "A cluster named 'dev' is already being created"
	wantTimeoutLeft     = "The cluster did not become ready in time; it was left in place"
)

// The values of the classes are stable (they are read by logs and by tests of other packages): the new
// one goes last, and the ones before it do not move.
func TestKubeconfigLeftIsTheTenthClassAndTheOthersDidNotMove(t *testing.T) {
	for _, c := range []struct {
		class cluster.Class
		value int
		words string
	}{
		{cluster.ClassUnknown, 0, "unknown"},
		{cluster.ClassToolNotFound, 1, "tool not found"},
		{cluster.ClassEngineUnavailable, 2, "engine unavailable"},
		{cluster.ClassRootlessDelegation, 3, "rootless delegation"},
		{cluster.ClassNameTaken, 4, "name taken"},
		{cluster.ClassPortTaken, 5, "port taken"},
		{cluster.ClassImagePull, 6, "image pull"},
		{cluster.ClassTimeout, 7, "timeout"},
		{cluster.ClassEngineNotSupported, 8, "engine not supported"},
		{cluster.ClassKubeconfigUnsafe, 9, "kubeconfig unsafe"},
		{cluster.ClassKubeconfigLeft, 10, "kubeconfig left"},
	} {
		if int(c.class) != c.value {
			t.Errorf("class %q has the value %d, want %d: values are stable", c.words, int(c.class), c.value)
		}
		if got := c.class.String(); got != c.words {
			t.Errorf("class %d words = %q, want %q", c.value, got, c.words)
		}
	}
}

// A kubeconfig of more than ResidueMaxBytes that no listed cluster explains is not "a cluster of that
// name exists": the user would look for one that is not there. It is a name taken that says so, so a
// caller that tested errors.Is(err, ErrNameTaken) keeps working.
func TestKubeconfigLeftIsANameTakenThatSaysSo(t *testing.T) {
	dev := mustName(t, "dev")
	e := cluster.NewError(cluster.ClassKubeconfigLeft, cluster.OpCreate, dev, "a dedicated kubeconfig of more than 64 bytes exists", nil)

	if !errors.Is(e, cluster.ErrKubeconfigLeft) {
		t.Error("errors.Is(err, ErrKubeconfigLeft) = false")
	}
	if !errors.Is(e, cluster.ErrNameTaken) {
		t.Error("errors.Is(err, ErrNameTaken) = false: a caller that read the old class must still read this one as a name taken")
	}
	if errors.Is(e, cluster.ErrKubeconfigUnsafe) {
		t.Error("the class answers ErrKubeconfigUnsafe: a file that holds credentials is not an unsafe one")
	}
	if errors.Is(cluster.NewError(cluster.ClassNameTaken, cluster.OpCreate, dev, "", nil), cluster.ErrKubeconfigLeft) {
		t.Error("a plain name taken answers ErrKubeconfigLeft")
	}
	if got := e.Error(); got != "cluster create failed: kubeconfig left" {
		t.Errorf("Error() = %q, want the fixed words of the class", got)
	}
	if got := e.UserMessage(); got != wantKubeconfigLeft {
		t.Errorf("UserMessage() = %q, want %q", got, wantKubeconfigLeft)
	}
	if got := cluster.UserMessage(fmt.Errorf("creating: %w", e)); got != wantKubeconfigLeft {
		t.Errorf("UserMessage(wrapped) = %q, want %q", got, wantKubeconfigLeft)
	}
	if got := cluster.ClassOf(fmt.Errorf("x: %w", e)); got != cluster.ClassKubeconfigLeft {
		t.Errorf("ClassOf = %v, want ClassKubeconfigLeft", got)
	}
	if got := cluster.KubeconfigLeftMessage(dev); got != wantKubeconfigLeft {
		t.Errorf("KubeconfigLeftMessage(dev) = %q, want %q", got, wantKubeconfigLeft)
	}
	anonymous := cluster.NewError(cluster.ClassKubeconfigLeft, cluster.OpCreate, cluster.Name{}, "", nil)
	for _, got := range []string{cluster.KubeconfigLeftMessage(cluster.Name{}), anonymous.UserMessage()} {
		if got != wantKubeconfigLeftA {
			t.Errorf("anonymous sentence = %q, want %q", got, wantKubeconfigLeftA)
		}
	}
	// The cause stays in the log: the error never carries it.
	if got := e.LogText(); got != "cluster create failed: kubeconfig left: a dedicated kubeconfig of more than 64 bytes exists" {
		t.Errorf("LogText() = %q", got)
	}
}

func TestNameBeingCreatedMessage(t *testing.T) {
	if got := cluster.NameBeingCreatedMessage(mustName(t, "dev")); got != wantBeingCreated {
		t.Errorf("NameBeingCreatedMessage(dev) = %q, want %q", got, wantBeingCreated)
	}
	if got := cluster.NameBeingCreatedMessage(mustName(t, "dev-2")); got != "A cluster named 'dev-2' is already being created" {
		t.Errorf("NameBeingCreatedMessage(dev-2) = %q", got)
	}
}

// A wait that expired with the cluster in place says so. The other timeouts (kubeadm failed and the tool
// deleted its nodes, DevDesk's own deadline) keep the plain sentence: it would be a lie for them, and for
// the list and the deletion that share the class.
func TestATimeoutThatLeftTheClusterSaysSo(t *testing.T) {
	dev := mustName(t, "dev")
	left := cluster.NewError(cluster.ClassTimeout, cluster.OpCreate, dev, "", nil)
	left.ClusterLeft = true

	if got := left.UserMessage(); got != wantTimeoutLeft {
		t.Errorf("UserMessage() = %q, want %q", got, wantTimeoutLeft)
	}
	if cluster.MsgTimeoutLeft != wantTimeoutLeft {
		t.Errorf("MsgTimeoutLeft = %q, want %q", cluster.MsgTimeoutLeft, wantTimeoutLeft)
	}
	if got := cluster.UserMessage(fmt.Errorf("x: %w", left)); got != wantTimeoutLeft {
		t.Errorf("UserMessage(wrapped) = %q, want %q", got, wantTimeoutLeft)
	}
	if !cluster.ClusterLeft(fmt.Errorf("x: %w", left)) {
		t.Error("ClusterLeft(wrapped) = false")
	}
	if !errors.Is(left, cluster.ErrTimeout) {
		t.Error("the class no longer answers ErrTimeout")
	}
	if got := left.Error(); got != "cluster create failed: timeout" {
		t.Errorf("Error() = %q: the fixed words of the class must not change", got)
	}

	plain := cluster.NewError(cluster.ClassTimeout, cluster.OpCreate, dev, "", nil)
	if got := plain.UserMessage(); got != cluster.MsgTimeout {
		t.Errorf("a timeout that left nothing says %q, want %q", got, cluster.MsgTimeout)
	}
	if cluster.ClusterLeft(plain) || cluster.ClusterLeft(nil) || cluster.ClusterLeft(errors.New("x")) {
		t.Error("ClusterLeft is true for an error that did not set it")
	}

	// The flag belongs to the timeout: on another class the sentence of that class is unchanged.
	other := cluster.NewError(cluster.ClassPortTaken, cluster.OpCreate, dev, "", nil)
	other.ClusterLeft = true
	if got := other.UserMessage(); got != cluster.MsgPortTaken {
		t.Errorf("ClusterLeft on a port taken changed the sentence to %q", got)
	}
	if cluster.MsgTimeoutLeft == cluster.MsgTimeout {
		t.Error("MsgTimeoutLeft equals MsgTimeout: the left variant has a sentence of its own")
	}
}

// The net under guard G10, for the new sentences: none names the tool, none is empty, none is the
// generic failure.
func TestTheNewSentencesNameNoToolAndNoPath(t *testing.T) {
	dev := mustName(t, "dev")
	for name, text := range map[string]string{
		"KubeconfigLeftMessage": cluster.KubeconfigLeftMessage(dev), "KubeconfigLeftMessage(zero)": cluster.KubeconfigLeftMessage(cluster.Name{}),
		"NameBeingCreatedMessage": cluster.NameBeingCreatedMessage(dev), "MsgTimeoutLeft": cluster.MsgTimeoutLeft,
		"Class words": cluster.ClassKubeconfigLeft.String(),
		"Error()":     cluster.NewError(cluster.ClassKubeconfigLeft, cluster.OpCreate, dev, "", nil).Error(),
	} {
		if text == "" || toolWord.MatchString(text) {
			t.Errorf("%s = %q: empty or names the tool", name, text)
		}
		for _, leak := range []string{"/", ".yaml", "~"} {
			if name != "Class words" && strings.Contains(text, leak) {
				t.Errorf("%s = %q holds %q: a sentence names the cluster and never a path", name, text, leak)
			}
		}
	}
}
