package stashmem

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// GG-36a (DEVDESK-934, D247): RemoveOwned(commonDir, sha) forgets one entry after the view dropped it from the stack
// (GG-36b reuses it after a pop). It reads, filters and writes the rest through the atomic write of the package. It only
// ever shrinks the list, writes nothing when there is nothing to forget, and never replaces a file it cannot read: the
// entries such a file may hold are the user's to look at.

// aged sets the modification time of the memory file far in the past, so that a rewrite is visible whatever the clock's
// resolution is.
func aged(t *testing.T, path string) time.Time {
	t.Helper()
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	return old
}

// assertUntouched holds that the file is byte for byte what it was and was not rewritten, and that no temporary file
// stayed in the directory.
func assertUntouched(t *testing.T, home, commonDir, wantRaw string, wantTime time.Time) {
	t.Helper()
	path := fileOf(home, commonDir)
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != wantRaw {
		t.Errorf("the file is %q (%v), was %q", raw, err, wantRaw)
	}
	if st, err := os.Stat(path); err != nil || !st.ModTime().Equal(wantTime) {
		t.Errorf("the file was rewritten: modification time %v (%v), was %v", st, err, wantTime)
	}
	files, err := os.ReadDir(dirOf(home))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		var names []string
		for _, f := range files {
			names = append(names, f.Name())
		}
		t.Errorf("the directory holds %v, want the one memory file", names)
	}
}

// The entry goes, the others stay in the order they had with every field they had (branch, work tree, a detached HEAD's
// empty branch), for a SHA-1 and a SHA-256 name alike.
func TestRemoveOwnedForgetsOnlyThatEntryAndKeepsTheRest(t *testing.T) {
	for name, victim := range map[string]string{"the middle one": sha1b, "the newest": sha1a, "the oldest": sha64} {
		t.Run(name, func(t *testing.T) {
			isolate(t)
			all := []Entry{
				{SHA: sha1a, Branch: "main", Worktree: treeA},
				{SHA: sha1b, Branch: "feature/x", Worktree: "/work/repo-a-wt"},
				{SHA: sha64, Branch: "", Worktree: treeA},
			}
			mustWrite(t, commonA, all...)

			if err := RemoveOwned(commonA, victim); err != nil {
				t.Fatalf("RemoveOwned: %v", err)
			}

			var want []Entry
			for _, e := range all {
				if e.SHA != victim {
					want = append(want, e)
				}
			}
			if got := mustRead(t, commonA); !slices.Equal(got, want) {
				t.Errorf("read %v, want %v", got, want)
			}
		})
	}
}

// Removing the only recorded entry leaves a memory that reads as nothing recorded, and a later add still works.
func TestRemoveOwnedOfTheLastEntryLeavesAnEmptyMemory(t *testing.T) {
	isolate(t)
	mustWrite(t, commonA, ent(sha1a))
	if err := RemoveOwned(commonA, sha1a); err != nil {
		t.Fatalf("RemoveOwned: %v", err)
	}
	if got := mustRead(t, commonA); len(got) != 0 {
		t.Errorf("read %v after the last entry was forgotten", got)
	}
	mustAdd(t, commonA, ent(sha1b))
	if got := shas(mustRead(t, commonA)); !slices.Equal(got, []string{sha1b}) {
		t.Errorf("read %v after an add", got)
	}
}

// The memory of another common directory is another file: forgetting here forgets nothing there, even for the same SHA.
func TestRemoveOwnedTouchesOnlyTheMemoryOfItsCommonDirectory(t *testing.T) {
	isolate(t)
	const commonB = "/work/repo-b/.git"
	mustWrite(t, commonA, ent(sha1a), ent(sha1b))
	mustWrite(t, commonB, ent(sha1a), ent(sha1b))

	if err := RemoveOwned(commonA, sha1a); err != nil {
		t.Fatalf("RemoveOwned: %v", err)
	}
	if got := shas(mustRead(t, commonA)); !slices.Equal(got, []string{sha1b}) {
		t.Errorf("repo A holds %v, want only %s", got, sha1b)
	}
	if got := shas(mustRead(t, commonB)); !slices.Equal(got, []string{sha1a, sha1b}) {
		t.Errorf("repo B holds %v, want both entries untouched", got)
	}
}

