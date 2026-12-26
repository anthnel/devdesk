package gitexec

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// DEVDESK-1057: git before 2.43 does not take `--end-of-options` in check-attr (it keeps `--`), and the
// executor put one before the attribute names: `check-attr -z --stdin --end-of-options filter` ended 255
// on git 2.32.7, so every read of the filters (the stage, the switch, the sweep) failed on the minimum git.
// The names go bare, and each is held to git's rule for an attribute name, which no option passes.

func attrSpec(root string, revs ...string) Spec {
	return Spec{Repo: root, Profile: Read, Sub: "check-attr", Opts: []string{"-z", "--stdin"}, Revs: revs,
		Stdin: strings.NewReader("a.txt\x00")}
}

func TestCheckAttrTakesItsAttributeNamesBare(t *testing.T) {
	s := attrSpec(absentRepo, "filter", "diff")
	if err := s.validate(); err != nil {
		t.Fatal(err)
	}
	want := []string{"check-attr", "-z", "--stdin", "filter", "diff"}
	if got := buildArgv(s); !slices.Equal(got, want) {
		t.Errorf("argv = %q, want %q", got, want)
	}
}

func TestCheckAttrRefusesWhatIsNotAnAttributeName(t *testing.T) {
	for _, name := range []string{"-a", "--all", "--end-of-options", "--source=HEAD", "a b", "a/b", "é", "a=b", "!x"} {
		if err := attrSpec(absentRepo, name).validate(); err == nil {
			t.Errorf("the attribute name %q is accepted", name)
		}
	}
	for _, name := range []string{"filter", "diff", "merge", "text", "eol", "my-attr", "a.b_c", "X9"} {
		if err := attrSpec(absentRepo, name).validate(); err != nil {
			t.Errorf("the attribute name %q is refused: %v", name, err)
		}
	}
	for _, opts := range [][]string{{"-z"}, {"-z", "--stdin", "-a"}, {"-z", "--stdin", "--all"}, {"--all"}} {
		s := attrSpec(absentRepo, "filter")
		s.Opts = opts
		if err := s.validate(); err == nil {
			t.Errorf("a check-attr of names with %q is accepted: without --stdin, or after -a, a bare word is a path", opts)
		}
	}
	// every attribute, the paths on the input, no name: unchanged (LFSInUse)
	all := attrSpec(absentRepo)
	all.Opts = []string{"-a", "-z", "--stdin"}
	if err := all.validate(); err != nil {
		t.Errorf("check-attr -a -z --stdin with no name is refused: %v", err)
	}
	s := attrSpec(absentRepo, "filter")
	s.Paths = []string{"a.txt"}
	if err := s.validate(); err == nil {
		t.Error("a check-attr with a path is accepted: the bare form has no place for one")
	}
}

// The control is the git on PATH: the form the executor builds is read by it, on every git from the minimum.
func TestCheckAttrOfTheExecutorRunsOnThisGit(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile(".gitattributes", "*.txt filter=x\n")
	res, err := Run(context.Background(), attrSpec(r.Root, "filter"))
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, res.Stderr)
	}
	if res.Stdout != "a.txt\x00filter\x00x\x00" {
		t.Errorf("stdout = %q", res.Stdout)
	}
}
