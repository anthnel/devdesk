package stashmem

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// GG-35 (DEVDESK-924, D246): the memory of the stash entries DevDesk made. One JSON array of objects {sha, branch,
// worktree} per common git directory, newest first, under the configuration directory. Each entry is tied to the branch
// and the work tree it was made from, because git does not put the work tree in the subject of a stash. The file is never
// a source of truth for what the stack holds: it is the set of entries the view recognizes as its own.

var (
	sha1a = strings.Repeat("a", 40)
	sha1b = strings.Repeat("b", 40)
	sha1c = strings.Repeat("c", 40)
	sha64 = strings.Repeat("d", 64)
)

const (
	commonA = "/work/repo-a/.git"
	treeA   = "/work/repo-a"
)

// ent is an entry made on main in the first work tree.
func ent(sha string) Entry { return Entry{SHA: sha, Branch: "main", Worktree: treeA} }

func shas(entries []Entry) []string {
	var out []string
	for _, e := range entries {
		out = append(out, e.SHA)
	}
	return out
}

// isolate points the home directory at a fresh one: nothing of these tests may touch the real ~/.devdesk.
func isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for _, k := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(k, home)
	}
	return home
}

// lower sets a cap of the package for the test and puts it back.
func lower[T any](t *testing.T, p *T, v T) {
	t.Helper()
	old := *p
	*p = v
	t.Cleanup(func() { *p = old })
}

// dirOf and fileOf say where the memory of a common directory lives: <config dir>/data/git-stash/<sha256 hex>.json.
func dirOf(home string) string { return filepath.Join(home, ".devdesk", "data", "git-stash") }

func fileOf(home, commonDir string) string {
	sum := sha256.Sum256([]byte(commonDir))
	return filepath.Join(dirOf(home), hex.EncodeToString(sum[:])+".json")
}

func mustRead(t *testing.T, commonDir string) []Entry {
	t.Helper()
	got, err := ReadOwned(commonDir)
	if err != nil {
		t.Fatalf("ReadOwned: %v", err)
	}
	return got
}

func mustWrite(t *testing.T, commonDir string, entries ...Entry) {
	t.Helper()
	if err := WriteOwned(commonDir, entries); err != nil {
		t.Fatalf("WriteOwned: %v", err)
	}
}

func mustAdd(t *testing.T, commonDir string, e Entry) {
	t.Helper()
	if err := AddOwned(commonDir, e); err != nil {
		t.Fatalf("AddOwned: %v", err)
	}
}

