package gitview

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/wslenv"
)

// GG-37: the view opens fast. Every read that needs nothing another will say starts at once, the
// reads that do start from that answer, no more than gitread.MaxInFlight git processes run, and
// every answer fills what it is for as it arrives.

// scripted is a reader that answers at once with canned values and says which reads were asked.
type scripted struct {
	reader
	mu    sync.Mutex
	calls []string
	state gitread.RepoState
}

func scriptedReads(state gitread.RepoState) *scripted {
	s := &scripted{state: state}
	note := func(name string) {
		s.mu.Lock()
		s.calls = append(s.calls, name)
		s.mu.Unlock()
	}
	s.reader = reader{
		state: func(context.Context, string) (gitread.RepoState, error) { note("state"); return s.state, nil },
		head: func(context.Context, string) (gitread.HeadInfo, error) {
			note("head")
			return gitread.HeadInfo{Branch: "main", Full: "refs/heads/main", Commit: strings.Repeat("a", 40)}, nil
		},
		worktrees: func(context.Context, string) (gitread.WorktreeList, error) {
			note("worktrees")
			return gitread.WorktreeList{Entries: []gitread.Worktree{{Path: "/main"}}}, nil
		},
		commits: func(context.Context, string, gitread.CommitsRequest) (gitread.CommitPage, error) {
			note("commits")
			return gitread.CommitPage{}, nil
		},
		status: func(context.Context, string, gitread.StatusRequest) (gitread.Status, error) {
			note("status")
			return gitread.Status{}, nil
		},
		refs: func(context.Context, string, gitread.RefsRequest) (gitread.RefList, error) {
			note("refs")
			return gitread.RefList{}, nil
		},
		stashes: func(context.Context, string) (gitread.StashList, error) {
			note("stashes")
			return gitread.StashList{}, nil
		},
		folder:  func(string) error { return nil },
		foreign: func(string) bool { return false },
		platform: func() (string, wslenv.Kind) {
			return "linux", wslenv.KindNone
		},
	}
	return s
}

func (s *scripted) asked() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := append([]string(nil), s.calls...)
	slices.Sort(out)
	return out
}

func (s *scripted) reset() {
	s.mu.Lock()
	s.calls = nil
	s.mu.Unlock()
}

// afterFirstAnswer is a view entered, with the first read answered: what the next Cmd starts is
// returned already run.
func afterFirstAnswer(t *testing.T, s *scripted) (Model, []string) {
	t.Helper()
	isolate(t)
	m := sized(withReader(New("/repo"), s.reader))
	m, cmd := feed(t, m, enteredMsg{})
	msgs := testutil.Msgs(cmd)
	if len(msgs) != 1 {
		t.Fatalf("the first read answered %d messages, want one", len(msgs))
	}
	if got := s.asked(); len(got) != 0 {
		t.Fatalf("git was asked before the folder answered: %v", got)
	}
	m, cmd = feed(t, m, msgs[0])
	for _, msg := range testutil.Msgs(cmd) {
		m, _ = feed(t, m, msg)
	}
	return m, s.asked()
}

// The reads that need nothing another read says start together, with the first answer: the
// commits, the references and the stashes do not wait for the facts, and the facts (the state and
// HEAD) do not wait for each other.
func TestTheReadsThatNeedNothingElseStartWithTheFirstAnswer(t *testing.T) {
	s := scriptedReads(gitread.RepoState{})
	_, asked := afterFirstAnswer(t, s)
	want := []string{"commits", "head", "refs", "stashes", "state"}
	if !slices.Equal(asked, want) {
		t.Errorf("asked %v, want %v", asked, want)
	}
}

// The status waits for the kind of the repository: a bare one has none, and git is never asked
// for it. A linked work tree also lists its work trees, from the same answer.
func TestTheStatusStartsFromTheStateAndOnlyForAWorkTree(t *testing.T) {
	cases := []struct {
		name  string
		state gitread.RepoState
		want  []string
	}{
		{"ordinary", gitread.RepoState{}, []string{"status"}},
		{"bare", gitread.RepoState{Bare: true}, nil},
		{"linked", gitread.RepoState{Linked: true}, []string{"status", "worktrees"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := scriptedReads(tc.state)
			m, _ := afterFirstAnswer(t, s)
			s.reset()
			m, cmd := feed(t, m, StateReadMsg{gen: m.gen, State: tc.state})
			testutil.Msgs(cmd)
			if got := s.asked(); !slices.Equal(got, tc.want) {
				t.Errorf("asked %v after the state, want %v", got, tc.want)
			}
			if tc.state.Bare && m.pending&partStatus != 0 {
				t.Error("a read of the status is pending for a bare repository")
			}
		})
	}
}

