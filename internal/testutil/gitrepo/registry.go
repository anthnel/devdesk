package gitrepo

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/anthnel/devdesk/internal/gitexec/rootguard"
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

// separators are the characters that cut a path into elements.
var separators = func() string {
	if filepath.Separator == '/' {
		return "/"
	}
	return "/\\"
}()

// init hands the registry to the run-time guard of the single git executor
// (internal/gitexec/rootguard): in a test binary that imports this package, gitexec.Run
// refuses, with a panic naming DEVDESK-GG, a repository no factory below created. The two
// meet in a leaf package because gitexec cannot import the harness and the harness cannot
// import gitexec (its own tests import the harness).
func init() { rootguard.SetSource(Allowed) }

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
	if real, ok := resolve(root); ok && real != forms[0] {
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
// allowed, a link inside a root that leads out of it is not (nor the `..` that
// follows it), and a path that does not exist yet is judged by its nearest
// existing parent. A relative or empty path is never allowed, nor one that
// cannot be judged: a link that cannot be resolved, a `..` after a component
// that does not exist.
func Allowed(path string) bool {
	if path == "" || !filepath.IsAbs(path) {
		return false
	}
	p, ok := resolve(path)
	if !ok {
		return false
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	for root := range registry.roots {
		if within(root, p) {
			return true
		}
	}
	return false
}

// resolve returns the real path of p, and false when p cannot be judged. The
// path goes to EvalSymlinks as it was written, never cleaned first: cleaning
// folds "link/../x" into "x" before the link is followed, and a `..` after a
// link leads out of the link's target, not out of its parent. The nearest
// existing parent is resolved and what does not exist yet is appended. It
// cannot be judged when what does not exist yet holds a `..` (it would be
// folded lexically after all), or when a component exists but cannot be
// resolved (a dangling link, or one in a loop: where it claims to lead is not a
// place).
func resolve(p string) (string, bool) {
	var rest []string
	for cur := p; ; {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			if slices.Contains(rest, "..") {
				return "", false
			}
			return filepath.Join(append([]string{real}, rest...)...), true
		}
		// Lstat of the name itself: with a trailing separator it would follow a link.
		if _, err := os.Lstat(strings.TrimRight(cur, separators)); err == nil {
			return "", false
		}
		parent, base, ok := splitLast(cur)
		if !ok {
			return "", false
		}
		rest = append([]string{base}, rest...)
		cur = parent
	}
}

// splitLast cuts the last element off a path without cleaning what is left
// (filepath.Dir would). It reports false when there is no element to cut.
func splitLast(p string) (parent, base string, ok bool) {
	vol := filepath.VolumeName(p)
	body := strings.TrimRight(p[len(vol):], separators)
	i := strings.LastIndexAny(body, separators)
	if i < 0 {
		return "", "", false
	}
	return vol + body[:i+1], body[i+1:], true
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