func rawFile(t *testing.T, home, commonDir string) string {
	t.Helper()
	raw, err := os.ReadFile(fileOf(home, commonDir))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestWriteAndRead(t *testing.T) {
	isolate(t)
	want := []Entry{
		{SHA: sha1b, Branch: "feature/x", Worktree: "/work/repo-a-wt"},
		{SHA: sha1a, Branch: "main", Worktree: treeA},
		{SHA: sha64, Branch: "", Worktree: treeA}, // a detached HEAD has no branch
	}
	mustWrite(t, commonA, want...)
	if got := mustRead(t, commonA); !slices.Equal(got, want) {
		t.Errorf("read %v, wrote %v: the order is the order written, newest first, and each entry keeps its origin", got, want)
	}
}

func TestAnEmptyListIsWrittenAndReadBack(t *testing.T) {
	home := isolate(t)
	mustWrite(t, commonA, ent(sha1a))
	mustWrite(t, commonA)
	if got := mustRead(t, commonA); len(got) != 0 {
		t.Errorf("read %v after an empty write", got)
	}
	var parsed []Entry
	if err := json.Unmarshal([]byte(rawFile(t, home, commonA)), &parsed); err != nil || parsed == nil {
		t.Errorf("the file is not a JSON array (%v): %s", err, rawFile(t, home, commonA))
	}
}

func TestAddPrepends(t *testing.T) {
	isolate(t)
	mustWrite(t, commonA, ent(sha1a), ent(sha1b))
	mustAdd(t, commonA, ent(sha1c))
	if got, want := shas(mustRead(t, commonA)), []string{sha1c, sha1a, sha1b}; !slices.Equal(got, want) {
		t.Errorf("read %v, want %v", got, want)
	}
}

func TestAddToAnAbsentFileMakesIt(t *testing.T) {
	isolate(t)
	e := Entry{SHA: sha1a, Branch: "topic", Worktree: "/elsewhere"}
	mustAdd(t, commonA, e)
	if got := mustRead(t, commonA); !slices.Equal(got, []Entry{e}) {
		t.Errorf("read %v, want %v", got, e)
	}
}

// A SHA that is already there is not there twice, the newest answer is that it is the newest, and the origin it carries is
// the one of the last add: the branch may have been renamed and the work tree moved since.
func TestAddDeDuplicatesMovesToTheFrontAndUpdatesTheOrigin(t *testing.T) {
	isolate(t)
	mustWrite(t, commonA, ent(sha1a), ent(sha1b), ent(sha1c))
	moved := Entry{SHA: sha1b, Branch: "renamed", Worktree: "/moved/repo-a"}
	mustAdd(t, commonA, moved)
	want := []Entry{moved, ent(sha1a), ent(sha1c)}
	if got := mustRead(t, commonA); !slices.Equal(got, want) {
		t.Errorf("read %v, want %v: the same three entries, none twice, the one added last first with its new origin", got, want)
	}
}

func TestReadOfAMissingFileIsNilAndNoError(t *testing.T) {
	home := isolate(t)
	got, err := ReadOwned(commonA)
	if err != nil || got != nil {
		t.Errorf("ReadOwned = %v, %v; want nil, nil", got, err)
	}
	if _, err := os.Stat(filepath.Join(home, ".devdesk")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a read made something under the configuration directory: %v", err)
	}
}

// The file is where the plan says: a JSON array of objects with the three keys, nothing else.
func TestTheFileIsAJSONArrayOfObjectsUnderTheConfigurationDirectory(t *testing.T) {
	home := isolate(t)
	a := Entry{SHA: sha1a, Branch: "main", Worktree: treeA}
	b := Entry{SHA: sha64, Branch: "feature", Worktree: "/other"}
	mustWrite(t, commonA, a, b)
	raw, err := os.ReadFile(fileOf(home, commonA))
	if err != nil {
		t.Fatalf("no file at %s: %v", fileOf(home, commonA), err)
	}
	var parsed []map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil || len(parsed) != 2 {
		t.Fatalf("the file holds %q (%v), want the JSON array of two objects", raw, err)
	}
	for i, want := range []Entry{a, b} {
		obj := parsed[i]
		if len(obj) != 3 || obj["sha"] != want.SHA || obj["branch"] != want.Branch || obj["worktree"] != want.Worktree {
			t.Errorf("object %d = %v, want exactly the keys sha, branch and worktree of %v", i, obj, want)
		}
	}
}

// The directory is private and so is the file.
func TestTheFileAndItsDirectoryArePrivate(t *testing.T) {
	skip.OnWindows(t, "the mode bits of Windows say nothing about who can read")
	home := isolate(t)
	mustWrite(t, commonA, ent(sha1a))
	if st, err := os.Stat(dirOf(home)); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("the directory is %v (%v), want 0700", st, err)
	}
	if st, err := os.Stat(fileOf(home, commonA)); err != nil || st.Mode().Perm()&0o077 != 0 {
		t.Errorf("the file is %v (%v), want no right for the group or the others", st, err)
	}
}

