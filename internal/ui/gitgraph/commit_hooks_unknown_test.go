package gitgraph

import (
	"slices"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-32 (DEVDESK-933, D242), the review of the security: a repository whose hooks the probe could not see is refused
// like one that has a hook, with a reason of its own, since a commit runs the hooks.

func TestAHookThatCannotBeRuledOutRefusesTheCommit(t *testing.T) {
	r, refused := CommitRefusal(CommitFacts{Hooks: gitread.CommitHooks{Unknown: true}})
	if !refused || r.Code != CodeCommitHooksUnknown || r.Level != components.LevelWarning {
		t.Fatalf("CommitRefusal = %+v, %v", r, refused)
	}
	// a hook that is there is the more precise sentence
	r, _ = CommitRefusal(CommitFacts{Hooks: gitread.CommitHooks{Unknown: true, PreCommit: true}})
	if r.Code != CodeCommitHooks {
		t.Errorf("a known hook and an unknown folder say %s, want commit-hooks", r.Code)
	}
	// the identity and the signing come before it, as the hooks do
	cfg := gitread.CommitConfig{}
	r, _ = CommitRefusal(CommitFacts{Config: &cfg, Hooks: gitread.CommitHooks{Unknown: true}})
	if r.Code != CodeIdentityUnset {
		t.Errorf("an unset identity says %s", r.Code)
	}
	// what was proven absent refuses nothing
	if _, refused := CommitRefusal(CommitFacts{Hooks: gitread.CommitHooks{}}); refused {
		t.Error("a repository with no hook, proven, is refused")
	}
}

func TestTheUnknownHooksSentenceIsDeclaredAndFitsEightyColumns(t *testing.T) {
	e, ok := Lookup(CodeCommitHooksUnknown)
	if !ok || e.Level != components.LevelWarning || string(CodeCommitHooksUnknown) != "commit-hooks-unknown" {
		t.Fatalf("Lookup = %+v, %v", e, ok)
	}
	text := e.Sample().Text
	if w := ansi.StringWidth(text); w > 80 {
		t.Errorf("%d cells: %q", w, text)
	}
	if text != "Cannot tell if this repository has commit hooks: commit from a terminal for now" {
		t.Errorf("the sentence is %q", text)
	}
	codes, _ := ActionRefusals(keymap.ActCommit)
	if !slices.Contains(codes, CodeCommitHooksUnknown) {
		t.Error("the commit does not list commit-hooks-unknown")
	}
	for _, a := range DeclaredActions() {
		if others, _ := ActionRefusals(a); a != keymap.ActCommit && slices.Contains(others, CodeCommitHooksUnknown) {
			t.Errorf("%q lists a reason of the commit", a)
		}
	}
}
