package gitview

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitlock"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/wslenv"
)

// GG-30, the key: what greys it, what the press reads, and the confirmation. The contract of production is in
// track_helpers_test.go.

// TestPressingEnterOnARemoteBranchReadsNothingInUpdate: the press numbers ONE read and returns it as a Cmd (Rule 110);
// the remotes' refspecs are read there and nowhere else, once, and no git command of a write has started when the read
// has not answered.
func TestPressingEnterOnARemoteBranchReadsNothingInUpdate(t *testing.T) {
	r, _ := trackWorld(t)
	m := openedWritable(t, r.Root)
	reads := countTrackReads(&m)
	m = onBranches(t, m, "origin/feature-x")

	m, cmd := press(t, m, "enter")
	if reads.total() != 0 {
		t.Fatalf("%d reads in Update", reads.total())
	}
	if m.trackPre == nil || m.trackPre.seq == 0 {
		t.Fatalf("the read is not numbered: %+v", m.trackPre)
	}
	if st := m.status(); !st.Activity {
		t.Errorf("the footer shows no activity while the read runs: %+v", st)
	}
	if cmd == nil {
		t.Fatal("the press returned no Cmd")
	}
	answered := false
	for _, msg := range msgsOf(cmd) {
		switch msg.(type) {
		case trackReadMsg:
			answered = true
		case jobs.StartMsg:
			t.Error("a write started before the read answered")
		}
	}
	if !answered {
		t.Fatal("the Cmd did not answer with the read")
	}
	if reads.fetch.Load() != 1 {
		t.Errorf("the read of the refspecs ran %d times, want 1", reads.fetch.Load())
	}
}

// Opening the view, going to the Branches level and moving over the rows read no refspec: the cost of an opening is
// the same as before the story (TestAnOpeningStartsTheProcessesItIsCountedFor holds the processes).
func TestOpeningTheViewAndMovingOnTheBranchesLevelReadTheRemotesNothing(t *testing.T) {
	r, _ := trackWorld(t)
	m, reads := openedWithoutTheRemotes(t, r.Root)
	m = onBranches(t, m, "origin/feature-x")
	for _, k := range []string{"down", "up", "end", "home"} {
		m = pressed(t, m, k)
	}
	if reads.total() != 0 {
		t.Errorf("%d reads of the tracking before any press of enter", reads.total())
	}
}

