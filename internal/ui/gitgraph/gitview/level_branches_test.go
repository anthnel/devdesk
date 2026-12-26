package gitview

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// The Branches level lists the local branches, the remote branches and the tags, each with the
// commit it points at, and acts on none of them.

// refRowNamed is the row of the Branches table for a reference.
func refRowNamed(t *testing.T, m Model, kind gitread.RefKind, name string) refRow {
	t.Helper()
	for _, r := range m.branches.Items() {
		if r.Ref.Kind == kind && r.Ref.Name == name {
			return r
		}
	}
	t.Fatalf("no reference %q of kind %d in the table", name, kind)
	return refRow{}
}

// branchesRepo is a repository with the references of every shape the level shows: main one
// commit ahead of origin/main, a branch behind it, one that is both, a tag of each kind on an
// older commit and a remote branch nothing matches.
func branchesRepo(t *testing.T) (r *gitrepo.Repo, old string) {
	t.Helper()
	r = gitrepo.WithRemotes(t)
	old = r.Head()
	rawGit(t, r, "tag", "light", old)
	rawGit(t, r, "tag", "-a", "-m", "annotated", "ann", old)
	r.CommitFile("ahead.txt", "x\n", "ahead")
	tree := rawGit(t, r, "rev-parse", old+"^{tree}")
	diverged := rawGit(t, r, "commit-tree", tree, "-p", old, "-m", "own commit")
	rawGit(t, r, "update-ref", "refs/heads/behind", old)
	rawGit(t, r, "update-ref", "refs/heads/both", diverged)
	rawGit(t, r, "update-ref", "refs/heads/loner", old)
	rawGit(t, r, "branch", "--set-upstream-to=main", "behind")
	rawGit(t, r, "branch", "--set-upstream-to=main", "both")
	rawGit(t, r, "update-ref", "refs/remotes/origin/feature-x", old)
	rawGit(t, r, "update-ref", "refs/remotes/team/fork/main", old)
	rawGit(t, r, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	return r, old
}

func TestBranchesShowTheTipTheUpstreamAndHowFarEachBranchIs(t *testing.T) {
	r, old := branchesRepo(t)
	head := r.Head()
	m := onLevel(t, opened(t, r.Root), keymap.GitBranches)

	for name, want := range map[string]struct{ commit, upstream, tracking string }{
		"main":   {shortHash(head), "origin/main", "⇡1 ⇣0"},
		"behind": {shortHash(old), "main", "⇡0 ⇣1"},
		"both":   {"", "main", "⇡1 ⇣1"},
		"loner":  {shortHash(old), "", ""},
	} {
		row := refRowNamed(t, m, gitread.RefBranch, name)
		if want.commit != "" && row.commit != want.commit {
			t.Errorf("%s: commit %q, want %q", name, row.commit, want.commit)
		}
		if row.upstream != want.upstream || row.tracking != want.tracking {
			t.Errorf("%s: upstream %q tracking %q, want %q and %q", name, row.upstream, row.tracking, want.upstream, want.tracking)
		}
	}
	if !refRowNamed(t, m, gitread.RefBranch, "main").Ref.Current {
		t.Error("the branch that is checked out is not marked")
	}
	for _, row := range m.branches.Items() {
		if row.Ref.Kind == gitread.RefBranch && row.Ref.Name != "main" && row.Ref.Current {
			t.Errorf("%s is marked as the current branch too", row.name)
		}
	}

	// the same facts, on the screen, in plain text
	out := ansi.Strip(m.Render())
	for _, want := range []string{"⇡1 ⇣0", "⇡0 ⇣1", "⇡1 ⇣1", "origin/main", "Tracking", "Upstream"} {
		if !strings.Contains(out, want) {
			t.Errorf("the screen does not show %q:\n%s", want, out)
		}
	}
}

func TestBranchesShowAnUpstreamThatIsGone(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	rawGit(t, r, "update-ref", "-d", "refs/remotes/origin/main")
	m := onLevel(t, opened(t, r.Root), keymap.GitBranches)
	row := refRowNamed(t, m, gitread.RefBranch, "main")
	if row.upstream != "origin/main" || row.tracking != trackedGone {
		t.Errorf("main: upstream %q tracking %q, want origin/main and %q", row.upstream, row.tracking, trackedGone)
	}
}

// Both kinds of tag are shown with the commit they point at: an annotated tag is read through to
// its commit, so its own object never takes the place of it.
func TestBothKindsOfTagShowTheCommitTheyPointAt(t *testing.T) {
	r, old := branchesRepo(t)
	m := onLevel(t, opened(t, r.Root), keymap.GitBranches)

	ann := refRowNamed(t, m, gitread.RefTag, "ann")
	light := refRowNamed(t, m, gitread.RefTag, "light")
	if ann.commit != shortHash(old) || light.commit != shortHash(old) {
		t.Errorf("tags show %q and %q, want %q for both", ann.commit, light.commit, shortHash(old))
	}
	if !ann.Ref.Annotated || ann.Ref.Target == old || shortHash(ann.Ref.Target) == ann.commit {
		t.Errorf("the annotated tag is not told from its commit: %+v", ann.Ref)
	}
	if ann.tracking != "" || light.tracking != "" || ann.upstream != "" {
		t.Errorf("a tag has an upstream or a tracking cell: %+v %+v", ann, light)
	}
}

func TestATagOfATreeEndsAtNoCommit(t *testing.T) {
	r := gitrepo.New(t)
	tree := rawGit(t, r, "rev-parse", "HEAD^{tree}")
	rawGit(t, r, "tag", "-a", "-m", "a tree", "treetag", tree)
	m := onLevel(t, opened(t, r.Root), keymap.GitBranches)
	if row := refRowNamed(t, m, gitread.RefTag, "treetag"); row.commit != noCommitCell {
		t.Errorf("a tag of a tree shows the commit %q, want %q", row.commit, noCommitCell)
	}
}

// On a tag, enter, D and space are greyed with the reasons of the key table, and pressing them
// says the reason and leaves every reference of the repository as it was.
func TestNothingCreatesDeletesOrMovesATag(t *testing.T) {
	r, _ := branchesRepo(t)
	m := onLevel(t, opened(t, r.Root), keymap.GitBranches)
	m.branches.SetCursor(indexOfRef(m, "light"))
	if row, _ := m.branches.Selected(); row.Ref.Kind != gitread.RefTag {
		t.Fatalf("the cursor is on %q, not on a tag", row.name)
	}
	if got := reasonOf(m, keymap.Delete); got != keymap.GitReasonTagNotDeletable {
		t.Errorf("D on a tag: %q, want %q", got, keymap.GitReasonTagNotDeletable)
	}
	if got := reasonOf(m, "enter"); got != keymap.GitReasonTagHasNoAction {
		t.Errorf("enter on a tag: %q, want %q", got, keymap.GitReasonTagHasNoAction)
	}
	// pressing them says the reason and changes no reference
	before := rawGit(t, r, "for-each-ref")
	for k, reason := range map[string]string{
		"enter":       keymap.GitReasonTagHasNoAction,
		keymap.Delete: keymap.GitReasonTagNotDeletable,
		keymap.Space:  keymap.GitReasonOnlyChangesStages,
	} {
		// the footer line is read before the timer that clears it runs
		next, _ := press(t, m, k)
		if got := footerText(next); !strings.Contains(got, reason) {
			t.Errorf("%s on a tag: footer %q does not say %q", k, got, reason)
		}
	}
	if after := rawGit(t, r, "for-each-ref"); after != before {
		t.Errorf("the references changed:\n%s\n--\n%s", before, after)
	}
}

// A remote branch no local branch tracks or is named after says so, in words; one that has a
// local branch does not, and neither does the symbolic reference of the remote.
func TestARemoteBranchWithNoLocalEquivalentSaysSo(t *testing.T) {
	r, _ := branchesRepo(t)
	m := onLevel(t, openedOnLinux(t, r.Root), keymap.GitBranches)

	for name, want := range map[string]string{
		"origin/feature-x": noLocalEquivalent,
		"origin/main":      "", // tracked by main
		"second/main":      "", // a local branch is named main
		"origin/HEAD":      markPoints + "origin/main",
		"team/fork/main":   "", // the remote is called team/fork and a local branch is named main
	} {
		if got := refRowNamed(t, m, gitread.RefRemote, name).tracking; got != want {
			t.Errorf("%s: cell %q, want %q", name, got, want)
		}
	}
	if out := ansi.Strip(m.Render()); !strings.Contains(out, noLocalEquivalent) {
		t.Errorf("the words are not on the screen:\n%s", out)
	}
	// the filter finds them by those words
	m = pressed(t, m, "/")
	for _, ch := range "no local" {
		m = pressed(t, m, string(ch))
	}
	rows := m.branches.Visible()
	if len(rows) != 1 || rows[0].Ref.Name != "origin/feature-x" {
		t.Errorf("the filter holds %d rows", len(rows))
	}
	// and enter acts on it since the story that tracks a remote branch (GG-30): the view knows nothing that greys it
	// (the refspecs of the remotes are read when the key is pressed, never before)
	m.branches.SetCursor(0)
	if got := reasonOf(m, "enter"); got != "" {
		t.Errorf("enter is greyed on a remote branch with %q", got)
	}
	if got := reasonOf(m, keymap.Delete); got != keymap.GitReasonRemoteBranchNotDeletable {
		t.Errorf("D on a remote branch: %q", got)
	}
}

// A list of local branches that was cut may not hold the branch that matches: the view does not
// claim there is none.
func TestNoLocalEquivalentIsNotClaimedWhenTheLocalBranchesAreCut(t *testing.T) {
	l := gitread.RefList{
		Branches:      []gitread.Ref{{Kind: gitread.RefBranch, Name: "a", Full: "refs/heads/a"}},
		TotalBranches: 3,
		Remotes:       []gitread.Ref{{Kind: gitread.RefRemote, Name: "origin/z", Full: "refs/remotes/origin/z"}},
		TotalRemotes:  1,
	}
	if got := lacksLocalBranch(l); len(got) != 0 {
		t.Errorf("claimed for %v although a local branch may be missing", got)
	}
	l.TotalBranches = 1
	if got := lacksLocalBranch(l); !got["refs/remotes/origin/z"] {
		t.Errorf("not claimed for a whole list: %v", got)
	}
}

// Names in any script, and names that read as an option, are drawn as the plain text they are and
// read from the real repository: nothing is run and nothing is written.
func TestNamesThatReadAsOptionsOrAreNotASCIIAreShownAsPlainText(t *testing.T) {
	r := gitrepo.New(t)
	names := []string{"-dash", "--output=x", "-", "unié", "日本語", "--help"}
	for _, n := range names {
		if res := r.Try("update-ref", "refs/heads/"+n, r.Head()); res.Err != nil {
			t.Fatalf("git refuses the name %q: %v", n, res.Err)
		}
		if res := r.Try("update-ref", "refs/tags/t"+n, r.Head()); res.Err != nil {
			t.Fatalf("git refuses the tag %q: %v", n, res.Err)
		}
	}
	rawGit(t, r, "update-ref", "refs/remotes/origin/-remote", r.Head())
	// a bidirectional control in a real reference name never reaches the screen
	bidi := "ab\u202ecd"
	if res := r.Try("update-ref", "refs/heads/"+bidi, r.Head()); res.Err != nil {
		t.Fatalf("git refuses the name %q: %v", bidi, res.Err)
	}
	m := onLevel(t, opened(t, r.Root), keymap.GitBranches)

	var kinds = map[gitread.RefKind]int{}
	for _, row := range m.branches.Items() {
		kinds[row.Ref.Kind]++
	}
	if kinds[gitread.RefBranch] != len(names)+2 || kinds[gitread.RefTag] != len(names) || kinds[gitread.RefRemote] != 1 {
		t.Fatalf("the table holds %v", kinds)
	}
	m.branches.Resize(200, 40)
	out := ansi.Strip(m.Render())
	for _, n := range append(names, "t-dash", "t日本語", "origin/-remote") {
		if !strings.Contains(out, n) {
			t.Errorf("%q is not shown as it is:\n%s", n, out)
		}
	}
	if strings.Contains(out, "\u202e") || !strings.Contains(out, "ab?cd") {
		t.Errorf("the bidirectional control is on the screen, or the name is not drawn with a replacement mark:\n%s", out)
	}
	if _, err := os.Stat(r.Path("x")); err == nil {
		t.Error("a file x was written: a name was read as an option")
	}
	// the filter takes a name that starts with a dash as text too
	m = pressed(t, m, "/")
	for _, ch := range "--out" {
		m = pressed(t, m, string(ch))
	}
	// the branch and the tag named after it, and nothing that merely starts with a dash
	if rows := m.branches.Visible(); len(rows) != 2 || rows[0].Ref.Name != "--output=x" || rows[1].Ref.Name != "t--output=x" {
		t.Errorf("the filter holds %d rows", len(rows))
	}
}

// A name made of escape sequences and bidirectional controls never reaches the cells, in any
// column of the level.
func TestAHostileReferenceNeverReachesACellOfTheBranchesLevel(t *testing.T) {
	isolate(t)
	m := sized(New("/repo"))
	m, _ = feed(t, m, enteredMsg{})
	hostile := "x\x1b[31mred\x1b[0m\u202eevil"
	hash := strings.Repeat("b", 40)
	m, _ = feed(t, m, RefsReadMsg{gen: m.gen, Refs: gitread.RefList{
		Branches: []gitread.Ref{{Kind: gitread.RefBranch, Name: hostile, Full: "refs/heads/x", Target: hash, Commit: hash, Upstream: hostile, Track: gitread.Track{Ahead: 2}}},
		Remotes: []gitread.Ref{
			{Kind: gitread.RefRemote, Name: "o/" + hostile, Full: "refs/remotes/o/x", Target: hash, Commit: hash},
			{Kind: gitread.RefRemote, Name: "o/HEAD", Full: "refs/remotes/o/HEAD", Target: hash, Commit: hash, Symbolic: "refs/remotes/o/" + hostile},
		},
		Tags:          []gitread.Ref{{Kind: gitread.RefTag, Name: hostile, Full: "refs/tags/x", Target: hash, Commit: hash}},
		TotalBranches: 1, TotalRemotes: 2, TotalTags: 1, TotalExact: true,
	}})
	m = onLevel(t, m, keymap.GitBranches)
	m.branches.Resize(200, 40)
	out := m.Render()
	for _, bad := range []string{"\x1b[31m", "\u202e"} {
		if strings.Contains(out, bad) {
			t.Errorf("%q reached the screen", bad)
		}
	}
	if !strings.Contains(ansi.Strip(out), "red") || !strings.Contains(ansi.Strip(out), "evil") {
		t.Errorf("the name is not shown:\n%s", ansi.Strip(out))
	}
	for _, row := range m.branches.Items() {
		for _, cell := range []string{row.name, row.upstream, row.tracking, row.commit} {
			if strings.ContainsAny(cell, "\x1b\u202e") {
				t.Errorf("a cell holds a control: %q", cell)
			}
		}
	}
}

// A kind with more references than the read keeps says how many are not shown, in the footer, with
// the count the read made.
func TestMoreReferencesThanTheReadKeepsSaysHowManyAreNotShown(t *testing.T) {
	r := gitrepo.New(t)
	for i := 0; i < 30; i++ {
		rawGit(t, r, "tag", fmt.Sprintf("v%02d", i))
	}
	isolate(t)
	m := sized(New(r.Root))
	base := m.reads.refs
	m.reads.refs = func(ctx context.Context, repo string, req gitread.RefsRequest) (gitread.RefList, error) {
		req.MaxPerKind = 12
		return base(ctx, repo, req)
	}
	m = drive(t, m, m.Init())
	m = onLevel(t, m, keymap.GitBranches)

	if tags := len(m.branches.Items()) - 1; tags != 12 {
		t.Errorf("%d tags listed, want the 12 the read kept", tags)
	}
	if got, _ := statusOf(m); !strings.Contains(got, "and 18 more references not shown") {
		t.Errorf("footer = %q", got)
	}
	if got := headerOf(m)["References"]; got != "13" {
		t.Errorf("the header counts %q references, want the 13 shown", got)
	}
}

// An empty level stays a table (Rule 139), and the level is available whenever the view is.
func TestTheBranchesLevelOfAnEmptyRepositoryIsAnEmptyTable(t *testing.T) {
	r := gitrepo.Empty(t)
	m := onLevel(t, opened(t, r.Root), keymap.GitBranches)
	if len(m.branches.Items()) != 0 {
		t.Errorf("rows: %+v", m.branches.Items())
	}
	if out := ansi.Strip(m.Render()); !strings.Contains(out, "Name") || !strings.Contains(out, "Tracking") {
		t.Errorf("an empty list lost its header:\n%s", out)
	}
	if got := headerOf(m)["References"]; got != "0" {
		t.Errorf("the header counts %q", got)
	}
	// esc leaves the view, whatever the level
	if _, cmd := press(t, m, "esc"); cmd == nil {
		t.Error("esc does nothing")
	}
}