// An answer of another generation is dropped, whatever read it answers: nothing is stored and
// nothing starts.
func TestAnAnswerOfAnotherGenerationIsDroppedWhateverItAnswers(t *testing.T) {
	s := scriptedReads(gitread.RepoState{})
	m, _ := afterFirstAnswer(t, s)
	m, _ = feed(t, m, HeadReadMsg{gen: m.gen, Head: gitread.HeadInfo{Branch: "now"}})
	s.reset()
	old := m.gen - 1
	for name, msg := range map[string]any{
		"facts":     FactsReadMsg{gen: old, Facts: repoFacts{Gone: true}},
		"state":     StateReadMsg{gen: old, State: gitread.RepoState{Bare: true}},
		"head":      HeadReadMsg{gen: old, Head: gitread.HeadInfo{Branch: "old"}},
		"worktrees": WorktreesReadMsg{gen: old, Main: "/old"},
		"slow":      StatusSlowMsg{gen: old},
		"none":      HeadReadMsg{gen: 0, Head: gitread.HeadInfo{Branch: "none"}},
	} {
		before := m
		next, cmd := feed(t, m, msg)
		if cmd != nil {
			t.Errorf("%s: an answer of another generation started a read", name)
		}
		if next.facts != before.facts || next.pending != before.pending || next.repoFail != nil || next.statusSlow {
			t.Errorf("%s: an answer of another generation changed the view", name)
		}
	}
	if got := s.asked(); len(got) != 0 {
		t.Errorf("asked %v", got)
	}
}

// A level fills from its own answer: the header says the branch as soon as HEAD answers, and the
// footer stops saying "Reading" for a level that is filled while others still are being read.
func TestEveryAnswerFillsWhatItIsForAsItArrives(t *testing.T) {
	isolate(t)
	s := scriptedReads(gitread.RepoState{})
	m := sized(withReader(New("/repo"), s.reader))
	m, _ = feed(t, m, enteredMsg{})
	m, _ = feed(t, m, FactsReadMsg{gen: m.gen, Facts: repoFacts{GOOS: "linux"}})
	if m.pending != partState|partHead|partCommits|partRefs|partStashes {
		t.Fatalf("pending = %b", m.pending)
	}
	if got := headerOf(m)["Branch"]; got != "-" {
		t.Fatalf("branch before HEAD answers = %q", got)
	}
	if text, _ := statusOf(m); text != "Reading the repository..." {
		t.Errorf("footer = %q before any answer", text)
	}

	m, _ = feed(t, m, HeadReadMsg{gen: m.gen, Head: gitread.HeadInfo{Branch: "main", Commit: strings.Repeat("a", 40)}})
	if got := headerOf(m)["Branch"]; got != "main" {
		t.Errorf("branch after HEAD answered = %q, want main while everything else is pending", got)
	}

	commits := gitread.CommitPage{Commits: []gitread.Commit{{Hash: strings.Repeat("b", 40), Subject: "one"}}}
	m, _ = feed(t, m, CommitsReadMsg{gen: m.gen, Page: commits})
	if len(m.graph.Items()) != 1 {
		t.Fatal("the graph is not filled by its answer")
	}
	if text, _ := statusOf(m); strings.Contains(text, "Reading") {
		t.Errorf("footer = %q: the level on screen is filled, refs and stashes are still under way", text)
	}
	if !m.reading() || m.pending&(partRefs|partStashes|partState) == 0 {
		t.Fatal("the other reads are not under way: the test proves nothing")
	}

	// the other levels are still empty and still being read
	on := onLevel(t, m, keymap.GitBranches)
	if text, _ := statusOf(on); text != "Reading the repository..." {
		t.Errorf("Branches before its answer: footer = %q", text)
	}
	on, _ = feed(t, on, RefsReadMsg{gen: on.gen, Refs: gitread.RefList{Branches: []gitread.Ref{{Kind: gitread.RefBranch, Name: "main", Full: "refs/heads/main", Current: true}}}})
	if text, _ := statusOf(on); strings.Contains(text, "Reading") {
		t.Errorf("Branches after its answer: footer = %q", text)
	}
	if got := len(on.branches.Items()); got != 1 {
		t.Errorf("Branches holds %d rows", got)
	}
}

