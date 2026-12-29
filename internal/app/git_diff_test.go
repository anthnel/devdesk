package app

import (
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/gitgraph/gitview"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	uiviewer "github.com/anthnel/devdesk/internal/ui/viewer"
	"github.com/anthnel/devdesk/internal/ui/workspaces"
)

// GG-19: enter in the git view opens the diff in the viewer the router keeps, esc there comes back
// to the same level and row of the same view, and nothing is read again on the way back.

func TestADiffOpensInTheViewerAndEscComesBackToTheSameRow(t *testing.T) {
	old := gitview.SwapStatusSlowAfterForTest(time.Millisecond)
	t.Cleanup(func() { gitview.SwapStatusSlowAfterForTest(old) })
	r := gitrepo.New(t)
	r.CommitFile("src/c.txt", "the third file\n", "adds c")
	r.CommitFile("src/d.txt", "the fourth file\n", "adds d")

	a := router(t, &bareView{})
	_, cmd := a.Update(workspaces.OpenGitGraphMsg{Repo: r.Root})
	pump(t, a, cmd)
	pump(t, a, feedKey(t, a, testutil.Key("down"))) // the second commit

	var reads atomic.Int64
	var observed []gitread.Event
	stop := gitread.Observe(func(e gitread.Event) {
		if e.Done {
			observed = append(observed, e)
		}
		reads.Add(1)
	})
	defer stop()

	// enter lists the files of the commit (one command), a second enter on its first row, which stands for
	// the whole commit, opens the diff: the router puts the viewer on screen, with the git view as its origin
	pump(t, a, feedKey(t, a, testutil.Key("enter")))
	if a.currentView != command.ViewGit {
		t.Fatalf("enter on a commit left the git view for %q", a.currentView)
	}
	if len(observed) != 1 {
		t.Errorf("the list of the files started %d git commands, want 1", len(observed))
	}
	observed = nil
	pump(t, a, feedKey(t, a, testutil.Key("enter")))
	if a.currentView != command.ViewViewer {
		t.Fatalf("current view = %q, want the viewer", a.currentView)
	}
	v, ok := a.views[command.ViewViewer].(uiviewer.Model)
	if !ok || v.OriginView != command.ViewGit {
		t.Fatalf("the viewer holds %T with origin %q", a.views[command.ViewViewer], v.OriginView)
	}
	screen := ansi.Strip(v.Render())
	// 180 cells: the diff is in two columns, so the added line reads `+ the third file` on the right
	if !strings.Contains(screen, "src/c.txt") || !strings.Contains(screen, "+ the third file") {
		t.Errorf("the second commit's diff is not on screen:\n%s", screen)
	}
	if got := ansi.Strip(v.RenderFooter(120)); !strings.Contains(got, "External diff and textconv are disabled") {
		t.Errorf("the viewer's footer says %q", got)
	}
	if len(observed) != 1 {
		t.Errorf("a diff started %d git commands, want 1", len(observed))
	}

	// esc: the git view is on screen again, on the list of the files of that commit, and read nothing
	before := reads.Load()
	pump(t, a, feedKey(t, a, testutil.Key("esc")))
	if a.currentView != command.ViewGit {
		t.Fatalf("current view = %q, want the git view", a.currentView)
	}
	if reads.Load() != before {
		t.Errorf("coming back from a diff made %d reads", reads.Load()-before)
	}
	held := a.views[command.ViewGit].(gitview.Model)
	if held.Level() != keymap.GitGraph {
		t.Errorf("back at %s", held.Level())
	}
	if hash, selected, ok := held.CommitFiles(); !ok || selected != "" || hash == "" {
		t.Errorf("the files of the commit are not on screen as they were left: %q %q %v", hash, selected, ok)
	}
	got := ansi.Strip(held.Render())
	if !strings.Contains(got, "src/c.txt") || !strings.Contains(got, "All files") {
		t.Errorf("the list is not what it was:\n%s", got)
	}
	// esc once more closes the files and shows the commits on the commit that was open; a third leaves
	pump(t, a, feedKey(t, a, testutil.Key("esc")))
	held = a.views[command.ViewGit].(gitview.Model)
	if _, _, ok := held.CommitFiles(); ok || !strings.Contains(ansi.Strip(held.Render()), "adds c") {
		t.Errorf("esc did not go back to the commits:\n%s", ansi.Strip(held.Render()))
	}
}

