package gitread

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// GG-36b (DEVDESK-937, D248): the paths a stash entry would create: those it adds as tracked relative to HEAD, and
// those of its untracked part (the third parent). The view looks for ignored files at these paths before git runs.

// stashed stashes the work tree with its untracked files and returns the SHA of the entry.
func stashed(r *gitrepo.Repo) string {
	r.Git("stash", "push", "--include-untracked", "--message=entry")
	return r.Git("rev-parse", "refs/stash")
}

func subs(list []gitexec.Spec) []string {
	var out []string
	for _, s := range list {
		out = append(out, s.Sub)
	}
	return out
}

func sorted(s []string) []string {
	s = slices.Clone(s)
	slices.Sort(s)
	return s
}

func TestReadStashPaths(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile("new.txt", "new\n")
	r.Git("add", "--", "new.txt")
	r.WriteFile("README.md", "edited\n")
	r.WriteFile("d/x", "untracked\n")
	sha := stashed(r)
	rec := recordSpecs(t)

	got, err := ReadStashPaths(t.Context(), r.Root, sha)
	if err != nil {
		t.Fatalf("ReadStashPaths: %v", err)
	}
	if !slices.Equal(got.Added, []string{"new.txt"}) {
		t.Errorf("Added = %q, want [new.txt]: a modification is no added path", got.Added)
	}
	if want := []string{"README.md", "new.txt"}; !slices.Equal(got.Changed, want) {
		t.Errorf("Changed = %q, want %q", got.Changed, want)
	}
	if !slices.Equal(got.Untracked, []string{"d/x"}) {
		t.Errorf("Untracked = %q, want [d/x]", got.Untracked)
	}
	if got.Truncated {
		t.Error("Truncated on a whole read")
	}
	if want := []string{"diff-tree", "diff-tree", "rev-parse", "ls-tree"}; !slices.Equal(subs(rec.all()), want) {
		t.Errorf("commands = %q, want %q", subs(rec.all()), want)
	}
	for _, s := range rec.all() {
		if s.Profile != gitexec.Read || s.MaxOut <= 0 {
			t.Errorf("%s: profile %s, MaxOut %d; want a bounded Read", s.Sub, s.Profile, s.MaxOut)
		}
	}
}

// An entry made with nothing untracked has an empty third parent (git 2.47.3): nothing is listed.
func TestReadStashPathsWithoutAnUntrackedPart(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile("README.md", "edited\n")
	sha := stashed(r)
	rec := recordSpecs(t)

	got, err := ReadStashPaths(t.Context(), r.Root, sha)
	if err != nil {
		t.Fatalf("ReadStashPaths: %v", err)
	}
	if len(got.Added) != 0 || len(got.Untracked) != 0 || got.Truncated {
		t.Errorf("got %+v, want nothing added or untracked", got)
	}
	if want := []string{"diff-tree", "diff-tree", "rev-parse"}; !slices.Equal(subs(rec.all()), want) {
		t.Errorf("commands = %q, want %q", subs(rec.all()), want)
	}
}

// An entry made without --include-untracked has no third parent: `rev-parse` says so with exit 1.
func TestReadStashPathsWithoutAThirdParent(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile("README.md", "edited\n")
	r.Git("stash", "push")
	sha := r.Git("rev-parse", "refs/stash")
	rec := recordSpecs(t)

	got, err := ReadStashPaths(t.Context(), r.Root, sha)
	if err != nil {
		t.Fatalf("ReadStashPaths: %v", err)
	}
	if len(got.Added) != 0 || len(got.Untracked) != 0 || got.Truncated {
		t.Errorf("got %+v, want nothing added or untracked", got)
	}
	if want := []string{"diff-tree", "diff-tree", "rev-parse"}; !slices.Equal(subs(rec.all()), want) {
		t.Errorf("commands = %q, want %q", subs(rec.all()), want)
	}
}

// HEAD is the side of the comparison: a path the entry holds that HEAD has lost since is one an apply would create.
func TestReadStashPathsIsRelativeToHead(t *testing.T) {
	r := gitrepo.New(t)
	r.CommitFile("kept.txt", "one\n", "add kept")
	r.WriteFile("kept.txt", "two\n")
	sha := stashed(r)
	r.Git("rm", "-q", "--", "kept.txt")
	r.Git("commit", "-q", "-m", "remove kept")

	got, err := ReadStashPaths(t.Context(), r.Root, sha)
	if err != nil {
		t.Fatalf("ReadStashPaths: %v", err)
	}
	if !slices.Equal(got.Added, []string{"kept.txt"}) {
		t.Errorf("Added = %q, want [kept.txt]", got.Added)
	}
}

