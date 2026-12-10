package gitlock

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// A name the repository chose must never take a lock path out of the git directory, and a line git
// (or a hook, or a file name) printed must never name one: both are held by fuzz targets, run on their
// seeds by `go test`.

func inside(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func FuzzValidRef(f *testing.F) {
	for _, s := range []string{"refs/heads/x", "refs/heads/../../x", "refs/heads/a.lock/b", "refs//x", "/abs", "refs/heads/\x00", "refs/heads/\xff",
		"refs/heads/a\\b", "refs/./x", "refs/heads/x/", "refs/x.lock"} {
		f.Add(s)
	}
	gd := filepath.Join(string(filepath.Separator), "repo", ".git")
	f.Fuzz(func(t *testing.T, ref string) {
		if !validRef(ref) {
			return
		}
		if p := filepath.Join(gd, filepath.FromSlash(ref+".lock")); !inside(gd, p) {
			t.Fatalf("the reference %q makes the lock path %q, which is outside %q", ref, p, gd)
		}
	})
}

func FuzzInText(f *testing.F) {
	r := gitrepo.New(f)
	gd := r.GitDir
	for _, s := range []string{
		"fatal: Unable to create '" + gd + "/index.lock': File exists.",
		"error: cannot lock ref 'refs/heads/x': Unable to create '" + gd + "/refs/heads/x.lock': File exists.",
		"error: could not delete reference refs/heads/y: Unable to create '" + gd + "/packed-refs.lock': File exists.",
		"fatal: Unable to create '" + gd + "/../../etc/x.lock': File exists.",
		"fatal: Unable to create '" + gd + "/a': File exists.' x.lock': File exists.",
		"fatal: Unable to create '.git/index.lock': File exists.",
		"fatal: Unable to create '../x/.git/index.lock': File exists.",
		"fatal: cannot lock ref 'refs/heads/a\nb': Unable to create '" + gd + "/x.lock': File exists.",
		"\x00fatal: Unable to create '" + gd + "/\x00.lock': File exists.",
		"error: could not lock config file .git/config: File exists",
		"error: could not lock config file " + gd + "/../../etc/x: File exists",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		held, ok := InText(context.Background(), r.Root, text)
		if !ok {
			if held != (Held{}) {
				t.Fatalf("a lock was named (%+v) that was not recognized", held)
			}
			return
		}
		if held.Rel == "" {
			return
		}
		if !strings.HasSuffix(held.Rel, ".lock") || strings.HasPrefix(held.Rel, "/") || strings.Contains(held.Rel, "\\") ||
			strings.Contains(held.Rel, "\x00") || strings.HasPrefix(held.Rel, "../") || strings.Contains(held.Rel, "/../") {
			t.Fatalf("the lock %q is not a clean path below the git directory (text %q)", held.Rel, text)
		}
		if p := filepath.Join(gd, filepath.FromSlash(held.Rel)); !inside(gd, p) {
			t.Fatalf("the lock %q names %q, which is outside %q (text %q)", held.Rel, p, gd, text)
		}
	})
}
