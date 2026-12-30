package patch

import "testing"

// FuzzUnifiedAppliesBack: whatever two edits say, the diff applied to the file gives what would be written.
func FuzzUnifiedAppliesBack(f *testing.F) {
	for _, tt := range unifiedCases() {
		var s [2]int
		var n [2]int
		var text [2]string
		for i, e := range tt.edits {
			if i < 2 {
				s[i], n[i], text[i] = e.Span.Start, e.Span.End-e.Span.Start, e.New
			}
		}
		f.Add(tt.src, s[0], n[0], text[0], s[1], n[1], text[1])
	}
	f.Fuzz(func(t *testing.T, src string, s1, n1 int, new1 string, s2, n2 int, new2 string) {
		edit := func(start, length int, new string) Edit {
			start = min(max(start, 0), len(src))
			end := start + min(max(length, 0), len(src)-start)
			return Edit{Span: Span{Start: start, End: end}, Old: src[start:end], New: new}
		}
		edits := []Edit{edit(s1, n1, new1), edit(s2, n2, new2)}
		got, err := Unified("Dockerfile", []byte(src), edits)
		if _, refused := Rewrite([]byte(src), edits); refused != nil {
			if err == nil {
				t.Fatalf("Unified accepts what Rewrite refuses: %v", refused)
			}
			return
		}
		if err != nil {
			t.Fatalf("Unified: %v", err)
		}
		checkUnified(t, "Dockerfile", []byte(src), edits, got)
	})
}
