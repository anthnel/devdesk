package gitview

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// The user page quotes the sentences staging says (GG-31): a sentence the page quotes must be the one the view says.
func TestTheGitViewPageQuotesTheSentencesOfStaging(t *testing.T) {
	page := readDoc(t, docsPage)
	for _, sentence := range []string{
		gitgraph.ReasonStageConflict.Text,
		gitgraph.ReasonStageSubmoduleMissing.Text,
		gitgraph.ReasonUnstageUnbornChanged.Text,
		gitgraph.ReasonNothingToStage.Text,
		gitgraph.ReasonStageStatusIncomplete.Text,
		gitgraph.ReasonStageFailed.Text,
		gitgraph.StageCleanFilter([]string{"a"}).Text,
		gitgraph.StageIgnored("a.log").Text,
		gitgraph.StageLineEndings("f").Text,
		gitgraph.StagePathTooLong("<file>").Text,
		gitgraph.StagedLineEndingsSentence("f", true),
		gitgraph.StagedEmbeddedSentence("inner/"),
		gitgraph.StagedSentence(gitgraph.StageRow{File: file("f", '.', 'D'), Area: gitgraph.AreaUnstaged}),
	} {
		if !strings.Contains(page, sentence) {
			t.Errorf("the page does not quote %q", sentence)
		}
	}
}
