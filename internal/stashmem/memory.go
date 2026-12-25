// Package stashmem remembers which stash entries DevDesk made, per repository (GG-35, DEVDESK-924, D246).
//
// The memory of one repository is a JSON array of objects {sha, branch, worktree}, newest first, in
// <configuration directory>/data/git-stash/<sha256 hex of the common git directory>.json: a linked work tree shares the
// stack of its common directory, so it shares the file. Each entry is tied to the branch and the work tree it was made
// from, because git does not put the work tree in the subject of a stash. The file is never a source of truth for what
// the stack holds, it is the set of entries the view recognizes as its own; whoever uses it reads the stack to know what
// is still there. The format was never released, so there is no migration: a file of an older shape (an array of SHA
// strings) is a file this package cannot read, like any other.
//
// A write goes to a temporary file of its own (mode 0600, in a directory of mode 0700) and is renamed over the target,
// so a reader never sees half a file. The temporary file is removed on any failure.
//
// There is no lock between two processes: when two add at the same time the last rename wins and the other's entry can
// be dropped. That is the safe direction: an entry that is not recorded is foreign, and a foreign entry is never
// popped or dropped by the view.
//
// A file this package cannot read (not JSON, an unknown key, a missing sha, text after the array, an older shape, or
// over maxReadBytes) is an error, never "nothing recorded", and an add never replaces it: the entries it may hold are
// the user's to look at. Nothing in an error repeats a value read from the file or given by the caller.
//
// Caps. At most maxEntries entries and maxFileBytes bytes are kept: an add drops the oldest entries until both hold and
// always keeps the one just added, and refuses an entry that alone does not fit. A write of a whole list over either
// cap is refused, never cut. A read stops at maxReadBytes (a bounded reader, never the whole file at once); that cap is
// above the one of a write, so a file this package wrote is always readable. Each of branch and worktree is at most 4096
// bytes, so the size of an entry is bounded however hostile its text.
//
// The branch and the work tree are hostile text, since a branch name or a path can hold nearly anything: they are
// stored raw (valid UTF-8, no NUL, nothing else altered) and whoever displays them sanitises them first.
//
// Windows: the writes of the git view are greyed on Windows (D211), so this file is not written there today. The mode
// bits say nothing about a DACL there: the file inherits the ACL of its directory. It holds no secret (object names,
// branch names, work tree paths). A process of the same account could replace the directory by a link, which is the
// same exposure as config.yaml and is accepted.
package stashmem

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/anthnel/devdesk/internal/config"
)

// rename is the seam of the atomic write: the last step of it, replaced by a test to make it fail.
var rename = os.Rename

// objectName is a full object name: 40 hex digits (SHA-1) or 64 (SHA-256), lowercase.
var objectName = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// maxTextBytes is the most a branch or a work tree path may hold.
const maxTextBytes = 4096

// Entry is one stash entry DevDesk made, tied to where it was made (GG-35, criterion 5). Branch is stored raw (it may be
// hostile text: whoever displays it sanitises it) and is empty for a detached HEAD; Worktree is never empty.
type Entry struct {
	SHA      string `json:"sha"`
	Branch   string `json:"branch"`
	Worktree string `json:"worktree"`
}

// The caps of the memory. maxFileBytes is the size of the file a write keeps and maxReadBytes the size a read accepts:
// the first is below the second, so a file this package wrote is always readable. Package variables so a test lowers them.
var (
	maxEntries   = 500
	maxFileBytes = 512 << 10
	maxReadBytes = 1 << 20
)

// ReadOwned returns the entries recorded for the common git directory, newest first. A memory that does not exist yet
// reads as nil, nil; a file that is not what this package writes, or is over the read cap, is an error.
func ReadOwned(commonDir string) ([]Entry, error) {
	path, err := fileFor(commonDir)
	if err != nil {
		return nil, err
	}
	return readFile(path)
}