func TestTwoCommonDirectoriesAreTwoFiles(t *testing.T) {
	home := isolate(t)
	other := "/work/repo-b/.git"
	mustWrite(t, commonA, ent(sha1a))
	mustWrite(t, other, ent(sha1b))
	if got := shas(mustRead(t, commonA)); !slices.Equal(got, []string{sha1a}) {
		t.Errorf("A reads %v", got)
	}
	if got := shas(mustRead(t, other)); !slices.Equal(got, []string{sha1b}) {
		t.Errorf("B reads %v", got)
	}
	if fileOf(home, commonA) == fileOf(home, other) {
		t.Fatal("the test names one file for two directories")
	}
	for _, c := range []string{commonA, other} {
		if _, err := os.Stat(fileOf(home, c)); err != nil {
			t.Errorf("no file for %s: %v", c, err)
		}
	}
}

// Nothing is kept in the process: a fresh call, and a file changed behind the package's back, are read as they are.
func TestTheMemorySurvivesAReopen(t *testing.T) {
	home := isolate(t)
	mustWrite(t, commonA, ent(sha1a))
	mustAdd(t, commonA, ent(sha1b))
	if got := shas(mustRead(t, commonA)); !slices.Equal(got, []string{sha1b, sha1a}) {
		t.Fatalf("read %v", got)
	}
	behind := `[{"sha":"` + sha1c + `","branch":"b","worktree":"/w"}]`
	if err := os.WriteFile(fileOf(home, commonA), []byte(behind), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := mustRead(t, commonA); !slices.Equal(got, []Entry{{SHA: sha1c, Branch: "b", Worktree: "/w"}}) {
		t.Errorf("read %v: a copy is kept somewhere", got)
	}
}

// The last step of a write fails: the previous file is byte for byte what it was, the call says so, and no temporary
// file is left in the directory.
func TestAFailedRenameLeavesThePreviousFileIntact(t *testing.T) {
	home := isolate(t)
	mustWrite(t, commonA, ent(sha1a))
	before := rawFile(t, home, commonA)

	failure := errors.New("the disk went away")
	old := rename
	rename = func(string, string) error { return failure }
	t.Cleanup(func() { rename = old })

	if err := WriteOwned(commonA, []Entry{ent(sha1b)}); err == nil {
		t.Error("WriteOwned reported success though the rename failed")
	}
	if err := AddOwned(commonA, ent(sha1c)); err == nil {
		t.Error("AddOwned reported success though the rename failed")
	}
	if after := rawFile(t, home, commonA); after != before {
		t.Errorf("the file is %q, was %q", after, before)
	}
	entries, err := os.ReadDir(dirOf(home))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("the directory holds %v, want the one file (no temporary left behind)", names)
	}
}

// A failed first write leaves no file: a read is still "nothing recorded", never a half file.
func TestAFailedFirstWriteLeavesNoFile(t *testing.T) {
	isolate(t)
	old := rename
	rename = func(string, string) error { return errors.New("no") }
	t.Cleanup(func() { rename = old })
	if err := WriteOwned(commonA, []Entry{ent(sha1a)}); err == nil {
		t.Fatal("WriteOwned reported success though the rename failed")
	}
	rename = old
	// the control: the same call works once the disk is back, so the nil below is not a stub's answer to everything
	mustWrite(t, commonA, ent(sha1a))
	if got := mustRead(t, commonA); len(got) != 1 {
		t.Errorf("read %v after a write that worked", got)
	}
}

// There is no lock: two writers may each drop what the other added, which is the safe direction (an entry that is not
// recorded is foreign, so read-only). What may never happen is a file that does not parse, or a write that fails
// because the other one is using the same temporary name.
func TestConcurrentAddsLeaveAParseableFileWithOneOfThem(t *testing.T) {
	home := isolate(t)
	const rounds = 25
	for i := range rounds {
		_ = os.RemoveAll(dirOf(home))
		var wg sync.WaitGroup
		errs := make(chan error, 2)
		for _, s := range []string{sha1a, sha1b} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := AddOwned(commonA, ent(s)); err != nil {
					errs <- err
				}
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Errorf("round %d: AddOwned failed: %v", i, err)
		}
		raw, err := os.ReadFile(fileOf(home, commonA))
		if err != nil {
			t.Fatalf("round %d: %v", i, err)
		}
		var parsed []Entry
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Fatalf("round %d: the file does not parse: %v\n%s", i, err, raw)
		}
		if !slices.Contains(shas(parsed), sha1a) && !slices.Contains(shas(parsed), sha1b) {
			t.Fatalf("round %d: the file holds neither SHA: %v", i, parsed)
		}
	}
}

