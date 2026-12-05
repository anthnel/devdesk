package git

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// fixtureRepo builds a repository with a committed file, a subdirectory, an
// ignored file and an uncommitted edit — everything ArchiveLocal must tell apart.
// The harness commits the content as written, with no conversion, so no
// line-ending setting of the machine reaches the archive.
func fixtureRepo(t *testing.T) *gitrepo.Repo {
	t.Helper()
	r := gitrepo.Empty(t)
	r.CommitFile("README.md", "committed\n", "readme")
	r.CommitFile("app/main.go", "package main\n", "app")
	r.CommitFile(".gitignore", "secret.env\n", "ignore")

	r.WriteFile("README.md", "edited but not committed\n")
	r.WriteFile("secret.env", "TOKEN=1\n")
	return r
}

func names(t *testing.T, raw []byte) map[string]string {
	t.Helper()
	out := map[string]string{}
	tr := tar.NewReader(bytes.NewReader(raw))
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		body, _ := io.ReadAll(tr)
		out[h.Name] = string(body)
	}
}

func TestArchiveLocalIsWhatWasCommitted(t *testing.T) {
	r := fixtureRepo(t)

	raw, err := ArchiveLocal(context.Background(), r.Root, "", "", 0)
	if err != nil {
		t.Fatalf("ArchiveLocal() error = %v", err)
	}
	got := names(t, raw)

	if got["README.md"] != "committed\n" {
		t.Errorf("README.md = %q, want the committed content, not the working-tree edit", got["README.md"])
	}
	if _, ok := got["secret.env"]; ok {
		t.Error("an ignored, untracked file is in the template")
	}
	for name := range got {
		if name == ".git" || len(name) > 4 && name[:5] == ".git/" {
			t.Errorf("%q is in the template", name)
		}
	}
}

func TestArchiveLocalRootsAtASubdirectory(t *testing.T) {
	r := fixtureRepo(t)

	raw, err := ArchiveLocal(context.Background(), r.Root, "", "app", 0)
	if err != nil {
		t.Fatalf("ArchiveLocal() error = %v", err)
	}
	got := names(t, raw)
	if len(got) != 1 || got["main.go"] == "" {
		t.Errorf("files = %v, want only main.go at the root", got)
	}
}

// A directory below the top of a repository is that subdirectory, as `git archive` run in it
// has always made it: a template pointed at a folder of a repository is the folder.
func TestArchiveLocalOfAFolderOfARepositoryIsTheFolder(t *testing.T) {
	r := fixtureRepo(t)

	raw, err := ArchiveLocal(context.Background(), r.Path("app"), "", "", 0)
	if err != nil {
		t.Fatalf("ArchiveLocal() error = %v", err)
	}
	if got := names(t, raw); len(got) != 1 || got["main.go"] == "" {
		t.Errorf("files = %v, want only main.go at the root", got)
	}
}

func TestArchiveLocalHonoursARef(t *testing.T) {
	r := fixtureRepo(t)
	r.Git("tag", "v1")
	r.CommitFile("later.txt", "x", "later")

	raw, err := ArchiveLocal(context.Background(), r.Root, "v1", "", 0)
	if err != nil {
		t.Fatalf("ArchiveLocal() error = %v", err)
	}
	if _, ok := names(t, raw)["later.txt"]; ok {
		t.Error("v1 contains a file committed after it")
	}
}

func TestArchiveLocalRefusesADirectoryThatIsNotARepository(t *testing.T) {
	if _, err := ArchiveLocal(context.Background(), gitrepo.NotARepository(t), "", "", 0); err == nil {
		t.Fatal("ArchiveLocal() accepted a plain directory")
	}
}

// A reference that starts with a dash is a reference, whatever git would make of it as an
// argument: the executor puts it after --end-of-options, so no option is read, no file is
// written and no program starts. (It used to be refused case by case.)
func TestAReferenceThatLooksLikeAnOptionIsLiteral(t *testing.T) {
	skip.OnWindows(t, "the program is a POSIX shell script")
	r := fixtureRepo(t)
	prog := gitrepo.NewSentinel(t)
	out := filepath.Join(t.TempDir(), "written")

	for _, ref := range []string{"--output=" + out, "--exec=" + prog.Script(), "-p", "--format=zip", "--remote=" + r.Root} {
		if _, err := ArchiveLocal(context.Background(), r.Root, ref, "", 0); err == nil {
			t.Errorf("ArchiveLocal accepted the reference %q", ref)
		}
		if _, err := ArchiveLocal(context.Background(), r.Root, "", ref, 0); err == nil {
			t.Errorf("ArchiveLocal accepted the subdirectory %q", ref)
		}
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("an option wrote a file")
	}
	prog.NoSentinel(t)
}