// The diff of one file of a commit opens in the viewer and esc comes back to the list on that file, with
// nothing read again.
func TestTheDiffOfOneFileOfACommitComesBackToTheSameFile(t *testing.T) {
	old := gitview.SwapStatusSlowAfterForTest(time.Millisecond)
	t.Cleanup(func() { gitview.SwapStatusSlowAfterForTest(old) })
	r := gitrepo.New(t)
	r.WriteFile("src/c.txt", "the third file\n")
	r.WriteFile("src/d.txt", "the fourth file\n")
	r.Git("add", "-A")
	r.Git("commit", "-q", "-m", "adds c and d")

	// in two columns (180 cells) and in one (100): the text that is read is the layout's, the claim is the same
	for _, width := range []int{180, 100} {
		t.Run(strconv.Itoa(width), func(t *testing.T) {
			a := routerAt(t, &bareView{}, width, 40)
			_, cmd := a.Update(workspaces.OpenGitGraphMsg{Repo: r.Root})
			pump(t, a, cmd)
			pump(t, a, feedKey(t, a, testutil.Key("enter"))) // the files
			pump(t, a, feedKey(t, a, testutil.Key("down")))  // src/c.txt
			pump(t, a, feedKey(t, a, testutil.Key("down")))  // src/d.txt

			pump(t, a, feedKey(t, a, testutil.Key("enter")))
			v, ok := a.views[command.ViewViewer].(uiviewer.Model)
			if a.currentView != command.ViewViewer || !ok {
				t.Fatalf("current view = %q", a.currentView)
			}
			// the added line reads `+the fourth file` in one column and `+ the fourth file` in two; the
			// header of the only file is hidden, so the title is what names it
			screen := v.GetTitle() + "\n" + ansi.Strip(v.Render())
			if !strings.Contains(screen, "src/d.txt") || !strings.Contains(screen, "the fourth file") {
				t.Errorf("the diff of src/d.txt is not on screen:\n%s", screen)
			}
			for _, other := range []string{"the third file", "src/c.txt", "c.txt"} {
				if strings.Contains(screen, other) {
					t.Errorf("%q, which is another file of the commit, is on screen:\n%s", other, screen)
				}
			}

			var reads atomic.Int64
			stop := gitread.Observe(func(gitread.Event) { reads.Add(1) })
			defer stop()
			pump(t, a, feedKey(t, a, testutil.Key("esc")))
			held := a.views[command.ViewGit].(gitview.Model)
			if _, selected, ok := held.CommitFiles(); !ok || selected != "src/d.txt" {
				t.Errorf("back on %q (open %v), want src/d.txt", selected, ok)
			}
			if reads.Load() != 0 {
				t.Errorf("coming back made %d reads", reads.Load())
			}
		})
	}
}

// A diff that was asked for and not shown yet is stopped by esc, and the view that asked is still
// the one the router holds.
func TestEscInTheViewerBeforeTheDiffAnswersLeavesTheGitViewHeld(t *testing.T) {
	old := gitview.SwapStatusSlowAfterForTest(time.Millisecond)
	t.Cleanup(func() { gitview.SwapStatusSlowAfterForTest(old) })
	r := gitrepo.New(t)
	a := router(t, &bareView{})
	_, cmd := a.Update(workspaces.OpenGitGraphMsg{Repo: r.Root})
	pump(t, a, cmd)

	_, cmd = a.handleKeyMsg(testutil.Key("enter"))
	pump(t, a, cmd) // the files of the commit
	_, cmd = a.handleKeyMsg(testutil.Key("enter"))
	var request uiviewer.OpenRequestMsg
	for _, msg := range testutil.Msgs(cmd) {
		if m, ok := msg.(uiviewer.OpenRequestMsg); ok {
			request = m
		}
	}
	if request.Source == nil {
		t.Fatal("enter asked for no document")
	}
	a.Update(request) // the viewer is on screen; its load has not run
	if _, cmd = a.handleKeyMsg(testutil.Key("esc")); cmd == nil {
		t.Fatal("esc in the viewer did nothing")
	}
	var back tea.Msg
	for _, msg := range testutil.Msgs(cmd) {
		if m, ok := msg.(uiviewer.BackToOriginMsg); ok {
			back = m
		}
	}
	a.Update(back)
	if a.currentView != command.ViewGit {
		t.Errorf("current view = %q", a.currentView)
	}
	if _, held := a.views[command.ViewGit].(gitview.Model); !held {
		t.Error("the git view is not held")
	}
}