// It only shrinks: whatever the call, the entries after it are a subsequence of the entries before it. A remove adds
// nothing, a second remove of the same SHA is a no-op, and neither reorders.
func TestRemoveOwnedOnlyShrinksTheList(t *testing.T) {
	home := isolate(t)
	mustWrite(t, commonA, ent(sha1a), ent(sha1b), ent(sha1c), ent(sha64))
	before := mustRead(t, commonA)

	if err := RemoveOwned(commonA, sha1c); err != nil {
		t.Fatalf("RemoveOwned: %v", err)
	}
	after := mustRead(t, commonA)
	if len(after) != len(before)-1 {
		t.Fatalf("read %v, want one entry less than %v", after, before)
	}
	i := 0
	for _, e := range before {
		if i < len(after) && after[i] == e {
			i++
		}
	}
	if i != len(after) {
		t.Errorf("%v is not a subsequence of %v: the call added or reordered", after, before)
	}

	raw := rawFile(t, home, commonA)
	old := aged(t, fileOf(home, commonA))
	if err := RemoveOwned(commonA, sha1c); err != nil {
		t.Fatalf("the second RemoveOwned of the same SHA: %v", err)
	}
	assertUntouched(t, home, commonA, raw, old)
}

// A SHA that is not recorded is nothing to forget: no error, and above all no write, so the file is the same bytes with
// the same modification time (the control: the same call with a recorded SHA does rewrite it).
func TestRemoveOwnedOfAnAbsentSHAWritesNothing(t *testing.T) {
	home := isolate(t)
	mustWrite(t, commonA, ent(sha1a), ent(sha1b))
	raw := rawFile(t, home, commonA)
	old := aged(t, fileOf(home, commonA))

	for name, sha := range map[string]string{
		"a well-formed SHA that is not recorded":      sha1c,
		"a SHA-256 name that is not recorded":         sha64,
		"a SHA-1 name that only shares its beginning": sha1a[:39] + "b",
	} {
		t.Run(name, func(t *testing.T) {
			if err := RemoveOwned(commonA, sha); err != nil {
				t.Fatalf("RemoveOwned: %v", err)
			}
			assertUntouched(t, home, commonA, raw, old)
		})
	}

	t.Run("control: a recorded SHA does rewrite the file", func(t *testing.T) {
		if err := RemoveOwned(commonA, sha1b); err != nil {
			t.Fatalf("RemoveOwned: %v", err)
		}
		if st, err := os.Stat(fileOf(home, commonA)); err != nil || st.ModTime().Equal(old) {
			t.Errorf("the file was not rewritten: %v (%v)", st, err)
		}
	})
}

// A memory that does not exist yet is nothing to forget: nil, and no file and no directory is made for it.
func TestRemoveOwnedWithNoMemoryWritesNothing(t *testing.T) {
	home := isolate(t)
	if err := RemoveOwned(commonA, sha1a); err != nil {
		t.Fatalf("RemoveOwned: %v", err)
	}
	if _, err := os.Stat(fileOf(home, commonA)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a memory file was made: %v", err)
	}
	if _, err := os.Stat(dirOf(home)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the memory directory was made: %v", err)
	}
	if _, err := os.Stat(home + "/.devdesk"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the configuration directory was made: %v", err)
	}
}

// A file the package cannot read is an error and is never replaced, whatever it holds: a forget would have to write the
// rest, and what it cannot read it cannot keep. The bytes and the modification time stay, and no temporary file is left.
func TestRemoveOwnedNeverReplacesAnUnreadableFile(t *testing.T) {
	good := `[{"sha":"` + sha1a + `","branch":"main","worktree":"/w"}]`
	for name, content := range map[string]string{
		"not JSON":                    "this is not json",
		"a truncated array":           `[{"sha":"` + sha1a + `",`,
		"an object":                   `{"a": 1}`,
		"an empty file":               "",
		"null":                        `null`,
		"JSON followed by junk":       good + " junk",
		"the old format: strings":     `["` + sha1a + `","` + sha1b + `"]`,
		"an unknown key":              `[{"sha":"` + sha1a + `","branch":"main","worktree":"/w","note":"x"}]`,
		"a missing worktree":          `[{"sha":"` + sha1a + `","branch":"main"}]`,
		"an abbreviated sha":          `[{"sha":"abc1234","branch":"main","worktree":"/w"}]`,
		"a good entry then a bad one": `[{"sha":"` + sha1a + `","branch":"main","worktree":"/w"},{"sha":"x","branch":"main","worktree":"/w"}]`,
		"over the size a read takes":  string(padded(1<<20 + 1)),
	} {
		t.Run(name, func(t *testing.T) {
			home := isolate(t)
			mustWrite(t, commonA, ent(sha1a), ent(sha1b))
			// a sound file forgets, or the errors below would hold for the wrong reason
			if err := RemoveOwned(commonA, sha1b); err != nil {
				t.Fatalf("a sound file: RemoveOwned: %v", err)
			}
			path := fileOf(home, commonA)
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			old := aged(t, path)

			// the SHA is recorded in the well-formed ones, absent from the others: the answer is the same
			for _, sha := range []string{sha1a, sha1c} {
				if err := RemoveOwned(commonA, sha); err == nil {
					t.Errorf("RemoveOwned(%.4s…) reported success on a file it cannot read", sha)
				}
			}
			assertUntouched(t, home, commonA, content, old)
		})
	}
}

