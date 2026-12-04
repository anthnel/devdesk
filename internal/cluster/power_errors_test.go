package cluster_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-70 (DEVDESK-888): the neutral types and sentences of the stop and the start of a cluster.
//
// Needs, in internal/cluster/errors.go: (*Error).UserMessage reads Op for a ClassTimeout (OpStop says
// MsgStopTimeout, OpStart says MsgStartTimeout, the others keep theirs), and ClassUnsupportedCluster has
// its words ("cluster not supported"), its sentinel (ErrClusterNotSupported) and its sentence
// (MsgPowerSeveralNodes). The constants are declared; their behaviour is not wired yet.

// A stop that ran out of time may have left nodes running; stopping again finishes it.
func TestATimeoutOfAStopSaysStopItAgain(t *testing.T) {
	err := cluster.NewError(cluster.ClassTimeout, cluster.OpStop, mustName(t, "dev"), "", context.DeadlineExceeded)

	if got := err.UserMessage(); got != cluster.MsgStopTimeout {
		t.Errorf("UserMessage() = %q, want %q", got, cluster.MsgStopTimeout)
	}
	if got := cluster.UserMessage(fmt.Errorf("stopping: %w", err)); got != cluster.MsgStopTimeout {
		t.Errorf("cluster.UserMessage(wrapped) = %q, want %q", got, cluster.MsgStopTimeout)
	}
}

// A start whose wait for the API server expired left its nodes running: the sentence says what is missing.
// The backend says so with WaitingForAPI; a deadline that fell anywhere else says the generic sentence, which
// is true of every start (the API server may not even have been asked).
func TestATimeoutOfAStartSaysTheAPIDidNotAnswer(t *testing.T) {
	err := cluster.NewError(cluster.ClassTimeout, cluster.OpStart, mustName(t, "dev"), "", context.DeadlineExceeded)
	err.WaitingForAPI = true

	if got := err.UserMessage(); got != cluster.MsgStartTimeout {
		t.Errorf("UserMessage() = %q, want %q", got, cluster.MsgStartTimeout)
	}
	if got := cluster.UserMessage(fmt.Errorf("starting: %w", err)); got != cluster.MsgStartTimeout {
		t.Errorf("cluster.UserMessage(wrapped) = %q, want %q", got, cluster.MsgStartTimeout)
	}
}

// MsgStartTimeout says the nodes run. A deadline during the read of the nodes or the start of a container does
// not know that: it says the generic sentence.
func TestAStartTimeoutOutsideTheWaitForTheAPIKeepsTheGenericSentence(t *testing.T) {
	err := cluster.NewError(cluster.ClassTimeout, cluster.OpStart, mustName(t, "dev"), "", context.DeadlineExceeded)

	if got := err.UserMessage(); got != cluster.MsgTimeout {
		t.Errorf("UserMessage() = %q, want %q", got, cluster.MsgTimeout)
	}
	// The flag changes nothing for another operation or another class.
	for _, op := range []cluster.Operation{cluster.OpStop, cluster.OpDelete, cluster.OpCreate} {
		flagged := cluster.NewError(cluster.ClassTimeout, op, mustName(t, "dev"), "", nil)
		plain := cluster.NewError(cluster.ClassTimeout, op, mustName(t, "dev"), "", nil)
		flagged.WaitingForAPI = true
		if flagged.UserMessage() != plain.UserMessage() {
			t.Errorf("%s: the flag changed %q into %q", op, plain.UserMessage(), flagged.UserMessage())
		}
	}
	other := cluster.NewError(cluster.ClassUnknown, cluster.OpStart, mustName(t, "dev"), "", nil)
	other.WaitingForAPI = true
	if got := other.UserMessage(); got != cluster.MsgFailed {
		t.Errorf("an unknown failure flagged WaitingForAPI says %q, want %q", got, cluster.MsgFailed)
	}
}

