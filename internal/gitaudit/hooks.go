package gitaudit

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// hooksPath judges a local core.hooksPath. Hooks are code the repository ships, and a
// folder outside the repository is a folder a third party may write in between this audit
// and the run, so only a folder inside the repository passes (a relative value is read
// against the work tree, which is where git runs a hook). A folder that cannot be judged is
// refused, never guessed.
func hooksPath(_ parsedKey, e entry, repo string) judgement {
	switch inside, readable := hooksInside(repo, e.value, e.hasValue); {
	case !readable:
		return pass(Refused, ReasonHooksUnread)
	case !inside:
		return pass(Refused, ReasonHooksOut)
	}
	return judgement{class: Safe, hooksInRepo: true}
}

// hooksInside reports whether the folder a value names is inside repo once every link is
// resolved, and whether that could be told at all.
//
// What it does not read: `~` and `%(prefix)/` are expanded by git from its own
// environment, so they are outside whatever they mean. A `..` element is refused rather
// than cleaned: cleaning `link/..` lexically gives the parent of the link, while the
// system gives the parent of its target. An empty value is read by git as the root.
func hooksInside(repo, value string, hasValue bool) (inside, readable bool) {
	if !hasValue || value == "" || repo == "" {
		return false, false
	}
	if strings.HasPrefix(value, "~") || strings.HasPrefix(value, "%(") {
		return false, true
	}
	for _, elem := range strings.FieldsFunc(value, func(r rune) bool { return r == '/' || r == '\\' }) {
		if elem == ".." {
			return false, false
		}
	}
	target := value
	if !filepath.IsAbs(target) {
		if strings.HasPrefix(target, "/") || strings.HasPrefix(target, `\`) || filepath.VolumeName(target) != "" {
			return false, false // rooted without a drive, or a drive without a root: not ours to read
		}
		target = filepath.Join(repo, target)
	}
	root, ok := resolve(repo)
	if !ok {
		return false, false
	}
	dir, ok := resolve(target)
	if !ok {
		return false, false
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return false, true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel), true
}

// resolve returns the path with every link resolved. A path that does not exist yet is
// resolved through its nearest existing parent (a hooks folder is not required to exist);
// a link that does not resolve (dangling, or a loop) is not judged.
func resolve(path string) (string, bool) {
	rest := ""
	for {
		real, err := filepath.EvalSymlinks(path)
		if err == nil {
			return filepath.Join(real, rest), true
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", false
		}
		if _, lerr := os.Lstat(path); lerr == nil {
			return "", false // it exists as a link that leads nowhere
		}
		parent := filepath.Dir(path)
		if parent == path {
			return "", false
		}
		rest = filepath.Join(filepath.Base(path), rest)
		path = parent
	}
}
