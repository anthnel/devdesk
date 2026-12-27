package gitread

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// gitDirState lists everything under the git directory: name, kind, size, mode, modification
// time and, for a file, a hash of its bytes. Nothing is left out: the index, its lock, a shared
// index, a commit graph, a reflog, a pack, a ref.
func gitDirState(t *testing.T, dir string) map[string]string {
	t.Helper()
	m := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// os.Lstat, not d.Info(): on Windows the entry of a directory listing is the copy NTFS keeps in the parent folder,
		// refreshed lazily, so the walk itself (which opens each folder) moved the mtime of logs/refs between two snapshots
		// of a git directory nothing wrote to (DEVDESK-1066). Lstat reads the file's own record.
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		sum := ""
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			h := sha256.Sum256(data)
			sum = hex.EncodeToString(h[:])
		}
		mtime := info.ModTime().UnixNano()
		if strings.HasPrefix(filepath.Base(p), "sharedindex.") {
			// the one tolerated difference: git sets the date of the shared file of a split
			// index to now whenever it reads the index, so that a gc keeps it. Its bytes, its
			// size and its name are still compared, and it takes no lock.
			mtime = 0
		}
		m[filepath.ToSlash(rel)] = fmt.Sprintf("%v size=%d mtime=%d %s", info.Mode(), info.Size(), mtime, sum)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func changedBetween(before, after map[string]string) []string {
	var out []string
	for k, v := range after {
		if before[k] != v {
			out = append(out, fmt.Sprintf("%s: %q -> %q", k, before[k], v))
		}
	}
	for k := range before {
		if _, ok := after[k]; !ok {
			out = append(out, "removed "+k)
		}
	}
	sort.Strings(out)
	return out
}

// staleSplitIndex makes a repository whose index is out of date in every way a read could be
// tempted to refresh it: a split index (a shared index file next to the index), entries of
// files that are the same but have a new date, a modified file, a staged one and an untracked one.
func staleSplitIndex(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := gitrepo.New(t)
	r.SetConfig("core.splitIndex", "true")
	rawGit(t, r, "update-index", "--split-index")
	rawGit(t, r, "status", "--porcelain") // a settled index: the entries carry their stat data
	later := time.Now().Add(time.Hour)
	for _, f := range []string{"src/a.txt", "src/b.txt"} {
		if err := os.Chtimes(r.Path(filepath.FromSlash(f)), later, later); err != nil {
			t.Fatal(err)
		}
	}
	r.WriteFile("README.md", "# dirty\n")
	r.WriteFile("staged.txt", "s\n")
	rawGit(t, r, "add", "--", "staged.txt")
	r.WriteFile("untracked.txt", "u\n")
	leaveOrphan(t, r)
	time.Sleep(30 * time.Millisecond)
	return r
}

