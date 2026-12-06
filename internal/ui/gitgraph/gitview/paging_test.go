package gitview

import (
	"context"
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/gitgraph"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/shared"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// The Graph level reads the next page of the history when the cursor reaches the last row. These
// tests drive the view with a reader that serves a flat history by cursor (for the mechanics) and
// with real repositories of the harness (for what git says: the lanes across a boundary, a history
// that moves between two pages).

// serveHistory is a reader of commits over a flat list: the page after a cursor, with the same
// contract as gitread.ReadCommits (a cursor whose last commit is not the one before the page is
// ErrStaleCursor). calls counts the reads that reach it.
func serveHistory(all []gitread.Commit, size int, calls *atomic.Int64) func(context.Context, string, gitread.CommitsRequest) (gitread.CommitPage, error) {
	return func(ctx context.Context, _ string, req gitread.CommitsRequest) (gitread.CommitPage, error) {
		if calls != nil {
			calls.Add(1)
		}
		if err := ctx.Err(); err != nil {
			return gitread.CommitPage{}, err
		}
		skip := req.Cursor.Skip
		if skip > 0 && (skip > len(all) || all[skip-1].Hash != req.Cursor.Last) {
			return gitread.CommitPage{}, gitread.ErrStaleCursor
		}
		end := min(skip+size, len(all))
		page := gitread.CommitPage{Commits: all[skip:end], More: end < len(all)}
		if end > skip {
			page.Next = gitread.Cursor{Skip: end, Last: all[end-1].Hash}
		}
		return page, nil
	}
}

// flatHistory is n commits in a line, newest first, with hashes of 40 digits.
func flatHistory(n int) []gitread.Commit {
	all := make([]gitread.Commit, n)
	for i := range all {
		h := strconv.Itoa(n - i)
		hash := strings.Repeat("0", 40-len(h)) + h
		all[i] = gitread.Commit{Hash: hash, Subject: "subject " + h, Author: "Ada"}
		if i+1 < n {
			p := strconv.Itoa(n - i - 1)
			all[i].Parents = []string{strings.Repeat("0", 40-len(p)) + p}
		}
	}
	return all
}

// pagedView is a sized view of a history served page by page: it has read the facts and the first
// page, as a real opening does, and every later read goes through serveHistory.
func pagedView(t *testing.T, all []gitread.Commit, size int, calls *atomic.Int64) Model {
	t.Helper()
	isolate(t)
	m := sized(New("/repo"))
	m, _ = feed(t, m, enteredMsg{})
	m.reads.commits = serveHistory(all, size, calls)
	m, _ = feed(t, m, FactsReadMsg{gen: m.gen, Facts: repoFacts{}})
	first, err := m.reads.commits(context.Background(), "/repo", gitread.CommitsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	m, _ = feed(t, m, CommitsReadMsg{gen: m.gen, Page: first})
	return m
}

func hashesOf(m Model) []string {
	var out []string
	for _, r := range m.graph.Items() {
		out = append(out, r.Commit.Hash)
	}
	return out
}

// plumbedHistory writes about n commits to a repository with commit-tree, with merges: a side
// branch every few commits and one long branch that leaves main early and joins it late, so that a
// lane is open across every page boundary. It returns the number of commits written.
func plumbedHistory(t *testing.T, r *gitrepo.Repo, n int) int {
	t.Helper()
	tree := rawGit(t, r, "write-tree")
	made := 0
	commit := func(parents ...string) string {
		made++ // the message makes each commit its own: the same tree, parents and message would be one commit
		args := []string{"commit-tree", tree, "-m", "commit " + strconv.Itoa(made)}
		for _, p := range parents {
			args = append(args, "-p", p)
		}
		return rawGit(t, r, args...)
	}
	count := 3 // the factory's own commits
	tip := r.Head()
	long := ""
	for i := 0; count < n; i++ {
		switch {
		case i == 30:
			long = commit(tip)
			tip = commit(tip)
			count += 2
		case long != "" && count >= n-150:
			tip = commit(tip, long) // the long branch joins main
			long = ""
			count++
		case long != "" && i%40 == 0:
			long = commit(long)
			tip = commit(tip)
			count += 2
		case i%7 == 3:
			a := commit(tip)
			b := commit(a)
			c := commit(tip)
			tip = commit(c, b)
			count += 4
		default:
			tip = commit(tip)
			count++
		}
	}
	rawGit(t, r, "update-ref", "refs/heads/main", tip)
	rawGit(t, r, "reset", "-q", "--hard", "main")
	return count
}

// AC 1 and 2: three pages of a history of more than 1 000 commits with merges, read one after the
// other as the cursor reaches the last row, draw exactly what laying out and drawing all of them at once draws: the
// same layout rows, the same drawing of every lane, the same width of the Graph column, and the same
// frames around each boundary.
func TestThePagesOfALongHistoryDrawWhatOneReadDraws(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a history of more than 1 000 commits")
	}
	skip.OnWindows(t, "starts about 1 200 git processes to build the history; the mechanics are tested without git below")
	r := gitrepo.New(t)
	written := plumbedHistory(t, r, 1100)

	isolate(t)
	var mu sync.Mutex
	logs := 0
	stop := gitread.Observe(func(e gitread.Event) {
		if e.Sub == "log" && !e.Done {
			mu.Lock()
			logs++
			mu.Unlock()
		}
	})
	paged := sized(New(r.Root))
	paged = live(t, paged, paged.Init())
	pages := 1
	for paged.page.More {
		if pages > 5 {
			t.Fatal("the history never ends")
		}
		paged = live(t, paged, mustCmd(t, &paged, "end"))
		pages++
	}
	stop()

	// everything at once: the same commits, laid out in ONE call from the empty state and put in a
	// table in one go (a read cannot give them in one page: a request never raises PageSize)
	whole := sized(New(r.Root))
	whole.refs, whole.refsRead, whole.facts, whole.haveHead = paged.refs, paged.refsRead, paged.facts, paged.haveHead
	all := commitsOf(paged.graph.Items())
	oneCall, _ := layoutRows(all, gitgraph.LaneState{})
	whole.putCommits(all, oneCall)
	whole.paging.lanes = paged.paging.lanes
	whole.paging.next = paged.paging.next

	if pages != 3 {
		t.Fatalf("the history was read in %d pages, want 3", pages)
	}
	mu.Lock()
	if logs != pages { // one `log` a page, nothing else asks for commits
		t.Errorf("%d `git log` for %d pages", logs, pages)
	}
	mu.Unlock()
	got, want := paged.graph.Items(), whole.graph.Items()
	if len(want) < 1000 || len(want) != written || len(got) != len(want) {
		t.Fatalf("%d commits paged, %d laid out at once, %d written", len(got), len(want), written)
	}
	// the order of the pages is the order of one raw `git log`
	raw := strings.Fields(rawGit(t, r, "log", "--topo-order", "--format=%H", "--branches", "--remotes", "--tags", "HEAD"))
	if !slices.Equal(raw, hashesOf(paged)) {
		t.Errorf("the paged order is not the order of one `git log --topo-order` (%d against %d commits)", len(hashesOf(paged)), len(raw))
	}
	merges, crossing := 0, 0
	for i := range want {
		if got[i].Commit.Hash != want[i].Commit.Hash || !reflect.DeepEqual(got[i].layout, want[i].layout) || !reflect.DeepEqual(got[i].lanes, want[i].lanes) {
			t.Fatalf("row %d differs: %q (%+v) against %q (%+v)", i, got[i].lanes.text, got[i].layout, want[i].lanes.text, want[i].layout)
		}
		if len(want[i].Commit.Parents) > 1 {
			merges++
		}
		if (i == gitread.PageSize || i == 2*gitread.PageSize) && want[i].layout.Width > 1 {
			crossing++
		}
	}
	if merges < 20 {
		t.Errorf("only %d merges: the history does not exercise the lanes", merges)
	}
	if crossing == 0 {
		t.Error("no lane is open at the first row of a later page: the boundary is not exercised")
	}
	_, wholeState := layoutRows(all, gitgraph.LaneState{})
	if !reflect.DeepEqual(paged.paging.lanes, wholeState) {
		t.Errorf("the lanes left open differ: %v against %v", paged.paging.lanes.Pending(), wholeState.Pending())
	}
	if a, b := paged.graph.Table().Columns(), whole.graph.Table().Columns(); !reflect.DeepEqual(a, b) {
		t.Errorf("the columns differ:\n%+v\n%+v", a, b)
	}
	// the frames, text and colour, with the cursor on and around each boundary
	for _, at := range []int{0, 1, 498, 499, 500, 501, 502, 998, 999, 1000, 1001, len(want) - 1} {
		paged.graph.SetCursor(at)
		whole.graph.SetCursor(at)
		if a, b := paged.graph.View(), whole.graph.View(); a != b {
			t.Errorf("the frame with the cursor on row %d differs", at)
		}
	}
}

// mustCmd presses a key and returns its Cmd, keeping the model the key produced in *m.
func mustCmd(t *testing.T, m *Model, key string) tea.Cmd {
	t.Helper()
	var cmd tea.Cmd
	*m, cmd = press(t, *m, key)
	return cmd
}

// AC 1: the page is asked for when the cursor reaches the last row, with the cursor of the page
// before, the activity says so, and the answer is appended without moving the selection: the
// same row index, the same commit under the cursor, the same window.
func TestTheNextPageIsAppendedWithoutMovingTheSelection(t *testing.T) {
	all := flatHistory(1200)
	var calls atomic.Int64
	m := pagedView(t, all, 500, &calls)
	calls.Store(0)
	if len(m.graph.Items()) != 500 || !m.page.More {
		t.Fatalf("%d rows, more %v", len(m.graph.Items()), m.page.More)
	}

	// up to the row before the last: nothing is read
	m, cmd := press(t, m, "end")
	if cmd == nil {
		t.Fatal("reaching the last row reads nothing")
	}
	if st := m.status(); !st.Activity || st.Text != noteReadingMore {
		t.Errorf("status while the page is read: %+v", st)
	}
	if !m.WantsBlink() {
		t.Error("the dot of the footer would not blink")
	}
	index, hash, offset := m.graph.Cursor(), mustSelected(t, m).Commit.Hash, m.graph.Offset()
	if index != 499 || offset != 499-m.graph.Table().Height()+1 {
		t.Fatalf("cursor %d, window at %d", index, offset)
	}
	// pressing again while the page is read starts nothing more
	if _, again := press(t, m, "down"); again != nil {
		t.Error("a second read starts while one is under way")
	}

	m = drive(t, m, cmd)
	if got := len(m.graph.Items()); got != 1000 {
		t.Fatalf("%d rows after the second page", got)
	}
	if m.graph.Cursor() != index || mustSelected(t, m).Commit.Hash != hash || m.graph.Offset() != offset {
		t.Errorf("the selection moved: row %d, %q, window %d, was %d, %q, %d", m.graph.Cursor(), mustSelected(t, m).Commit.Hash, m.graph.Offset(), index, hash, offset)
	}
	if st := m.status(); st.Activity {
		t.Errorf("the dot stays after the answer: %+v", st)
	}
	if calls.Load() != 1 {
		t.Errorf("%d reads for one page", calls.Load())
	}

	// the cursor walks on into the new rows, and the last of them reads the third page
	for range 499 {
		m, _ = press(t, m, "down")
	}
	if calls.Load() != 1 {
		t.Fatalf("a read started before the last row: %d", calls.Load())
	}
	m = pressed(t, m, "down")
	if got := len(m.graph.Items()); got != 1200 || calls.Load() != 2 || m.page.More {
		t.Fatalf("%d rows, %d reads, more %v", got, calls.Load(), m.page.More)
	}
	if want := hashesOf(m); want[0] != all[0].Hash || want[1199] != all[1199].Hash {
		t.Error("the rows are not the history, in order")
	}
}

func mustSelected(t *testing.T, m Model) commitRow {
	t.Helper()
	row, ok := m.graph.Selected()
	if !ok {
		t.Fatal("nothing is selected")
	}
	return row
}

// A reference that answers after the page was appended still labels the rows of every page.
func TestTheReferencesLabelTheRowsOfEveryPage(t *testing.T) {
	all := flatHistory(30)
	m := pagedView(t, all, 10, nil)
	m = pressed(t, m, "end")
	if len(m.graph.Items()) != 20 {
		t.Fatalf("%d rows", len(m.graph.Items()))
	}
	late := all[15].Hash // on the second page
	m, _ = feed(t, m, RefsReadMsg{gen: m.gen, Refs: gitread.RefList{Tags: []gitread.Ref{{Kind: gitread.RefTag, Name: "v1", Commit: late}}}})
	if got := rowOf(t, m, late).refs; got != "tag: v1" {
		t.Errorf("the commit of the second page shows %q", got)
	}
	// and the lanes of every row were kept by it
	m = pressed(t, m, "end")
	m, _ = feed(t, m, RefsReadMsg{gen: m.gen, Refs: gitread.RefList{Tags: []gitread.Ref{{Kind: gitread.RefTag, Name: "v2", Commit: all[25].Hash}}}})
	if got := rowOf(t, m, all[25].Hash).refs; got != "tag: v2" {
		t.Errorf("the commit of the third page shows %q", got)
	}
}

// Drawing the rows again for a new window draws every page, from the layout the rows hold.
func TestAResizeDrawsEveryLoadedRowAgain(t *testing.T) {
	// two lanes open from the first page to the second: a branch and the line it leaves
	all := []gitread.Commit{
		{Hash: h40('f'), Parents: []string{h40('e')}},
		{Hash: h40('e'), Parents: []string{h40('d'), h40('b')}},
		{Hash: h40('d'), Parents: []string{h40('c')}},
		{Hash: h40('c'), Parents: []string{h40('a')}},
		{Hash: h40('b'), Parents: []string{h40('a')}},
		{Hash: h40('a')},
	}
	m := pagedView(t, all, 3, nil)
	m = pressed(t, m, "end")
	if len(m.graph.Items()) != 6 {
		t.Fatalf("%d rows", len(m.graph.Items()))
	}
	before := graphCells(m)
	m, _ = feed(t, m, tea.WindowSizeMsg{Width: 40, Height: 30}) // too narrow for the lanes at 100 cells? the budget drops
	m, _ = feed(t, m, tea.WindowSizeMsg{Width: testWidth, Height: testHeight})
	if after := graphCells(m); !reflect.DeepEqual(before, after) {
		t.Errorf("the rows changed with a resize and back: %v then %v", before, after)
	}
	for i, r := range m.graph.Items() {
		if r.lanes.text == "" {
			t.Errorf("row %d has no drawing", i)
		}
	}
}

func h40(c byte) string { return strings.Repeat(string(c), 40) }

// AC 4: at the real end of the history nothing more is read and the footer says so once the user
// goes past it; at the cap of rows it says to use a terminal; neither starts a read.
func TestTheEndOfTheHistoryAndTheCapStartNoRead(t *testing.T) {
	cases := []struct {
		name  string
		total int
		cap   int
		note  string
	}{
		{"the end", 26, 0, noteHistoryEnd},
		{"the cap", 45, 30, noteHistoryCapped},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := gitrepo.New(t)
			tree := rawGit(t, r, "write-tree")
			parent := r.Head()
			for i := 0; i < tc.total-3; i++ {
				parent = rawGit(t, r, "commit-tree", tree, "-p", parent, "-m", "commit "+strconv.Itoa(i))
			}
			rawGit(t, r, "update-ref", "refs/heads/main", parent)
			rawGit(t, r, "reset", "-q", "--hard", "main")

			isolate(t)
			var calls atomic.Int64
			m := sized(New(r.Root))
			base := m.reads.commits
			m.reads.commits = func(ctx context.Context, repo string, req gitread.CommitsRequest) (gitread.CommitPage, error) {
				calls.Add(1)
				req.PageSize = 10
				if tc.cap > 0 {
					req.MaxCommits = tc.cap
				}
				return base(ctx, repo, req)
			}
			m = drive(t, m, m.Init())
			for m.page.More {
				m = pressed(t, m, "end")
			}
			wantRows := tc.total
			if tc.cap > 0 {
				wantRows = tc.cap
			}
			if got := len(m.graph.Items()); got != wantRows {
				t.Fatalf("%d rows, want %d", got, wantRows)
			}
			reads := calls.Load()
			if st, _ := statusOf(m); tc.note == noteHistoryEnd && strings.Contains(st, noteHistoryEnd) {
				t.Errorf("the footer says %q before the user went past the end", st)
			}
			m = pressed(t, m, "end")
			for range 4 {
				m = pressed(t, m, "pgdown")
				m = pressed(t, m, "down")
			}
			if calls.Load() != reads {
				t.Errorf("%d reads after the end, %d before", calls.Load(), reads)
			}
			if st, _ := statusOf(m); !strings.Contains(st, tc.note) {
				t.Errorf("the footer says %q, want %q", st, tc.note)
			}
			if tc.note == noteHistoryEnd {
				// the sentence goes when the cursor moves off the last row
				m = pressed(t, m, "up")
				if st, _ := statusOf(m); strings.Contains(st, noteHistoryEnd) {
					t.Errorf("the footer still says %q", st)
				}
			}
		})
	}
}

