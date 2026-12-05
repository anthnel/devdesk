package gitrepo

import (
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

type recorder struct {
	mu      sync.Mutex
	allowed []string
	left    []string
}

func (r *recorder) Allow(root string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.allowed = append(r.allowed, root)
}

func (r *recorder) Forget(root string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.left = append(r.left, root)
}

func TestAFactoryRegistersTheRootsItCreatesAndForgetsThemAtTheEnd(t *testing.T) {
	var wt, main string
	t.Run("inside", func(t *testing.T) {
		r := Worktree(t)
		wt, main = r.Root, r.Main.Root
		for _, p := range []string{r.Root, r.Main.Root, filepath.Join(r.Root, "src", "a.txt"), filepath.Join(r.Root, "no", "such", "file")} {
			if !Allowed(p) {
				t.Errorf("Allowed(%s) = false, want true", p)
			}
		}
		for _, p := range []string{
			r.Root + "-sibling",  // a prefix is not a parent
			filepath.Dir(r.Root), // the parent of a root is not allowed
			filepath.Join(r.Root, "..", ".."),
			os.TempDir(),
			moduleRoot(t), // DevDesk's own repository
			"",
			".",
		} {
			if Allowed(p) {
				t.Errorf("Allowed(%q) = true, want false", p)
			}
		}
		if !slices.Contains(Roots(), r.Root) {
			t.Errorf("Roots() = %v does not list %s", Roots(), r.Root)
		}
	})
	for _, p := range []string{wt, main} {
		if Allowed(p) {
			t.Errorf("%s is still allowed after the test that created it", p)
		}
	}
}

func TestARootIsAllowedThroughALinkAndItsRealPath(t *testing.T) {
	var link string
	t.Run("inside", func(t *testing.T) {
		r := New(t)
		link = filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(r.Root, link); err != nil {
			t.Skipf("no symbolic link here: %v", err)
		}
		if !Allowed(link) {
			t.Error("a path through a link to the root must be allowed: git reports real paths")
		}
		real, err := filepath.EvalSymlinks(r.Root)
		if err != nil {
			t.Fatal(err)
		}
		if !Allowed(real) {
			t.Error("the real path of the root must be allowed")
		}
		// a link that leaves the root is judged by where it leads
		out := filepath.Join(r.Root, "out")
		if err := os.Symlink(os.TempDir(), out); err == nil && Allowed(filepath.Join(out, "x")) {
			t.Error("a link inside the root that leads out of it must not widen the allowance")
		}
	})
}

func TestTheRegistrarIsToldOfEveryRootAndOfItsEnd(t *testing.T) {
	rec := &recorder{}
	t.Cleanup(SetRegistrar(rec))

	var bare, clone string
	t.Run("inside", func(t *testing.T) {
		r := Bare(t)
		c := r.Clone("work")
		bare, clone = r.Root, c.Root
		for _, p := range []string{bare, clone} {
			if !slices.Contains(rec.allowed, p) {
				t.Errorf("Allow was not called with %s: %v", p, rec.allowed)
			}
		}
		if len(rec.left) != 0 {
			t.Errorf("Forget was called too early: %v", rec.left)
		}
	})
	for _, p := range []string{bare, clone} {
		if !slices.Contains(rec.left, p) {
			t.Errorf("Forget was not called with %s: %v", p, rec.left)
		}
	}
}

func TestSetRegistrarReturnsTheWayBack(t *testing.T) {
	a, b := &recorder{}, &recorder{}
	restoreA := SetRegistrar(a)
	restoreB := SetRegistrar(b)
	t.Run("both", func(t *testing.T) { New(t) })
	restoreB()
	t.Run("a only", func(t *testing.T) { New(t) })
	restoreA()
	t.Run("none", func(t *testing.T) { New(t) })
	if len(b.allowed) == 0 || len(a.allowed) == 0 {
		t.Fatalf("recorders must be called: a=%v b=%v", a.allowed, b.allowed)
	}
	if len(a.allowed) != 1 || len(b.allowed) != 1 {
		t.Errorf("a registrar replaces the previous one, and restoring brings it back: a=%d b=%d", len(a.allowed), len(b.allowed))
	}
}

// -race: factories run in parallel while others read the registry.
func TestTheRegistryIsSafeUnderParallelUse(t *testing.T) {
	t.Run("group", func(t *testing.T) {
		for i := 0; i < 6; i++ {
			t.Run("w", func(t *testing.T) {
				t.Parallel()
				r := Empty(t)
				for j := 0; j < 50; j++ {
					_ = Roots()
					if !Allowed(r.Root) {
						t.Error("own root not allowed")
					}
				}
			})
		}
	})
}