// GG-40: a diff opened from the git view is drawn in two columns from 120 cells, in the frame the
// router gives the viewer: its lines are the width of what is left once the borders are taken off, so
// the router does not wrap a row into two.
func TestADiffFromTheGitViewIsDrawnInTwoColumnsInTheRoutersFrame(t *testing.T) {
	old := gitview.SwapStatusSlowAfterForTest(time.Millisecond)
	t.Cleanup(func() { gitview.SwapStatusSlowAfterForTest(old) })
	r := gitrepo.New(t)
	line := func(head string) string {
		return head + " " + strings.Repeat("0123456789 abcdefghij klmnopqrst ", 3) + "\n"
	}
	r.CommitFile("a.txt", line("one")+line("two")+line("three"), "adds a")
	r.CommitFile("a.txt", line("one")+line("TWO")+line("three")+line("four"), "edits a")

	for _, tc := range []struct {
		width int
		split bool
	}{{130, true}, {120, true}, {119, false}} {
		a := routerAt(t, &bareView{}, tc.width, 30)
		_, cmd := a.Update(workspaces.OpenGitGraphMsg{Repo: r.Root})
		pump(t, a, cmd)
		pump(t, a, feedKey(t, a, testutil.Key("enter"))) // the files of the commit
		pump(t, a, feedKey(t, a, testutil.Key("enter"))) // the whole commit, its first row
		if a.currentView != command.ViewViewer {
			t.Fatalf("width %d: current view = %q", tc.width, a.currentView)
		}
		rows := strings.Split(a.renderBody(false), "\n")
		var edits, separators int
		for _, row := range rows {
			if w := ansi.StringWidth(row); w != tc.width {
				t.Fatalf("width %d: a row is %d cells: %q", tc.width, w, ansi.Strip(row))
			}
			plain := ansi.Strip(row)
			if strings.Contains(plain, "TWO") {
				edits++
			}
			if strings.Count(plain, "│") == 3 { // the two borders and the separator
				separators++
			}
		}
		if got := separators > 0; got != tc.split {
			t.Errorf("width %d: two columns = %v, want %v\n%s", tc.width, got, tc.split, ansi.Strip(strings.Join(rows, "\n")))
		}
		if edits != 1 {
			t.Errorf("width %d: the added line is on %d rows, want 1 (a row was wrapped)", tc.width, edits)
		}
		// the key that toggles it is in the header of the viewer
		v := a.views[command.ViewViewer].(uiviewer.Model)
		if !testutil.HasShortcut(v.GetShortcuts(), "d") {
			t.Errorf("width %d: d is not offered", tc.width)
		}
	}
}

// GG-42: the diff of one file of a commit opens with every line of the file, and `a` reads it again
// with the changed lines only, through the router, in two columns, with every row the width of the frame.
func TestTheDiffOfAFileOpensWholeAndAGoesToTheChangedLinesThroughTheRouter(t *testing.T) {
	old := gitview.SwapStatusSlowAfterForTest(time.Millisecond)
	t.Cleanup(func() { gitview.SwapStatusSlowAfterForTest(old) })
	r := gitrepo.New(t)
	body := func(changed string) string {
		var b strings.Builder
		for i := 1; i <= 60; i++ {
			if i == 30 {
				b.WriteString(changed + "\n")
				continue
			}
			b.WriteString("an unchanged line of the file number " + strconv.Itoa(i) + "\n")
		}
		return b.String()
	}
	r.CommitFile("a.txt", body("before"), "adds a")
	r.CommitFile("a.txt", body("after"), "edits a")

	a := routerAt(t, &bareView{}, 130, 30)
	_, cmd := a.Update(workspaces.OpenGitGraphMsg{Repo: r.Root})
	pump(t, a, cmd)
	pump(t, a, feedKey(t, a, testutil.Key("enter"))) // the files of the commit
	pump(t, a, feedKey(t, a, testutil.Key("down")))  // a.txt
	pump(t, a, feedKey(t, a, testutil.Key("enter"))) // its diff
	if a.currentView != command.ViewViewer {
		t.Fatalf("current view = %q", a.currentView)
	}
	check := func(want string, unchanged func(int) bool) {
		t.Helper()
		v := a.views[command.ViewViewer].(uiviewer.Model)
		if !testutil.ShortcutEnabled(v.GetShortcuts(), "a") {
			t.Errorf("%s: a is not offered", want)
		}
		screen := ansi.Strip(a.renderBody(false))
		if n := strings.Count(screen, "an unchanged line of the file"); !unchanged(n) {
			t.Errorf("%s: %d unchanged lines on screen\n%s", want, n, screen)
		}
		if !strings.Contains(screen, "after") || !strings.Contains(screen, "before") {
			t.Errorf("%s: the change is not on screen\n%s", want, screen)
		}
		for _, row := range strings.Split(a.renderBody(false), "\n") {
			if w := ansi.StringWidth(row); w != 130 {
				t.Fatalf("%s: a row is %d cells: %q", want, w, ansi.Strip(row))
			}
		}
	}
	// the whole file opens on its first changed line: the lines above it are scrolled off
	check("whole file", func(n int) bool { return n > 10 })
	pump(t, a, feedKey(t, a, testutil.Key("a")))
	check("changed lines", func(n int) bool { return n > 0 && n <= 14 }) // two columns draw a context line twice
}

