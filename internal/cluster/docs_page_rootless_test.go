package cluster_test

import (
	"strings"
	"testing"
)

// OC-61b1 (DEVDESK-878), criterion 1: the Clusters page of the documentation says what a regular user needs on
// Podman (cgroup v2, the controllers delegated), why `N` is greyed, and the correction, in full, as text. The
// sentences the footer says point here with "see ?" (the help) and the page holds the long form.
//
// The page is the one place that spells the commands. It never offers the `systemd-run` scope: whether a scope
// under the user manager can delegate a controller the manager does not have is not proven, so the option was
// dropped until it is measured and is shipped nowhere.

const rootlessHeading = "### Podman without root"

func TestTheClustersPageExplainsPodmanWithoutRoot(t *testing.T) {
	page := readFile(t, docsPage)
	body := pageSection(t, page, rootlessHeading)
	flat := strings.Join(strings.Fields(body), " ")

	// The section is under "What the machine needs", before the table of messages.
	needs, messages := strings.Index(page, "## What the machine needs"), strings.Index(page, "## What each message means")
	at := strings.Index(page, rootlessHeading)
	if needs < 0 || at <= needs || at >= messages {
		t.Errorf("%q is at %d, want it between %q (%d) and %q (%d)", rootlessHeading, at, "What the machine needs", needs, "What each message means", messages)
	}

	for _, topic := range []struct{ why, text string }{
		{"Podman rootless", "Podman"},
		{"cgroup v2", "cgroup v2"},
		{"the controllers by their names", "cpu"},
		{"the memory controller", "memory"},
		{"the process controller", "pids"},
		{"the drop-in file", "/etc/systemd/system/user@.service.d/delegate.conf"},
		{"the section of the drop-in", "[Service]"},
		{"the line of the drop-in", "Delegate=yes"},
		{"the reload", "sudo systemctl daemon-reload"},
		{"the new login", "log out"},
		{"the refresh of the verdict", "`ctrl+r`"},
		{"the kernel parameter for cgroup v1", "systemd.unified_cgroup_hierarchy=1"},
		{"which key is affected", "`N`"},
		{"the list that keeps working", "list"},
		{"the delete key that keeps working", "`D`"},
		{"the copy key that keeps working", "`Y`"},
		{"the fact that DevDesk runs nothing", "never runs"},
		{"the read when the view opens", "opens"},
	} {
		if !strings.Contains(flat, topic.text) {
			t.Errorf("the section does not cover %s: it never says %q", topic.why, topic.text)
		}
	}
	if strings.Contains(page, "systemd-run") {
		t.Error("the page offers `systemd-run`: it was removed as unproven until the lab measurement, and the drop-in is the one correction")
	}
}

// The three sentences of the footer are in the table of messages, quoted up to their pointer, so a user who reads
// one in the footer finds what it means and what to do.
func TestTheClustersPageExplainsTheRootlessMessages(t *testing.T) {
	page := readFile(t, docsPage)
	body := pageSection(t, page, "## What each message means")

	for _, sentence := range []string{sentenceCPU, sentenceV1, sentenceLimits} {
		head, _, _ := strings.Cut(sentence, " (see ?)")
		if !strings.Contains(body, head) {
			t.Errorf("the table of messages does not explain %q", head)
		}
	}
}
