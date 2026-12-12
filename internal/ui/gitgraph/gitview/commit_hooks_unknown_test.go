package gitview

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// GG-32 (DEVDESK-933, D242), the review of the security: a repository whose hooks the probe could not see is refused like
// one that has a hook, at the key (the one availability) and again in the Run, before git.

func TestARepositoryWhoseHooksCannotBeSeenIsRefusedAtTheKey(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "pre-commit"), []byte(hookScript()), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, setup := range map[string]func(t *testing.T) string{
		"a core.hooksPath outside the roots": func(t *testing.T) string { return outside },
		"a core.hooksPath of the machine":    func(t *testing.T) string { return "/usr/local/share/git-hooks" },
	} {
		t.Run(name, func(t *testing.T) {
			spies := countCommits(t)
			r := stagedOnly(t)
			r.SetConfig("core.hooksPath", setup(t))
			m := onLevel(t, openedWritable(t, r.Root), keymap.GitChanges)
			want := gitgraph.ReasonCommitHooksUnknown
			if got := reasonOf(m, keymap.New); got != want.Text {
				t.Fatalf("N is greyed with %q, want %q", got, want.Text)
			}
			if !testutil.ShortcutDisabled(m.GetShortcuts(), keymap.New) {
				t.Error("N is lit in the header")
			}
			f := newFlow(t, m)
			f.key(keymap.New)
			if text, level := f.said(); text != want.Text || level != components.LevelWarning || f.m.commitForm != nil || spies.count() != 0 {
				t.Errorf("footer %q at %v, form %v, %d start(s)", text, level, f.m.commitForm != nil, spies.count())
			}
		})
	}
}

// A hook folder the probe could not see when the view opened, or a hook that turned up unseen, is met again by the read in
// the Run, and git is not started.
func TestTheRunRefusesAHookThatCannotBeRuledOut(t *testing.T) {
	r := stagedOnly(t)
	spies := countCommits(t)
	f := typed(t, r, "msg")
	base := f.m.reads.commitHooks
	f.m.reads.commitHooks = func(ctx context.Context, repo string) (gitread.CommitHooks, error) {
		h, err := base(ctx, repo)
		h.Unknown = true
		return h, err
	}
	commits := commitCount(r)
	f.key("enter")
	res := f.result()
	want := gitgraph.ReasonCommitHooksUnknown
	if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeCommitHooksUnknown {
		t.Fatalf("outcome %v, refusal %+v", res.Outcome, res.Refusal)
	}
	if f.g.footer != want.Text || f.g.level != want.Level || spies.count() != 0 || commitCount(r) != commits {
		t.Errorf("footer %q at %v, %d start(s), commits %d -> %d", f.g.footer, f.g.level, spies.count(), commits, commitCount(r))
	}
	if f.m.commitDraft != "msg" {
		t.Errorf("the message was lost: %q", f.m.commitDraft)
	}
}
