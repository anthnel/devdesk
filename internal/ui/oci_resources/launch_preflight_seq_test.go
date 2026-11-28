package ociresources

import (
	"context"
	"testing"

	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-26 (DEVDESK-824), review of PR 2: the sequence number of a check belongs to the
// package, so the late answer of a form that was closed never applies to the next one.

func TestTheLateAnswerOfAClosedFormIsIgnoredByTheNextForm(t *testing.T) {
	usage := machineUsage(t, "docker")

	// Form A: a submit that checks the name "web", then esc and close.
	mA, _ := quietModel(t)
	useUsageRead(t, fixedUsage(usage))
	mA.launchForm.nameInput.SetValue("web")
	mA, checkA := pressLaunch(t, mA)
	requireCheck(t, mA, checkA)
	answersA := testutil.Msgs(checkA)
	if len(answersA) != 1 {
		t.Fatalf("setup: the check produced %d messages, want one", len(answersA))
	}
	answerA, ok := answersA[0].(LaunchPreflightMsg)
	if !ok {
		t.Fatalf("setup: the check produced a %T", answersA[0])
	}
	seqA := mA.launchForm.checkSeq
	mA, _ = step(t, mA, testutil.Key("esc")) // the check
	mA, closing := step(t, mA, testutil.Key("esc"))
	mA, _ = deliver(t, mA, closing) // the form
	if mA.launchForm != nil {
		t.Fatal("setup: the form is still open")
	}

	// Form B: a fresh form, submitted, waiting for its own answer.
	mB, _ := quietModel(t)
	useUsageRead(t, fixedUsage(usage))
	mB.launchForm.nameInput.SetValue("web")
	mB, checkB := pressLaunch(t, mB)
	requireCheck(t, mB, checkB)
	if mB.launchForm.checkSeq == seqA {
		t.Fatalf("two forms were given the same sequence number %d", seqA)
	}

	mB, cmd := step(t, mB, answerA)

	if !mB.launchForm.Checking() || mB.launchForm.validation.Invalid(nameKey) || len(testutil.Msgs(cmd)) != 0 {
		t.Error("the answer of the check of a closed form was applied to the next form")
	}
}

// The deadline and the answer can be ready together: the read that did finish is kept.
func TestAReadThatFinishedIsNotThrownAwayAtTheDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the deadline is over
	ch := make(chan int, 1)
	ch <- 7 // and the answer is there too

	for range 50 { // select picks at random between two ready cases: try it many times
		if got, ok := awaitRead(ctx, ch); !ok || got != 7 {
			t.Fatalf("awaitRead() = (%d, %v), want (7, true)", got, ok)
		}
		ch <- 7
	}
	if _, ok := awaitRead(ctx, make(chan int)); ok {
		t.Error("awaitRead() reported an answer for a read that never answered")
	}
}