// A reader never sees half a file while a writer replaces it.
func TestAReaderNeverSeesAHalfWrittenFile(t *testing.T) {
	isolate(t)
	mustWrite(t, commonA, ent(sha1a))
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if i%2 == 0 {
				_ = WriteOwned(commonA, []Entry{ent(sha1a), ent(sha1b), ent(sha1c), ent(sha64)})
			} else {
				_ = WriteOwned(commonA, []Entry{ent(sha1a)})
			}
		}
	}()
	for range 300 {
		if _, err := ReadOwned(commonA); err != nil {
			close(stop)
			wg.Wait()
			t.Fatalf("a read met a file that does not parse: %v", err)
		}
	}
	close(stop)
	wg.Wait()
}

// A file that is not what this package writes is an error, never "nothing recorded", and an add does not replace it:
// the entries it may hold are the user's to look at. The format of the first draft (an array of SHA strings) was never
// released, so it is not migrated: it is such a file.
func TestACorruptOrForeignFileIsAnErrorAndIsNotOverwrittenByAnAdd(t *testing.T) {
	good := func(extra string) string {
		return `[{"sha":"` + sha1a + `","branch":"main","worktree":"/w"` + extra + `}]`
	}
	for name, content := range map[string]string{
		"not JSON":                    "this is not json",
		"a truncated array":           `[{"sha":"` + sha1a + `",`,
		"an object":                   `{"a": 1}`,
		"numbers":                     `[1, 2]`,
		"an empty file":               "",
		"JSON followed by junk":       good("") + " junk",
		"two arrays":                  good("") + good(""),
		"null":                        `null`,
		"the old format: strings":     `["` + sha1a + `"]`,
		"the old format: two strings": `["` + sha1a + `","` + sha1b + `"]`,
		"an unknown key":              good(`,"note":"x"`),
		"an unknown key, any case":    good(`,"Extra":1`),
		"a missing sha":               `[{"branch":"main","worktree":"/w"}]`,
		"an empty sha":                `[{"sha":"","branch":"main","worktree":"/w"}]`,
		"an abbreviated sha":          `[{"sha":"abc1234","branch":"main","worktree":"/w"}]`,
		"an upper case sha":           `[{"sha":"` + strings.ToUpper(sha1a) + `","branch":"main","worktree":"/w"}]`,
		"an empty worktree":           `[{"sha":"` + sha1a + `","branch":"main","worktree":""}]`,
		"a missing worktree":          `[{"sha":"` + sha1a + `","branch":"main"}]`,
		"a null entry":                `[null]`,
		"an empty object":             `[{}]`,
		"a number for the branch":     `[{"sha":"` + sha1a + `","branch":1,"worktree":"/w"}]`,
		"a good entry then a bad one": `[{"sha":"` + sha1a + `","branch":"main","worktree":"/w"},{"sha":"x","branch":"main","worktree":"/w"}]`,
	} {
		t.Run(name, func(t *testing.T) {
			home := isolate(t)
			path := fileOf(home, commonA)
			// a sound file reads, or the errors below would hold for the wrong reason
			mustWrite(t, commonA, ent(sha1a))
			if got := mustRead(t, commonA); !slices.Equal(shas(got), []string{sha1a}) {
				t.Fatalf("read %v", got)
			}
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if got, err := ReadOwned(commonA); err == nil {
				t.Errorf("ReadOwned = %v, nil; want an error", got)
			}
			if err := AddOwned(commonA, ent(sha1b)); err == nil {
				t.Error("AddOwned reported success on a file it cannot read")
			}
			if after, err := os.ReadFile(path); err != nil || string(after) != content {
				t.Errorf("the file is now %q (%v), was %q", after, err, content)
			}
		})
	}
}