// What the view knows without a process greys the key with the reason and starts nothing: ONE availability for the
// header, the key and the check of startWrite (Rule 130). Nothing is read, nothing is registered, nothing moves.
func TestTheKeyOfATrackIsGreyedForWhatTheViewKnows(t *testing.T) {
	type tc struct {
		name   string
		repo   func(t *testing.T) (*gitrepo.Repo, func(m *Model))
		branch string
		want   func(m Model) string
	}
	none := func(*Model) {}
	world := func(t *testing.T) *gitrepo.Repo { r, _ := trackWorld(t); return r }
	for _, c := range []tc{
		{"origin/HEAD, which only points at another remote branch", func(t *testing.T) (*gitrepo.Repo, func(m *Model)) {
			r := world(t)
			rawGit(t, r, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
			return r, none
		}, "origin/HEAD", func(Model) string { return gitgraph.RemoteNotTrackable("origin/HEAD", gitgraph.WhyTrackSymbolic).Text }},
		{"a local branch of that name that tracks it at the same commit", func(t *testing.T) (*gitrepo.Repo, func(m *Model)) {
			r := world(t)
			rawGit(t, r, "branch", "--track", "feature-x", "origin/feature-x")
			return r, none
		}, "origin/feature-x", func(Model) string { return "Local branch feature-x already exists" }},
		{"a local branch of that name at another commit", func(t *testing.T) (*gitrepo.Repo, func(m *Model)) {
			r := world(t)
			rawGit(t, r, "branch", "feature-x", "main")
			return r, none
		}, "origin/feature-x", func(Model) string { return "Local branch feature-x already exists" }},
		{"every way to read the name has a local branch", func(t *testing.T) (*gitrepo.Repo, func(m *Model)) {
			r := world(t)
			tip := publishBranch(t, r, "origin", "a/b", "ab.txt")
			rawGit(t, r, "branch", "a/b", tip)
			rawGit(t, r, "branch", "b", tip)
			return r, none
		}, "origin/a/b", func(Model) string { return gitgraph.LocalBranchExists("a/b").Text }},
		{"an unfinished merge", func(t *testing.T) (*gitrepo.Repo, func(m *Model)) {
			r := world(t)
			r.WriteFile(".git/MERGE_HEAD", r.Head()+"\n")
			return r, none
		}, "origin/feature-x", func(Model) string { return gitgraph.OperationInProgress(gitlock.OpMerge).Text }},
		{"a platform that has no writes", func(t *testing.T) (*gitrepo.Repo, func(m *Model)) {
			return world(t), func(m *Model) { m.facts.GOOS, m.facts.WSL = "windows", wslenv.KindNone }
		}, "origin/feature-x", func(Model) string { return gitgraph.WritesAvailability("windows", wslenv.KindNone).Reason }},
		{"a bare repository", func(t *testing.T) (*gitrepo.Repo, func(m *Model)) {
			r := gitrepo.Bare(t)
			fakeRemoteBranch(t, r, "origin", "side", "HEAD")
			return r, none
		}, "origin/side", func(Model) string { return gitgraph.ReasonBareRepository.Text }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, set := c.repo(t)
			m := openedWritable(t, r.Root)
			set(&m)
			reads := countTrackReads(&m)
			check := func() {}
			if strings.TrimSpace(r.Git("rev-parse", "--is-bare-repository")) != "true" { // a bare repository has no status to compare
				check = untouched(t, r)
			}
			if c.name == "an unfinished merge" && m.facts.State.Operation == gitlock.OpNone {
				t.Fatal("the view does not see the merge: the test proves nothing")
			}
			m = onBranches(t, m, c.branch)
			want := c.want(m)
			if got := reasonOf(m, "enter"); got != want {
				t.Errorf("enter is greyed with %q, want %q", got, want)
			}
			if !testutil.ShortcutDisabled(m.GetShortcuts(), "enter") {
				t.Error("the header does not grey enter")
			}
			s := pressTrackOn(t, m, c.branch)
			s.refused(t, want, components.LevelWarning)
			if reads.total() != 0 {
				t.Errorf("%d reads for a refusal the view knew", reads.total())
			}
			check()
		})
	}
}

// The sentence of the story, exactly, and no switch to the existing branch made implicitly: the local branch is a row
// of its own just above, where enter switches.
func TestEnterOnARemoteBranchWhoseLocalNameExistsIsRefusedWithTheSentenceOfTheStory(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T, r *gitrepo.Repo){
		"tracking the line at the same commit": func(t *testing.T, r *gitrepo.Repo) {
			rawGit(t, r, "branch", "--track", "feature-x", "origin/feature-x")
		},
		"at another commit with no upstream": func(t *testing.T, r *gitrepo.Repo) { rawGit(t, r, "branch", "feature-x", "main") },
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := trackWorld(t)
			setup(t, r)
			m := openedWritable(t, r.Root)
			check := untouched(t, r)
			s := pressTrackOn(t, m, "origin/feature-x")
			s.refused(t, "Local branch feature-x already exists", components.LevelWarning)
			if head(r) != "refs/heads/main" {
				t.Errorf("HEAD = %q: the existing branch was switched to", head(r))
			}
			check()
		})
	}
}

// A remote may hold a slash, so a short name has several readings; the key is greyed only when EVERY reading has a local
// branch. With one left, the key is lit and the read of the refspecs decides which remote it is: here `origin`, so the
// local name is `a/b`, which exists.
func TestAShortNameWithSeveralReadingsIsRefusedByTheReadWhenOnlyTheRealOneExists(t *testing.T) {
	r, _ := trackWorld(t)
	tip := publishBranch(t, r, "origin", "a/b", "ab.txt")
	rawGit(t, r, "branch", "a/b", tip)
	m := openedWritable(t, r.Root)
	m = onBranches(t, m, "origin/a/b")
	if got := reasonOf(m, "enter"); got != "" {
		t.Fatalf("the key is greyed with %q although `b` has no local branch", got)
	}
	reads := countTrackReads(&m)
	check := untouched(t, r)
	s := pressTrackOn(t, m, "origin/a/b")
	s.refused(t, gitgraph.LocalBranchExists("a/b").Text, components.LevelWarning)
	if reads.fetch.Load() != 1 {
		t.Errorf("the refspecs were read %d times, want once: the read is what decides", reads.fetch.Load())
	}
	check()
}

