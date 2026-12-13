package gitgraph

import "strings"

// HookOutputTitle is the name of the document the output of the hooks of a commit is shown as in the viewer (GG-33a): what
// happened to the commit, in the words of the sentence the footer said, and nothing a hook printed. opens says the output
// is to be shown by itself: a hook failed, either so that the commit was not made or after it was (a post-commit that
// failed), which is the case where the output explains what the footer says (Q4 a).
func HookOutputTitle(v CommitVerdict, f CommitRunFacts) (title string, opens bool) {
	switch v.Refusal.Code {
	case CodeCommitHookFailed, CodeCommitHookSignal, CodeCommitHookNotStarted:
		// `pre-commit hook failed (exit 3) — nothing was committed` is `pre-commit failed (exit 3)`
		lead, _, _ := strings.Cut(v.Refusal.Text, " — ")
		return "Hook output — " + strings.Replace(lead, " hook", "", 1), true
	case CodeCommitHookFailedUnnamed:
		return "Hook output — a hook failed", true
	case CodeCommitHooksTimeout:
		return "Hook output — hooks stopped after 1 minute", true
	case CodeCommittedHookFailed, CodeCommittedHookTimeout:
		return "Hook output — commit " + shortHash(f.HeadAfter), true
	}
	if v.Made {
		return "Hook output — commit " + shortHash(f.HeadAfter), false
	}
	return "Hook output — commit not made", false
}
