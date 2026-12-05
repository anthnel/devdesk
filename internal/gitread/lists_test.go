package gitread

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

func TestReadStashes(t *testing.T) {
	r := gitrepo.New(t)
	if l, err := ReadStashes(t.Context(), r.Root); err != nil || len(l.Entries) != 0 || l.Truncated {
		t.Fatalf("no stash: %+v %v", l, err)
	}
	for i := 0; i < 3; i++ {
		r.WriteFile("README.md", "change "+strconv.Itoa(i)+"\n")
		rawGit(t, r, "stash", "push", "-q", "-m", "stash number "+strconv.Itoa(i))
	}
	l, err := ReadStashes(t.Context(), r.Root)
	if err != nil || len(l.Entries) != 3 {
		t.Fatalf("%+v %v", l, err)
	}
	for i, e := range l.Entries {
		want := "stash number " + strconv.Itoa(2-i)
		if e.Index != i || !isHash(e.Commit) || !strings.Contains(e.Message, want) || e.Time.IsZero() {
			t.Errorf("entry %d: %+v", i, e)
		}
	}
	if got := rawGit(t, r, "rev-parse", "stash@{0}"); l.Entries[0].Commit != got {
		t.Errorf("stash@{0} is %s, the list says %s", got, l.Entries[0].Commit)
	}
}

func TestReadStashesOfAnEmptyRepository(t *testing.T) {
	if l, err := ReadStashes(t.Context(), gitrepo.Empty(t).Root); err != nil || len(l.Entries) != 0 {
		t.Errorf("%+v %v", l, err)
	}
}

func TestParseStashesRefusesAnOutputThatIsNotTheFormat(t *testing.T) {
	good := h('a') + "\x00" + "100" + "\x00" + "WIP on main\x00"
	if got, err := parseStashes(good, false); err != nil || len(got) != 1 || got[0].Message != "WIP on main" {
		t.Fatalf("%v %v", got, err)
	}
	for name, out := range map[string]string{
		"a hash that is not": "nothex\x00100\x00m\x00",
		"a date that is not": h('a') + "\x00soon\x00m\x00",
		"a field short":      h('a') + "\x00100\x00",
		"text left over":     good + "stray",
	} {
		if got, err := parseStashes(out, false); !errors.Is(err, ErrUnexpectedOutput) || got != nil {
			t.Errorf("%s: %v %v", name, got, err)
		}
	}
	if got, err := parseStashes(good+h('b')+"\x00100\x00cut", true); err != nil || len(got) != 1 {
		t.Errorf("a cut record is dropped: %v %v", got, err)
	}
}

func TestReadWorktrees(t *testing.T) {
	w := gitrepo.Worktree(t)
	rawGit(t, w, "worktree", "lock", "--reason", "on a usb stick", w.Root)
	l, err := ReadWorktrees(t.Context(), w.Root)
	if err != nil || len(l.Entries) != 2 || l.Truncated {
		t.Fatalf("%+v %v", l, err)
	}
	var main, linked Worktree
	for _, e := range l.Entries {
		if samePath(e.Path, w.Main.Root) {
			main = e
		} else if samePath(e.Path, w.Root) {
			linked = e
		}
	}
	if main.Branch != "refs/heads/main" || main.Head != w.Main.Head() || main.Detached || main.Bare || main.Locked {
		t.Errorf("main: %+v", main)
	}
	if linked.Branch != "refs/heads/feature" || !linked.Locked || linked.Prunable {
		t.Errorf("linked: %+v", linked)
	}
}

func TestReadWorktreesOfOtherShapes(t *testing.T) {
	d := gitrepo.Detached(t)
	if l, err := ReadWorktrees(t.Context(), d.Root); err != nil || len(l.Entries) != 1 || !l.Entries[0].Detached || l.Entries[0].Branch != "" {
		t.Errorf("detached: %+v %v", l, err)
	}
	b := gitrepo.Bare(t)
	if l, err := ReadWorktrees(t.Context(), b.Root); err != nil || len(l.Entries) != 1 || !l.Entries[0].Bare {
		t.Errorf("bare: %+v %v", l, err)
	}
	// a worktree whose folder was removed is prunable
	w := gitrepo.Worktree(t)
	if err := removeAll(w.Root); err != nil {
		t.Fatal(err)
	}
	l, err := ReadWorktrees(t.Context(), w.Main.Root)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range l.Entries {
		found = found || e.Prunable
	}
	if !found {
		t.Errorf("no prunable worktree: %+v", l.Entries)
	}
}

func TestParseWorktreesKeepsPathsExactAndDropsACutBlock(t *testing.T) {
	out := "worktree /a b\nc\x00HEAD " + h('a') + "\x00branch refs/heads/x\x00\x00" +
		"worktree /esc\x1b[2J\x00HEAD " + h('b') + "\x00detached\x00locked a reason\x00prunable gitdir file points to non-existent location\x00\x00" +
		"worktree /bare\x00bare\x00\x00"
	got, trunc := parseWorktrees(out, 100, false)
	if len(got) != 3 || trunc {
		t.Fatalf("%d %v", len(got), trunc)
	}
	if got[0].Path != "/a b\nc" || got[0].Branch != "refs/heads/x" || got[0].Head != h('a') {
		t.Errorf("%+v", got[0])
	}
	if got[1].Path != "/esc\x1b[2J" || !got[1].Detached || !got[1].Locked || !got[1].Prunable {
		t.Errorf("%+v", got[1])
	}
	if !got[2].Bare {
		t.Errorf("%+v", got[2])
	}
	// the block that a cut left half written is not a worktree
	cut, trunc := parseWorktrees(out+"worktree /half\x00HEA", 100, true)
	if len(cut) != 3 || !trunc {
		t.Errorf("a cut block: %d %v", len(cut), trunc)
	}
	// cut right after the last attribute, before the empty one that closes the worktree
	if cut, trunc := parseWorktrees("worktree /x\x00HEAD "+h('a')+"\x00branch refs/heads/x\x00", 100, true); len(cut) != 0 || !trunc {
		t.Errorf("an unclosed block: %d %v", len(cut), trunc)
	}
	// a block nothing closes is not a worktree even on an output that was not cut
	if open, trunc := parseWorktrees("worktree /x\x00HEAD "+h('a')+"\x00", 100, false); len(open) != 0 || !trunc {
		t.Errorf("an unclosed block: %d %v", len(open), trunc)
	}
	// the cap on the entries
	if capped, trunc := parseWorktrees(out, 2, false); len(capped) != 2 || !trunc {
		t.Errorf("cap: %d %v", len(capped), trunc)
	}
}