// A tag is not a branch to track: the cell of the key table says so, nothing is read.
func TestEnterOnATagStaysGreyedAndReadsNothing(t *testing.T) {
	r, _ := trackWorld(t)
	rawGit(t, r, "tag", "v1")
	m := openedWritable(t, r.Root)
	reads := countTrackReads(&m)
	check := untouched(t, r)
	s := pressTrackOn(t, m, "v1")
	s.refused(t, keymap.GitReasonTagHasNoAction, components.LevelWarning)
	if reads.total() != 0 {
		t.Errorf("%d reads for a tag", reads.total())
	}
	check()
}

// The refusals the read decides: the remote of the line cannot be told from the refspecs of EVERY remote, so nothing is
// made. Each is said with the registry's closed reason, git is never asked to make a branch, and every byte of the
// repository is as it was (the references, the configuration of the branches, the index and the work tree).
func TestWhatTheReadOfTheRefspecsSaysRefusesTheTrackingAndNothingChanges(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(t *testing.T, r *gitrepo.Repo)
		row   string
		why   string
	}{
		{"two remotes map into the same references", func(t *testing.T, r *gitrepo.Repo) { withEvilRemote(t, r) },
			"origin/feature-x", gitgraph.WhyTrackSeveral},
		{"the remote excludes the branch from its fetch", func(t *testing.T, r *gitrepo.Repo) {
			rawGit(t, r, "config", "--add", "remote.origin.fetch", "^refs/heads/feature-x")
		}, "origin/feature-x", gitgraph.WhyTrackExcludes},
		{"the remote fetches the branch under another name", func(t *testing.T, r *gitrepo.Repo) {
			rawGit(t, r, "config", "--replace-all", "remote.origin.fetch", "+refs/heads/feature-x:refs/remotes/origin/feature-x")
		}, "origin/feature-x", gitgraph.WhyTrackOwnName},
		// git reads the upstream of the new branch from the FIRST refspec whose source is the branch: this one, put before the
		// standard refspec, makes it refs/heads/victim although set-upstream-to succeeds, so the branch would read as
		// tracking another local branch
		{"a refspec before the standard one maps the branch to a local reference", func(t *testing.T, r *gitrepo.Repo) {
			rawGit(t, r, "config", "--unset-all", "remote.origin.fetch")
			rawGit(t, r, "config", "--add", "remote.origin.fetch", "+refs/heads/feature-x:refs/heads/victim")
			rawGit(t, r, "config", "--add", "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*")
		}, "origin/feature-x", gitgraph.WhyTrackOwnName},
		{"no remote fetches into the reference", func(t *testing.T, r *gitrepo.Repo) {
			fakeRemoteBranch(t, r, "other", "thing", "main")
			rawGit(t, r, "config", "--remove-section", "remote.other")
		}, "other/thing", gitgraph.WhyTrackNoRemote},
		{"the section of the remote is gone from the configuration", func(t *testing.T, r *gitrepo.Repo) {
			publishBranch(t, r, "second", "feature-x", "feature-x2.txt")
			rawGit(t, r, "config", "--remove-section", "remote.second")
		}, "second/feature-x", gitgraph.WhyTrackNoRemote},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, _ := trackWorld(t)
			c.setup(t, r)
			m := openedWritable(t, r.Root)
			cmds := countTrackCommands(t)
			check := untouched(t, r)
			s := pressTrackOn(t, m, c.row)
			s.refused(t, gitgraph.RemoteNotTrackable(c.row, c.why).Text, components.LevelWarning)
			if branchExists(r, "feature-x") || branchExists(r, "thing") {
				t.Error("a local branch was made")
			}
			if cmds.count("set-upstream")+cmds.count("switch") != 0 {
				t.Errorf("git was started: %v", cmds.order)
			}
			check()
		})
	}
}

