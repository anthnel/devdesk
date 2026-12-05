package gitaudit

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/skip"
)

func TestHooksPath(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	mustMkdir(t, filepath.Join(root, ".husky", "_"))
	mustMkdir(t, filepath.Join(root, ".git", "hooks"))

	tests := []struct {
		name         string
		value        string
		inside, read bool
	}{
		{"relative husky folder", ".husky/_", true, true},
		{"relative folder that does not exist yet", "tools/hooks", true, true},
		{"dot slash", "./.husky/_", true, true},
		{"absolute inside", filepath.Join(root, ".husky", "_"), true, true},
		{"absolute inside, missing", filepath.Join(root, "later", "hooks"), true, true},
		{"the git directory's own hooks", filepath.Join(root, ".git", "hooks"), true, true},
		{"the work tree itself", ".", true, true},
		{"absolute outside", outside, false, true},
		{"absolute outside, missing", filepath.Join(outside, "no", "such"), false, true},
		{"home", "~/hooks", false, true},
		{"another user's home", "~someone/hooks", false, true},
		{"prefix", "%(prefix)/hooks", false, true},
		{"empty", "", false, false},
		{"a parent element", "../elsewhere", false, false},
		{"a parent element after a name", ".husky/../../x", false, false},
		{"a parent element, backslash", `.husky\..\..\x`, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inside, readable := hooksInside(root, tt.value, true)
			if inside != tt.inside || readable != tt.read {
				t.Errorf("hooksInside(%q) = %v, %v; want %v, %v", tt.value, inside, readable, tt.inside, tt.read)
			}
		})
	}
	if inside, readable := hooksInside(root, "", false); inside || readable {
		t.Errorf("a key with no value: %v, %v", inside, readable)
	}
}

// A link inside the repository that leads out is outside, and one that leads nowhere is not
// judged (a missing target is not "inside").
func TestHooksPathFollowsLinks(t *testing.T) {
	skip.OnWindows(t, "creating a symbolic link needs a privilege on Windows")
	root := t.TempDir()
	outside := t.TempDir()
	mustMkdir(t, filepath.Join(root, "real"))
	mustLink(t, outside, filepath.Join(root, "out"))
	mustLink(t, filepath.Join(root, "real"), filepath.Join(root, "in"))
	mustLink(t, filepath.Join(root, "missing-target"), filepath.Join(root, "dangling"))

	tests := []struct {
		name         string
		value        string
		inside, read bool
	}{
		{"a link that stays inside", "in", true, true},
		{"under a link that stays inside", "in/x", true, true},
		{"a link to outside", "out", false, true},
		{"under a link to outside", "out/hooks", false, true},
		{"a dangling link", "dangling", false, false},
		{"under a dangling link", "dangling/x", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inside, readable := hooksInside(root, tt.value, true)
			if inside != tt.inside || readable != tt.read {
				t.Errorf("hooksInside(%q) = %v, %v; want %v, %v", tt.value, inside, readable, tt.inside, tt.read)
			}
		})
	}
}

func TestHooksPathVerdict(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if _, j := classify(kv("core.hooksPath", ".husky/_"), root); j.class != Safe || !j.hooksInRepo {
		t.Errorf("inside: %+v", j)
	}
	if _, j := classify(kv("core.hooksPath", outside), root); j.class != Refused || j.reason != ReasonHooksOut {
		t.Errorf("outside: %+v", j)
	}
	if _, j := classify(kv("core.hooksPath", "../x"), root); j.class != Refused || j.reason != ReasonHooksUnread {
		t.Errorf("unjudgeable: %+v", j)
	}
	if _, j := classify(entry{key: "core.hooksPath"}, root); j.class != Refused || j.reason != ReasonHooksUnread {
		t.Errorf("no value: %+v", j)
	}
}

func mustMkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func mustLink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}
