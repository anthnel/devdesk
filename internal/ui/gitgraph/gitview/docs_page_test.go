package gitview

import (
	"os"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitnet"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/gitversion"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// The user page of the view says what is checked and what has never run, and the navigation lists
// it. A sentence of the footer that the page quotes must be the one the view says.

const (
	docsPage   = "../../../../docs-site/docs/reference/git-graph.md"
	docsMkdocs = "../../../../docs-site/mkdocs.yml"
)

func readDoc(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the Git view page of the documentation is missing or unreadable: %v", err)
	}
	return string(b)
}

func TestTheGitViewPageIsInTheNavigationAndTitled(t *testing.T) {
	page := readDoc(t, docsPage)
	if !strings.HasPrefix(page, "# Git view\n") {
		t.Error("the page is not titled `Git view`")
	}
	if !strings.Contains(readDoc(t, docsMkdocs), "reference/git-graph.md") {
		t.Error("mkdocs.yml does not list the page under Reference")
	}
}

func TestTheGitViewPageQuotesTheSentencesTheViewSays(t *testing.T) {
	page := readDoc(t, docsPage)
	for _, sentence := range []string{
		gitgraph.ReasonNotARepository.Text,
		gitgraph.ReasonGitAbsent.Text,
		gitgraph.ReasonFolderGone.Text,
		"Git 2.30.2 is too old: DevDesk needs " + gitversion.Minimum.MajorMinor() + " or later",
		noteBare, noteNoCommits, noteBranchNone, noteShallow, notePartial,
		reasonRefused.Text,
		noteStatusSlow, noteHistoryEnd, noteHistoryCapped, noteFilterLoaded, noteHistoryChanged, noteReadingMore, "Cannot read more commits",
		"Reading the repository...",
		"Cannot read this repository",
		noteStale,
		gitgraph.ReasonRepositoryChanged.Text,
		gitgraph.LockHeld("index.lock").Text,
		gitgraph.ReasonOperationRunning.Text,
		gitgraph.ReasonLFSMayDownload.Text,
		gitgraph.ReasonSubmodulesNotUpdated.Text,
		gitgraph.LFSNotInstalled(gitread.LFSUse{Files: 3, Complete: true}).Text,
		"restart DevDesk after installing Git LFS",
		"switch to a branch that **adds** LFS paths",
	} {
		if !strings.Contains(page, sentence) {
			t.Errorf("the page does not quote %q", sentence)
		}
	}
}

func TestTheGitViewPageQuotesTheSentencesOfADiff(t *testing.T) {
	page := readDoc(t, docsPage)
	for _, sentence := range []string{
		noteDiffRaw, noteDiffEmpty, diffCutNote(20000), noteDiffWholeCut, reasonUntrackedNoDiff.Text,
		"Binary files a/x and b/x differ", "Subproject commit", "Cannot read this diff", "␍",
	} {
		if !strings.Contains(page, sentence) {
			t.Errorf("the page does not quote %q", sentence)
		}
	}
}

func TestTheGitViewPageQuotesTheSentencesOfTheFilesOfACommit(t *testing.T) {
	page := readDoc(t, docsPage)
	note := func(total, hidden int) string {
		return (&commitFiles{short: "1a2b3c4d", total: total, hidden: hidden}).note()
	}
	for _, sentence := range []string{note(12, 0), note(0, 0), note(7312, 2312), "changed more than", "All files"} {
		if !strings.Contains(page, sentence) {
			t.Errorf("the page does not quote %q", sentence)
		}
	}
}

func TestTheGitViewPageSaysWhatNeverRan(t *testing.T) {
	page := strings.ToLower(readDoc(t, docsPage))
	for _, word := range []string{"windows", "macos", "wsl", "git 2.32", "only reads", "greyed"} {
		if !strings.Contains(page, word) {
			t.Errorf("the page does not mention %q", word)
		}
	}
	for _, l := range keymap.GitLevels() {
		if !strings.Contains(page, strings.ToLower(string(l))) {
			t.Errorf("the page does not name the level %s", l)
		}
	}
}

func TestTheGitViewPageQuotesTheSentencesOfF(t *testing.T) {
	page := readDoc(t, docsPage)
	for _, sentence := range []string{
		sentenceDiverged,
		sentenceDivergedFetched,
		gitgraph.RemoteNotFetchable(gitgraph.WhyUpstreamElsewhere).Text,
		gitgraph.RemoteNotFetchable(gitgraph.WhyRemoteUnknown).Text,
		DetailDoneBeforeCancel,
		"Working tree has local changes: ",
		"Fetching origin...",
		"Fast-forwarded main: 3 commits",
		"Fetched origin: already up to date",
		gitgraph.RemoteNotFetchable(gitgraph.WhyUpstreamLocal).Text,
		gitgraph.RemoteNotFetchable(gitgraph.WhyRemoteNameNotValid).Text,
		"Cannot reach origin: could not connect",
		"git pull",
	} {
		if !strings.Contains(page, sentence) {
			t.Errorf("the page does not quote %q", sentence)
		}
	}
}

func TestTheGitViewPageQuotesTheSentencesOfAPush(t *testing.T) {
	page := readDoc(t, docsPage)
	for _, sentence := range []string{
		gitgraph.PushNoUpstream("main").Text,
		gitgraph.PushUpstreamGone("origin/main").Text,
		gitgraph.PushDiverged("main", "origin/main").Text,
		gitgraph.NothingToPush("main", "origin/main").Text,
		gitgraph.PushRemoteDiffers("main", "fork", "origin").Text,
		gitgraph.RemoteNotPushable(gitgraph.WhyRemoteIsFolder).Text,
		gitgraph.ReasonPushLFS.Text,
		gitgraph.ReasonPushLFSUnchecked.Text,
		gitgraph.RemoteNotPushable(gitgraph.WhyRemoteSeveralAddresses).Text,
		gitgraph.PushRejectedBehind("origin/main", "main").Text,
		"Push 3 commits to origin/main?",
		"Only main is sent: never forced, no tag.",
		"Pushing to origin...",
		"Pushed 3 commits to origin/main",
		DetailCancelledPush,
		gitgraph.WithPushTail(gitgraph.CannotReach("origin", gitnet.ReasonConnect), gitgraph.TailNothingPushed).Text,
		"The remote refused the push, nothing was pushed: the server said: ",
	} {
		if !strings.Contains(page, sentence) {
			t.Errorf("the page does not quote %q", sentence)
		}
	}
}