// AC 1: an answer that is not the current request of the current generation is dropped, whatever
// it holds: an older generation, an older request, a cursor the request was not made from.
func TestAStaleAnswerIsIgnored(t *testing.T) {
	all := flatHistory(30)
	m := pagedView(t, all, 10, nil)
	m, cmd := press(t, m, "end")
	if cmd == nil {
		t.Fatal("no read")
	}
	msgs := testutil.Msgs(cmd)
	if len(msgs) != 1 {
		t.Fatalf("%d messages", len(msgs))
	}
	good, ok := msgs[0].(MoreCommitsReadMsg)
	if !ok {
		t.Fatalf("%T", msgs[0])
	}
	for name, mutate := range map[string]func(MoreCommitsReadMsg) MoreCommitsReadMsg{
		"an older generation": func(x MoreCommitsReadMsg) MoreCommitsReadMsg { x.gen--; return x },
		"an older request":    func(x MoreCommitsReadMsg) MoreCommitsReadMsg { x.seq--; return x },
		"another cursor":      func(x MoreCommitsReadMsg) MoreCommitsReadMsg { x.From.Skip++; return x },
		"no generation":       func(x MoreCommitsReadMsg) MoreCommitsReadMsg { x.gen = 0; return x },
	} {
		got, _ := feed(t, m, mutate(good))
		if len(got.graph.Items()) != 10 || !got.paging.reading {
			t.Errorf("%s: %d rows, reading %v", name, len(got.graph.Items()), got.paging.reading)
		}
	}
	// an answer with no request under way
	idle := pagedView(t, all, 10, nil)
	if got, _ := feed(t, idle, good); len(got.graph.Items()) != 10 {
		t.Errorf("an unasked answer was taken: %d rows", len(got.graph.Items()))
	}
	// a refresh starts another generation, and the page of the old one is dropped
	again, _ := feed(t, m, shared.TerminalFocusMsg{Resume: true, Focused: true})
	if again.gen == good.gen {
		t.Fatal("a refresh kept the generation")
	}
	if got, _ := feed(t, again, good); got.paging.reading || len(got.graph.Items()) != 10 {
		t.Errorf("the page of the old generation was taken: %d rows", len(got.graph.Items()))
	}
	// the right one is taken
	m, _ = feed(t, m, good)
	if len(m.graph.Items()) != 20 {
		t.Errorf("%d rows", len(m.graph.Items()))
	}
}

