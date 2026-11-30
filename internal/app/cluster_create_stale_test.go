package app

import (
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/ui/clusters"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-63a2 (DEVDESK-880), review finding 2 (security): the checks of the creation form answer to ONE
// opening of ONE form. The router rebuilds every view at a context switch, a saved configuration or a
// theme, and the answer of the old view's checks, still on its way, reaches the new view, which has opened
// its own form with the same Seq (each model counted from 0). It must be ignored: taken for the new
// answer it would replace the warnings of the new form, a sensitive mount could pass with no Warn.

// messagesOf runs a Cmd and returns what it produced within a moment: a cursor blink or any other timer is
// not waited for. The Cmds of a batch run in parallel.
func messagesOf(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	answer := make(chan tea.Msg, 1)
	go func() { answer <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-answer:
	case <-time.After(150 * time.Millisecond):
		return nil
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		results := make([][]tea.Msg, len(batch))
		var wg sync.WaitGroup
		for i, c := range batch {
			wg.Add(1)
			go func() { defer wg.Done(); results[i] = messagesOf(c) }()
		}
		wg.Wait()
		var out []tea.Msg
		for _, r := range results {
			out = append(out, r...)
		}
		return out
	}
	if msg == nil {
		return nil
	}
	return []tea.Msg{msg}
}

func checksIn(t *testing.T, cmd tea.Cmd) clusters.ProfileChecksMsg {
	t.Helper()
	for _, msg := range messagesOf(cmd) {
		if checks, ok := msg.(clusters.ProfileChecksMsg); ok {
			return checks
		}
	}
	t.Fatal("the Cmd of N produced no ProfileChecksMsg")
	return clusters.ProfileChecksMsg{}
}

func oneProfile(name string, node config.ProfileNode, ports []config.ProfilePort, mounts []config.ProfileMount) func(*config.Config) {
	return func(cfg *config.Config) {
		cfg.Kubernetes.Profiles = []config.ClusterProfile{{Name: name, Nodes: []config.ProfileNode{node}, Ports: ports, Mounts: mounts}}
	}
}

func TestALateAnswerOfARebuiltViewIsIgnoredByTheNewForm(t *testing.T) {
	b := newCreationBench(t)
	b.let()
	oneProfile("calm", config.ProfileNode{Role: "control-plane"}, nil, nil)(b.a.config)
	b.p.command("clusters")

	// Context A: the form is open and its answer is on its way (the Cmd is not delivered).
	staleCmd := feedKey(t, b.a, testutil.Key("N"))
	if !strings.Contains(clustersFrame(b.a), "New cluster") {
		t.Fatalf("N did not open the form:\n%s", clustersFrame(b.a))
	}
	stale := checksIn(t, staleCmd)

	// The views are built again against another configuration: a profile that warns four ways.
	oneProfile("risky",
		config.ProfileNode{Role: "control-plane", Image: "ghcr.io/x/node:1"},
		[]config.ProfilePort{{HostPort: 8080, NodePort: 80, ListenAddress: "0.0.0.0"}},
		[]config.ProfileMount{{HostPath: "/etc", NodePath: "/host-etc"}})(b.a.config)
	b.p.run(b.a.reinitializeViews())
	b.p.settle()
	b.a.Update(testutil.Resize(180, 40)) // a rebuilt view learns its size from the next resize

	// Context B: its own form, its own answer, not delivered yet.
	freshCmd := feedKey(t, b.a, testutil.Key("N"))
	if !strings.Contains(clustersFrame(b.a), "New cluster") {
		t.Fatalf("N did not open the form of the rebuilt view:\n%s", clustersFrame(b.a))
	}
	fresh := checksIn(t, freshCmd)

	// The old answer arrives first.
	b.a.Update(stale)
	frame := strings.Join(formArea(t, clustersFrame(b.a)), "\n")
	if !strings.Contains(frame, "Checking the profile...") {
		t.Errorf("the form of the rebuilt view took the answer of the old one (Seq %d and %d): its button no longer says it is checking\n%s", stale.Seq, fresh.Seq, frame)
	}
	if strings.Contains(frame, "Warnings (") || strings.Contains(frame, "No warnings") {
		t.Errorf("the warnings of the old view are on the screen of the new one:\n%s", frame)
	}

	// The real answer is taken, and its warnings are the new profile's.
	b.a.Update(fresh)
	b.p.key("right") // the profile of the user
	frame = strings.Join(formArea(t, clustersFrame(b.a)), "\n")
	if strings.Contains(frame, "Checking the profile...") {
		t.Errorf("the form is still checking after its own answer:\n%s", frame)
	}
	for _, want := range []string{"published on 0.0.0.0", "/etc"} {
		if !strings.Contains(frame, want) {
			t.Errorf("the screen lacks %q of the profile that was checked:\n%s", want, frame)
		}
	}
}
