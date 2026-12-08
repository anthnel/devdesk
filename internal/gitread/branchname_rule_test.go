package gitread_test

import (
	"testing"

	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// The rule of the form (gitgraph.BranchNameProblem) is never looser than git's: every name it accepts is one
// gitread.CheckBranchName answers true to, on a real git, across every single character in the three places it can
// sit and the corpus of the classes. It may be stricter, and is. This is an external test package because
// gitgraph imports gitread. The corpus is the one of gitexec's TestTheLocalRuleNeverAcceptsWhatGitRefuses, so the
// two rules and git are compared on the same names.
func TestTheLocalRuleNeverAcceptsWhatGitRefuses(t *testing.T) {
	r := gitrepo.New(t)
	var names []string
	for c := rune(1); c < 0x80; c++ {
		s := string(c)
		names = append(names, "a"+s+"b", s+"ab", "ab"+s, "a/"+s, s+"/a")
	}
	for _, c := range []string{"\u00a0", "\u0085", "\u200b", "\u200d", "\u202e", "\u2060", "\ufeff", "é", "日", "\U0001f600", "\u3000", "\u2028"} {
		names = append(names, "a"+c+"b", c+"ab", "ab"+c)
	}
	names = append(names, "", "main", "feature/x", "feat/GG-28", "v1.2", "fonctionnalité", "a b", "a..b", "a~", "a^", "a:b", "a\\b", "a.lock", "a/b.lock", "a@{b",
		"a//b", ".a", "a/.b", "a.", "/a", "a/", "@", "@{", "a@", "@a", "a@{-1}", "HEAD", "head", "FETCH_HEAD", "MERGE_HEAD", "refs/heads/x", "refs/x",
		"x.lock.y", "a/.lock", "a.lock.", "-", "--", "-a", "a/-b", "a-/b", "a/./b", "a/../b", "...", "a...b", "a.b.c", "{", "}", "a{b", "a}b", "a{0}",
		"@{-1}x", "x@{-1}", "a\xffb")
	accepted := 0
	for _, name := range names {
		sentence, problem := gitgraph.BranchNameProblem(name)
		if problem {
			if sentence == "" {
				t.Errorf("%q: a problem with no sentence", name)
			}
			continue
		}
		accepted++
		ok, err := gitread.CheckBranchName(t.Context(), r.Root, name)
		if err != nil || !ok {
			t.Errorf("BranchNameProblem accepts %q and git says (%v, %v)", name, ok, err)
		}
	}
	if accepted < 100 {
		t.Errorf("only %d names of the corpus are accepted: the test proves little", accepted)
	}
}