// The control of the design (D239): on the same ambiguous repository, the command the story first named, `git switch
// --create --track`, updates the index and the work tree to the target BEFORE it fails, leaving HEAD where it was; the
// refusal of the view leaves nothing. It is the proof that the refusal above is not caution but the only safe answer.
func TestTheRawSwitchCreateTrackThatTheDesignDoesNotUseLeavesTheTargetInTheIndex(t *testing.T) {
	build := func() *gitrepo.Repo {
		r, _ := trackWorld(t)
		withEvilRemote(t, r)
		return r
	}
	raw := build()
	out := raw.TryWith(identityEnv(raw), "switch", "--create=feature-x", "--track=direct", "--no-guess", "--no-overwrite-ignore", "--end-of-options", "refs/remotes/origin/feature-x")
	if out.Err == nil {
		t.Fatal("control: git accepted an ambiguous tracking")
	}
	if got := strings.TrimSpace(raw.Git("status", "--porcelain")); got != "A  feature-x.txt" || head(raw) != "refs/heads/main" {
		t.Fatalf("control: HEAD %q, status %q: the danger is not shown", head(raw), got)
	}

	r := build()
	m := openedWritable(t, r.Root)
	before := snapshot(t, r)
	s := pressTrackOn(t, m, "origin/feature-x")
	s.refused(t, gitgraph.RemoteNotTrackable("origin/feature-x", gitgraph.WhyTrackSeveral).Text, components.LevelWarning)
	if snapshot(t, r) != before || strings.TrimSpace(r.Git("status", "--porcelain")) != "" {
		t.Error("the refusal of the view changed the index or the work tree")
	}
}

// A read that fails, one that is cut, and a view with no read at all are refused: not knowing the remote is not knowing
// it is `origin`.
func TestAReadOfTheRefspecsThatFailsIsCutOrIsMissingRefusesTheTracking(t *testing.T) {
	for name, tc := range map[string]struct {
		set   func(r *reader)
		want  string
		level components.Level
	}{
		"a read that fails": {func(r *reader) {
			r.remoteFetch = func(context.Context, string) (gitread.RemoteFetch, error) {
				return gitread.RemoteFetch{}, errors.New("boom")
			}
		}, gitgraph.ReasonCheckFailed.Text, components.LevelError},
		"a read that was cut": {func(r *reader) {
			r.remoteFetch = func(context.Context, string) (gitread.RemoteFetch, error) {
				return gitread.RemoteFetch{Complete: false, Entries: []gitread.FetchEntry{{Remote: "origin", Value: "+refs/heads/*:refs/remotes/origin/*", HasValue: true}}}, nil
			}
		}, gitgraph.RemoteNotTrackable("origin/feature-x", gitgraph.WhyTrackUnread).Text, components.LevelWarning},
		"a key with no value": {func(r *reader) {
			r.remoteFetch = func(context.Context, string) (gitread.RemoteFetch, error) {
				return gitread.RemoteFetch{Complete: true, Entries: []gitread.FetchEntry{{Remote: "origin", Value: "+refs/heads/*:refs/remotes/origin/*", HasValue: true}, {Remote: "v"}}}, nil
			}
		}, gitgraph.RemoteNotTrackable("origin/feature-x", gitgraph.WhyTrackUnread).Text, components.LevelWarning},
		"no read at all": {func(r *reader) { r.remoteFetch = nil }, gitgraph.ReasonCheckFailed.Text, components.LevelError},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := trackWorld(t)
			m := openedTweaked(t, r.Root, tc.set)
			check := untouched(t, r)
			s := pressTrackOn(t, m, "origin/feature-x")
			s.refused(t, tc.want, tc.level)
			check()
		})
	}
}

