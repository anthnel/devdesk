package gitview

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitlock"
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
		noteCommitUninterruptible,
	} {
		if !strings.Contains(page, sentence) {
			t.Errorf("the page does not quote %q", sentence)
		}
	}
}