// A level whose read answered with nothing does not say "Reading" either, though another read is
// still under way.
func TestALevelThatAnsweredEmptyDoesNotSayReading(t *testing.T) {
	isolate(t)
	s := scriptedReads(gitread.RepoState{})
	m := sized(withReader(New("/repo"), s.reader))
	m, _ = feed(t, m, enteredMsg{})
	m, _ = feed(t, m, FactsReadMsg{gen: m.gen, Facts: repoFacts{GOOS: "linux"}})
	on := onLevel(t, m, keymap.GitStash)
	on, _ = feed(t, on, StashesReadMsg{gen: on.gen})
	if text, _ := statusOf(on); strings.Contains(text, "Reading") {
		t.Errorf("footer = %q for a stash list that answered empty", text)
	}
	if !on.reading() {
		t.Fatal("nothing else is under way: the test proves nothing")
	}
}

// A status that takes longer than its time says so in the footer, with a fixed sentence, and
// stops saying it when it answers.
func TestASlowStatusSaysSoInTheFooter(t *testing.T) {
	isolate(t)
	s := scriptedReads(gitread.RepoState{})
	m := sized(withReader(New("/repo"), s.reader))
	m, _ = feed(t, m, enteredMsg{})
	m = feedFacts(t, m, repoFacts{GOOS: "linux", Head: gitread.HeadInfo{Branch: "main", Commit: strings.Repeat("a", 40)}})
	m, _ = feed(t, m, CommitsReadMsg{gen: m.gen, Page: gitread.CommitPage{Commits: []gitread.Commit{{Hash: strings.Repeat("b", 40)}}}})
	if m.pending&partStatus == 0 {
		t.Fatal("the status is not under way")
	}
	if text, _ := statusOf(m); text != "" {
		t.Fatalf("footer = %q before the status is slow", text)
	}

	m, _ = feed(t, m, StatusSlowMsg{gen: m.gen})
	text, level := statusOf(m)
	if text != noteStatusSlow || level != components.LevelInfo {
		t.Errorf("footer = %q (%v), want the fixed sentence at Info", text, level)
	}
	if !strings.Contains(footerText(m), "git status") {
		t.Errorf("the footer does not say what to do: %q", footerText(m))
	}
	// on Changes, with nothing to show yet, it is the load itself and keeps the dot
	on := onLevel(t, m, keymap.GitChanges)
	if st := on.status(); st.Text != noteStatusSlow || !st.Activity {
		t.Errorf("Changes while the status is slow: %+v", st)
	}

	m, _ = feed(t, m, StatusReadMsg{gen: m.gen})
	if text, _ := statusOf(m); strings.Contains(text, "slow") {
		t.Errorf("footer = %q after the status answered", text)
	}
	// a late word of the timer changes nothing
	m, _ = feed(t, m, StatusSlowMsg{gen: m.gen})
	if m.statusSlow {
		t.Error("a status that answered was said to be slow")
	}
}

// The wait for a slow status ends with the generation or with the answer, and says so only after
// its time: no goroutine outlives the read it watches.
func TestTheWaitForASlowStatusEndsWithItsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan any, 1)
	go func() { done <- slowStatusCmd(ctx, 3, time.Hour)() }()
	select {
	case <-done:
		t.Fatal("the wait ended before its time or its context")
	case <-time.After(30 * time.Millisecond):
	}
	cancel()
	select {
	case msg := <-done:
		if msg != nil {
			t.Errorf("a cancelled wait answered %v", msg)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the wait outlived its context")
	}
	if msg := slowStatusCmd(t.Context(), 7, time.Millisecond)(); msg != (StatusSlowMsg{gen: 7}) {
		t.Errorf("an expired wait answered %v", msg)
	}
}

// A new generation forgets that the last status was slow, and ends the wait of the old one.
func TestARefreshForgetsASlowStatus(t *testing.T) {
	isolate(t)
	s := scriptedReads(gitread.RepoState{})
	m := sized(withReader(New("/repo"), s.reader))
	m, _ = feed(t, m, enteredMsg{})
	m = feedFacts(t, m, repoFacts{GOOS: "linux"})
	m, _ = feed(t, m, StatusSlowMsg{gen: m.gen})
	if !m.statusSlow {
		t.Fatal("the status was not said to be slow")
	}
	oldGen := m.gen
	// the focus replaces a read under way
	m, _ = feed(t, m, shared.TerminalFocusMsg{Focused: true, Resume: true})
	if m.gen == oldGen || m.statusSlow {
		t.Errorf("gen %d -> %d, slow = %v", oldGen, m.gen, m.statusSlow)
	}
}