// AC 5: ending the view ends the read of a page: the context it reads with is the generation's, so
// leaving with esc, the router dropping the view and a new generation all end it.
func TestLeavingTheViewEndsTheReadOfAPage(t *testing.T) {
	for name, end := range map[string]func(Model) Model{
		"esc": func(m Model) Model {
			_, cmd := press(t, m, "esc")
			if cmd == nil {
				t.Fatal("esc does nothing")
			}
			return m
		},
		"the router dropping the view": func(m Model) Model { m.Cancel(); return m },
	} {
		t.Run(name, func(t *testing.T) {
			all := flatHistory(30)
			m := pagedView(t, all, 10, nil)
			started := make(chan struct{})
			var once sync.Once
			m.reads.commits = func(ctx context.Context, _ string, _ gitread.CommitsRequest) (gitread.CommitPage, error) {
				once.Do(func() { close(started) })
				<-ctx.Done()
				return gitread.CommitPage{}, ctx.Err()
			}
			m, cmd := press(t, m, "end")
			done := make(chan tea.Msg, 1)
			go func() { done <- cmd() }()
			select {
			case <-started:
			case <-time.After(10 * time.Second):
				t.Fatal("the read did not start")
			}
			select {
			case <-done:
				t.Fatal("the read ended on its own")
			default:
			}
			m = end(m)
			var msg tea.Msg
			select {
			case msg = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("the read did not end when the view was left")
			}
			if !m.Cancelled() {
				t.Error("the context of the generation is not cancelled")
			}
			// the cancellation says nothing: no error in the footer, the rows as they were
			got, _ := feed(t, m, msg)
			if got.paging.reading || len(got.graph.Items()) != 10 || got.levelFail[levelIndex(got.level)] != nil {
				t.Errorf("reading %v, %d rows, failure %v", got.paging.reading, len(got.graph.Items()), got.levelFail)
			}
		})
	}
}

