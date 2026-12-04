package kind

// OC-87f (DEVDESK-985): the rule that tells a tool the context killed from one that ended on its own, where the
// exit status cannot (Windows: Exited() is true for every ended process). Pure, so the Linux CI runs it; only
// runner_windows.go calls it in production.

// exitedOnItsOwn reports a tool that ended by itself. A tool counts as cut by the context only when DevDesk cut it:
// the job object was terminated by the cancellation (cutByContext), AND the process either ended with the code that
// termination leaves (killedExitCode), or the termination itself failed (terminateFailed), in which case it died by
// the closing of the job or by Go's own kill, with another code. Without that cut a tool that exits with the
// sentinel value by itself keeps its code, and a tool that failed by itself is never read as cancelled: the caller
// compensates a cancelled creation, so the two must never be confused (OC-64a1).
func exitedOnItsOwn(code int, cutByContext, terminateFailed bool) bool {
	return !cutByContext || (code != killedExitCode && !terminateFailed)
}