// The other operations keep the sentence they had, ClusterLeft included, and a class other than the timeout
// keeps its own whatever the operation.
func TestOtherTimeoutsKeepTheirSentence(t *testing.T) {
	dev := mustName(t, "dev")
	for _, tc := range []struct {
		op   cluster.Operation
		want string
	}{
		{cluster.OpCreate, cluster.MsgTimeout},
		{cluster.OpDelete, cluster.MsgDeleteTimeout},
		{cluster.OpList, cluster.MsgTimeout},
		{cluster.OpDetect, cluster.MsgTimeout},
		{cluster.OpStart, cluster.MsgTimeout}, // a deadline that did not fall while waiting for the API
	} {
		if got := cluster.NewError(cluster.ClassTimeout, tc.op, dev, "", nil).UserMessage(); got != tc.want {
			t.Errorf("a timeout of %s says %q, want %q", tc.op, got, tc.want)
		}
	}
	left := cluster.NewError(cluster.ClassTimeout, cluster.OpCreate, dev, "", nil)
	left.ClusterLeft = true
	if got := left.UserMessage(); got != cluster.MsgTimeoutLeft {
		t.Errorf("a creation that left its cluster says %q, want %q", got, cluster.MsgTimeoutLeft)
	}
	for _, op := range []cluster.Operation{cluster.OpStop, cluster.OpStart} {
		if got := cluster.NewError(cluster.ClassUnknown, op, dev, "", nil).UserMessage(); got != cluster.MsgFailed {
			t.Errorf("an unknown failure of %s says %q, want %q", op, got, cluster.MsgFailed)
		}
		if got := cluster.NewError(cluster.ClassEngineUnavailable, op, dev, "", nil).UserMessage(); got != cluster.MsgEngineUnavailable {
			t.Errorf("an unreachable engine on %s says %q, want %q", op, got, cluster.MsgEngineUnavailable)
		}
	}
	// A bare deadline carries no operation and keeps the generic sentence (the written limit of OC-65a).
	if got := cluster.UserMessage(context.DeadlineExceeded); got != cluster.MsgTimeout {
		t.Errorf("a bare deadline says %q, want %q", got, cluster.MsgTimeout)
	}
}

// The words are fixed: they are the ones the user reads in :jobs and the documentation quotes.
func TestThePowerSentencesAreTheDocumentedOnes(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{cluster.MsgStopTimeout, "Not fully stopped in time; stop it again"},
		{cluster.MsgStartTimeout, "The API server did not answer in time"},
		{cluster.MsgPowerSeveralNodes, "Stopping and starting a cluster of several nodes is not supported yet"},
	} {
		if c.got != c.want {
			t.Errorf("sentence %q, want %q", c.got, c.want)
		}
	}
}

// A cluster the backend does not stop or start is a class of its own: words, sentinel and sentence.
func TestTheUnsupportedClusterClassIsComplete(t *testing.T) {
	dev := mustName(t, "dev")
	for _, op := range []cluster.Operation{cluster.OpStop, cluster.OpStart} {
		err := cluster.NewError(cluster.ClassUnsupportedCluster, op, dev, "2 nodes", nil)

		if got, want := err.Error(), "cluster "+string(op)+" failed: cluster not supported"; got != want {
			t.Errorf("%s: Error() = %q, want %q", op, got, want)
		}
		if !errors.Is(fmt.Errorf("x: %w", err), cluster.ErrClusterNotSupported) {
			t.Errorf("%s: errors.Is(ErrClusterNotSupported) = false", op)
		}
		if got := err.UserMessage(); got != cluster.MsgPowerSeveralNodes {
			t.Errorf("%s: UserMessage() = %q, want %q", op, got, cluster.MsgPowerSeveralNodes)
		}
		if got := cluster.UserMessage(err); got != cluster.MsgPowerSeveralNodes {
			t.Errorf("%s: cluster.UserMessage() = %q, want %q", op, got, cluster.MsgPowerSeveralNodes)
		}
		if got := cluster.ClassOf(err); got != cluster.ClassUnsupportedCluster {
			t.Errorf("%s: ClassOf = %v, want ClassUnsupportedCluster", op, got)
		}
		if !strings.Contains(err.LogText(), "2 nodes") || strings.Contains(err.Error(), "2 nodes") {
			t.Errorf("%s: the cause belongs to LogText() only: Error() = %q, LogText() = %q", op, err.Error(), err.LogText())
		}
	}
	// And no other class matches it.
	other := cluster.NewError(cluster.ClassUnknown, cluster.OpStop, dev, "", nil)
	if errors.Is(other, cluster.ErrClusterNotSupported) {
		t.Error("an unknown failure matches ErrClusterNotSupported")
	}
	// The new class goes last: the values of the earlier ones are stable.
	if cluster.ClassUnsupportedCluster <= cluster.ClassKubeconfigLeft {
		t.Errorf("ClassUnsupportedCluster = %d, want a value after ClassKubeconfigLeft (%d): values are stable", cluster.ClassUnsupportedCluster, cluster.ClassKubeconfigLeft)
	}
}

// G10 at run time: no sentence of OC-70 names the cluster tool, in any letter case.
func TestNoPowerSentenceNamesTheTool(t *testing.T) {
	dev := mustName(t, "dev")
	texts := []string{cluster.MsgStopTimeout, cluster.MsgStartTimeout, cluster.MsgPowerSeveralNodes}
	for _, op := range []cluster.Operation{cluster.OpStop, cluster.OpStart} {
		for _, class := range allClasses {
			e := cluster.NewError(class, op, dev, "", nil)
			texts = append(texts, e.Error(), e.UserMessage(), class.String())
		}
	}
	for _, text := range texts {
		if toolWord.MatchString(text) {
			t.Errorf("%q names the tool", text)
		}
	}
}