// AC 1: with the filter on no page is read, the footer says the filter covers what is loaded, and
// clearing the filter gives the reading back.
func TestNoPageIsReadWhileTheFilterIsOn(t *testing.T) {
	all := flatHistory(30)
	var calls atomic.Int64
	m := pagedView(t, all, 10, &calls)
	calls.Store(0)

	m, _ = press(t, m, "/")
	for _, msg := range testutil.Type("subject") {
		m, _ = feed(t, m, msg)
	}
	m, _ = press(t, m, "enter") // applied, the keyboard is the table's again
	if len(m.graph.Visible()) != 10 {
		t.Fatalf("the filter kept %d rows", len(m.graph.Visible()))
	}
	if st, _ := statusOf(m); !strings.Contains(st, noteFilterLoaded) {
		t.Errorf("the footer says %q", st)
	}
	for _, key := range []string{"end", "down", "pgdown", "down"} {
		var cmd tea.Cmd
		m, cmd = press(t, m, key)
		if cmd != nil {
			t.Fatalf("%s starts a read with the filter on", key)
		}
	}
	if calls.Load() != 0 || len(m.graph.Items()) != 10 {
		t.Errorf("%d reads, %d rows", calls.Load(), len(m.graph.Items()))
	}

	// clear the filter: the keyboard goes to it, esc empties it
	m, _ = press(t, m, "/")
	m, _ = press(t, m, "esc")
	if st, _ := statusOf(m); strings.Contains(st, noteFilterLoaded) {
		t.Errorf("the footer still says %q", st)
	}
	m, cmd := press(t, m, "end")
	if cmd == nil {
		t.Fatal("the last row reads nothing once the filter is gone")
	}
	m = drive(t, m, cmd)
	if calls.Load() != 1 || len(m.graph.Items()) != 20 {
		t.Errorf("%d reads, %d rows", calls.Load(), len(m.graph.Items()))
	}
}

