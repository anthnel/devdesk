package cluster

import (
	"context"
	"errors"
)

// InterruptedError says a call was cancelled after its backend had begun changing the machine
// (OC-64): the cluster tool was started, so nodes or a kubeconfig may exist. It is what separates
// a cancellation that left nothing, the bare context.Canceled of a call cut before it began, from
// one a caller has to clean up after. It is a cancellation, never a failure: it has no sentence.
type InterruptedError struct {
	Op   Operation
	Name Name
}

// NewInterrupted builds one.
func NewInterrupted(op Operation, name Name) *InterruptedError {
	return &InterruptedError{Op: op, Name: name}
}

// Error is fixed. It names no tool and no cause: the context ended, and that is all there is to say.
func (e *InterruptedError) Error() string {
	return "the cluster operation was cancelled after it started"
}

// Unwrap makes it a cancellation: errors.Is(err, context.Canceled) holds.
func (e *InterruptedError) Unwrap() error { return context.Canceled }

// Interrupted reports whether err holds an *InterruptedError, that is a cancellation that came
// after the backend started to change the machine.
func Interrupted(err error) bool {
	var interrupted *InterruptedError
	return errors.As(err, &interrupted)
}
