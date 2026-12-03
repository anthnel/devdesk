// Package cluster describes a local Kubernetes cluster and the tool that runs it,
// without naming the tool. A backend (internal/kind today) implements Backend;
// views and configuration only see this package. Guard G10 keeps every text
// written here free of the tool's name; see docs/architecture/clusters.md.
//
// Cancellation and deadlines: every method of a Backend honors its context. A
// cancelled call returns an error that satisfies errors.Is(err, context.Canceled)
// and is not a *Error (a cancellation is not a failure). A deadline set by the
// caller becomes a *Error of ClassTimeout wrapping context.DeadlineExceeded. A
// creation cancelled after the backend began changing the machine is an
// *InterruptedError (also context.Canceled); cancelled before, it is the bare
// context.Canceled. A backend never compensates a cancelled creation: the caller
// runs a Delete with a fresh context, and only for an *InterruptedError.
//
// Progress: the callback of Create may be nil; it is called in order, never
// concurrently, never after Create returned, from the goroutine that runs Create.
//
// Concurrency: the methods are safe to call from several commands at once (List
// may run during a creation); serializing the mutations is the caller's job.
package cluster
