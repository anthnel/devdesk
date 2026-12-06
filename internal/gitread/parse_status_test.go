package gitread

import (
	"strings"
	"testing"
)

// nul joins records the way `git status --porcelain=v2 -z` ends each with a NUL.
func nul(records ...string) string { return strings.Join(records, "\x00") + "\x00" }

const sha1a, sha1b = "1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"

func TestParseStatusReadsTheBranchHeader(t *testing.T) {
	st := parseStatus(nul(
		"# branch.oid "+sha1a, "# branch.head main", "# branch.upstream origin/main", "# branch.ab +3 -2"), 100, false)
	want := BranchStatus{Commit: sha1a, Head: "main", Upstream: "origin/main", HasCounts: true, Ahead: 3, Behind: 2}
	if st.Branch != want {
		t.Errorf("branch = %+v, want %+v", st.Branch, want)
	}

	st = parseStatus(nul("# branch.oid "+sha1a, "# branch.head (detached)"), 100, false)
	if !st.Branch.Detached || st.Branch.Head != "" || st.Branch.Commit != sha1a {
		t.Errorf("detached = %+v", st.Branch)
	}

	st = parseStatus(nul("# branch.oid (initial)", "# branch.head main"), 100, false)
	if !st.Branch.Unborn || st.Branch.Commit != "" || st.Branch.Head != "main" {
		t.Errorf("unborn = %+v", st.Branch)
	}

	st = parseStatus(nul("# branch.oid "+sha1a, "# branch.head main"), 100, false)
	if st.Branch.HasCounts || st.Branch.Upstream != "" {
		t.Errorf("no upstream: %+v", st.Branch)
	}
}

func TestParseStatusReadsEveryKindOfEntry(t *testing.T) {
	out := nul(
		"1 .M N... 100644 100644 100644 "+sha1a+" "+sha1b+" src/a file.go",
		"1 A. N... 000000 100644 100644 "+sha1a+" "+sha1b+" new.go",
		"1 MM N... 100644 100644 100644 "+sha1a+" "+sha1b+" both.go",
		"2 R. N... 100644 100644 100644 "+sha1a+" "+sha1b+" R87 new name.go", "old name.go",
		"u UU N... 100644 100644 100644 100644 "+sha1a+" "+sha1b+" "+sha1a+" conflict.go",
		"1 .M S.M. 160000 160000 160000 "+sha1a+" "+sha1b+" libs/sub",
		"? untracked dir/",
		"! ignored.o",
	)
	st := parseStatus(out, 100, false)
	if st.Total != 8 || len(st.Files) != 8 || st.Hidden() != 0 || st.Skipped != 0 || st.Truncated {
		t.Fatalf("counts: %+v", st)
	}
	f := st.Files
	if f[0].Path != "src/a file.go" || f[0].Index != '.' || f[0].Worktree != 'M' || f[0].Staged() || !f[0].Unstaged() {
		t.Errorf("worktree-modified: %+v", f[0])
	}
	if !f[1].Staged() || f[1].Unstaged() || f[1].Index != 'A' {
		t.Errorf("added: %+v", f[1])
	}
	if !f[2].Staged() || !f[2].Unstaged() {
		t.Errorf("a file in both states must be in both lists: %+v", f[2])
	}
	if f[3].Kind != FileRenamed || f[3].Path != "new name.go" || f[3].From != "old name.go" || f[3].Score != 87 || f[3].Index != 'R' {
		t.Errorf("renamed: %+v", f[3])
	}
	if f[4].Kind != FileUnmerged || !f[4].Conflicted() || f[4].Index != 'U' || f[4].Worktree != 'U' || f[4].Path != "conflict.go" {
		t.Errorf("unmerged: %+v", f[4])
	}
	if !f[5].Submodule.Is || f[5].Submodule.CommitChanged || !f[5].Submodule.ModifiedContent || f[5].Submodule.Untracked {
		t.Errorf("submodule: %+v", f[5].Submodule)
	}
	if f[6].Kind != FileUntracked || f[6].Path != "untracked dir/" || f[6].Staged() || f[6].Unstaged() {
		t.Errorf("untracked: %+v", f[6])
	}
	if f[7].Kind != FileIgnored || f[7].Path != "ignored.o" {
		t.Errorf("ignored: %+v", f[7])
	}
}

func TestParseStatusKeepsThePathAsGitPrintedIt(t *testing.T) {
	hostile := []string{"line\nbreak", "esc\x1b[31mred", "bidi\u202eevil", "bad\xff\xfeutf8", " leading space", "-dash", "a  b", ":(top)x", "*"}
	var recs []string
	for _, p := range hostile {
		recs = append(recs, "? "+p)
	}
	st := parseStatus(nul(recs...), 100, false)
	if len(st.Files) != len(hostile) {
		t.Fatalf("files = %d, want %d", len(st.Files), len(hostile))
	}
	for i, p := range hostile {
		if st.Files[i].Path != p {
			t.Errorf("path %d = %q, want %q", i, st.Files[i].Path, p)
		}
	}
}

func TestParseStatusCapsTheFilesAndCountsTheRest(t *testing.T) {
	var recs []string
	for i := 0; i < 10; i++ {
		recs = append(recs, "? f"+string(rune('a'+i)))
	}
	st := parseStatus(nul(recs...), 3, false)
	if len(st.Files) != 3 || st.Total != 10 || st.Hidden() != 7 || st.Truncated {
		t.Errorf("len=%d total=%d hidden=%d truncated=%v", len(st.Files), st.Total, st.Hidden(), st.Truncated)
	}
	if len(st.Files) != 3 || st.Files[2].Path != "fc" {
		t.Errorf("the cap keeps the first entries: %+v", st.Files)
	}
}