// The read is numbered and one at a time. esc ends it without leaving the view, and its answer, when it comes, does
// nothing; so does a second press, and so do the answers of another number, another generation or another repository;
// ctrl+r starts a new generation, which ends it too.
func TestTheReadOfATrackIsNumberedAndEndedByEscAndByAReread(t *testing.T) {
	block := func(r *reader) {
		r.remoteFetch = func(ctx context.Context, _ string) (gitread.RemoteFetch, error) {
			<-ctx.Done()
			return gitread.RemoteFetch{}, ctx.Err()
		}
	}
	start := func(t *testing.T) (Model, *gitrepo.Repo) {
		r, _ := trackWorld(t)
		rawGit(t, r, "branch", "side")
		m := onBranches(t, openedTweaked(t, r.Root, block), "origin/feature-x")
		m, _ = press(t, m, "enter")
		if m.trackPre == nil || !m.status().Activity {
			t.Fatalf("the read is not under way: %+v", m.status())
		}
		return m, r
	}
	t.Run("a second press does nothing", func(t *testing.T) {
		m, _ := start(t)
		again, next := press(t, m, "enter")
		if next != nil || again.trackPre == nil || again.trackPre.seq != m.trackPre.seq {
			t.Error("a second press did something")
		}
	})
	t.Run("esc ends the read and does not leave the view", func(t *testing.T) {
		m, _ := start(t)
		seq, gen := m.trackPre.seq, m.trackPre.gen
		m, esc := press(t, m, "esc")
		if m.trackPre != nil {
			t.Error("esc did not end the read")
		}
		for _, msg := range msgsOf(esc) {
			if _, left := msg.(LeaveMsg); left {
				t.Error("esc left the view while it ended the read")
			}
		}
		m, cmd := feed(t, m, trackReadMsg{seq: seq, gen: gen, repo: m.repo})
		if m.switchConfirm != nil || cmd != nil {
			t.Error("the answer of a read that was ended opened a question or started something")
		}
	})
	t.Run("a new generation ends the read", func(t *testing.T) {
		m, _ := start(t)
		seq, gen := m.trackPre.seq, m.trackPre.gen
		m, _ = press(t, m, "ctrl+r")
		if m.trackPre != nil {
			t.Error("ctrl+r did not end the read")
		}
		m, cmd := feed(t, m, trackReadMsg{seq: seq, gen: gen, repo: m.repo})
		if m.switchConfirm != nil || cmd != nil {
			t.Error("the answer of the older generation was taken")
		}
	})
	t.Run("an answer that is not the read in flight does nothing", func(t *testing.T) {
		m, _ := start(t)
		for name, msg := range map[string]trackReadMsg{
			"another number":     {seq: m.trackPre.seq + 1, gen: m.gen, repo: m.repo},
			"another generation": {seq: m.trackPre.seq, gen: m.gen + 1, repo: m.repo},
			"another repository": {seq: m.trackPre.seq, gen: m.gen, repo: "/elsewhere"},
		} {
			got, cmd := feed(t, m, msg)
			if got.switchConfirm != nil || got.trackPre == nil || cmd != nil {
				t.Errorf("%s: the answer was taken", name)
			}
		}
	})
	t.Run("another numbered read waits for it", func(t *testing.T) {
		m, _ := start(t)
		m = onBranches(t, m, "side")
		for _, key := range []string{"enter", keymap.New, keymap.Delete} {
			got, cmd := press(t, m, key)
			if cmd != nil {
				t.Errorf("%s started something while the read of a tracking runs", key)
			}
			if got.switchPre != nil || got.deletePre != nil || got.branchForm != nil || got.trackPre == nil {
				t.Errorf("%s: another numbered read or a form opened while the read of a tracking runs", key)
			}
		}
	})
}

