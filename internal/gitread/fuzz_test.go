package gitread

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func FuzzParseWorktrees(f *testing.F) {
	f.Add("worktree /a\x00HEAD "+h('a')+"\x00branch refs/heads/x\x00\x00worktree /b\x00bare\x00\x00", 5, false)
	f.Add("worktree /a\x00locked\x00", 1, true)
	f.Fuzz(func(t *testing.T, out string, max int, cut bool) {
		if max < 0 || max > 20 {
			max = 3
		}
		got, truncated := parseWorktrees(out, max, cut)
		if len(got) > max || (cut && !truncated) {
			t.Fatalf("%d entries for a cap of %d, truncated=%v cut=%v", len(got), max, truncated, cut)
		}
		for _, w := range got {
			if w.Path == "" {
				t.Fatal("a worktree with no path")
			}
		}
	})
}

func FuzzParseStashes(f *testing.F) {
	f.Add(h('a')+"\x00100\x00WIP\x00", false)
	f.Add(h('a')+"\x00100\x00WIP\x00"+h('b')+"\x00", true)
	f.Fuzz(func(t *testing.T, out string, cut bool) {
		got, err := parseStashes(out, cut)
		if err != nil && got != nil {
			t.Fatal("an error and entries")
		}
		for i, e := range got {
			if e.Index != i || !isHash(e.Commit) {
				t.Fatalf("%+v", e)
			}
		}
	})
}

func FuzzBoundDiff(f *testing.F) {
	f.Add("diff --git a/x b/x\n+one\n+two\n", int64(10), 1, false)
	f.Add("ééé", int64(3), 5, true)
	f.Fuzz(func(t *testing.T, out string, maxBytes int64, maxLines int, cut bool) {
		if maxBytes < 1 || maxBytes > 1<<12 || maxLines < 1 || maxLines > 100 {
			return
		}
		d := boundDiff(out, maxBytes, maxLines, cut)
		if int64(len(d.Text)) > maxBytes || d.Lines > maxLines+1 || (cut && !d.Truncated) {
			t.Fatalf("len=%d lines=%d truncated=%v", len(d.Text), d.Lines, d.Truncated)
		}
		if len(d.Text) < len(out) && !d.Truncated {
			t.Fatal("text was dropped and not said")
		}
		// a valid text stays valid: a cut never ends inside a character
		if utf8.ValidString(out) && !utf8.ValidString(d.Text) {
			t.Fatalf("%q", d.Text)
		}
	})
}

func FuzzParseCommitFiles(f *testing.F) {
	f.Add("M\x00a\x00R100\x00old\x00new\x00", 5, false)
	f.Add("A\x00a\x00R09", 1, true)
	f.Fuzz(func(t *testing.T, out string, max int, cut bool) {
		if max < 1 || max > 20 {
			max = 3
		}
		got, err := parseCommitFiles(out, max, cut)
		if err != nil {
			if got.Files != nil || got.Total != 0 {
				t.Fatal("an error and files")
			}
			return
		}
		if len(got.Files) > max || got.Total < len(got.Files) || got.Truncated != cut {
			t.Fatalf("%d files for a cap of %d, total %d", len(got.Files), max, got.Total)
		}
		for _, f := range got.Files {
			if f.Path == "" || strings.ContainsRune(f.Path, 0) || (f.Status == 'R' || f.Status == 'C') != (f.From != "") {
				t.Fatalf("%+v", f)
			}
		}
	})
}