// What is recorded is a full object name: 40 hex digits (SHA-1) or 64 (SHA-256), lowercase, nothing else. The refusal is
// before any file is made, and a bad list replaces nothing.
func TestOnlyAFullHexSHAIsRecorded(t *testing.T) {
	bad := map[string]string{
		"empty":            "",
		"abbreviated":      "abc1234",
		"39 digits":        strings.Repeat("a", 39),
		"41 digits":        strings.Repeat("a", 41),
		"63 digits":        strings.Repeat("a", 63),
		"65 digits":        strings.Repeat("a", 65),
		"not hex":          strings.Repeat("g", 40),
		"upper case":       strings.Repeat("A", 40),
		"a newline":        strings.Repeat("a", 40) + "\n",
		"a space":          strings.Repeat("a", 39) + " ",
		"a path":           "../../../etc/passwd" + strings.Repeat("a", 21),
		"a reference name": "refs/stash",
		"stash@{0}":        "stash@{0}",
	}
	for name, sha := range bad {
		t.Run(name, func(t *testing.T) {
			home := isolate(t)
			// the control: the same call with a good SHA works, so the refusals below are the SHA's
			mustAdd(t, commonA, ent(sha1c))
			if err := os.Remove(fileOf(home, commonA)); err != nil {
				t.Fatal(err)
			}
			if err := AddOwned(commonA, ent(sha)); err == nil {
				t.Errorf("AddOwned accepted %q", sha)
			}
			if _, err := os.Stat(fileOf(home, commonA)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("a refused SHA still made a file: %v", err)
			}

			mustWrite(t, commonA, ent(sha1a))
			if err := WriteOwned(commonA, []Entry{ent(sha1b), ent(sha)}); err == nil {
				t.Errorf("WriteOwned accepted a list holding %q", sha)
			}
			if got := shas(mustRead(t, commonA)); !slices.Equal(got, []string{sha1a}) {
				t.Errorf("a refused list replaced the previous one: %v", got)
			}
		})
	}
	t.Run("40 and 64 digits are accepted", func(t *testing.T) {
		isolate(t)
		for _, s := range []string{sha1a, sha64} {
			if err := AddOwned(commonA, ent(s)); err != nil {
				t.Errorf("AddOwned(%d digits): %v", len(s), err)
			}
		}
	})
}

// A memory with no repository to belong to is no memory: two unrelated callers would share one file.
func TestAnEmptyCommonDirectoryIsRefused(t *testing.T) {
	isolate(t)
	mustWrite(t, commonA, ent(sha1a)) // the same calls work with a directory, or the errors below hold for the wrong reason
	if err := AddOwned("", ent(sha1a)); err == nil {
		t.Error("AddOwned accepted an empty common directory")
	}
	if err := WriteOwned("", []Entry{ent(sha1a)}); err == nil {
		t.Error("WriteOwned accepted an empty common directory")
	}
	if _, err := ReadOwned(""); err == nil {
		t.Error("ReadOwned accepted an empty common directory")
	}
}

// ---- the origin of an entry: the branch and the work tree ----

