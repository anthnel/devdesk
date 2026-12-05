package gitrepo

import (
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
)

// Registrar is the hook a runtime guard plugs into. The harness tells it the
// root of every repository it creates, and again when the test that owns the
// repository ends. The guard that refuses a git command aimed anywhere else
// (GX-2, in the single git executor) implements it, or reads Allowed; this
// package does not guard anything itself, since nothing it could guard exists
// without that executor.
//
// Allow and Forget are called without any lock held, from the goroutine of the
// test, and from its cleanup for Forget. They may call Allowed and Roots.
type Registrar interface {
	// Allow is called with the root of a repository just created: the work
	// tree, or the git directory of a bare repository.
	Allow(root string)
	// Forget is called with the same value when the test ends, once.
	Forget(root string)
}

var registry struct {
	mu        sync.Mutex
	roots     map[string]int
	registrar Registrar
}

// SetRegistrar installs the Registrar that is told of the repositories created
// from now on, and returns the function that puts the previous one back. It
// replaces rather than adds, it is global state, and it does not combine with
// t.Parallel; a guard installs it once, from a TestMain. A repository that was
// created under a Registrar is forgotten by that same Registrar, whatever was
// installed since.
func SetRegistrar(r Registrar) (restore func()) {
	registry.mu.Lock()
	previous := registry.registrar
	registry.registrar = r
	registry.mu.Unlock()
	return func() {
		registry.mu.Lock()
		registry.registrar = previous
		registry.mu.Unlock()
	}
}

// register records a root and returns the function that forgets it. The root is
// kept as given and, when it differs, under its real path: git reports real
// paths (/private/var for /var on macOS).
func register(root string) (forget func()) {
	forms := []string{filepath.Clean(root)}
	if real := resolve(root); real != forms[0] {
		forms = append(forms, real)
	}

	registry.mu.Lock()
	if registry.roots == nil {
		registry.roots = map[string]int{}
	}
	for _, f := range forms {
		registry.roots[f]++
	}
	r := registry.registrar
	registry.mu.Unlock()
	if r != nil {
		r.Allow(forms[0])
	}

	return func() {
		registry.mu.Lock()
		for _, f := range forms {
			if registry.roots[f]--; registry.roots[f] <= 0 {
				delete(registry.roots, f)
			}
		}
		registry.mu.Unlock()
		if r != nil {
			r.Forget(forms[0])
		}
	}
}

// Roots returns the roots registered now, each under the name it was given and
// under its real path, sorted.
func Roots() []string {
	registry.mu.Lock()
	out := make([]string, 0, len(registry.roots))
	for r := range registry.roots {
		out = append(out, r)
	}
	registry.mu.Unlock()
	slices.Sort(out)
	return out
}

// Allowed reports whether an absolute path is a registered root or lies under
// one. The path is judged by where it really leads: a link to a root is
// allowed, a link inside a root that leads out of it is not, and a path that
// does not exist yet is judged by its nearest existing parent. A relative or
// empty path is never allowed.
func Allowed(path string) bool {
	if path == "" || !filepath.IsAbs(path) {
		return false
	}
	p := resolve(path)
	registry.mu.Lock()
	defer registry.mu.Unlock()
	for root := range registry.roots {
		if within(root, p) {
			return true
		}
	}
	return false
}

// resolve returns the real path of p: its nearest existing parent with links
// resolved, then what does not exist yet.
func resolve(p string) string {
	p = filepath.Clean(p)
	rest := ""
	for cur := p; ; {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

// within reports whether p is root or below it; a name that merely starts with
// the root's is not below it. Windows paths are compared without regard to case.
func within(root, p string) bool {
	if runtime.GOOS == "windows" {
		root, p = strings.ToLower(root), strings.ToLower(p)
	}
	if p == root {
		return true
	}
	if !strings.HasSuffix(root, string(filepath.Separator)) {
		root += string(filepath.Separator)
	}
	return strings.HasPrefix(p, root)
}