// A tree with changes that the branches do not differ on: the question of a switch is asked, with the title of a
// tracking and the changes named, Cancel having the focus and no letter answering; Cancel makes nothing; the button
// tracks, and the file goes along untouched.
func TestATrackCarriesLocalChangesUnderTheRulesOfSwitching(t *testing.T) {
	r, tip := trackWorld(t)
	r.WriteFile("scratch.txt", "mine\n")
	m := openedWritable(t, r.Root)
	check := untouched(t, r)

	s := pressTrackOn(t, m, "origin/feature-x")
	if s.m.switchConfirm == nil {
		t.Fatalf("no confirmation (footer %q at %v)", s.after, s.level)
	}
	if s.f != nil || s.busy != nil || len(s.g.reg.Snapshot()) != 0 {
		t.Error("a write started before the user answered")
	}
	text := modalText(s.modal)
	for _, want := range []string{"Track origin/feature-x and switch to it?", "It makes the local branch feature-x", "Your local changes go with you: scratch.txt",
		"None of them differs between the two branches.", "Track and switch", "Cancel"} {
		if !strings.Contains(text, want) {
			t.Errorf("the confirmation does not say %q:\n%s", want, text)
		}
	}
	if !s.m.InEditMode() {
		t.Error("the confirmation does not hold the keyboard")
	}
	for _, k := range []string{"y", "Y", "n", "t", "T"} {
		n, _ := press(t, s.m, k)
		if n.switchConfirm == nil {
			t.Errorf("the letter %q answered the confirmation", k)
		}
	}
	m2, cmd := press(t, s.m, "enter")
	m2, f, _ := s.g.deliverTrack(m2, cmd)
	if f != nil || m2.switchConfirm != nil {
		t.Error("enter on Cancel did not close the confirmation or started a write")
	}
	if branchExists(r, "feature-x") {
		t.Error("Cancel made the branch")
	}
	check()

	s = s.confirm(t)
	if s.f == nil {
		t.Fatalf("Track and switch started nothing (footer %q)", s.after)
	}
	if _, res := s.finish(t); res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%q)", res.Outcome, res.LogText())
	}
	trackedBranchIs(t, r, "feature-x", "origin", tip)
	if head(r) != "refs/heads/feature-x" || read(t, r, "scratch.txt") != "mine\n" {
		t.Errorf("HEAD %q, scratch.txt %q", head(r), read(t, r, "scratch.txt"))
	}
}

// A changed file that the two commits differ on is refused before ANYTHING is made: the branch is not created, git is
// not asked, and the sentence is the one of a switch, with the local name the branch would have.
func TestATrackThatWouldOverwriteAChangedFileIsRefusedBeforeTheBranchIsMade(t *testing.T) {
	r, _ := trackWorld(t)
	r.WriteFile("feature-x.txt", "mine\n") // the file the remote branch adds
	m := openedWritable(t, r.Root)
	cmds := countTrackCommands(t)
	check := untouched(t, r)
	s := pressTrackOn(t, m, "origin/feature-x")
	s.refused(t, gitgraph.SwitchOverwrite("feature-x", []string{"feature-x.txt"}, 1).Text, components.LevelWarning)
	if branchExists(r, "feature-x") || cmds.count("set-upstream") != 0 || cmds.count("switch") != 0 {
		t.Errorf("something was made (%v)", cmds.order)
	}
	check()
}

// From a detached HEAD, a tracking asks the question of GG-27: the commits no branch carries would be left behind.
// Cancel makes nothing; the button makes the branch, tracks and switches, and the orphan commits stay in the reflog.
func TestATrackFromADetachedHeadAsksAboutTheCommitsLeftBehind(t *testing.T) {
	r := orphanRepo(t, 2)
	tip := fakeRemoteBranch(t, r, "origin", "feat", "main")
	m := openedWritable(t, r.Root)
	before := detachedSnapshot(t, r)

	s := pressTrackOn(t, m, "origin/feat")
	if s.m.switchConfirm == nil {
		t.Fatalf("no question (footer %q)", s.after)
	}
	text := modalText(s.modal)
	for _, want := range []string{"Track origin/feat and switch to it?", "It makes the local branch feat", "2 commits are on no branch and will be left behind: " + shortOf(r) + " orphan 2"} {
		if !strings.Contains(text, want) {
			t.Errorf("the question lacks %q:\n%s", want, text)
		}
	}
	m2, cmd := press(t, s.m, "enter") // Cancel
	if m3, f, _ := s.g.deliverTrack(m2, cmd); f != nil || m3.switchConfirm != nil || branchExists(r, "feat") || detachedSnapshot(t, r) != before {
		t.Fatal("Cancel made something")
	}

	s = s.confirm(t)
	if _, res := s.finish(t); res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%q)", res.Outcome, res.LogText())
	}
	if head(r) != "refs/heads/feat" || branchOf(r, "feat") != tip || upstreamOf(r, "feat") != "refs/remotes/origin/feat" {
		t.Errorf("HEAD %q, feat on %s, upstream %q", head(r), branchOf(r, "feat"), upstreamOf(r, "feat"))
	}
}