// A repository git cannot read ends the generation with the reason, whatever the other reads
// answer, and starts neither the status nor the work trees.
func TestARepositoryThatCannotBeReadIsNotRescuedByTheOtherAnswers(t *testing.T) {
	isolate(t)
	s := scriptedReads(gitread.RepoState{})
	m := sized(withReader(New("/repo"), s.reader))
	m, _ = feed(t, m, enteredMsg{})
	m, _ = feed(t, m, FactsReadMsg{gen: m.gen, Facts: repoFacts{GOOS: "linux"}})
	m, cmd := feed(t, m, StateReadMsg{gen: m.gen, Err: gitread.ErrUnreadableRepository})
	if cmd != nil {
		t.Error("an unreadable repository started more reads")
	}
	if m.repoFail == nil {
		t.Fatal("the repository was not said to be unreadable")
	}
	first := m.repoFail.Text
	m, _ = feed(t, m, CommitsReadMsg{gen: m.gen, Page: gitread.CommitPage{Commits: []gitread.Commit{{Hash: strings.Repeat("b", 40)}}}})
	m, _ = feed(t, m, HeadReadMsg{gen: m.gen, Err: gitread.ErrUnreadableRepository})
	if len(m.graph.Items()) != 0 {
		t.Error("a level was filled for a repository that cannot be read")
	}
	if m.repoFail.Text != first {
		t.Errorf("the reason changed from %q to %q", first, m.repoFail.Text)
	}
	if text, _ := statusOf(m); text != first {
		t.Errorf("footer = %q, want the reason %q", text, first)
	}
}

// The real reads, on a real repository, with a delay inside each git command: what ran one
// after another, and how many processes that was. The depth is counted from the order the commands
// started and ended in (gitread.Depth, in commands, and gitread.ProcessDepth, in the processes the
// executor says each started: gitexec.Result.Processes), never from a clock.
func TestOpeningARepositoryWaitsForFiveProcessesInARowAtMost(t *testing.T) {
	repos := map[string]func(t testing.TB) *gitrepo.Repo{
		"ordinary": gitrepo.New,
		"linked":   gitrepo.Worktree,
	}
	for name, build := range repos {
		t.Run(name, func(t *testing.T) {
			r := build(t)
			// no bound: what the reads wait for from one another, and from nothing else
			restore := gitread.SwapForTest(gitread.Seams{Latency: 60 * time.Millisecond, Limit: 64})
			events := openAndObserve(t, r.Root)
			restore()

			chain, inARow := gitread.Depth(events), gitread.ProcessDepth(events)
			t.Logf("%d commands, %d in a row: %d processes in a row", countStarts(events), chain, inARow)
			// the state (2 processes: the check of the repository and the command), then the status
			// (3: the check, the reading of the configuration the filter drivers need, the command)
			if inARow > 5 {
				t.Errorf("%d commands in a row = %d processes in a row, want 5 at most (the state, then the status)", chain, inARow)
			}
			if chain < 2 {
				t.Errorf("depth %d: the status and the work trees start from the state, which must be seen", chain)
			}
		})
	}
}

// The processes of an opening are COUNTED, one command at a time, from what the executor reports.
// The commands of an opening and what each one costs:
//
//	state        rev-parse (the check of the repository and the facts: ONE process) and
//	             config --get-regexp (the check, the command): 1 + 2
//	head         symbolic-ref and rev-parse, each the check and the command: 2 + 2
//	commits      log, the check and the command: 2 (HEAD is named in the same command)
//	references   for-each-ref over the three namespaces: 2
//	stashes      stash list: 2
//	status       the check, the reading of the configuration the filter drivers need, the
//	             command: 3
//
// 8 commands and 16 processes (9 and 18 for a linked work tree, whose list of work trees is one
// more of the two-process kind). Before the three merges it was 11 and 23, and before the table of
// the forms that read no listing, 33.
func TestAnOpeningStartsTheProcessesItIsCountedFor(t *testing.T) {
	for name, tc := range map[string]struct {
		build               func(t testing.TB) *gitrepo.Repo
		commands, processes int
		each                []string
	}{
		"ordinary": {gitrepo.New, 8, 16, []string{
			"config:2", "for-each-ref:2", "log:2", "rev-parse:1", "rev-parse:2", "stash list:2", "status:3", "symbolic-ref:2"}},
		"linked": {gitrepo.Worktree, 9, 18, []string{
			"config:2", "for-each-ref:2", "log:2", "rev-parse:1", "rev-parse:2", "stash list:2", "status:3", "symbolic-ref:2", "worktree list:2"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := tc.build(t)
			events := openAndObserve(t, r.Root)
			if got := countStarts(events); got != tc.commands {
				t.Errorf("%d commands, want %d", got, tc.commands)
			}
			if got := gitread.ProcessCount(events); got != tc.processes {
				t.Errorf("%d processes, want %d", got, tc.processes)
			}
			// what each command cost, which of them paid for the listing (the status alone), and
			// which one is the single check-and-facts command
			var each []string
			for _, e := range events {
				if e.Done {
					each = append(each, fmt.Sprintf("%s:%d", e.Sub, e.Processes))
				}
			}
			slices.Sort(each)
			if !slices.Equal(each, tc.each) {
				t.Errorf("commands %v, want %v", each, tc.each)
			}
		})
	}
}