// The branch is whatever git printed for the branch, so it can be anything a branch name may hold and more: the store
// keeps it byte for byte (the consumers sanitise it for display, the store never alters it), and a detached HEAD has none.
func TestTheBranchIsStoredRawAndMayBeEmpty(t *testing.T) {
	isolate(t)
	for name, branch := range map[string]string{
		"empty (detached HEAD)": "",
		"escape sequences":      "\x1b[31mred\x1b[0m\x1b]0;title\x07",
		"control characters":    "a\tb\nc\rd\x01\x7f",
		"bidi and zero width":   "ev\u202eil\u200bname",
		"markup and quotes":     `"><script>'$(x)` + "`",
		"non ASCII":             "feature/été-日本語",
		"spaces around":         "  padded  ",
		"JSON look":             `{"sha":"x"}`,
	} {
		t.Run(name, func(t *testing.T) {
			e := Entry{SHA: sha1a, Branch: branch, Worktree: treeA}
			mustAdd(t, commonA, e)
			got := mustRead(t, commonA)
			if len(got) != 1 || got[0].Branch != branch {
				t.Fatalf("read %q, stored %q", got, branch)
			}
			mustWrite(t, commonA, e)
			if got := mustRead(t, commonA); len(got) != 1 || got[0] != e {
				t.Errorf("after WriteOwned read %q, stored %q", got, e)
			}
		})
	}
}

// The text of an origin must be text the file can hold and a consumer can print: valid UTF-8, no NUL, at most 4096 bytes
// (exactly 4096 is fine). The worktree must also be there. A refused entry writes nothing: not a file, not a change to
// the file there is, and WriteOwned refuses a list holding one.
func TestTheOriginOfAnEntryIsBounded(t *testing.T) {
	const limit = 4096
	cases := []struct {
		name string
		e    Entry
		ok   bool
	}{
		{"the control: a normal origin", Entry{sha1b, "main", treeA}, true},
		{"a detached HEAD", Entry{sha1b, "", treeA}, true},
		{"a branch of exactly the limit", Entry{sha1b, strings.Repeat("b", limit), treeA}, true},
		{"a worktree of exactly the limit", Entry{sha1b, "main", strings.Repeat("w", limit)}, true},
		{"a multi-byte branch of exactly the limit", Entry{sha1b, strings.Repeat("é", limit/2), treeA}, true},
		{"a branch over the limit", Entry{sha1b, strings.Repeat("b", limit+1), treeA}, false},
		{"a multi-byte branch over the limit in bytes", Entry{sha1b, strings.Repeat("é", limit/2+1), treeA}, false},
		{"a worktree over the limit", Entry{sha1b, "main", strings.Repeat("w", limit+1)}, false},
		{"a branch with a NUL", Entry{sha1b, "ma\x00in", treeA}, false},
		{"a worktree with a NUL", Entry{sha1b, "main", "/work\x00/repo"}, false},
		{"a branch that is not UTF-8", Entry{sha1b, "ma\xffin", treeA}, false},
		{"a branch cut in the middle of a character", Entry{sha1b, "ma\xc3", treeA}, false},
		{"a worktree that is not UTF-8", Entry{sha1b, "main", "/work/\xfe\xff"}, false},
		{"an empty worktree", Entry{sha1b, "main", ""}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := isolate(t)
			err := AddOwned(commonA, tc.e)
			if tc.ok {
				if err != nil {
					t.Fatalf("AddOwned refused it: %v", err)
				}
				if got := mustRead(t, commonA); len(got) != 1 || got[0] != tc.e {
					t.Errorf("read %q, added %q", got, tc.e)
				}
				return
			}
			// the same refusal on a memory that has an entry already: the file is what it was; and on an absent one: no file
			if err == nil {
				t.Error("AddOwned accepted it")
			}
			if _, err := os.Stat(fileOf(home, commonA)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("a refused entry made a file: %v", err)
			}
			// the control that the refusal is the entry's: a good entry in the same memory is recorded
			mustAdd(t, commonA, ent(sha1a))
			before := rawFile(t, home, commonA)
			if err := AddOwned(commonA, tc.e); err == nil {
				t.Error("AddOwned accepted it on a memory that has entries")
			}
			if err := WriteOwned(commonA, []Entry{ent(sha1c), tc.e}); err == nil {
				t.Error("WriteOwned accepted a list holding it")
			}
			if after := rawFile(t, home, commonA); after != before {
				t.Errorf("a refused entry changed the file: %q, was %q", after, before)
			}
		})
	}
}