// A command stopped at the cap on its output ends in the middle of a record: the record is
// dropped, never parsed as the path it looks like, and the status says it is not complete.
func TestParseStatusDropsTheRecordACutLeftHalfWritten(t *testing.T) {
	whole := nul("? complete one", "? complete two")
	for _, tail := range []string{"? cut in the mid", "1 .M N... 100644 100644 100644 " + sha1a + " " + sha1b + " cut-pa", "2 R. N... 100644 100644 100644 " + sha1a + " " + sha1b + " R100 new.go\x00"} {
		st := parseStatus(whole+tail, 100, true)
		if st.Total != 2 || len(st.Files) != 2 || !st.Truncated {
			t.Errorf("tail %q: total=%d files=%d truncated=%v", tail, st.Total, len(st.Files), st.Truncated)
		}
	}
	// the same text, not cut by the cap, is not a status this package can read whole
	st := parseStatus(whole+"? cut in the mid", 100, false)
	if st.Skipped != 1 || st.Total != 2 || st.Truncated {
		t.Errorf("an unterminated record of an uncut output must not count as a file: %+v", st)
	}
}

func TestParseStatusSkipsWhatItDoesNotKnow(t *testing.T) {
	st := parseStatus(nul("x something new", "? ok", "1 short", "? ", "1 .M N... 1 1 1 a b"), 100, false)
	if st.Total != 1 || st.Skipped != 4 {
		t.Errorf("total=%d skipped=%d, want 1 and 4", st.Total, st.Skipped)
	}
}

func TestParseStatusToleratesBadNumbers(t *testing.T) {
	st := parseStatus(nul("# branch.ab +x -99999999999999999999", "# branch.ab", "# branch.oid", "# branch.head"), 100, false)
	if st.Branch.HasCounts {
		t.Errorf("counts that are not numbers: %+v", st.Branch)
	}
}

func FuzzParseStatus(f *testing.F) {
	f.Add(nul("# branch.oid "+sha1a, "# branch.head main", "1 .M N... 100644 100644 100644 "+sha1a+" "+sha1b+" a", "? b"), 3, false)
	f.Add(nul("2 R. N... 100644 100644 100644 "+sha1a+" "+sha1b+" R100 n", "o")+"u UU", 1, true)
	f.Add("", 0, false)
	f.Add("\x00\x00\x00? \x00", 5, false)
	f.Fuzz(func(t *testing.T, out string, max int, truncated bool) {
		if max < 0 || max > 50 {
			max = 5
		}
		st := parseStatus(out, max, truncated)
		if len(st.Files) > max || st.Total < len(st.Files) || st.Hidden() < 0 {
			t.Fatalf("counts: files=%d total=%d max=%d", len(st.Files), st.Total, max)
		}
		for _, f := range st.Files {
			if f.Path == "" || strings.ContainsRune(f.Path, 0) || strings.ContainsRune(f.From, 0) {
				t.Fatalf("a file with no path or a NUL in it: %+v", f)
			}
			if f.Kind < FileOrdinary || f.Kind > FileIgnored {
				t.Fatalf("kind: %+v", f)
			}
		}
		if !truncated && st.Truncated {
			t.Fatal("Truncated without a cut")
		}
	})
}

// The index's object name (hI) and the mode of the work tree file (mW) are kept, so a file staged
// again with other content is another entry although its letters are the same.
func TestParseStatusKeepsTheIndexObjectAndTheWorkTreeMode(t *testing.T) {
	st := parseStatus(nul(
		"1 M. N... 100644 100644 100755 "+sha1a+" "+sha1b+" a.go",
		"2 R. N... 100644 100644 100644 "+sha1a+" "+sha1b+" R87 new.go", "old.go",
		"u UU N... 100644 100644 100644 100644 "+sha1a+" "+sha1b+" "+sha1a+" c.go",
		"? u.txt",
	), 100, false)
	want := []struct{ id, mode string }{
		{sha1b, "100755"},
		{sha1b, "100644"},
		{sha1a + "," + sha1b + "," + sha1a, "100644"},
		{"", ""},
	}
	if len(st.Files) != len(want) {
		t.Fatalf("%d files", len(st.Files))
	}
	for i, w := range want {
		if st.Files[i].IndexID != w.id || st.Files[i].WorktreeMode != w.mode {
			t.Errorf("%s: index %q, mode %q, want %q, %q", st.Files[i].Path, st.Files[i].IndexID, st.Files[i].WorktreeMode, w.id, w.mode)
		}
	}
}

// What git did not print in the shape it prints is not read: a hash or a mode that is not one fails the
// record, which the read counts as skipped (never a record with a made-up field).
func TestParseStatusRefusesAMalformedHashOrMode(t *testing.T) {
	for name, rec := range map[string]string{
		"a hash too short":   "1 M. N... 100644 100644 100644 " + sha1a + " abc a.go",
		"a hash that is not": "1 M. N... 100644 100644 100644 " + sha1a + " " + strings.Repeat("g", 40) + " a.go",
		"an upper-case hash": "1 M. N... 100644 100644 100644 " + sha1a + " " + strings.Repeat("A", 40) + " a.go",
		"a mode of 5 digits": "1 M. N... 100644 100644 10064 " + sha1a + " " + sha1b + " a.go",
		"a mode that is not": "1 M. N... 100644 100644 10064x " + sha1a + " " + sha1b + " a.go",
	} {
		t.Run(name, func(t *testing.T) {
			st := parseStatus(nul(rec), 100, false)
			if len(st.Files) != 0 || st.Skipped != 1 {
				t.Errorf("files %d, skipped %d: the record was read", len(st.Files), st.Skipped)
			}
		})
	}
}
