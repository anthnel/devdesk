package gitview

import (
	"context"
	"github.com/charmbracelet/x/ansi"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// The view is driven the way the router drives it: Update with a message, the Cmd it returns
// run, and its answers fed back, until nothing is left to run. No terminal is involved.

const (
	testWidth  = 100
	testHeight = 30
)

// isolate keeps a test off the machine's home and shortens the footer timer and the wait that says
// the status is slow: Msgs runs a Cmd to its end, so the real 500 ms would be waited for at every
// opening.
func isolate(t *testing.T) {
	t.Helper()
	old := statusSlowAfter
	statusSlowAfter = time.Millisecond
	t.Cleanup(func() { statusSlowAfter = old })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	testutil.FastTimers(t, &components.FooterMsgDuration)
}

// sized lays a view out at the test size.
func sized(m Model) Model {
	next, _ := m.Update(tea.WindowSizeMsg{Width: testWidth, Height: testHeight})
	return next.(Model)
}

// feed delivers one message and returns the model and the Cmd.
func feed(t *testing.T, m Model, msg tea.Msg) (Model, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	got, ok := next.(Model)
	if !ok {
		t.Fatalf("Update returned %T", next)
	}
	return got, cmd
}

// feedFacts delivers what the first read, the read of the state and the read of HEAD would have
// said for these facts, as the reads answer one by one.
func feedFacts(t *testing.T, m Model, f repoFacts) Model {
	t.Helper()
	m, _ = feed(t, m, FactsReadMsg{gen: m.gen, Facts: f})
	m, _ = feed(t, m, StateReadMsg{gen: m.gen, State: f.State})
	m, _ = feed(t, m, HeadReadMsg{gen: m.gen, Head: f.Head})
	return m
}

// drive runs a Cmd and every Cmd its answers return, feeding each answer to the view, until
// none is left. A LeaveMsg is not fed: it is the router's.
func drive(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	queue := []tea.Cmd{cmd}
	for steps := 0; len(queue) > 0; steps++ {
		if steps > 200 {
			t.Fatal("the view keeps returning commands")
		}
		c := queue[0]
		queue = queue[1:]
		for _, msg := range testutil.Msgs(c) {
			if _, ok := msg.(LeaveMsg); ok {
				continue
			}
			var next tea.Cmd
			m, next = feed(t, m, msg)
			queue = append(queue, next)
		}
	}
	return m
}

// opened is the view of a repository after it was entered and every read answered.
func opened(t *testing.T, repo string) Model {
	t.Helper()
	isolate(t)
	m := sized(New(repo))
	return drive(t, m, m.Init())
}

// openedOnLinux is opened on the platform of the writes (linux), for a test that says a write key is lit: on macOS and
// Windows D211 greys it, which is the platform's answer and not what the test is about (DEVDESK-1057). Unlike
// openedWritable it skips on no platform: the test reads, it starts no write.
func openedOnLinux(t *testing.T, repo string) Model {
	t.Helper()
	isolate(t)
	m := linux(sized(New(repo)))
	return drive(t, m, m.Init())
}

// openedWith is opened with a detection of git handed over first.
func openedWith(t *testing.T, repo string, report *scan.Report) Model {
	t.Helper()
	isolate(t)
	m := sized(New(repo))
	m, _ = feed(t, m, shared.ScanToolsMsg{Report: report})
	return drive(t, m, m.Init())
}

func okGit(version string) *scan.Report {
	return &scan.Report{GitAvailable: true, GitVersion: "git version " + version}
}

// press sends a key and returns the model and the Cmd.
func press(t *testing.T, m Model, key string) (Model, tea.Cmd) {
	t.Helper()
	return feed(t, m, testutil.Key(key))
}

// pressed is press with the Cmd run and its answers fed back.
func pressed(t *testing.T, m Model, key string) Model {
	t.Helper()
	m, cmd := press(t, m, key)
	return drive(t, m, cmd)
}

// screen is what the view puts on the terminal: the table, then the footer.
func screen(m Model) string { return m.Render() + "\n" + m.RenderFooter(testWidth) }

// plainFooter is the footer without its colours.
func footerText(m Model) string { return stripANSI(m.RenderFooter(testWidth)) }

// countingReader wraps the production reader and counts the reads that reach git.
type countingReader struct {
	reader
	reads atomic.Int64
}

func counting() *countingReader {
	c := &countingReader{reader: gitReads}
	base := gitReads
	c.state = func(ctx context.Context, repo string) (gitread.RepoState, error) {
		c.reads.Add(1)
		return base.state(ctx, repo)
	}
	c.head = func(ctx context.Context, repo string) (gitread.HeadInfo, error) {
		c.reads.Add(1)
		return base.head(ctx, repo)
	}
	c.worktrees = func(ctx context.Context, repo string) (gitread.WorktreeList, error) {
		c.reads.Add(1)
		return base.worktrees(ctx, repo)
	}
	c.commits = func(ctx context.Context, repo string, r gitread.CommitsRequest) (gitread.CommitPage, error) {
		c.reads.Add(1)
		return base.commits(ctx, repo, r)
	}
	c.status = func(ctx context.Context, repo string, r gitread.StatusRequest) (gitread.Status, error) {
		c.reads.Add(1)
		return base.status(ctx, repo, r)
	}
	c.refs = func(ctx context.Context, repo string, r gitread.RefsRequest) (gitread.RefList, error) {
		c.reads.Add(1)
		return base.refs(ctx, repo, r)
	}
	c.stashes = func(ctx context.Context, repo string) (gitread.StashList, error) {
		c.reads.Add(1)
		return base.stashes(ctx, repo)
	}
	return c
}

func newRepo(t *testing.T) *gitrepo.Repo { t.Helper(); return gitrepo.New(t) }

func missingFolder(t *testing.T) string { return filepath.Join(t.TempDir(), "gone") }

func stripANSI(s string) string { return ansi.Strip(s) }

// live runs a Cmd and every Cmd its answers return the way the runtime does: each in a goroutine of
// its own, so the reads overlap, and every answer fed to the view one at a time, here. It returns
// when nothing is left to run. A LeaveMsg is not fed: it is the router's.
func live(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	results := make(chan tea.Msg)
	running := 0
	spawn := func(c tea.Cmd) {
		if c == nil {
			return
		}
		running++
		go func() { results <- c() }()
	}
	spawn(cmd)
	deadline := time.After(2 * time.Minute)
	for running > 0 {
		select {
		case msg := <-results:
			running--
			switch x := msg.(type) {
			case nil, LeaveMsg:
			case tea.BatchMsg:
				for _, c := range x {
					spawn(c)
				}
			default:
				var next tea.Cmd
				m, next = feed(t, m, msg)
				spawn(next)
			}
		case <-deadline:
			t.Fatal("the reads did not end")
		}
	}
	return m
}
