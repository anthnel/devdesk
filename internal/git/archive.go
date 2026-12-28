package git

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// ArchiveLocal returns the committed content of ref (HEAD when empty) in the
// repository at repoPath, as a tar stream.
//
// It is `git archive`, so what comes back is what was committed: no .git,
// nothing ignored, and no uncommitted edit — a template must not depend on the
// state of someone's working tree. subdir, when set, becomes the archive root.
// maxBytes (0 for the executor's default, 16 MiB) stops a repository larger
// than that from being buffered whole; the error is ErrOutputTooLarge.
//
// ref and subdir come from a catalog the user may not have written: they are
// revisions of the command and never options, whatever they start with. The
// archive is made under the Read profile, which empties the filter drivers (an
// archive checks the files out through their smudge filter) and takes no program
// of the repository's configuration. A directory below the top of a repository is
// that subdirectory, as it is for `git archive` run there.
func ArchiveLocal(ctx context.Context, repoPath, ref, subdir string, maxBytes int64) ([]byte, error) {
	loc, err := locate(ctx, repoPath)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%s is not a git repository", repoPath)
	}
	return archiveTree(ctx, loc.Top, treeish(ref, loc.Prefix+subdir), maxBytes)
}

// ArchiveRemote returns ref (the default branch when empty) of the repository
// at repoURL as a tar stream, fetching a single commit into a throwaway
// directory that is removed before returning.
//
// `fetch --depth 1 <ref>` rather than `clone --branch`: the latter refuses a
// commit SHA, and a template pinned to a SHA is the reproducible kind. token
// is offered over HTTPS exactly as Clone offers it.
//
// repoURL and ref are revisions of the command and never options. The fetch runs
// under the Network profile in a repository made empty for it, with no template
// (no hook), and the archive under the Read profile.
func ArchiveRemote(ctx context.Context, repoURL, ref, subdir, token string, maxBytes int64) ([]byte, error) {
	dir, err := os.MkdirTemp("", "devdesk-template-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	if err := gitexec.Init(ctx, dir); err != nil {
		return nil, err
	}
	if ref == "" {
		ref = "HEAD"
	}
	// the token is for the URL asked for: its own origin (an ssh URL has none and needs none)
	if _, err := fetch(ctx, dir, token, repoURL, []string{"--quiet", "--depth=1"}, repoURL, ref); err != nil {
		return nil, redirected(err)
	}
	return archiveTree(ctx, dir, treeish("FETCH_HEAD", subdir), maxBytes)
}

// archiveTree is the archive of a tree of the repository at top, refused when it holds a
// submodule.
func archiveTree(ctx context.Context, top, tree string, maxBytes int64) ([]byte, error) {
	if err := refuseSubmodules(ctx, top, tree); err != nil {
		return nil, err
	}
	out, err := run(ctx, call{repo: top, profile: gitexec.Read, sub: "archive",
		opts: []string{"--format=tar"}, revs: []string{tree}, maxOut: maxBytes})
	if err != nil {
		return nil, err
	}
	return []byte(out), nil
}

// treeish names the tree to archive: `ref` or `ref:subdir`, the latter making
// the subdirectory the archive root.
func treeish(ref, subdir string) string {
	if ref == "" {
		ref = "HEAD"
	}
	subdir = strings.Trim(strings.ReplaceAll(subdir, `\`, "/"), "/")
	if subdir == "" {
		return ref
	}
	return ref + ":" + subdir
}

// refuseSubmodules fails when tree holds a submodule. `git archive` writes one
// as an empty directory, so the template would arrive missing what it says it
// contains, and nothing would say so.
func refuseSubmodules(ctx context.Context, dir, tree string) error {
	out, err := read(ctx, dir, "ls-tree", []string{"-r"}, tree)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "160000 ") {
			_, path, _ := strings.Cut(line, "\t")
			return fmt.Errorf("%s is a git submodule, which a template cannot carry", path)
		}
	}
	return nil
}
