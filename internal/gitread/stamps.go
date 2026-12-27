package gitread

import (
	"os"
	"path/filepath"
	"strings"
)

// PathStamp is what an `lstat` says of one path of the work tree (GG-33a): its absence, or its device, inode, mode,
// size and dates (mtime and ctime). A link is stamped as itself, never followed; nothing is read, so a FIFO costs nothing
// and a file nobody can read is stamped all the same. On Linux and macOS nothing is opened either; on Windows, where
// `lstat` has no file identifier and no change time, the path is opened for its attributes alone, sharing everything,
// and closed at once (fstat_windows.go, DEVDESK-1059).
type PathStamp struct {
	Missing                bool
	Dev, Ino, Mode         uint64
	Size, MtimeNs, CtimeNs int64
}

// stampPath is the stamp of one absolute path: a seam, so a test counts the calls. It is the one call StampPaths makes on a
// path of the status: its `lstat`, and on Windows the attribute-only open of statPath. A path that is not there is a stamp
// with Missing, not an error; "not there" is what missingErr proves (on Windows a share that went away is an error).
var stampPath = func(path string) (PathStamp, error) {
	fi, err := os.Lstat(fsPath(path))
	if missingErr(err) {
		return PathStamp{Missing: true}, nil
	}
	if err != nil {
		return PathStamp{}, err
	}
	s, err := statPath(path, fi)
	if missingErr(err) {
		return PathStamp{Missing: true}, nil
	}
	if err != nil {
		return PathStamp{}, err
	}
	return PathStamp{Dev: s.Dev, Ino: s.Ino, Mode: s.Mode, Size: s.Size, MtimeNs: s.MtimeNs, CtimeNs: s.CtimeNs}, nil
}

// StampPaths stamps the paths of a status, relative to the top of the work tree (an absolute path), to compare the files a
// hook may have touched before and after a commit. The map is keyed by the path as given. It is made of `lstat` only on
// Linux and macOS; on Windows each path is also opened for its attributes alone (fstat_windows.go).
// The paths are the repository's own text, so a path that could leave the work tree has no entry and makes the second
// result false: an empty one, an absolute one, one with a NUL or a `..` component, and one reached through a link (a
// component that is a symbolic link). A path below something that is not a folder, or in a folder that is not there, is
// stamped as missing. More than MaxFiles paths are not stamped past the cap, and the second result is false.
func StampPaths(top string, paths []string) (map[string]PathStamp, bool) {
	if !filepath.IsAbs(top) {
		return nil, false
	}
	ok := true
	if len(paths) > MaxFiles {
		paths, ok = paths[:MaxFiles], false
	}
	stamps := make(map[string]PathStamp, len(paths))
	parents := map[string]parentState{}
	for _, p := range paths {
		if _, done := stamps[p]; done {
			continue
		}
		parts, allowed := splitStatusPath(p)
		if !allowed {
			ok = false
			continue
		}
		switch checkParents(top, parts, parents) {
		case parentRefused:
			ok = false
			continue
		case parentGone:
			stamps[p] = PathStamp{Missing: true}
			continue
		}
		s, err := stampPath(filepath.Join(append([]string{top}, parts...)...))
		if err != nil {
			ok = false
			continue
		}
		stamps[p] = s
	}
	return stamps, ok
}

// splitStatusPath cuts a path of a status into its components, refusing what is not a relative path that stays below
// the top.
func splitStatusPath(p string) ([]string, bool) {
	if p == "" || strings.ContainsRune(p, 0) || strings.HasPrefix(p, "/") || filepath.IsAbs(p) {
		return nil, false
	}
	var parts []string
	for _, part := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == filepath.Separator }) {
		switch part {
		case "..":
			return nil, false
		case ".":
		default:
			parts = append(parts, part)
		}
	}
	return parts, len(parts) > 0
}

type parentState uint8

const (
	parentFolder  parentState = iota // every folder on the way is there and is a folder
	parentGone                       // one is not there, or is not a folder: nothing can be below it
	parentRefused                    // one is a link, or could not be looked at
)

// checkParents looks at each folder on the way to the last component with `lstat`: a link anywhere refuses the path, a
// folder that is missing or a file where a folder should be says the path is gone. The answers are kept by folder.
func checkParents(top string, parts []string, seen map[string]parentState) parentState {
	dir := top
	for _, part := range parts[:len(parts)-1] {
		dir = filepath.Join(dir, part)
		st, known := seen[dir]
		if !known {
			st = lstatParent(dir)
			seen[dir] = st
		}
		if st != parentFolder {
			return st
		}
	}
	return parentFolder
}

func lstatParent(dir string) parentState {
	fi, err := os.Lstat(fsPath(dir))
	switch {
	case missingErr(err):
		return parentGone
	case err != nil:
		return parentRefused
	case fi.Mode()&os.ModeSymlink != 0:
		return parentRefused
	case !fi.IsDir():
		return parentGone
	}
	return parentFolder
}
