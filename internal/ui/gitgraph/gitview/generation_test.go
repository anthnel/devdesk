package gitview

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// A failure of the state or of HEAD says the repository cannot be read, so the reads of the
// generation that are still queued or running are ended at once and give their slots back. A
// failure of any other read fails its level and nothing else.

// underway is a view whose first answer was delivered: the opening reads are started and none has
// answered. The reads are given the context of the generation (m.ctx), which is what ends them.
func underway(t *testing.T) Model {
	t.Helper()
	isolate(t)
	s := scriptedReads(gitread.RepoState{})
	m := sized(withReader(New("/repo"), s.reader))
	m, _ = feed(t, m, enteredMsg{})
	m, _ = feed(t, m, FactsReadMsg{gen: m.gen, Facts: repoFacts{GOOS: "linux"}})
	if m.Cancelled() || !m.reading() {
		t.Fatalf("cancelled %v, reading %v: the opening is not under way", m.Cancelled(), m.reading())
	}
	return m
}

func TestAFailureOfTheStateOrOfHeadEndsTheReadsOfTheGeneration(t *testing.T) {
	failures := map[string]func(gen int) tea.Msg{
		"state": func(gen int) tea.Msg { return StateReadMsg{gen: gen, Err: gitread.ErrUnreadableRepository} },
		"head":  func(gen int) tea.Msg { return HeadReadMsg{gen: gen, Err: gitread.ErrUnreadableRepository} },
	}
	for name, failure := range failures {
		t.Run(name, func(t *testing.T) {
			m := underway(t)
			ctx := m.ctx
			m, _ = feed(t, m, failure(m.gen))
			if ctx.Err() == nil || !m.Cancelled() {
				t.Error("the reads of the generation were not ended")
			}
			if m.repoFail == nil {
				t.Fatal("the repository was not said to be unreadable")
			}
			first := m.repoFail.Text
			// what the ended reads answer is a cancellation: it says nothing and settles them
			for _, msg := range []tea.Msg{
				CommitsReadMsg{gen: m.gen, Err: context.Canceled},
				RefsReadMsg{gen: m.gen, Err: context.Canceled},
				StashesReadMsg{gen: m.gen, Err: context.Canceled},
				StateReadMsg{gen: m.gen, Err: context.Canceled},
				HeadReadMsg{gen: m.gen, Err: context.Canceled},
			} {
				m, _ = feed(t, m, msg)
				if m.repoFail == nil || m.repoFail.Text != first {
					t.Fatalf("the reason changed after %T", msg)
				}
			}
			if m.reading() {
				t.Errorf("reads still pending after every answer: %b", m.pending)
			}
		})
	}
}

func TestAFailureOfAnotherReadCancelsNothing(t *testing.T) {
	failures := map[string]tea.Msg{}
	m := underway(t)
	failures["commits"] = CommitsReadMsg{gen: m.gen, Err: gitread.ErrUnreadableRepository}
	failures["refs"] = RefsReadMsg{gen: m.gen, Err: gitread.ErrUnreadableRepository}
	failures["stashes"] = StashesReadMsg{gen: m.gen, Err: gitread.ErrUnreadableRepository}
	failures["status"] = StatusReadMsg{gen: m.gen, Err: gitread.ErrUnreadableRepository}
	for name, msg := range failures {
		t.Run(name, func(t *testing.T) {
			m := underway(t)
			ctx := m.ctx
			m, _ = feed(t, m, msg)
			if ctx.Err() != nil || m.Cancelled() {
				t.Error("a failure of a secondary read ended the others")
			}
			if m.repoFail != nil {
				t.Error("a failure of a secondary read made the repository unreadable")
			}
		})
	}
}

// A state that fails because it was cancelled is no new failure: the generation is already
// ended by whoever cancelled it, and the view says nothing.
func TestACancelledStateReadFailsNothing(t *testing.T) {
	m := underway(t)
	m, _ = feed(t, m, StateReadMsg{gen: m.gen, Err: context.Canceled})
	if m.repoFail != nil || m.Cancelled() {
		t.Errorf("a cancellation failed the repository (%v) or ended the generation (%v)", m.repoFail != nil, m.Cancelled())
	}
}

// The next generation starts with live reads again, after a failure ended the last one.
func TestARefreshAfterAFailureReadsAgain(t *testing.T) {
	m := underway(t)
	m, _ = feed(t, m, StateReadMsg{gen: m.gen, Err: gitread.ErrUnreadableRepository})
	for _, msg := range []tea.Msg{
		CommitsReadMsg{gen: m.gen, Err: context.Canceled},
		RefsReadMsg{gen: m.gen, Err: context.Canceled},
		StashesReadMsg{gen: m.gen, Err: context.Canceled},
		HeadReadMsg{gen: m.gen, Err: context.Canceled},
	} {
		m, _ = feed(t, m, msg)
	}
	m, cmd := press(t, m, "ctrl+r")
	if cmd == nil || m.Cancelled() || m.repoFail != nil || !m.reading() {
		t.Errorf("ctrl+r after a failure: cmd %v, cancelled %v, fail %v, reading %v", cmd != nil, m.Cancelled(), m.repoFail != nil, m.reading())
	}
}

// The note that the status is slow is an Info: it does not take the place of the Warn that says
// HEAD is detached.
func TestASlowStatusDoesNotHideADetachedHead(t *testing.T) {
	r := gitrepo.Detached(t)
	r.WriteFile("untracked.txt", "x\n")
	m := onLevel(t, opened(t, r.Root), keymap.GitChanges)
	if len(m.changes.Items()) == 0 {
		t.Fatal("no row on Changes: the test proves nothing")
	}
	m.statusSlow = true
	text, level := statusOf(m)
	if !strings.Contains(text, "detached") || level != components.LevelWarning {
		t.Errorf("footer = %q (%v), want the detached HEAD at Warn", text, level)
	}
	if strings.Contains(text, "slow") {
		t.Errorf("footer = %q: the slow note replaced the Warn", text)
	}

	// with nothing to warn about, the note still shows
	plain := onLevel(t, opened(t, newRepo(t).Root), keymap.GitChanges)
	plain.statusSlow = true
	if text, level := statusOf(plain); text != noteStatusSlow || level != components.LevelInfo {
		t.Errorf("footer = %q (%v), want the slow note at Info", text, level)
	}
}