// Names are kept raw: nothing is quoted, split or read as an option or a revision.
func TestReadStashPathsKeepsHostileNamesRaw(t *testing.T) {
	skip.OnWindows(t, "a newline and a quote are no file name characters on Windows")
	r := gitrepo.New(t)
	staged := []string{"-added", "line\nbreak", "qu\"ote", "HEAD"}
	for _, name := range staged {
		r.WriteFile(name, "x\n")
		r.Git("add", "--", name)
	}
	untracked := []string{"-loose", "other\nline", "o'ne\"two", "dir/HEAD"}
	for _, name := range untracked {
		r.WriteFile(name, "x\n")
	}
	sha := stashed(r)

	got, err := ReadStashPaths(t.Context(), r.Root, sha)
	if err != nil {
		t.Fatalf("ReadStashPaths: %v", err)
	}
	if !slices.Equal(sorted(got.Added), sorted(staged)) {
		t.Errorf("Added = %q, want %q", got.Added, staged)
	}
	if !slices.Equal(sorted(got.Untracked), sorted(untracked)) {
		t.Errorf("Untracked = %q, want %q", got.Untracked, untracked)
	}
}

// A list cut at its cap says so: the view must not take what was read for the whole. The cap is lowered on the
// command itself, one list at a time.
func TestReadStashPathsSaysWhenAListIsCut(t *testing.T) {
	r := gitrepo.New(t)
	for _, name := range []string{"added-one", "added-two", "added-three"} {
		r.WriteFile(name, "x\n")
		r.Git("add", "--", name)
	}
	for _, name := range []string{"loose-one", "loose-two", "loose-three"} {
		r.WriteFile(name, "x\n")
	}
	sha := stashed(r)

	for _, sub := range []string{"diff-tree", "ls-tree"} {
		t.Run(sub, func(t *testing.T) {
			old := run
			run = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
				if s.Sub == sub {
					s.MaxOut = 12
				}
				return old(ctx, s)
			}
			t.Cleanup(func() { run = old })

			got, err := ReadStashPaths(t.Context(), r.Root, sha)
			if err != nil {
				t.Fatalf("ReadStashPaths: %v", err)
			}
			if !got.Truncated {
				t.Errorf("Truncated = false with `%s` cut: %+v", sub, got)
			}
		})
	}
}

// Only a full lowercase object name is read: anything else is refused before any process.
func TestReadStashPathsRefusesAnythingButAFullSHABeforeAnyProcess(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile("README.md", "edited\n")
	sha := stashed(r)

	for name, bad := range map[string]string{
		"empty": "", "HEAD": "HEAD", "a reference": "refs/stash@{0}", "an abbreviation": sha[:7],
		"uppercase": strings.ToUpper(sha), "a suffix": sha + "^3", "an option": "--all",
		"a newline": sha + "\n", "not hex": strings.Repeat("g", 40),
	} {
		t.Run(name, func(t *testing.T) {
			rec := recordSpecs(t)
			if _, err := ReadStashPaths(t.Context(), r.Root, bad); !errors.Is(err, ErrInvalidRequest) {
				t.Errorf("err = %v, want ErrInvalidRequest", err)
			}
			if n := len(rec.all()); n != 0 {
				t.Errorf("%d command(s) started: %q", n, subs(rec.all()))
			}
		})
	}
}

// The sweep of sweep_test.go reads an entry with no untracked part; this one reads a real entry, all three commands,
// in a repository armed with each vector.
func TestReadStashPathsStartsNoProgramOfTheRepository(t *testing.T) {
	for _, v := range gitrepo.Vectors() {
		t.Run(string(v), func(t *testing.T) {
			r := gitrepo.WithRemotes(t)
			r.WriteFile("new.txt", "new\n")
			r.Git("add", "--", "new.txt")
			r.WriteFile("loose.txt", "loose\n")
			sha := stashed(r)
			// a stale stat makes the raw control `status` read the content again, so that a filter runs every time
			old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
			if err := os.Chtimes(r.Path("README.md"), old, old); err != nil {
				t.Fatal(err)
			}
			tr := r.Arm(v)
			tr.Fire()
			tr.SentinelExists(t)
			tr.Reset()
			got, err := ReadStashPaths(t.Context(), r.Root, sha)
			if err != nil {
				t.Fatalf("ReadStashPaths: %v", err)
			}
			if len(got.Untracked) != 1 {
				t.Fatalf("the untracked part was not read: %+v", got)
			}
			tr.NoSentinel(t)
		})
	}
}

// A path that left HEAD since the entry was made and that the entry never changed is not one an apply writes.
func TestReadStashPathsSkipsWhatTheEntryNeverChanged(t *testing.T) {
	r := gitrepo.New(t)
	r.CommitFile("conf", "one\n", "add conf")
	r.WriteFile("README.md", "edited\n")
	sha := stashed(r)
	r.Git("rm", "-q", "--", "conf")
	r.Git("commit", "-q", "-m", "remove conf")

	got, err := ReadStashPaths(t.Context(), r.Root, sha)
	if err != nil {
		t.Fatalf("ReadStashPaths: %v", err)
	}
	if len(got.Added) != 0 {
		t.Errorf("Added = %q, want nothing", got.Added)
	}
}
