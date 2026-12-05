package gitexec

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

func TestInitMakesAnEmptyDirectoryARepository(t *testing.T) {
	dir := gitrepo.NotARepository(t)
	if err := Init(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	loc, err := Locate(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	sameFile(t, loc.Top, dir)
	if _, err := Run(t.Context(), Spec{Repo: dir, Profile: Read, Sub: "status"}); err != nil {
		t.Errorf("a status of the new repository: %v", err)
	}
}

// What the directory already holds is not touched: Init never re-initialises a repository,
// and never lets a path that exists and is not ours be turned into one.
func TestInitRefusesWhatIsNotAnEmptyDirectory(t *testing.T) {
	r := newRepo(t)
	file := filepath.Join(gitrepo.NotARepository(t), "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{
		"a repository":                  r.Root,
		"a file":                        file,
		"a directory that is not there": filepath.Join(gitrepo.NotARepository(t), "missing"),
		"a relative path":               "relative",
	} {
		t.Run(name, func(t *testing.T) {
			if err := Init(t.Context(), dir); !errors.Is(err, ErrInvalidSpec) {
				t.Errorf("err = %v, want ErrInvalidSpec", err)
			}
		})
	}
}

// A template directory of the user's (init.templateDir) is how a hook gets into every new
// repository: none is copied, so a repository made to fetch into holds no hook at all.
func TestInitCopiesNoTemplate(t *testing.T) {
	skip.OnWindows(t, "the hook is a POSIX shell script")
	prog := gitrepo.NewSentinel(t)
	templates := filepath.Join(t.TempDir(), "templates")
	mkdirs(t, filepath.Join(templates, "hooks"))
	if err := os.WriteFile(filepath.Join(templates, "hooks", "post-checkout"), []byte(prog.ScriptText()), 0o755); err != nil {
		t.Fatal(err)
	}
	useGlobalConfig(t, "[init]\n\ttemplateDir = "+filepath.ToSlash(templates)+"\n")

	// the control: git copies it
	raw := filepath.Join(gitrepo.NotARepository(t), "raw")
	if err := rawGit(t, "init", "--quiet", raw); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(raw, ".git", "hooks", "post-checkout")); err != nil {
		t.Fatalf("the control did not copy the template, so the test proves nothing: %v", err)
	}

	dir := gitrepo.NotARepository(t)
	if err := Init(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "hooks", "post-checkout")); err == nil {
		t.Error("the template's hook was copied into the new repository")
	}
}

// GIT_DIR of the process that started DevDesk does not decide where the repository is made.
func TestInitIgnoresGitDir(t *testing.T) {
	other := newRepo(t)
	t.Setenv("GIT_DIR", other.GitDir)
	dir := gitrepo.NotARepository(t)
	if err := Init(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		t.Errorf("no repository in the directory: %v", err)
	}
}