// GG-43: in one column a cut line fits the router's frame: one screen line per diff line, the cut mark
// in the last cell, and `end` shows the last line.
func TestACutDiffLineTakesOneScreenLineInTheRoutersFrame(t *testing.T) {
	old := gitview.SwapStatusSlowAfterForTest(time.Millisecond)
	t.Cleanup(func() { gitview.SwapStatusSlowAfterForTest(old) })
	r := gitrepo.New(t)
	var body strings.Builder
	for i := 1; i <= 60; i++ {
		body.WriteString("row" + strconv.Itoa(100+i) + " " + strings.Repeat("0123456789", 15) + "\n")
	}
	r.CommitFile("a.txt", body.String(), "adds a")

	a := routerAt(t, &bareView{}, 100, 30)
	_, cmd := a.Update(workspaces.OpenGitGraphMsg{Repo: r.Root})
	pump(t, a, cmd)
	pump(t, a, feedKey(t, a, testutil.Key("enter"))) // the files of the commit
	pump(t, a, feedKey(t, a, testutil.Key("down")))  // a.txt
	pump(t, a, feedKey(t, a, testutil.Key("enter"))) // its diff
	if a.currentView != command.ViewViewer {
		t.Fatalf("current view = %q", a.currentView)
	}
	added := func() []string {
		t.Helper()
		var out []string
		for _, row := range strings.Split(a.renderBody(false), "\n") {
			if w := ansi.StringWidth(row); w != 100 {
				t.Fatalf("a row is %d cells: %q", w, ansi.Strip(row))
			}
			if plain := ansi.Strip(row); strings.Contains(plain, "+row") {
				out = append(out, plain)
			}
		}
		return out
	}
	rows := added()
	if len(rows) < 10 {
		t.Fatalf("%d added lines on screen:\n%s", len(rows), ansi.Strip(a.renderBody(false)))
	}
	for i, row := range rows {
		if !strings.Contains(row, "+row"+strconv.Itoa(101+i)+" ") || !strings.HasSuffix(row, "…│") {
			t.Errorf("row %d is not one cut line: %q", i, row)
		}
	}
	screen := strings.Split(ansi.Strip(a.renderBody(false)), "\n")
	for i, row := range screen[:len(screen)-1] {
		if strings.Contains(row, "+row101 ") && !strings.Contains(screen[i+1], "+row102 ") {
			t.Errorf("the line after %q is %q", row, screen[i+1])
		}
	}
	pump(t, a, feedKey(t, a, testutil.Key("end")))
	if rows = added(); len(rows) == 0 || !strings.Contains(rows[len(rows)-1], "+row160 ") {
		t.Errorf("end does not show the last line:\n%s", ansi.Strip(a.renderBody(false)))
	}
}

// GG-43: the sideways offset belongs to the document: the next diff opens at column 1.
func TestTheNextDiffOpensAtTheFirstColumn(t *testing.T) {
	old := gitview.SwapStatusSlowAfterForTest(time.Millisecond)
	t.Cleanup(func() { gitview.SwapStatusSlowAfterForTest(old) })
	r := gitrepo.New(t)
	long := strings.Repeat("0123456789", 20) + "\n"
	r.WriteFile("a.txt", long)
	r.WriteFile("b.txt", long)
	r.Git("add", "--", "a.txt", "b.txt")
	r.Git("commit", "-m", "two files")

	a := routerAt(t, &bareView{}, 100, 30)
	_, cmd := a.Update(workspaces.OpenGitGraphMsg{Repo: r.Root})
	pump(t, a, cmd)
	pump(t, a, feedKey(t, a, testutil.Key("enter"))) // the files of the commit
	pump(t, a, feedKey(t, a, testutil.Key("down")))  // a.txt
	footer := func() string {
		t.Helper()
		v, ok := a.views[command.ViewViewer].(uiviewer.Model)
		if !ok || a.currentView != command.ViewViewer {
			t.Fatalf("current view = %q, want the viewer", a.currentView)
		}
		return ansi.Strip(v.RenderFooter(100))
	}
	pump(t, a, feedKey(t, a, testutil.Key("enter")))
	pump(t, a, feedKey(t, a, testutil.Key("right")))
	if got := footer(); !strings.Contains(got, "columns 9-") {
		t.Fatalf("the first diff did not scroll: %q", got)
	}
	pump(t, a, feedKey(t, a, testutil.Key("esc")))
	pump(t, a, feedKey(t, a, testutil.Key("down"))) // b.txt
	pump(t, a, feedKey(t, a, testutil.Key("enter")))
	if got := footer(); !strings.Contains(got, "columns 1-") {
		t.Errorf("the next diff did not open at column 1: %q", got)
	}
}