// The URL of a remote template is an operand: with --upload-pack spelled in it, git reads it as
// the name of a repository that is not there. The control is the same words given to git raw,
// which start the program.
func TestAURLThatLooksLikeAnOptionIsLiteral(t *testing.T) {
	skip.OnWindows(t, "the program is a POSIX shell script")
	gitrepo.ScratchTemp(t)
	r := fixtureRepo(t)
	prog := gitrepo.NewSentinel(t)

	r.Try("fetch", "--upload-pack="+prog.Script(), r.Root, "HEAD")
	prog.SentinelExists(t)
	prog.Reset()

	for _, url := range []string{"--upload-pack=" + prog.Script(), "-c"} {
		if _, err := ArchiveRemote(context.Background(), url, "", "", "", 0); err == nil {
			t.Errorf("ArchiveRemote accepted the URL %q", url)
		}
	}
	// and a reference that is an option is a reference
	if _, err := ArchiveRemote(context.Background(), r.Root, "--upload-pack="+prog.Script(), "", "", 0); err == nil {
		t.Error("ArchiveRemote accepted a reference that is an option")
	}
	prog.NoSentinel(t)
}

// ArchiveRemote is exercised against a local path: git treats it as a remote
// for fetch, and it needs no network.
func TestArchiveRemoteFetchesABranchAndASHA(t *testing.T) {
	gitrepo.ScratchTemp(t)
	r := fixtureRepo(t)
	sha := r.Head()
	r.SetConfig("uploadpack.allowAnySHA1InWant", "true")

	for name, ref := range map[string]string{"default": "", "branch": "main", "sha": sha} {
		t.Run(name, func(t *testing.T) {
			raw, err := ArchiveRemote(context.Background(), r.Root, ref, "", "", 0)
			if err != nil {
				t.Fatalf("ArchiveRemote(%q) error = %v", ref, err)
			}
			if names(t, raw)["README.md"] != "committed\n" {
				t.Errorf("README.md is not the committed content")
			}
		})
	}
}

// The throwaway directory is gone when the archive is, whether it worked or not.
func TestArchiveRemoteLeavesNoDirectoryBehind(t *testing.T) {
	scratch := gitrepo.ScratchTemp(t)
	r := fixtureRepo(t)

	if _, err := ArchiveRemote(context.Background(), r.Root, "", "", "", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := ArchiveRemote(context.Background(), filepath.Join(scratch, "nowhere"), "", "", "", 0); err == nil {
		t.Fatal("a fetch of nothing succeeded")
	}
	if entries, _ := os.ReadDir(scratch); len(entries) != 0 {
		t.Errorf("the temporary directory holds %d entries after the archives", len(entries))
	}
}

func TestArchiveLocalStopsAtTheByteLimit(t *testing.T) {
	r := fixtureRepo(t)

	_, err := ArchiveLocal(context.Background(), r.Root, "", "", 512)
	if !errors.Is(err, ErrOutputTooLarge) {
		t.Fatalf("ArchiveLocal() error = %v, want ErrOutputTooLarge", err)
	}
}

func TestArchiveLocalRefusesASubmodule(t *testing.T) {
	r := fixtureRepo(t)
	// A gitlink is what a submodule is in the tree; no second repository needed.
	r.Git("update-index", "--add", "--cacheinfo",
		"160000,1234567890123456789012345678901234567890,vendor/lib")
	r.Git("commit", "--quiet", "-m", "add a submodule")

	_, err := ArchiveLocal(context.Background(), r.Root, "", "", 0)
	if err == nil || !strings.Contains(err.Error(), "vendor/lib") {
		t.Fatalf("ArchiveLocal() error = %v, want a refusal naming the submodule", err)
	}
}

// An archive checks the files out through the repository's filter drivers (smudge), which are
// programs its configuration names: none runs, the files come out as committed. The raw command
// is the control, on a second repository.
func TestArchiveLocalRunsNoFilterDriverOfTheRepository(t *testing.T) {
	control := gitrepo.New(t).Arm(gitrepo.FilterSmudge)
	control.Fire()
	control.SentinelExists(t)

	r := gitrepo.New(t)
	tr := r.Arm(gitrepo.FilterSmudge)
	raw, err := ArchiveLocal(context.Background(), r.Root, "", "", 0)
	if err != nil {
		t.Fatalf("ArchiveLocal() error = %v", err)
	}
	if names(t, raw)["README.md"] == "" {
		t.Error("the archive has no README.md")
	}
	tr.NoSentinel(t)
}