// A SHA that is not a full lowercase object name is refused with an error, as every call of the package does, before
// anything is read or written: a sound file is left alone, and an absent memory stays absent. The value is never put in
// the error.
func TestRemoveOwnedRefusesAMalformedSHAAndWritesNothing(t *testing.T) {
	bad := map[string]string{
		"empty":                "",
		"abbreviated":          "abc1234",
		"upper case":           strings.ToUpper(sha1a),
		"41 digits":            sha1a + "a",
		"63 digits":            sha64[:63],
		"not hex":              strings.Repeat("g", 40),
		"a trailing newline":   sha1a + "\n",
		"a leading space":      " " + sha1a,
		"a name of the stack":  "stash@{0}",
		"a NUL":                sha1a[:39] + "\x00",
		"a reference, not SHA": "refs/stash@{0}",
	}
	for name, sha := range bad {
		t.Run(name, func(t *testing.T) {
			home := isolate(t)
			mustWrite(t, commonA, ent(sha1a), ent(sha1b))
			raw := rawFile(t, home, commonA)
			old := aged(t, fileOf(home, commonA))

			err := RemoveOwned(commonA, sha)
			if err == nil {
				t.Fatal("RemoveOwned accepted a malformed SHA")
			}
			if sha != "" && strings.Contains(err.Error(), sha) {
				t.Errorf("the error repeats the value it was given: %v", err)
			}
			assertUntouched(t, home, commonA, raw, old)
		})
	}

	t.Run("with no memory file nothing is made", func(t *testing.T) {
		home := isolate(t)
		if err := RemoveOwned(commonA, "abc1234"); err == nil {
			t.Error("RemoveOwned accepted a malformed SHA")
		}
		if _, err := os.Stat(fileOf(home, commonA)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("a memory file was made: %v", err)
		}
	})
}

// A call with no common directory is refused, like every call of the package, and makes no file.
func TestRemoveOwnedWithNoCommonDirectoryIsRefused(t *testing.T) {
	home := isolate(t)
	if err := RemoveOwned("", sha1a); err == nil {
		t.Error("RemoveOwned accepted an empty common directory")
	}
	if _, err := os.Stat(dirOf(home)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the memory directory was made: %v", err)
	}
}

// The last step of the write fails: the call says so, the previous file is byte for byte what it was (the entry is still
// recorded: a SHA that stayed recorded is safe, as an absent one never matches) and no temporary file stays.
func TestRemoveOwnedWithAFailedRenameLeavesThePreviousFileIntact(t *testing.T) {
	home := isolate(t)
	mustWrite(t, commonA, ent(sha1a), ent(sha1b))
	raw := rawFile(t, home, commonA)
	old := aged(t, fileOf(home, commonA))

	oldRename := rename
	rename = func(string, string) error { return errors.New("the disk went away") }
	t.Cleanup(func() { rename = oldRename })

	if err := RemoveOwned(commonA, sha1a); err == nil {
		t.Error("RemoveOwned reported success though the rename failed")
	}
	assertUntouched(t, home, commonA, raw, old)

	rename = oldRename
	if err := RemoveOwned(commonA, sha1a); err != nil {
		t.Fatalf("the control, once the disk is back: %v", err)
	}
	if got := shas(mustRead(t, commonA)); !slices.Equal(got, []string{sha1b}) {
		t.Errorf("read %v after the retry, want only %s", got, sha1b)
	}
}