// A page that was under way when the filter was typed is appended, and the cursor stays on its
// commit.
func TestAPageThatArrivesWithTheFilterOnKeepsTheCursorOnItsCommit(t *testing.T) {
	all := flatHistory(30)
	m := pagedView(t, all, 10, nil)
	m, cmd := press(t, m, "end")
	m, _ = press(t, m, "/")
	for _, msg := range testutil.Type("subject 2") { // the commits 2, 20 to 29
		m, _ = feed(t, m, msg)
	}
	hash := mustSelected(t, m).Commit.Hash
	m = drive(t, m, cmd)
	if len(m.graph.Items()) != 20 {
		t.Fatalf("%d rows", len(m.graph.Items()))
	}
	if got := mustSelected(t, m).Commit.Hash; got != hash {
		t.Errorf("the cursor moved to %q from %q", got, hash)
	}
}

// A page that fails keeps the rows, says so, and the next move onto the last row asks again.
func TestAFailedPageKeepsTheRowsAndIsAskedAgain(t *testing.T) {
	all := flatHistory(30)
	var failed atomic.Int64
	m := pagedView(t, all, 10, nil)
	good := m.reads.commits
	fail := true
	m.reads.commits = func(ctx context.Context, repo string, req gitread.CommitsRequest) (gitread.CommitPage, error) {
		if fail {
			failed.Add(1)
			return gitread.CommitPage{}, gitread.ErrUnexpectedOutput
		}
		return good(ctx, repo, req)
	}
	m = pressed(t, m, "end")
	if len(m.graph.Items()) != 10 || m.paging.reading {
		t.Fatalf("%d rows, reading %v", len(m.graph.Items()), m.paging.reading)
	}
	if st, level := statusOf(m); !strings.Contains(st, "Cannot read more commits") || level != components.LevelError {
		t.Errorf("the footer says %q", st)
	}
	fail = false
	m = pressed(t, m, "down")
	if len(m.graph.Items()) != 20 || failed.Load() != 1 {
		t.Errorf("%d rows, %d failed reads", len(m.graph.Items()), failed.Load())
	}
	if st, _ := statusOf(m); strings.Contains(st, "Cannot read") {
		t.Errorf("the footer still says %q", st)
	}
}