// ---- the caps ----

// The three caps are the ones the story says, and the one a write keeps is below the one a read accepts: that order is
// what makes a file this package wrote a file it can read.
func TestTheCapsAreTheDocumentedOnesAndAWriteFitsARead(t *testing.T) {
	if maxEntries != 500 {
		t.Errorf("maxEntries = %d, want 500", maxEntries)
	}
	if maxFileBytes != 512<<10 {
		t.Errorf("maxFileBytes = %d, want 512 KiB", maxFileBytes)
	}
	if maxReadBytes != 1<<20 {
		t.Errorf("maxReadBytes = %d, want 1 MiB", maxReadBytes)
	}
	if maxFileBytes >= maxReadBytes {
		t.Errorf("a file written up to %d bytes may be refused by a read that stops at %d", maxFileBytes, maxReadBytes)
	}
}

// padded is a valid memory file of exactly n bytes: one entry and blanks after the array, which JSON allows.
func padded(n int) []byte {
	body := `[{"sha":"` + sha1a + `","branch":"main","worktree":"/w"}]`
	return []byte(body + strings.Repeat(" ", n-len(body)))
}

// A file over 1 MiB is an error, not a silent truncation: the entries it holds are the user's to look at, so the file is
// left alone, by the read and by an add. A file of exactly 1 MiB is read (the control: the error is the size's).
func TestReadRefusesAFileOverTheReadCapAndLeavesItAlone(t *testing.T) {
	home := isolate(t)
	mustWrite(t, commonA, ent(sha1a)) // makes the directory
	path := fileOf(home, commonA)

	if err := os.WriteFile(path, padded(1<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadOwned(commonA); err != nil || len(got) != 1 {
		t.Fatalf("a file of exactly 1 MiB: ReadOwned = %v, %v; want its one entry", got, err)
	}

	over := padded(1<<20 + 1)
	if err := os.WriteFile(path, over, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadOwned(commonA); err == nil {
		t.Errorf("ReadOwned = %v, nil on a file over 1 MiB; want an error, not a truncation", got)
	}
	if err := AddOwned(commonA, ent(sha1b)); err == nil {
		t.Error("AddOwned reported success on a file it cannot read")
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != string(over) {
		t.Errorf("the file was changed (%d bytes, was %d): %v", len(after), len(over), err)
	}
}

// The count cap, lowered so no test writes 500 entries: the oldest go first, the newest stay, in order.
func TestAddKeepsAtMostMaxEntriesDroppingTheOldest(t *testing.T) {
	isolate(t)
	lower(t, &maxEntries, 3)
	all := []string{sha1a, sha1b, sha1c, sha64, strings.Repeat("e", 40)}
	for i, s := range all {
		mustAdd(t, commonA, ent(s))
		got := shas(mustRead(t, commonA))
		wantNewestFirst := slices.Clone(all[max(0, i-2) : i+1])
		slices.Reverse(wantNewestFirst)
		if !slices.Equal(got, wantNewestFirst) {
			t.Fatalf("after %d adds read %v, want %v", i+1, got, wantNewestFirst)
		}
	}

	t.Run("re-adding one of them at the cap drops nothing", func(t *testing.T) {
		before := shas(mustRead(t, commonA))
		oldest := before[len(before)-1]
		mustAdd(t, commonA, ent(oldest))
		got := shas(mustRead(t, commonA))
		if len(got) != 3 || got[0] != oldest || !slices.Contains(got, before[0]) || !slices.Contains(got, before[1]) {
			t.Errorf("read %v after re-adding %s to %v", got, oldest[:4], before)
		}
	})
}

// The byte cap, lowered: an entry is up to 8 KiB of text, so 500 of them would make a file the read refuses. The add drops
// the oldest entries until the count AND the size fit, always keeps the one just added, and what it wrote is readable.
func TestAddKeepsTheFileUnderTheByteCapDroppingTheOldest(t *testing.T) {
	home := isolate(t)
	const capBytes = 3000
	lower(t, &maxFileBytes, capBytes)
	// about 1.1 KB of JSON each: two fit under 3000 bytes, three do not
	big := func(sha, tag string) Entry {
		return Entry{SHA: sha, Branch: tag + strings.Repeat("b", 599), Worktree: "/" + tag + strings.Repeat("w", 398)}
	}
	var added []Entry
	for i, s := range []string{sha1a, sha1b, sha1c, sha64, strings.Repeat("e", 40)} {
		e := big(s, fmt.Sprint(i))
		added = append(added, e)
		mustAdd(t, commonA, e)

		if size := len(rawFile(t, home, commonA)); size > capBytes {
			t.Fatalf("after %d adds the file is %d bytes, over the cap of %d", i+1, size, capBytes)
		}
		got := mustRead(t, commonA) // readable by the reader, whatever its own cap
		if len(got) == 0 || got[0] != e {
			t.Fatalf("after %d adds the newest entry is not the one just added: %v", i+1, shas(got))
		}
		// the survivors are the newest ones, in order, with nothing missing in the middle
		want := slices.Clone(added[max(0, i+1-len(got)):])
		slices.Reverse(want)
		if !slices.Equal(got, want) {
			t.Fatalf("after %d adds read %v, want the newest %d, newest first: %v", i+1, shas(got), len(got), shas(want))
		}
	}
	if got := mustRead(t, commonA); len(got) != 2 {
		t.Errorf("%d entries kept, want 2: two of about 1.1 KB fit under %d bytes and three do not", len(got), capBytes)
	}

	t.Run("an entry that alone is over the cap is refused and nothing is written", func(t *testing.T) {
		before := rawFile(t, home, commonA)
		huge := Entry{SHA: sha1b, Branch: strings.Repeat("b", 4096), Worktree: strings.Repeat("w", 4096)}
		if err := AddOwned(commonA, huge); err == nil {
			t.Error("AddOwned accepted an entry bigger than the whole file may be")
		}
		if after := rawFile(t, home, commonA); after != before {
			t.Errorf("a refused entry changed the file: %d bytes, was %d", len(after), len(before))
		}

		fresh := isolate(t)
		if err := AddOwned(commonA, huge); err == nil {
			t.Error("AddOwned accepted it on an absent file")
		}
		if _, err := os.Stat(fileOf(fresh, commonA)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("a refused entry made a file: %v", err)
		}
	})
}

// A whole list is not cut like an add's: over either cap, WriteOwned refuses it and the file there is what it was.
func TestWriteRefusesAListOverEitherCapAndWritesNothing(t *testing.T) {
	home := isolate(t)
	mustWrite(t, commonA, ent(sha1a))
	before := rawFile(t, home, commonA)

	lower(t, &maxEntries, 2)
	if err := WriteOwned(commonA, []Entry{ent(sha1a), ent(sha1b), ent(sha1c)}); err == nil {
		t.Error("WriteOwned accepted more entries than the cap")
	}
	if err := WriteOwned(commonA, []Entry{ent(sha1a), ent(sha1b)}); err != nil {
		t.Errorf("WriteOwned refused a list exactly at the cap: %v", err)
	}
	mustWrite(t, commonA, ent(sha1a))

	lower(t, &maxFileBytes, len(before)+10)
	if err := WriteOwned(commonA, []Entry{ent(sha1a), ent(sha1b)}); err == nil {
		t.Error("WriteOwned accepted a list over the byte cap")
	}
	if after := rawFile(t, home, commonA); after != before {
		t.Errorf("a refused list changed the file: %q, was %q", after, before)
	}
}