// The header and the key are one thing: enter is lit on a trackable remote row and greyed where the refusal knows.
func TestTheKeyOfATrackIsLitExactlyWhereItActs(t *testing.T) {
	r, _ := trackWorld(t)
	rawGit(t, r, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	m := openedWritable(t, r.Root)
	lit := func(m Model) bool {
		for _, s := range m.GetShortcuts() {
			if s.Key == "enter" {
				return !s.Disabled
			}
		}
		t.Fatal("no enter in the header")
		return false
	}
	if !lit(onBranches(t, m, "origin/feature-x")) {
		t.Error("enter is greyed on a remote branch it can track")
	}
	if lit(onBranches(t, m, "origin/HEAD")) {
		t.Error("enter is lit on origin/HEAD")
	}
	// the one availability: what greys the key is what the refusal says
	on := onBranches(t, m, "origin/HEAD")
	row, _ := on.branches.Selected()
	if refusal, refused := on.trackRefusal(row.Ref); !refused || refusal.Text != reasonOf(on, "enter") {
		t.Errorf("trackRefusal = %+v, %v; the key says %q", refusal, refused, reasonOf(on, "enter"))
	}
}

// The question is asked on a picture, and the pick compares it with what the view displays then: a status that changed, a
// remote branch that moved or went and a local branch of that name that appeared are refused with nothing started, nothing
// made, and the repository read again. What the display cannot show (the refspecs) is read again by the Run
// (TestTheRunReadsAgainBeforeItWrites).
func TestTheQuestionOfATrackIsAskedAgainWhenTheRepositoryChangedUnderIt(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(t *testing.T, r *gitrepo.Repo)
		want   []string
	}{
		{"a status that changed", func(t *testing.T, r *gitrepo.Repo) { r.WriteFile("another.txt", "new\n") }, []string{gitgraph.ReasonRepositoryChanged.Text}},
		{"a remote branch that moved", func(t *testing.T, r *gitrepo.Repo) {
			rawGit(t, r, "update-ref", "refs/remotes/origin/feature-x", "main")
		}, []string{gitgraph.ReasonRepositoryChanged.Text}},
		{"a remote branch that is gone", func(t *testing.T, r *gitrepo.Repo) {
			rawGit(t, r, "update-ref", "-d", "refs/remotes/origin/feature-x")
		}, []string{gitgraph.ReasonRepositoryChanged.Text, gitgraph.ReasonBranchNotFound.Text}},
		{"a local branch of that name that appeared", func(t *testing.T, r *gitrepo.Repo) { rawGit(t, r, "branch", "feature-x", "main") },
			[]string{gitgraph.LocalBranchExists("feature-x").Text}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, _ := trackWorld(t)
			r.WriteFile("scratch.txt", "mine\n")
			m := openedWritable(t, r.Root)
			s := pressTrackOn(t, m, "origin/feature-x")
			if s.m.switchConfirm == nil {
				t.Fatalf("no question (%q)", s.after)
			}
			cmds := countTrackCommands(t)
			c.change(t, r)
			s.m = refreshed(t, s.m)
			s = s.confirm(t)
			said := false
			for _, want := range c.want {
				said = said || strings.HasPrefix(s.after, want)
			}
			if s.f != nil || !said {
				t.Fatalf("started %v, footer %q, want one of %q", s.f != nil, s.after, c.want)
			}
			if cmds.count("set-upstream")+cmds.count("switch") != 0 || head(r) != "refs/heads/main" {
				t.Errorf("something ran (%v) or HEAD moved", cmds.order)
			}
			if c.name != "a local branch of that name that appeared" && branchExists(r, "feature-x") {
				t.Error("the branch was made")
			}
		})
	}
}
