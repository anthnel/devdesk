package gitread

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// Every read is built on a stable format and on the options a read may have (GG-8, criterion 4):
// the Read profile, an explicit machine format, NUL-terminated output where a name can hold a
// line feed, no color, and never --all.
func TestEveryReadUsesAStableFormat(t *testing.T) {
	r := gitrepo.WithRemotes(t)
	leaveOrphan(t, r)
	r.WriteFile("README.md", "changed\n")
	rec := recordSpecs(t)
	readEverything(t, r)
	got := rec.all()
	if len(got) < 15 {
		t.Fatalf("only %d commands were seen", len(got))
	}
	seen := map[string]bool{}
	for _, s := range got {
		seen[s.Sub] = true
		if s.Profile != gitexec.Read || s.Repo != r.Root {
			t.Errorf("%s: profile %v on %q", s.Sub, s.Profile, s.Repo)
		}
		for _, o := range s.Opts {
			for _, bad := range []string{"--all", "--color", "--ignore-submodules", "--ext-diff", "--textconv", "--paginate", "--show-signature", "--decorate", "--output", "--recurse-submodules"} {
				if strings.HasPrefix(o, bad) && (bad != "--all" || s.Sub != "remote get-url") {
					t.Errorf("%s has the option %s", s.Sub, o)
				}
			}
			if strings.Contains(o, "%D") || strings.Contains(o, "ahead-behind") || strings.Contains(o, "%G") || strings.Contains(o, "%(signature") {
				t.Errorf("%s asks for %s", s.Sub, o)
			}
		}
		for _, v := range append(append([]string(nil), s.Revs...), s.Paths...) {
			if strings.HasPrefix(v, "-") {
				t.Errorf("%s passes %q as a revision or a path", s.Sub, v)
			}
		}
		switch s.Sub {
		case "log":
			if slices.Contains(s.Opts, "--name-status") {
				// the files of a commit: one commit, no header, the first parent of a merge, a root
				// shown whatever log.showRoot says, NUL-separated names, and no revision but the hash
				for _, want := range []string{"-z", "--max-count=1", "--format=", "--diff-merges=first-parent", "--root", "-M", "--find-copies"} {
					if !slices.Contains(s.Opts, want) {
						t.Errorf("the files of a commit lack %s: %v", want, s.Opts)
					}
				}
				if len(s.Revs) != 1 || !isHash(s.Revs[0]) || len(s.Paths) != 0 {
					t.Errorf("the files of a commit: %v %v", s.Revs, s.Paths)
				}
				continue
			}
			if slices.Contains(s.Opts, "--format=%s") {
				// the subject of the commit a switch would leave on no branch (GG-27): one commit, NUL-terminated,
				// and no revision but the hash
				for _, want := range []string{"-z", "--max-count=1"} {
					if !slices.Contains(s.Opts, want) {
						t.Errorf("the subject of a commit lacks %s: %v", want, s.Opts)
					}
				}
				if len(s.Revs) != 1 || !isHash(s.Revs[0]) || len(s.Paths) != 0 {
					t.Errorf("the subject of a commit: %v %v", s.Revs, s.Paths)
				}
				continue
			}
			if slices.Contains(s.Opts, "--format=%H%x00%P") {
				// the commit HEAD is on and its parents (GG-33a): one commit, HEAD alone, never the other references
				for _, want := range []string{"-z", "--max-count=1", "--ignore-missing"} {
					if !slices.Contains(s.Opts, want) {
						t.Errorf("the commit HEAD is on lacks %s: %v", want, s.Opts)
					}
				}
				if !slices.Equal(s.Revs, []string{"HEAD"}) || len(s.Paths) != 0 {
					t.Errorf("the commit HEAD is on: %v %v", s.Revs, s.Paths)
				}
				continue
			}
			for _, want := range []string{"-z", "--topo-order", "--branches", "--remotes", "--tags", logFormat} {
				if !slices.Contains(s.Opts, want) {
					t.Errorf("log lacks %s: %v", want, s.Opts)
				}
			}
		case "status":
			for _, want := range []string{"--porcelain=v2", "-z", "--branch"} {
				if !slices.Contains(s.Opts, want) {
					t.Errorf("status lacks %s: %v", want, s.Opts)
				}
			}
			if !slices.ContainsFunc(s.Opts, func(o string) bool { return strings.HasPrefix(o, "--untracked-files=") }) {
				t.Errorf("status leaves the untracked files to the configuration: %v", s.Opts)
			}
		case "for-each-ref":
			// a namespace (ending in a slash), or the one branch the push of the view asks about, just before it
			oneBranch := len(s.Revs) == 1 && strings.HasPrefix(s.Revs[0], "refs/heads/") && !strings.HasSuffix(s.Revs[0], "/")
			if !slices.ContainsFunc(s.Opts, func(o string) bool { return strings.HasPrefix(o, "--format=") }) || len(s.Revs) == 0 ||
				(!oneBranch && slices.ContainsFunc(s.Revs, func(r string) bool { return !strings.HasSuffix(r, "/") })) {
				t.Errorf("for-each-ref: %v %v", s.Opts, s.Revs)
			}
			if i := slices.IndexFunc(s.Opts, func(o string) bool { return strings.HasPrefix(o, "--merged") }); i >= 0 {
				// the local branches HEAD already holds (GG-29b): the whole hash glued to the option, a cap, the local
				// namespace alone, never the negation
				if !strings.HasPrefix(s.Opts[i], "--merged=") || !isHash(strings.TrimPrefix(s.Opts[i], "--merged=")) ||
					!slices.ContainsFunc(s.Opts, func(o string) bool { return strings.HasPrefix(o, "--count=") }) ||
					slices.Contains(s.Opts, "--no-merged") || !slices.Equal(s.Revs, []string{"refs/heads/"}) || len(s.Paths) != 0 {
					t.Errorf("for-each-ref --merged: %v %v", s.Opts, s.Revs)
				}
			}
		case "remote get-url":
			// the address a push of the remote would use, rewrites applied: one remote, `--push --all`
			if !slices.Equal(s.Opts, []string{"--push", "--all"}) || len(s.Revs) != 1 {
				t.Errorf("remote get-url: %v %v", s.Opts, s.Revs)
			}
		case "stash list", "worktree list":
			if !slices.Contains(s.Opts, "-z") {
				t.Errorf("%s lacks -z: %v", s.Sub, s.Opts)
			}
		case "diff-tree":
			// the paths two commits differ on (a switch): two trees, the raw form with the modes, NUL-separated, a rename
			// listing its old path too, the two commits and no path
			for _, want := range []string{"-r", "-z", "--raw", "--no-renames"} {
				if !slices.Contains(s.Opts, want) {
					t.Errorf("the changed paths lack %s: %v", want, s.Opts)
				}
			}
			// in the paths of a stash entry (GG-36b) the first tree is HEAD or the first parent of the entry
			if len(s.Revs) != 2 || (s.Revs[0] != "HEAD" && !isHash(strings.TrimSuffix(s.Revs[0], "^1"))) || !isHash(s.Revs[1]) ||
				len(s.Paths) != 0 {
				t.Errorf("the changed paths: %v %v", s.Revs, s.Paths)
			}
		case "diff", "show":
			if !slices.Contains(s.Opts, "--no-color") || !slices.Contains(s.Opts, "-p") {
				t.Errorf("%s: %v", s.Sub, s.Opts)
			}
		case "rev-list":
			// the commits of one commit that no branch, tag or remote branch carries (GG-27): a count, a cap, the three
			// namespaces between two toggles, the commit, then each stash commit negated; never --all
			first := slices.Index(s.Opts, "--not")
			if first < 0 && slices.Contains(s.Opts, "--count") {
				// the commits of a branch's frozen tip that HEAD does not hold (GG-29): a count, a cap, the tip, then HEAD
				// negated unless it is unborn; no toggle, no namespace, never --all
				if !slices.ContainsFunc(s.Opts, func(o string) bool { return strings.HasPrefix(o, "--max-count=") }) ||
					slices.ContainsFunc(s.Opts, func(o string) bool { return o == "--branches" || o == "--tags" || o == "--remotes" }) {
					t.Errorf("rev-list of a branch: %v", s.Opts)
				}
				if len(s.Revs) == 0 || len(s.Revs) > 2 || !isHash(s.Revs[0]) || len(s.Paths) != 0 ||
					(len(s.Revs) == 2 && (!strings.HasPrefix(s.Revs[1], "^") || !isHash(s.Revs[1][1:]))) {
					t.Errorf("rev-list of a branch: %v %v", s.Revs, s.Paths)
				}
				continue
			}
			if first < 0 || !slices.Contains(s.Opts[first+1:], "--not") || !slices.Contains(s.Opts, "--count") ||
				!slices.ContainsFunc(s.Opts, func(o string) bool { return strings.HasPrefix(o, "--max-count=") }) {
				t.Errorf("rev-list: %v", s.Opts)
			}
			for _, want := range []string{"--branches", "--tags", "--remotes"} {
				if !slices.Contains(s.Opts, want) {
					t.Errorf("rev-list lacks %s: %v", want, s.Opts)
				}
			}
			if len(s.Revs) == 0 || !isHash(s.Revs[0]) || len(s.Paths) != 0 {
				t.Errorf("rev-list: %v %v", s.Revs, s.Paths)
			}
			for _, neg := range s.Revs[1:] {
				if !strings.HasPrefix(neg, "^") || !isHash(neg[1:]) {
					t.Errorf("rev-list: %q is not a negated hash", neg)
				}
			}
		case "check-ref-format":
			// a name checked by git (GG-28): the one form, three words. The executor adds no delimiter, so the name is
			// the only Rev, as written, and nothing but --branch is an option
			if !slices.Equal(s.Opts, []string{"--branch"}) || len(s.Revs) != 1 || len(s.Paths) != 0 {
				t.Errorf("check-ref-format: %v %v %v", s.Opts, s.Revs, s.Paths)
			}
		case "symbolic-ref", "rev-parse", "config":
		case "ls-tree":
			// the paths of a tree, from nothing: recursive, NUL-separated, names only, from the top of the work tree
			for _, want := range []string{"-r", "-z", "--name-only", "--full-tree"} {
				if !slices.Contains(s.Opts, want) {
					t.Errorf("ls-tree lacks %s: %v", want, s.Opts)
				}
			}
			if len(s.Revs) != 1 || !isHash(s.Revs[0]) || len(s.Paths) != 0 {
				t.Errorf("ls-tree: %v %v", s.Revs, s.Paths)
			}
		case "ls-files":
			if slices.Contains(s.Opts, "--others") {
				// the ignored files of the work tree (a switch): NUL-separated, from the ignore files only, whole or narrowed
				want := []string{"-z", "--ignored", "--exclude-standard"}
				if !slices.Contains(s.Opts, "--ignored") {
					// the files among some paths that the index does not track, ignored or not: no ignore option at all
					want = []string{"-z"}
					if len(s.Paths) == 0 || slices.Contains(s.Opts, "--exclude-standard") {
						t.Errorf("the untracked files take paths and no ignore option: %v %v", s.Opts, s.Paths)
					}
				}
				for _, w := range want {
					if !slices.Contains(s.Opts, w) {
						t.Errorf("the ignored files lack %s: %v", w, s.Opts)
					}
				}
				if len(s.Revs) != 0 {
					t.Errorf("the ignored files take no revision: %v", s.Revs)
				}
				continue
			}
			// the tracked paths, NUL-separated and in full, for the attributes of LFSInUse
			for _, want := range []string{"-z", "--cached", "--full-name", "--deduplicate"} {
				if !slices.Contains(s.Opts, want) {
					t.Errorf("ls-files lacks %s: %v", want, s.Opts)
				}
			}
		case "check-attr":
			if len(s.Revs) == 1 {
				// the filter of the files a switch writes, as the target commit says it (a hash as the source) or as the work
				// tree does (none): one attribute, the paths on the input
				if !slices.Contains(s.Opts, "-z") || !slices.Contains(s.Opts, "--stdin") || s.Revs[0] != "filter" || s.Stdin == nil || len(s.Paths) != 0 {
					t.Errorf("the filters: %v %v %v", s.Opts, s.Revs, s.Paths)
				}
				for _, o := range s.Opts {
					if v, ok := strings.CutPrefix(o, "--source="); ok && !isHash(v) {
						t.Errorf("the source of the attributes is %q, not a hash", v)
					}
				}
				continue
			}
			// every attribute that is set, one NUL-separated triple a path, the paths on the input
			for _, want := range []string{"-a", "-z", "--stdin"} {
				if !slices.Contains(s.Opts, want) {
					t.Errorf("check-attr lacks %s: %v", want, s.Opts)
				}
			}
			if s.Stdin == nil || len(s.Revs) != 0 || len(s.Paths) != 0 {
				t.Errorf("check-attr takes its paths on the standard input: %v %v", s.Revs, s.Paths)
			}
		default:
			t.Errorf("a command nobody listed: %s", s.Sub)
		}
	}
	for _, sub := range []string{"log", "status", "for-each-ref", "stash list", "worktree list", "diff", "show", "symbolic-ref", "rev-parse", "config", "ls-files", "check-attr", "ls-tree", "rev-list", "check-ref-format"} {
		if !seen[sub] {
			t.Errorf("no %s was started", sub)
		}
	}
}

// A name of the repository reaches git as a revision or a path and nowhere else: the options
// of every read are written by the code, so none holds a name that came from the repository.
func TestNamesOfTheRepositoryNeverReachTheOptionsOfARead(t *testing.T) {
	r := gitrepo.New(t)
	setRef(t, r, "refs/heads/HOSTILE-branch", r.Head())
	setRef(t, r, "refs/tags/HOSTILE-tag", r.Head())
	r.CommitFile("HOSTILE-file", "x\n", "a file with a name")
	r.WriteFile("HOSTILE-file", "y\n")
	rec := recordSpecs(t)
	readEverything(t, r)
	if _, err := ReadDiff(t.Context(), r.Root, DiffRequest{Target: DiffWorktree, Path: "HOSTILE-file"}); err != nil {
		t.Fatal(err)
	}
	var inPaths bool
	for _, s := range rec.all() {
		for _, o := range s.Opts {
			if strings.Contains(o, "HOSTILE") {
				t.Errorf("%s: the option %q holds a name of the repository", s.Sub, o)
			}
		}
		inPaths = inPaths || slices.Contains(s.Paths, "HOSTILE-file")
	}
	if !inPaths {
		t.Error("the path of the diff was not given as a path")
	}
}