func TestOpeningARepositoryRunsNoMoreThanFourGitCommandsAtOnce(t *testing.T) {
	r := gitrepo.New(t)
	defer gitread.SwapForTest(gitread.Seams{Latency: 40 * time.Millisecond})()
	events := openAndObserve(t, r.Root)

	live, peak, starts := 0, 0, 0
	for _, e := range events {
		if e.Done {
			live--
			continue
		}
		starts++
		live++
		peak = max(peak, live)
	}
	t.Logf("%d commands, %d at once at most, %d in a row", starts, peak, gitread.Depth(events))
	if peak != gitread.MaxInFlight {
		t.Errorf("%d commands ran at once at most, want exactly %d", peak, gitread.MaxInFlight)
	}
	if starts < 8 {
		t.Errorf("%d commands in all: the opening reads %d of them", starts, 8)
	}
	// 8 commands through 4 slots: two turns, and the status can only start once the state is
	// in, so a third at worst; before the unbounded reads the same opening waited for 7 in a row
	if got := gitread.Depth(events); got > 4 {
		t.Errorf("depth %d with the bound, want 4 at most", got)
	}
}

// openAndObserve enters a view on the repository and runs its reads the way the runtime does,
// returning the commands they ran, in order.
func openAndObserve(t *testing.T, repo string) []gitread.Event {
	t.Helper()
	isolate(t)
	var mu sync.Mutex
	var events []gitread.Event
	stop := gitread.Observe(func(e gitread.Event) {
		mu.Lock()
		events = append(events, e)
		mu.Unlock()
	})
	defer stop()

	m := sized(New(repo))
	m = live(t, m, m.Init())
	if m.reading() {
		t.Fatal("the view is still reading")
	}
	if len(m.graph.Items()) == 0 || len(m.branches.Items()) == 0 {
		t.Fatal("the levels were not filled")
	}
	mu.Lock()
	defer mu.Unlock()
	return append([]gitread.Event(nil), events...)
}

func countStarts(events []gitread.Event) int {
	n := 0
	for _, e := range events {
		if !e.Done {
			n++
		}
	}
	return n
}

// Leaving the view ends every read under way, the commands waiting for a slot included, and
// nothing is left running: each Cmd returns with the end of the context of its generation.
func TestLeavingTheViewEndsEveryReadUnderWay(t *testing.T) {
	r := gitrepo.New(t)
	defer gitread.SwapForTest(gitread.Seams{Latency: time.Minute})()
	isolate(t)
	var mu sync.Mutex
	started, ended := 0, 0
	stop := gitread.Observe(func(e gitread.Event) {
		mu.Lock()
		defer mu.Unlock()
		if e.Done {
			ended++
		} else {
			started++
		}
	})
	defer stop()
	counts := func() (int, int) { mu.Lock(); defer mu.Unlock(); return started, ended }

	m := sized(New(r.Root))
	m, cmd := feed(t, m, enteredMsg{})
	m, cmd = feed(t, m, testutil.Msg(cmd))
	var wg sync.WaitGroup
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) != 5 {
		t.Fatalf("the first answer started %v, want a batch of the five reads", cmd())
	}
	for _, c := range batch {
		wg.Add(1)
		go func() { defer wg.Done(); c() }()
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if s, _ := counts(); s >= gitread.MaxInFlight {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if s, _ := counts(); s != gitread.MaxInFlight {
		t.Fatalf("%d commands running, want the %d slots full", s, gitread.MaxInFlight)
	}

	_, leave := press(t, m, "esc")
	if leave == nil || !m.Cancelled() {
		t.Fatal("leaving the view did not cancel its reads")
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("a read outlived its generation")
	}
	if s, e := counts(); s != e {
		t.Errorf("%d commands started and %d ended", s, e)
	}
}
