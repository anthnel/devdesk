package gitlock

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// conflicting is a repository with two branches that changed the same line: main and other. The tree is
// on main, clean.
func conflicting(t *testing.T) (*gitrepo.Repo, string) {
	t.Helper()
	r := gitrepo.New(t)
	r.Git("switch", "-q", "--create", "other")
	otherTip := r.CommitFile("README.md", "# other\n", "other edits the readme")
	r.Git("switch", "-q", "main")
	r.CommitFile("README.md", "# main\n", "main edits the readme")
	return r, otherTip
}

func TestNoOperationInACleanRepository(t *testing.T) {
	r := gitrepo.New(t)
	op, err := InProgress(context.Background(), r.Root)
	if err != nil || op != OpNone {
		t.Fatalf("InProgress = %q, %v, want none", op, err)
	}
}

// Each unfinished operation is recognized from the files git leaves, made by real git.
func TestEachUnfinishedOperationIsRecognized(t *testing.T) {
	start := map[Operation]func(t *testing.T, r *gitrepo.Repo, other string){
		OpMerge: func(t *testing.T, r *gitrepo.Repo, other string) {
			if out := r.Try("merge", "--no-commit", "--no-ff", other); out.Err == nil {
				t.Fatal("the merge had no conflict")
			}
		},
		OpCherryPick: func(t *testing.T, r *gitrepo.Repo, other string) {
			if out := r.Try("cherry-pick", other); out.Err == nil {
				t.Fatal("the cherry-pick had no conflict")
			}
		},
		OpRevert: func(t *testing.T, r *gitrepo.Repo, _ string) {
			// the commit that edited the readme can no longer be reverted once the readme moved on
			r.CommitFile("README.md", "# later\n", "later edit")
			if out := r.Try("revert", "HEAD~1"); out.Err == nil {
				t.Fatal("the revert had no conflict")
			}
		},
		OpRebase: func(t *testing.T, r *gitrepo.Repo, other string) {
			r.Git("switch", "-q", "other")
			if out := r.Try("rebase", "main"); out.Err == nil {
				t.Fatal("the rebase had no conflict")
			}
		},
	}
	for op, f := range start {
		t.Run(string(op), func(t *testing.T) {
			r, other := conflicting(t)
			f(t, r, other)
			got, err := InProgress(context.Background(), r.Root)
			if err != nil || got != op {
				t.Fatalf("InProgress = %q, %v, want %q", got, err, op)
			}
		})
	}
}

// What git leaves for the operations a test cannot start with a conflict is looked for by name.
func TestTheFilesOfTheOtherOperationsAreRecognized(t *testing.T) {
	for name, tt := range map[string]struct {
		make func(t *testing.T, gitDir string)
		want Operation
	}{
		"am": {func(t *testing.T, d string) {
			mkdir(t, d, "rebase-apply")
			touch(t, d, "rebase-apply/applying")
		}, OpAm},
		"rebase-apply without applying": {func(t *testing.T, d string) {
			mkdir(t, d, "rebase-apply")
		}, OpRebase},
		"rebase-merge": {func(t *testing.T, d string) { mkdir(t, d, "rebase-merge") }, OpRebase},
		"a sequencer alone": {func(t *testing.T, d string) {
			mkdir(t, d, "sequencer")
		}, OpSequence},
		"MERGE_HEAD":       {func(t *testing.T, d string) { touch(t, d, "MERGE_HEAD") }, OpMerge},
		"REVERT_HEAD":      {func(t *testing.T, d string) { touch(t, d, "REVERT_HEAD") }, OpRevert},
		"CHERRY_PICK_HEAD": {func(t *testing.T, d string) { touch(t, d, "CHERRY_PICK_HEAD") }, OpCherryPick},
	} {
		t.Run(name, func(t *testing.T) {
			r := gitrepo.New(t)
			tt.make(t, r.GitDir)
			got, err := InProgress(context.Background(), r.Root)
			if err != nil || got != tt.want {
				t.Fatalf("InProgress = %q, %v, want %q", got, err, tt.want)
			}
		})
	}
}

func TestEveryOperationIsInTheClosedList(t *testing.T) {
	for _, op := range []Operation{OpMerge, OpRebase, OpCherryPick, OpRevert, OpAm, OpSequence} {
		if !slices.Contains(Operations(), op) {
			t.Errorf("%q is not listed", op)
		}
	}
}

// The linked work tree has its own git directory: the operation of the main work tree is not the linked one's.
func TestAnOperationIsOfTheWorkTreeItIsIn(t *testing.T) {
	r := gitrepo.Worktree(t)
	touch(t, r.Main.GitDir, "MERGE_HEAD")
	if op, err := InProgress(context.Background(), r.Root); err != nil || op != OpNone {
		t.Fatalf("the linked work tree sees %q, %v", op, err)
	}
	if op, err := InProgress(context.Background(), r.Main.Root); err != nil || op != OpMerge {
		t.Fatalf("the main work tree sees %q, %v", op, err)
	}
}

// Only Lstat looks: a git directory that cannot be searched is not "no operation", and nothing is changed.
func TestADirectoryThatCannotBeSearchedIsNotKnown(t *testing.T) {
	if _, err := Detect("/nonexistent-dir/\x00bad"); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("err = %v, want ErrUnreadable", err)
	}
}

func TestDetectChangesNothing(t *testing.T) {
	r := gitrepo.New(t)
	touch(t, r.GitDir, "MERGE_HEAD")
	before := tree(t, r.GitDir)
	if _, err := Detect(r.GitDir); err != nil {
		t.Fatal(err)
	}
	if after := tree(t, r.GitDir); !slices.Equal(before, after) {
		t.Errorf("the git directory changed")
	}
}

func mkdir(t *testing.T, dir, rel string) {
	t.Helper()
	if err := os.MkdirAll(dir+"/"+rel, 0o755); err != nil {
		t.Fatal(err)
	}
}

func touch(t *testing.T, dir, rel string) {
	t.Helper()
	if err := os.WriteFile(dir+"/"+rel, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}