// AddOwned records e as the newest entry of the common git directory. An entry with the same SHA is replaced, so the
// origin kept is the one of the last add; the oldest entries go until the caps hold. A memory that cannot be read is
// left alone and the add fails.
func AddOwned(commonDir string, e Entry) error {
	path, err := fileFor(commonDir)
	if err != nil {
		return err
	}
	if err := checkEntry(e); err != nil {
		return err
	}
	old, err := readFile(path)
	if err != nil {
		return err
	}
	list := make([]Entry, 0, len(old)+1)
	list = append(list, e)
	for _, o := range old {
		if o.SHA != e.SHA {
			list = append(list, o)
		}
	}
	data, err := trimToCaps(list)
	if err != nil {
		return err
	}
	return writeFile(path, data)
}

// RemoveOwned forgets sha for the common git directory: read, filter, write. An absent memory or an absent SHA
// writes nothing and returns nil; a memory that cannot be read is an error and is never replaced. It only shrinks,
// so the caps of a write do not apply: a readable file that is over them can still be forgotten from.
// Like AddOwned it takes no lock: a RemoveOwned that races another writer can overwrite an entry just added, or bring
// back one just removed.
func RemoveOwned(commonDir, sha string) error {
	path, err := fileFor(commonDir)
	if err != nil {
		return err
	}
	if !objectName.MatchString(sha) {
		return errors.New("stashmem: the SHA is not a full lowercase hex object name")
	}
	old, err := readFile(path)
	if err != nil {
		return err
	}
	kept := make([]Entry, 0, len(old))
	for _, e := range old {
		if e.SHA != sha {
			kept = append(kept, e)
		}
	}
	if len(kept) == len(old) {
		return nil
	}
	data, err := encode(kept)
	if err != nil {
		return err
	}
	return writeFile(path, data)
}

// WriteOwned replaces the recorded entries of the common git directory, atomically. A list over the cap of entries or
// of bytes is refused: nothing is written and nothing is cut.
func WriteOwned(commonDir string, entries []Entry) error {
	path, err := fileFor(commonDir)
	if err != nil {
		return err
	}
	if err := checkEntries(entries); err != nil {
		return err
	}
	if len(entries) > maxEntries {
		return errors.New("stashmem: too many entries")
	}
	data, err := encode(entries)
	if err != nil {
		return err
	}
	if len(data) > maxFileBytes {
		return errors.New("stashmem: the list is too big to be recorded")
	}
	return writeFile(path, data)
}

// fileFor is the file of the memory of a common git directory.
func fileFor(commonDir string) (string, error) {
	if commonDir == "" {
		return "", errors.New("stashmem: no common git directory")
	}
	base, err := config.ConfigDir()
	if err != nil {
		return "", fmt.Errorf("stashmem: locating the configuration directory: %w", err)
	}
	sum := sha256.Sum256([]byte(commonDir))
	return filepath.Join(base, "data", "git-stash", hex.EncodeToString(sum[:])+".json"), nil
}

// checkEntries applies checkEntry to each entry. The value is never put in the error.
func checkEntries(entries []Entry) error {
	for i, e := range entries {
		if err := checkEntry(e); err != nil {
			return fmt.Errorf("entry %d: %w", i, err)
		}
	}
	return nil
}

// checkEntry refuses an entry the file could not hold or a consumer could not print: a SHA that is not a full object
// name, a branch or work tree that is not valid UTF-8, holds a NUL or is over maxTextBytes, or an empty work tree. The
// value is never put in the error.
func checkEntry(e Entry) error {
	switch {
	case !objectName.MatchString(e.SHA):
		return errors.New("stashmem: the SHA is not a full lowercase hex object name")
	case !validText(e.Branch):
		return errors.New("stashmem: the branch is not valid text of at most 4096 bytes")
	case e.Worktree == "" || !validText(e.Worktree):
		return errors.New("stashmem: the work tree is empty or not valid text of at most 4096 bytes")
	}
	return nil
}

// validText is valid UTF-8 with no NUL, of at most maxTextBytes bytes.
func validText(s string) bool {
	return len(s) <= maxTextBytes && utf8.ValidString(s) && strings.IndexByte(s, 0) < 0
}