// AC 3: a reference that moved between two pages makes the next page stale. The view reads again
// from the start, with the lanes empty, the references and HEAD too; it says so, shows only the new
// first page with no commit twice, and keeps the cursor on its commit when that commit is still
// there, else on the first row.
func TestAFetchBetweenTwoPagesReloadsFromTheStart(t *testing.T) {
	for _, tc := range []struct {
		name string
		// up is how many rows the cursor moves up while the page is read
		up        int
		wantIndex func(oldIndex int) int
	}{
		{"the commit is still in the first page", 16, func(old int) int { return old + 1 }},
		{"the commit is gone from the first page", 0, func(int) int { return 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := gitrepo.WithRemotes(t)
			tree := rawGit(t, r, "write-tree")
			parent := r.Head()
			for i := 0; i < 40; i++ {
				parent = rawGit(t, r, "commit-tree", tree, "-p", parent, "-m", "commit "+strconv.Itoa(i))
			}
			rawGit(t, r, "update-ref", "refs/heads/main", parent)
			rawGit(t, r, "reset", "-q", "--hard", "main")

			isolate(t)
			var logs, refs, heads atomic.Int64
			m := sized(New(r.Root))
			baseLog, baseRefs, baseHead := m.reads.commits, m.reads.refs, m.reads.head
			m.reads.commits = func(ctx context.Context, repo string, req gitread.CommitsRequest) (gitread.CommitPage, error) {
				logs.Add(1)
				req.PageSize = 20
				return baseLog(ctx, repo, req)
			}
			m.reads.refs = func(ctx context.Context, repo string, req gitread.RefsRequest) (gitread.RefList, error) {
				refs.Add(1)
				return baseRefs(ctx, repo, req)
			}
			m.reads.head = func(ctx context.Context, repo string) (gitread.HeadInfo, error) {
				heads.Add(1)
				return baseHead(ctx, repo)
			}
			m = drive(t, m, m.Init())
			if len(m.graph.Items()) != 20 || refs.Load() != 1 || heads.Load() != 1 {
				t.Fatalf("%d rows, %d reference reads, %d HEAD reads", len(m.graph.Items()), refs.Load(), heads.Load())
			}
			oldTip := m.graph.Items()[0].Commit.Hash

			// the page is asked for ...
			m, cmd := press(t, m, "end")
			if cmd == nil {
				t.Fatal("no read of the next page")
			}
			for range tc.up {
				m, _ = press(t, m, "up")
			}
			kept := mustSelected(t, m).Commit.Hash
			oldIndex := m.graph.Cursor()
			// ... and a fetch moves a remote branch to a new tip before it is answered
			newTip := rawGit(t, r, "commit-tree", tree, "-p", oldTip, "-m", "fetched")
			rawGit(t, r, "update-ref", "refs/remotes/origin/main", newTip)

			m = driveKeepingFooter(t, m, cmd)

			items := m.graph.Items()
			if len(items) != 20 || items[0].Commit.Hash != newTip {
				t.Fatalf("%d rows, the first is %q, want the new tip", len(items), items[0].Commit.Hash)
			}
			seen := map[string]bool{}
			for _, row := range items {
				if seen[row.Commit.Hash] {
					t.Fatalf("%q is listed twice", row.Commit.Hash)
				}
				seen[row.Commit.Hash] = true
			}
			if _, lanes := layoutRows(commitsOf(items), gitgraph.LaneState{}); !reflect.DeepEqual(m.paging.lanes, lanes) {
				t.Errorf("the lanes are not those of the new first page alone: %v", m.paging.lanes.Pending())
			}
			if logs.Load() != 3 || refs.Load() != 2 || heads.Load() != 2 {
				t.Errorf("%d page reads, %d reference reads, %d HEAD reads: the references and HEAD are read again with the first page", logs.Load(), refs.Load(), heads.Load())
			}
			if got := m.graph.Cursor(); got != tc.wantIndex(oldIndex) {
				t.Errorf("the cursor is on row %d, want %d", got, tc.wantIndex(oldIndex))
			}
			if tc.up > 0 && mustSelected(t, m).Commit.Hash != kept {
				t.Errorf("the cursor left its commit")
			}
			if !strings.Contains(footerText(m), noteHistoryChanged) {
				t.Errorf("the footer says %q", footerText(m))
			}
			if got := rowOf(t, m, newTip).refs; !strings.Contains(got, "origin/main") {
				t.Errorf("the new tip shows %q: the references were not read again", got)
			}
			// the paging goes on from the new first page
			if !m.page.More || m.paging.next.Skip != 20 || m.paging.reading {
				t.Errorf("paging %+v, page %+v", m.paging.next, m.page)
			}
			m = pressed(t, m, "end")
			if len(m.graph.Items()) != 40 {
				t.Errorf("%d rows after the next page of the new history", len(m.graph.Items()))
			}
		})
	}
}

