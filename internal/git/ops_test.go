package git

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

func TestCloneCopiesRepositoryContents(t *testing.T) {
	source := gitrepo.New(t)
	target := cloneTarget(t)

	if err := Clone(source.Root, target, CloneOptions{}); err != nil {
		t.Fatalf("Clone() error = %v", err)
	}

	if _, err := os.Stat(filepath.Join(target, "README.md")); err != nil {
		t.Errorf("cloned repo is missing README.md: %v", err)
	}
	if !DirExists(filepath.Join(target, ".git")) {
		t.Error("cloned repo has no .git directory")
	}
}

// The clone is a working copy Sync reads: it tracks the source.
func TestACloneTracksItsSource(t *testing.T) {
	source := gitrepo.New(t)
	target := cloneTarget(t)
	if err := Clone(source.Root, target, CloneOptions{}); err != nil {
		t.Fatalf("Clone() error = %v", err)
	}
	status, err := ReadStatus(target)
	if err != nil || !status.HasUpstream || status.Branch != "main" {
		t.Errorf("ReadStatus = %+v, %v; want a branch main with an upstream", status, err)
	}
}

func TestCloneFailsOnMissingSource(t *testing.T) {
	source := filepath.Join(gitrepo.NotARepository(t), "does-not-exist")

	if err := Clone(source, cloneTarget(t), CloneOptions{}); err == nil {
		t.Error("Clone() from a missing source returned no error")
	}
}

func TestCloneFailsWhenTargetIsNotEmpty(t *testing.T) {
	source := gitrepo.New(t)
	target := gitrepo.NotARepository(t)
	if err := os.WriteFile(filepath.Join(target, "existing.txt"), []byte("x"), 0o600); err != nil {
		t.Fatalf("writing existing file: %v", err)
	}

	if err := Clone(source.Root, target, CloneOptions{}); err == nil {
		t.Error("Clone() into a non-empty directory returned no error")
	}
}

// A failure reports git's own reason. It is what the clone list's Detail column
// shows, and without it a failed row says only that something went wrong.
func TestCloneReportsGitsReason(t *testing.T) {
	source := filepath.Join(gitrepo.NotARepository(t), "does-not-exist")

	err := Clone(source, cloneTarget(t), CloneOptions{})

	if err == nil {
		t.Fatal("Clone() from a missing source returned no error")
	}
	// "exit status 128" is what the bare ExitError says, and it is what this
	// used to return: git's stderr went to the null device.
	if strings.HasPrefix(err.Error(), "exit status") || strings.Contains(err.Error(), "gitexec") {
		t.Errorf("Clone() reported something that is not git's reason: %v", err)
	}
	if !strings.Contains(strings.ToLower(err.Error()), "repository") {
		t.Errorf("Clone() error does not name the problem: %v", err)
	}
}

func TestLastLineIsGitsReasonNotItsProgress(t *testing.T) {
	tests := []struct {
		name   string
		output string
		want   string
	}{
		{"the reason is last", "Cloning into 'x'...\nfatal: repository not found\n", "fatal: repository not found"},
		{"carriage returns are progress", "remote: Counting\rremote: Done\rfatal: boom\n", "fatal: boom"},
		{"trailing blank lines", "fatal: boom\n\n\n", "fatal: boom"},
		{"nothing at all", "   \n\n", ""},
		{
			"a transport failure reports ssh's reason, not git's footer",
			"Cloning into 'x'...\nHost key verification failed.\r\nfatal: Could not read from remote repository.\n\nPlease make sure you have the correct access rights\nand the repository exists.\n",
			"Host key verification failed.",
		},
		{
			"a rejected key is named",
			"git@gitlab.com: Permission denied (publickey).\nfatal: Could not read from remote repository.\n\nPlease make sure you have the correct access rights\nand the repository exists.\n",
			"git@gitlab.com: Permission denied (publickey).",
		},
		{
			"a transport failure with no reason keeps git's own line",
			"Cloning into 'x'...\nfatal: Could not read from remote repository.\n\nPlease make sure you have the correct access rights\nand the repository exists.\n",
			"fatal: Could not read from remote repository.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := lastLine(tt.output); got != tt.want {
				t.Errorf("lastLine() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDirExists(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatalf("writing file: %v", err)
	}

	tests := []struct {
		name string
		path string
		want bool
	}{
		{"existing directory", dir, true},
		{"nested missing path", filepath.Join(dir, "nope", "deeper"), false},
		{"a file is not a directory", file, false},
		{"empty path", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := DirExists(tt.path); got != tt.want {
				t.Errorf("DirExists(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}
