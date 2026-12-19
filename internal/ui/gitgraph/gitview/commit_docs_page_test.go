package gitview

import (
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// The user page quotes the sentences a commit says (GG-32): a sentence the page quotes must be the one the view says.
func TestTheGitViewPageQuotesTheSentencesOfACommit(t *testing.T) {
	page := readDoc(t, docsPage)
	note, _ := gitgraph.NotStagedNote(2, false)
	hint, _ := gitgraph.SubjectHint(strings.Repeat("x", 84))
	tooLong, _ := gitgraph.CommitMessageProblem(strings.Repeat("x", 1204))
	for _, sentence := range []string{
		gitgraph.ReasonNothingStaged.Text,
		gitgraph.ReasonCommitUnmerged.Text,
		gitgraph.ReasonBareRepository.Text,
		gitgraph.ReasonIdentityUnset.Text,
		gitgraph.ReasonCommitSigning.Text,
		gitgraph.ReasonCommitNotMade.Text,
		gitgraph.OperationInProgress(gitlock.OpMerge).Text,
		// GG-33a step 10: the page quotes the sentences of the hooks (commit-hooks is gone from the registry)
		gitgraph.CommitMessageEmpty,
		tooLong,
		hint,
		note,
		gitgraph.DetachedCommitTitle,
		gitgraph.DetachedCommitQuestion,
		gitgraph.DetachedCommitHint,
		gitgraph.Committed("1a2b3c4", gitgraph.CommitPlace{Branch: "main"}),
		gitgraph.Committed("1a2b3c4", gitgraph.CommitPlace{Detached: true}),
		gitgraph.Committed("1a2b3c4", gitgraph.CommitPlace{Branch: "main", Unborn: true}),
		gitgraph.CommitTitle(gitgraph.CommitPlace{Branch: "main", Staged: 3}),
		gitgraph.CommitTitle(gitgraph.CommitPlace{Branch: "main", Unborn: true}),
		gitgraph.CommitTitle(gitgraph.CommitPlace{Short: "1a2b3c4", Detached: true}),
	} {
		if !strings.Contains(page, sentence) {
			t.Errorf("the page does not quote %q", sentence)
		}
	}
}

// The user page quotes the sentences a commit says when its hooks run (GG-33a, D243): what the field announces, how a
// hook that failed is said, what the hooks did to the files and the key that shows what they printed. A sentence the
// page quotes must be the one the view says, so each is built by the code that says it.
func TestTheGitViewPageQuotesTheSentencesOfCommitHooks(t *testing.T) {
	page := readDoc(t, docsPage)
	var sentences []string

	// what the field announces
	h := gitread.CommitHooks{PreCommit: true, CommitMsg: true, Configured: 1, FirstConfigured: "lint"}
	h.NotExecutable[1] = true // pre-commit, in the order git starts them
	sentences = append(sentences, gitgraph.HooksLine(h)...)

	// the registry's own fixed sentences
	for _, code := range []gitgraph.Code{
		gitgraph.CodeCommitHooksUnknown, gitgraph.CodeCommitHookFailedUnnamed,
		gitgraph.CodeCommitHeadUnexpected, gitgraph.CodeCommitHookIndexChanged, gitgraph.CodeCommitHooksIncomplete, gitgraph.CodeNoHookOutput, gitgraph.CodeRepositoryChanged,
	} {
		e, ok := gitgraph.Lookup(code)
		if !ok {
			t.Fatalf("the registry has no %q", code)
		}
		sentences = append(sentences, e.Format)
	}

	// the sentences with a subject, as the verdict builds them
	const before, after = "1111111111111111111111111111111111111111", "1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b"
	notMade := func(runs ...gitexec.HookRun) gitgraph.CommitRunFacts {
		return gitgraph.CommitRunFacts{
			End: gitgraph.EndedExit, ExitCode: 1, HeadBefore: before, HeadAfter: before, HeadRead: true,
			Announced: true, HookRuns: runs,
		}
	}
	made := func(end gitgraph.CommitEnd, runs ...gitexec.HookRun) gitgraph.CommitRunFacts {
		return gitgraph.CommitRunFacts{
			End: end, HeadBefore: before, HeadAfter: after, ParentOfAfter: before, HeadRead: true, Announced: true,
			Place: gitgraph.CommitPlace{Branch: "main"}, HookRuns: runs,
		}
	}
	failed := notMade(gitexec.HookRun{Name: "pre-commit", Code: 3, Ended: true})
	failed.Touched, failed.TouchedKnown = 3, true
	failed.Skipped = []string{"pre-commit"}
	signalled := notMade(gitexec.HookRun{Name: "pre-commit", Code: 143, Ended: true})
	signalled.Stderr = "error: .git/hooks/pre-commit died of signal 15\n"
	post := made(gitgraph.EndedClean, gitexec.HookRun{Name: "post-commit", Code: 5, Ended: true})
	post.AddedToCommit, post.AddedKnown = 2, true
	for _, f := range []gitgraph.CommitRunFacts{
		failed, signalled, notMade(gitexec.HookRun{Name: "pre-commit", Code: -1, Ended: true}), post,
	} {
		v := gitgraph.JudgeCommitRun(f)
		sentences = append(sentences, v.Sentence)
		for _, r := range append(append([]gitgraph.Refusal{}, v.Notices...), v.Effects...) {
			sentences = append(sentences, r.Text)
		}
	}

	// what the key that shows the output says
	sentences = append(sentences, keyThatShowsTheOutput())

	for _, sentence := range sentences {
		if !strings.Contains(page, sentence) {
			t.Errorf("the page does not quote %q", sentence)
		}
	}
}

// The user page quotes what a commit says while it runs, when esc stops it and when a hook asks for a terminal (GG-33b,
// D244). A sentence the page quotes must be the one the view says, so each is built by the code that says it.
func TestTheGitViewPageQuotesTheSentencesOfAStoppedCommit(t *testing.T) {
	page := readDoc(t, docsPage)
	var sentences []string

	// the derived line while it runs, and after esc
	for _, f := range []gitgraph.CommitProgressFacts{
		{Elapsed: 12 * time.Second, Announced: true, WarnAfter: time.Minute},
		{Elapsed: 2 * time.Second, WarnAfter: time.Minute},
		{Elapsed: 64 * time.Second, Announced: true, WarnAfter: time.Minute},
		{Elapsed: 64 * time.Second, WarnAfter: time.Minute},
		{Elapsed: 5 * time.Second, Stopping: true, SinceStop: 2 * time.Second},
	} {
		text, _ := gitgraph.CommitProgress(f)
		sentences = append(sentences, text)
	}

	const before, after = "1111111111111111111111111111111111111111", "1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b"
	const ttyLine = ".git/hooks/prepare-commit-msg: 2: cannot open /dev/tty: No such device or address\n"
	notMade := func(end gitgraph.CommitEnd, runs ...gitexec.HookRun) gitgraph.CommitRunFacts {
		return gitgraph.CommitRunFacts{
			End: end, ExitCode: 1, HeadBefore: before, HeadAfter: before, HeadRead: true, Announced: true, HookRuns: runs,
		}
	}
	made := func(end gitgraph.CommitEnd, runs ...gitexec.HookRun) gitgraph.CommitRunFacts {
		return gitgraph.CommitRunFacts{
			End: end, HeadBefore: before, HeadAfter: after, ParentOfAfter: before, HeadRead: true, Announced: true,
			Place: gitgraph.CommitPlace{Branch: "main"}, HookRuns: runs,
		}
	}
	stoppedNotMade := notMade(gitgraph.EndedCancel, gitexec.HookRun{Name: "pre-commit"})
	stoppedNotMade.LockLeft = "index.lock"
	stoppedMade := made(gitgraph.EndedCancel, gitexec.HookRun{Name: "post-commit"})
	stoppedLate := made(gitgraph.EndedCancel)
	stoppedOther := made(gitgraph.EndedCancel, gitexec.HookRun{Name: "reference-transaction"})
	needs := notMade(gitgraph.EndedExit, gitexec.HookRun{Name: "prepare-commit-msg", Code: 2, Ended: true})
	needs.Stderr = ttyLine
	needsMade := made(gitgraph.EndedClean, gitexec.HookRun{Name: "prepare-commit-msg", Code: 0, Ended: true})
	needsMade.Stderr = ttyLine
	for _, f := range []gitgraph.CommitRunFacts{stoppedNotMade, stoppedMade, stoppedLate, stoppedOther, needs, needsMade} {
		v := gitgraph.JudgeCommitRun(f)
		sentences = append(sentences, v.Sentence)
		for _, r := range append(append([]gitgraph.Refusal{}, v.Notices...), v.Effects...) {
			sentences = append(sentences, r.Text)
		}
	}

	for _, sentence := range sentences {
		if !strings.Contains(page, sentence) {
			t.Errorf("the page does not quote %q", sentence)
		}
	}
	// the timeout sentences are gone from the page with the limit they spoke of
	for _, gone := range []string{"ran past 1 minute", "stopped after 1 minute", "ends after one minute"} {
		if strings.Contains(page, gone) {
			t.Errorf("the page still says %q", gone)
		}
	}
}