// A history that shrank under the cursor is the same refusal and the same reload.
func TestAHistoryThatShrankReloadsToo(t *testing.T) {
	r := gitrepo.New(t)
	tree := rawGit(t, r, "write-tree")
	parent := r.Head()
	hashes := []string{parent}
	for i := 0; i < 40; i++ {
		parent = rawGit(t, r, "commit-tree", tree, "-p", parent, "-m", "commit "+strconv.Itoa(i))
		hashes = append(hashes, parent)
	}
	rawGit(t, r, "update-ref", "refs/heads/main", parent)
	rawGit(t, r, "reset", "-q", "--hard", "main")

	isolate(t)
	m := sized(New(r.Root))
	base := m.reads.commits
	m.reads.commits = func(ctx context.Context, repo string, req gitread.CommitsRequest) (gitread.CommitPage, error) {
		req.PageSize = 20
		return base(ctx, repo, req)
	}
	m = drive(t, m, m.Init())
	m, cmd := press(t, m, "end")
	rawGit(t, r, "update-ref", "refs/heads/main", hashes[len(hashes)-12]) // 11 commits gone
	left, _ := strconv.Atoi(rawGit(t, r, "rev-list", "--count", "main"))
	m = driveKeepingFooter(t, m, cmd)
	if len(m.graph.Items()) != 20 || !m.page.More {
		t.Fatalf("%d rows, more %v", len(m.graph.Items()), m.page.More)
	}
	if !strings.Contains(footerText(m), noteHistoryChanged) {
		t.Errorf("the footer says %q", footerText(m))
	}
	m = pressed(t, m, "end")
	if len(m.graph.Items()) != left || m.page.More {
		t.Errorf("%d rows after the next page of the shorter history of %d, more %v", len(m.graph.Items()), left, m.page.More)
	}
}

// driveKeepingFooter is drive that leaves the expiry of a footer message unfed, so that the
// message a step posted is still there to read.
func driveKeepingFooter(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	queue := []tea.Cmd{cmd}
	for steps := 0; len(queue) > 0; steps++ {
		if steps > 200 {
			t.Fatal("the view keeps returning commands")
		}
		c := queue[0]
		queue = queue[1:]
		for _, msg := range testutil.Msgs(c) {
			switch msg.(type) {
			case LeaveMsg, components.ClearFooterMsg:
				continue
			}
			var next tea.Cmd
			m, next = feed(t, m, msg)
			queue = append(queue, next)
		}
	}
	return m
}

func commitsOf(rows []commitRow) []gitread.Commit {
	out := make([]gitread.Commit, len(rows))
	for i, r := range rows {
		out[i] = r.Commit
	}
	return out
}

// Opening the view still reads the first page only: no later page is read on demand's account.
func TestOpeningReadsOnlyTheFirstPage(t *testing.T) {
	all := flatHistory(30)
	var calls atomic.Int64
	m := pagedView(t, all, 10, &calls)
	if calls.Load() != 1 { // pagedView's own read of the first page
		t.Fatalf("%d reads", calls.Load())
	}
	m = pressed(t, m, "up")
	m = pressed(t, m, "pgup")
	m = pressed(t, m, "home")
	if calls.Load() != 1 {
		t.Errorf("moving up read %d times", calls.Load()-1)
	}
	_ = m
}

