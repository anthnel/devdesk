package cluster_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-65b (DEVDESK-883), step B6: the Clusters page of the documentation says how a cluster is deleted, what
// the confirmation asks, what is destroyed and what stays, and what to do after a timeout. The sentence of
// the timeout is quoted word for word (the user reads it in the footer and in :jobs, and looks it up here).
// Nothing is said of the mouse: the page mentions none anywhere, and one isolated sentence would suggest
// the other pages are silent about it (D11 of the UX review, refused).

// section is the text of a heading of the page, up to the next heading of the same or a higher level.
func pageSection(t *testing.T, page, heading string) string {
	t.Helper()
	level := len(heading) - len(strings.TrimLeft(heading, "#"))
	start := -1
	var lines []string
	for line := range strings.Lines(page) {
		trimmed := strings.TrimRight(line, "\r\n")
		if start < 0 {
			if trimmed == heading {
				start = 0
			}
			continue
		}
		if m := regexp.MustCompile(`^(#+)\s`).FindStringSubmatch(trimmed); m != nil && len(m[1]) <= level {
			break
		}
		lines = append(lines, trimmed)
	}
	if start < 0 {
		t.Fatalf("the Clusters page has no heading %q", heading)
	}
	return strings.Join(lines, "\n")
}

func TestTheClustersPageDescribesDeletingACluster(t *testing.T) {
	page := readFile(t, docsPage)
	body := pageSection(t, page, "## Deleting a cluster")
	flat := strings.Join(strings.Fields(body), " ")

	for _, topic := range []struct{ why, text string }{
		{"the key", "`D`"},
		{"the name typed again", "type"},
		{"the line above the buttons", "The cluster name does not match"},
		{"a mistake of case", "check the case"},
		{"a mistake of spaces", "remove the spaces around it"},
		{"the way out", "`esc`"},
		{"the default", "Cancel"},
		{"the other clusters", "not created by DevDesk"},
		{"the kubeconfig that goes with it", "devdesk-"},
		{"the file that stays", "~/.kube/config"},
		{"the shared network that stays", "network"},
		{"the node image that stays", "image"},
		{"the queue", "`:jobs`"},
		{"a deletion that cannot be stopped once started", "cannot be stopped"},
		{"the way to finish after a timeout", "delete it again"},
	} {
		if !strings.Contains(flat, topic.text) {
			t.Errorf("the section \"Deleting a cluster\" does not cover %s: it never says %q", topic.why, topic.text)
		}
	}
	if !strings.Contains(page, cluster.MsgDeleteTimeout) {
		t.Errorf("the page does not quote the sentence of a deletion that timed out, word for word: %q", cluster.MsgDeleteTimeout)
	}
	if strings.Contains(strings.ToLower(page), "deleting a cluster is not available yet") ||
		regexp.MustCompile(`(?i)deleting[^.]*not available yet`).MatchString(page) {
		t.Error("the page still says deleting a cluster is not available yet")
	}
	if regexp.MustCompile(`(?i)\bmouse\b|\bclick`).MatchString(body) {
		t.Error("the section talks about the mouse: no page of the documentation does")
	}
}

// The troubleshooting of a deletion is under its heading (a subsection of it): the two sentences a user can
// meet there are looked up in that section.
func TestTheClustersPageTroubleshootsADeletion(t *testing.T) {
	page := readFile(t, docsPage)
	body := pageSection(t, page, "## Deleting a cluster")
	if !regexp.MustCompile(`(?m)^### .*[Tt]roubleshoot`).MatchString(body) {
		t.Error("the section \"Deleting a cluster\" has no troubleshooting subsection")
	}
	for _, want := range []string{cluster.MsgDeleteTimeout, "The kubeconfig of cluster", "is not private to you"} {
		if !strings.Contains(body, want) {
			t.Errorf("the troubleshooting of a deletion does not hold %q", want)
		}
	}
}

func TestTheClustersPageDoesNotNameTheToolInTheDeletionSentences(t *testing.T) {
	// The page may name the tool (it is the one place that does), but the sentences it quotes for a
	// deletion are the footer's: none of them holds the word.
	for _, s := range []string{cluster.MsgDeleteTimeout, cluster.KubeconfigUnsafeMessage(mustName(t, "dev"))} {
		if toolWord.MatchString(s) {
			t.Errorf("the sentence %q names the tool", s)
		}
	}
}
