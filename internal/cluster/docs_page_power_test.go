package cluster_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-70 (DEVDESK-888): the Clusters page of the documentation says how a cluster is stopped and started, what
// the choice of `K` offers by state, what stays, what is not supported and not measured, and the three things the
// confirmation of a deletion now says about stopping. The sentences a user reads in the footer are quoted word
// for word; the page may name the tool (it is the one place that does), the sentences it quotes do not.

func TestTheClustersPageDescribesStoppingAndStartingACluster(t *testing.T) {
	page := readFile(t, docsPage)
	body := pageSection(t, page, "## Stopping and starting a cluster")
	flat := strings.Join(strings.Fields(body), " ")

	for _, topic := range []struct{ why, text string }{
		{"the key", "`K`"},
		{"the button of a running cluster", "Stop cluster"},
		{"the button of a stopped cluster", "Start cluster"},
		{"the way to a deletion", "Delete cluster"},
		{"the default button", "Cancel"},
		{"the pick is the confirmation", "confirmation"},
		{"what a stop keeps", "kubeconfig"},
		{"what a stop frees", "CPU and memory"},
		{"the wait for the API server", "API server"},
		{"the row while it runs", "starting"},
		{"the row while it stops", "stopping"},
		{"the queue", "`:jobs`"},
		{"a run that cannot be stopped once started", "cannot be stopped"},
		{"a node stopped from the containers list", "`:containers`"},
		{"the partial state", "partial"},
		{"a paused node", "paused"},
		{"the reading again", "`ctrl+r`"},
		{"what was not measured", "measured"},
		{"the help that cites the key", "`?`"},
	} {
		if !strings.Contains(flat, topic.text) {
			t.Errorf("the section \"Stopping and starting a cluster\" does not cover %s: it never says %q", topic.why, topic.text)
		}
	}
	// The shape that is stopped and started, and the sentences of the refusals as the user reads them.
	if !regexp.MustCompile(`(?i)one control plane and up to 3 workers`).MatchString(flat) {
		t.Error("the section does not say that stop and start are for one control plane and up to 3 workers")
	}
	for _, sentence := range []string{
		"Stop and start do not handle a cluster of several control planes.",
		"Stop and start handle up to 4 nodes; this cluster has 5.",
		cluster.MsgStopTimeout, cluster.MsgStartTimeout,
		"Stopped cluster 'dev'", "Started cluster 'dev'",
	} {
		if !strings.Contains(flat, sentence) {
			t.Errorf("the section does not quote %q word for word", sentence)
		}
	}
	// Nothing that was not measured is promised.
	for _, forbidden := range []string{"Start its stopped nodes"} {
		if strings.Contains(page, forbidden) {
			t.Errorf("the page says %q, which was never measured", forbidden)
		}
	}
	if regexp.MustCompile(`(?i)\bmouse\b|\bclick`).MatchString(body) {
		t.Error("the section talks about the mouse: no page of the documentation does")
	}
}

func TestTheClustersPageTroubleshootsAStopAndAStart(t *testing.T) {
	body := pageSection(t, readFile(t, docsPage), "## Stopping and starting a cluster")
	if !regexp.MustCompile(`(?m)^### .*[Tt]roubleshoot`).MatchString(body) {
		t.Error("the section \"Stopping and starting a cluster\" has no troubleshooting subsection")
	}
	for _, want := range []string{
		"Failed to stop cluster 'dev' — " + cluster.MsgStopTimeout,
		"Failed to start cluster 'dev' — " + cluster.MsgStartTimeout,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the troubleshooting of a stop and a start does not hold %q", want)
		}
	}
}

// The deletion section says what the confirmation says about stopping, in its three forms, and the sentence
// "DevDesk cannot stop a cluster and keep it yet" is gone: it is false for a backend that stops.
func TestTheClustersPageSaysWhatTheDeletionSaysAboutStopping(t *testing.T) {
	page := readFile(t, docsPage)
	body := pageSection(t, page, "## Deleting a cluster")
	flat := strings.Join(strings.Fields(body), " ")
	for _, sentence := range []string{
		"To keep it and free its resources, cancel and stop it with K instead.",
		"DevDesk cannot stop it: deleting it is the only way to free its resources.",
		"Stopping a cluster is not available yet: deleting it is the only way to free its resources.",
	} {
		if !strings.Contains(flat, sentence) {
			t.Errorf("the section \"Deleting a cluster\" does not quote %q", sentence)
		}
	}
	if strings.Contains(flat, "DevDesk cannot stop a cluster and keep it yet") {
		t.Error("the page still says DevDesk cannot stop a cluster and keep it yet")
	}
	if !strings.Contains(flat, "Delete cluster") {
		t.Error("the section does not say that Delete cluster, in the choice of K, opens the same confirmation")
	}
}

func TestTheClustersPageDoesNotNameTheToolInTheStopAndStartSentences(t *testing.T) {
	for _, s := range []string{
		cluster.MsgStopTimeout, cluster.MsgStartTimeout, cluster.MsgPowerUnsupported, cluster.ReasonStopNotOffered,
		"To keep it and free its resources, cancel and stop it with K instead.",
		"DevDesk cannot stop it: deleting it is the only way to free its resources.",
	} {
		if toolWord.MatchString(s) {
			t.Errorf("the sentence %q names the tool", s)
		}
	}
}