// The file a forget writes is as private as the one an add writes.
func TestRemoveOwnedKeepsTheFilePrivate(t *testing.T) {
	skip.OnWindows(t, "the mode bits of Windows say nothing about who can read")
	home := isolate(t)
	mustWrite(t, commonA, ent(sha1a), ent(sha1b))
	if err := os.Chmod(fileOf(home, commonA), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RemoveOwned(commonA, sha1a); err != nil {
		t.Fatalf("RemoveOwned: %v", err)
	}
	if st, err := os.Stat(fileOf(home, commonA)); err != nil || st.Mode().Perm()&0o077 != 0 {
		t.Errorf("the file is %v (%v), want no right for the group or the others", st, err)
	}
}

// bigEntries are n valid entries whose branch is as long as an entry may make it, so that a few hundred of them weigh
// more than a write keeps (maxFileBytes) and less than a read accepts (maxReadBytes).
func bigEntries(n int) []Entry {
	out := make([]Entry, n)
	for i := range out {
		out[i] = Entry{SHA: fmt.Sprintf("%040x", i+1), Branch: strings.Repeat("x", maxTextBytes), Worktree: treeA}
	}
	return out
}

// A file a read accepts but a write would refuse (between 512 KiB and 1 MiB, or with more than 500 entries: a file of
// another build, or a cap lowered since) is still forgotten from: the rewrite is strictly smaller than what was read, so it
// is never refused for its size, and every other entry is kept as it was. The refusal of WriteOwned is for a list that
// grows, not for one that shrinks. Without this, the drop of the view would say "DevDesk's record was not updated" on every
// entry of such a file, for ever.
func TestRemoveOwnedShrinksAFileThatIsOverTheCapsOfAWrite(t *testing.T) {
	for name, tc := range map[string]struct {
		entries []Entry
		over    func(data []byte, n int) bool
	}{
		// 160 entries of about 4.1 KB: about 650 KB, over the 512 KiB of a write and under the 1 MiB of a read
		"over the bytes of a write": {bigEntries(160), func(data []byte, _ int) bool { return len(data) > maxFileBytes && len(data) <= maxReadBytes }},
		// 520 small entries: under the bytes, over the 500 entries of a write
		"over the entries of a write": {func() []Entry {
			out := make([]Entry, 520)
			for i := range out {
				out[i] = Entry{SHA: fmt.Sprintf("%040x", i+1), Branch: "main", Worktree: treeA}
			}
			return out
		}(), func(_ []byte, n int) bool { return n > maxEntries }},
	} {
		t.Run(name, func(t *testing.T) {
			home := isolate(t)
			data, err := encode(tc.entries)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.over(data, len(tc.entries)) {
				t.Fatalf("the world of the test is wrong: %d entries, %d bytes", len(tc.entries), len(data))
			}
			mustWrite(t, commonA, ent(sha1a)) // makes the directory
			path := fileOf(home, commonA)
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			if got, err := ReadOwned(commonA); err != nil || len(got) != len(tc.entries) {
				t.Fatalf("the file is not readable (%d entries, %v): the world of the test is wrong", len(got), err)
			}

			victim := tc.entries[len(tc.entries)/2]
			if err := RemoveOwned(commonA, victim.SHA); err != nil {
				t.Fatalf("RemoveOwned of an entry of a readable file that a write would refuse: %v", err)
			}
			want := slices.DeleteFunc(slices.Clone(tc.entries), func(e Entry) bool { return e.SHA == victim.SHA })
			if got := mustRead(t, commonA); !slices.Equal(got, want) {
				t.Errorf("read %d entries, want the %d others in their order", len(got), len(want))
			}
			after, err := os.ReadFile(path)
			if err != nil || len(after) >= len(data) {
				t.Errorf("the file is %d bytes (%v), want strictly fewer than the %d it had", len(after), err, len(data))
			}
			if files, err := os.ReadDir(dirOf(home)); err != nil || len(files) != 1 {
				t.Errorf("the directory holds %d files (%v), want the memory file alone", len(files), err)
			}
		})
	}
}

// Shrinking a big file is allowed only when something goes: a SHA that is absent from a big readable file writes nothing,
// not even a smaller copy (the file over the size a read takes stays an error, TestRemoveOwnedNeverReplacesAnUnreadableFile).
func TestRemoveOwnedOfABigFileWritesNothingWhenThereIsNothingToForget(t *testing.T) {
	home := isolate(t)
	data, err := encode(bigEntries(160))
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, commonA, ent(sha1a))
	path := fileOf(home, commonA)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	old := aged(t, path)
	if err := RemoveOwned(commonA, sha1c); err != nil {
		t.Fatalf("RemoveOwned of an absent SHA: %v", err)
	}
	assertUntouched(t, home, commonA, string(data), old)
}