// A read changes nothing under .git (GG-8 criterion 2): no index rewritten, no index.lock taken
// even for an instant, no shared index, no commit graph. The check compares the whole directory,
// names, sizes, dates and bytes, before and after each read, on a repository whose index is stale
// and split. `git diff` is the one that refreshes an index by default (diff.autoRefreshIndex),
// which GIT_OPTIONAL_LOCKS does not stop.
func TestNoReadChangesAnythingUnderTheGitDirectory(t *testing.T) {
	reads := map[string]func(r *gitrepo.Repo) error{
		"head":    func(r *gitrepo.Repo) error { _, e := ReadHead(t.Context(), r.Root); return e },
		"state":   func(r *gitrepo.Repo) error { _, e := ReadState(t.Context(), r.Root); return e },
		"commits": func(r *gitrepo.Repo) error { _, e := ReadCommits(t.Context(), r.Root, CommitsRequest{}); return e },
		"status": func(r *gitrepo.Repo) error {
			for _, m := range []UntrackedMode{UntrackedNormal, UntrackedAll, UntrackedNo} {
				if _, e := ReadStatus(t.Context(), r.Root, StatusRequest{Untracked: m}); e != nil {
					return e
				}
			}
			return nil
		},
		"refs":    func(r *gitrepo.Repo) error { _, e := ReadRefs(t.Context(), r.Root, RefsRequest{}); return e },
		"stashes": func(r *gitrepo.Repo) error { _, e := ReadStashes(t.Context(), r.Root); return e },
		"commits on no reference": func(r *gitrepo.Repo) error {
			// the commit HEAD is on (a branch carries it) and the orphan (the subject is read too)
			if _, e := ReadUnreachable(t.Context(), r.Root, r.Head()); e != nil {
				return e
			}
			o, _ := orphans.Load(r.Root)
			u, e := ReadUnreachable(t.Context(), r.Root, o.(string))
			if e == nil && u.Count != 1 {
				e = ErrUnexpectedOutput
			}
			return e
		},
		"the name of a branch": func(r *gitrepo.Repo) error {
			for _, name := range []string{"feature/x", "a b", "@{-1}", "-x"} {
				if _, e := CheckBranchName(t.Context(), r.Root, name); e != nil {
					return e
				}
			}
			return nil
		},
		"the digest of the index": func(r *gitrepo.Repo) error {
			_, e := ReadIndexDigest(t.Context(), r.Root)
			return e
		},
		"the existence of a commit": func(r *gitrepo.Repo) error {
			for _, c := range []string{r.Head(), strings.Repeat("b", 40)} {
				if _, e := ReadCommitExists(t.Context(), r.Root, c); e != nil {
					return e
				}
			}
			return nil
		},
		"the branches HEAD holds": func(r *gitrepo.Repo) error {
			_, e := ReadMergedBranches(t.Context(), r.Root, r.Head())
			return e
		},
		"worktrees": func(r *gitrepo.Repo) error { return readWorktreesIfThereIsTheForm(t, t.Context(), r.Root) },
		"diff of the work tree": func(r *gitrepo.Repo) error {
			if _, e := ReadDiff(t.Context(), r.Root, DiffRequest{Target: DiffWorktree}); e != nil {
				return e
			}
			if _, e := ReadDiff(t.Context(), r.Root, DiffRequest{Target: DiffWorktree, Path: "src/a.txt"}); e != nil {
				return e
			}
			_, e := ReadDiff(t.Context(), r.Root, DiffRequest{Target: DiffWorktree, Path: "src/a.txt", WholeFile: true})
			return e
		},
		"diff of the index": func(r *gitrepo.Repo) error {
			if _, e := ReadDiff(t.Context(), r.Root, DiffRequest{Target: DiffStaged}); e != nil {
				return e
			}
			_, e := ReadDiff(t.Context(), r.Root, DiffRequest{Target: DiffStaged, WholeFile: true})
			return e
		},
		"diff of a commit": func(r *gitrepo.Repo) error {
			if _, e := ReadDiff(t.Context(), r.Root, DiffRequest{Target: DiffCommit, Commit: r.Head()}); e != nil {
				return e
			}
			_, e := ReadDiff(t.Context(), r.Root, DiffRequest{Target: DiffCommit, Commit: r.Head(), WholeFile: true})
			return e
		},
		"the target of a push": func(r *gitrepo.Repo) error {
			_, e := ReadPushTarget(t.Context(), r.Root, "main", "origin")
			return e
		},
		"files of a commit": func(r *gitrepo.Repo) error {
			_, e := ReadCommitFiles(t.Context(), r.Root, CommitFilesRequest{Commit: r.Head()})
			return e
		},
	}
	for name, read := range reads {
		t.Run(name, func(t *testing.T) {
			r := staleSplitIndex(t)
			before := gitDirState(t, r.GitDir)
			if err := read(r); err != nil {
				t.Fatal(err)
			}
			if d := changedBetween(before, gitDirState(t, r.GitDir)); len(d) > 0 {
				t.Errorf("the read changed the git directory:\n%s", strings.Join(d, "\n"))
			}
		})
	}
	t.Run("everything", func(t *testing.T) {
		r := staleSplitIndex(t)
		before := gitDirState(t, r.GitDir)
		readEverything(t, r)
		if d := changedBetween(before, gitDirState(t, r.GitDir)); len(d) > 0 {
			t.Errorf("the reads changed the git directory:\n%s", strings.Join(d, "\n"))
		}
	})
	// the control: the same stale repository, read by a plain git, is changed
	t.Run("control", func(t *testing.T) {
		r := staleSplitIndex(t)
		before := gitDirState(t, r.GitDir)
		rawGit(t, r, "diff")
		if len(changedBetween(before, gitDirState(t, r.GitDir))) == 0 {
			t.Fatal("control: a plain git diff left .git as it was; this test proves nothing")
		}
	})
}