// encode is the bytes of the file for a list: a JSON array (never null) and a newline, with the text kept as it is.
func encode(entries []Entry) ([]byte, error) {
	if entries == nil {
		entries = []Entry{}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(entries); err != nil {
		return nil, errors.New("stashmem: encoding the entries")
	}
	return buf.Bytes(), nil
}

// trimToCaps drops the oldest entries (the tail) of a newest-first list until it fits maxEntries and maxFileBytes, keeps
// the first one whatever happens, and returns the bytes to write. It fails when the first entry alone is over the size.
func trimToCaps(list []Entry) ([]byte, error) {
	list = list[:min(len(list), max(maxEntries, 1))]
	// the size of the file is "[", the objects, a comma between two of them, "]" and a newline: each object is the
	// encoding of its entry alone without the "[", the "]" and the newline
	size := 3 - 1
	for _, e := range list {
		one, err := encode([]Entry{e})
		if err != nil {
			return nil, err
		}
		size += len(one) - 3 + 1
	}
	for size > maxFileBytes && len(list) > 1 {
		one, err := encode(list[len(list)-1:])
		if err != nil {
			return nil, err
		}
		size -= len(one) - 3 + 1
		list = list[:len(list)-1]
	}
	data, err := encode(list)
	if err != nil {
		return nil, err
	}
	if len(data) > maxFileBytes {
		return nil, errors.New("stashmem: the entry is too big to be recorded")
	}
	return data, nil
}

// readFile reads and checks the memory file; a missing file is nil, nil.
func readFile(path string) ([]Entry, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("stashmem: opening the memory file")
	}
	defer func() { _ = f.Close() }()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil, errors.New("stashmem: the memory file is not a regular file")
	}
	raw, err := io.ReadAll(io.LimitReader(f, int64(maxReadBytes)+1))
	if err != nil {
		return nil, errors.New("stashmem: reading the memory file")
	}
	if len(raw) > maxReadBytes {
		return nil, errors.New("stashmem: the memory file is over the size a read accepts")
	}
	return decode(raw)
}

// decode parses the file: exactly one JSON array of objects with the three keys (branch may be missing), valid entries,
// and nothing but blanks after it.
func decode(raw []byte) ([]Entry, error) {
	errForeign := errors.New("stashmem: the memory file is not a list of entries")
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var items []*Entry
	if err := dec.Decode(&items); err != nil || items == nil {
		return nil, errForeign
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errForeign
	}
	entries := make([]Entry, 0, len(items))
	for _, it := range items {
		if it == nil || checkEntry(*it) != nil {
			return nil, errForeign
		}
		entries = append(entries, *it)
	}
	if len(entries) == 0 {
		return nil, nil
	}
	return slices.Clip(entries), nil
}

// writeFile replaces the file with data: a temporary file in the same directory, then the rename. The temporary file is
// removed whatever fails.
func writeFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return errors.New("stashmem: making the memory directory")
	}
	tmp, err := os.CreateTemp(dir, ".stash-*.tmp")
	if err != nil {
		return errors.New("stashmem: making a temporary file")
	}
	name := tmp.Name()
	done := false
	defer func() {
		if !done {
			_ = tmp.Close()
			_ = os.Remove(name)
		}
	}()
	if err := os.Chmod(name, 0o600); err != nil && !errors.Is(err, os.ErrPermission) {
		return errors.New("stashmem: securing the temporary file")
	}
	if _, err := tmp.Write(data); err != nil {
		return errors.New("stashmem: writing the temporary file")
	}
	if err := tmp.Sync(); err != nil {
		return errors.New("stashmem: writing the temporary file")
	}
	if err := tmp.Close(); err != nil {
		return errors.New("stashmem: writing the temporary file")
	}
	if err := rename(name, path); err != nil {
		return errors.New("stashmem: replacing the memory file")
	}
	done = true
	return nil
}