// BenchmarkAppendingTenPages measures what the view does to read ten pages of 500 commits one after
// the other, as the user would by going down: the layout from the kept lanes, the rows with their
// labels and drawing, the table's own rebuild and measure, and one frame at the end. The commits are
// laid out from a synthetic history with realistic subjects. It asserts nothing: the figures are
// the live heap after the ten pages (HeapAlloc after a collection, less what the process held
// before), the time per page on average, and the time of the tenth append alone (the table rebuilds
// every row it holds, so an append costs more the more rows there are).
//
//	go test ./internal/ui/gitgraph/gitview -run '^$' -bench AppendingTenPages -benchmem -count=5
func BenchmarkAppendingTenPages(b *testing.B) {
	const pages = 10
	for _, branches := range []int{2, 10, 40} {
		b.Run(fmt.Sprintf("branches=%d", branches), func(b *testing.B) {
			history := synthHistory(b, pages*gitread.PageSize, branches)
			commits := realisticCommits(history)
			var held *Model
			var heap uint64
			var last time.Duration
			b.ReportAllocs()
			for b.Loop() {
				isolateBench(b)
				var before runtime.MemStats
				runtime.GC()
				runtime.ReadMemStats(&before)

				m := sized(New("/repo"))
				next, _ := m.Update(enteredMsg{})
				m = next.(Model)
				read := serveHistory(commits, gitread.PageSize, nil)
				page, _ := read(context.Background(), "", gitread.CommitsRequest{})
				m.setCommits(page)
				for p := 1; p < pages; p++ {
					m.paging.reading, m.paging.seq = true, m.paging.seq+1
					page, _ = read(context.Background(), "", gitread.CommitsRequest{Cursor: m.paging.next})
					start := time.Now()
					m.appendCommits(page)
					if p == pages-1 {
						last += time.Since(start)
					}
					m.paging.reading = false
				}
				_ = m.graph.View()

				var after runtime.MemStats
				runtime.GC()
				runtime.ReadMemStats(&after)
				heap = after.HeapAlloc - min(after.HeapAlloc, before.HeapAlloc)
				held = &m
			}
			if len(held.graph.Items()) != pages*gitread.PageSize {
				b.Fatalf("%d rows", len(held.graph.Items()))
			}
			b.ReportMetric(float64(heap)/(1<<20), "heap-MB")
			b.ReportMetric(float64(last.Nanoseconds())/float64(b.N)/1e6, "ms/tenth-page")
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/pages/1e6, "ms/page")
			runtime.KeepAlive(held)
		})
	}
}

// isolateBench is isolate for a benchmark: the footer timers are not armed by anything it does.
func isolateBench(b *testing.B) {
	b.Helper()
	b.Setenv("HOME", b.TempDir())
}

// realisticCommits gives a history the text of real ones: conventional subjects of different
// lengths, a few authors, dates spread over years.
func realisticCommits(history []gitgraph.Commit) []gitread.Commit {
	kinds := []string{"feat", "fix", "refactor", "docs", "test", "chore", "perf", "ci"}
	areas := []string{"parser", "scheduler", "auth", "cache", "ui/table", "config", "network", "storage", "viewer", "export"}
	verbs := []string{"handle", "avoid", "report", "keep", "drop", "rename", "bound", "retry", "validate", "wire"}
	nouns := []string{"empty input", "the second page", "a stale cursor", "long names", "the selected row", "timeouts", "a closed pipe", "unicode widths", "the last record", "an unborn branch"}
	authors := []string{"Ada Lovelace", "Grace Hopper", "Linus Torvalds", "Margaret Hamilton", "Ken Thompson", "Barbara Liskov"}
	out := make([]gitread.Commit, len(history))
	now := time.Now()
	for i, c := range history {
		subject := fmt.Sprintf("%s(%s): %s %s", kinds[i%len(kinds)], areas[(i/3)%len(areas)], verbs[(i/7)%len(verbs)], nouns[(i/11)%len(nouns)])
		if i%9 == 0 {
			subject += " when the working tree has more than a few thousand changed files (#" + strconv.Itoa(1000+i) + ")"
		}
		out[i] = gitread.Commit{
			Hash: c.Hash, Parents: c.Parents, Subject: subject, Author: authors[i%len(authors)],
			Time: now.Add(-time.Duration(i) * 7 * time.Hour),
		}
	}
	return out
}

// A page with no commit adds nothing and leaves the cursor of the rows shown where it was: the next
// read does not start over from the first page.
func TestAnEmptyPageKeepsTheCursorOfTheRowsShown(t *testing.T) {
	all := flatHistory(30)
	m := pagedView(t, all, 10, nil)
	next := m.paging.next
	var from []gitread.Cursor
	m.reads.commits = func(_ context.Context, _ string, req gitread.CommitsRequest) (gitread.CommitPage, error) {
		from = append(from, req.Cursor)
		return gitread.CommitPage{More: true}, nil
	}
	m = pressed(t, m, "end")
	if len(m.graph.Items()) != 10 || m.paging.next != next {
		t.Fatalf("%d rows, cursor %+v, want %+v", len(m.graph.Items()), m.paging.next, next)
	}
	m = pressed(t, m, "down")
	if len(from) != 2 || from[0] != next || from[1] != next {
		t.Errorf("the pages were asked from %+v, want %+v twice", from, next)
	}
}
