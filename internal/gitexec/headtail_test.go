package gitexec

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// The standard error of a command keeps its head AND its tail (GG-33a, DEVDESK-935, step 1). A capWriter kept the first
// 64 KiB and threw the rest away without saying so, so the last line of a long report (git's `died of signal`, the
// summary of a linter) was lost. The contract the tests hold, for the code to be written against:
//
//	func newHeadTailWriter(head, tail int) *headTailWriter
//	func (w *headTailWriter) Write(p []byte) (int, error) // always len(p), nil: a writer that fails would stop the command
//	func (w *headTailWriter) String() string               // the head, then the tail, nothing between them
//	func (w *headTailWriter) Dropped() int64               // bytes written and kept in neither part
//
//   - under head+tail bytes, String is everything written and Dropped is 0, whatever the sizes of the writes;
//   - past it, String is the first head bytes then the last tail bytes, and Dropped is what is between them (exact
//     accounting: written = len(String) + Dropped);
//   - a cut never leaves half of a UTF-8 rune: the head ends on the last whole rune before its limit and the tail starts
//     on the first whole rune after its own, and the bytes given up for that count in Dropped;
//   - the result does not depend on how the writes were split;
//   - Run uses one for standard error with 32 KiB and 32 KiB (maxStderr stays the total, 64 KiB), for every profile,
//     and puts what it dropped in Result.StderrDropped; lastLine reads the tail, so ExitError.Detail is the last line
//     of the command, not a line of its beginning.

const (
	stderrHead = 32 << 10
	stderrTail = 32 << 10
)

// writeInChunks feeds the writer s in pieces of chunk bytes (the whole of s when chunk is 0).
func writeInChunks(t *testing.T, w *headTailWriter, s string, chunk int) {
	t.Helper()
	if chunk <= 0 {
		chunk = len(s)
	}
	for i := 0; i < len(s); i += chunk {
		j := min(i+chunk, len(s))
		n, err := w.Write([]byte(s[i:j]))
		if n != j-i || err != nil {
			t.Fatalf("Write of %d bytes = %d, %v: a writer of standard error never fails and never writes short", j-i, n, err)
		}
	}
}

func TestAHeadTailWriterKeepsWhatFitsAndSaysNothingWasDropped(t *testing.T) {
	for _, size := range []int{0, 1, 7, 15, 16} { // head 8 + tail 8: 16 is the last size that fits
		for _, chunk := range []int{0, 1, 3, 16} {
			t.Run(fmt.Sprintf("%d bytes in chunks of %d", size, chunk), func(t *testing.T) {
				in := strings.Repeat("abcdefgh", 2)[:size]
				w := newHeadTailWriter(8, 8)
				writeInChunks(t, w, in, chunk)
				if got := w.String(); got != in {
					t.Errorf("String() = %q, want %q", got, in)
				}
				if d := w.Dropped(); d != 0 {
					t.Errorf("Dropped() = %d, want 0", d)
				}
			})
		}
	}
}

func TestAHeadTailWriterKeepsTheFirstAndTheLastBytesPastItsLimit(t *testing.T) {
	// 40 distinguishable bytes, head 8 and tail 8: bytes 0-7 and 32-39 are kept, 24 are dropped
	var in strings.Builder
	for i := range 40 {
		in.WriteByte(byte('A' + i%26))
	}
	text := in.String()
	for _, chunk := range []int{0, 1, 2, 3, 7, 8, 9, 39} {
		t.Run(fmt.Sprintf("chunks of %d", chunk), func(t *testing.T) {
			w := newHeadTailWriter(8, 8)
			writeInChunks(t, w, text, chunk)
			if got, want := w.String(), text[:8]+text[32:]; got != want {
				t.Errorf("String() = %q, want %q", got, want)
			}
			if d := w.Dropped(); d != 24 {
				t.Errorf("Dropped() = %d, want 24", d)
			}
		})
	}
}

// One byte past the limit is the frontier: the whole text is not kept and exactly one byte is dropped.
func TestAHeadTailWriterDropsExactlyWhatIsPastTheLimit(t *testing.T) {
	text := "0123456789abcdefX" // 17 bytes, limit 16
	w := newHeadTailWriter(8, 8)
	writeInChunks(t, w, text, 0)
	if got, want := w.String(), text[:8]+text[9:]; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
	if d := w.Dropped(); d != 1 {
		t.Errorf("Dropped() = %d, want 1", d)
	}
}

func TestAHeadTailWriterNeverCutsARune(t *testing.T) {
	// head 8: "1234567" then the two bytes of é, the second starts at offset 8: the cut at 8 is in the middle of it
	// tail 8: the last byte before "abcdefg" is the second byte of another é
	text := "1234567é" + strings.Repeat("x", 40) + "éabcdefg"
	for _, chunk := range []int{0, 1, 5} {
		w := newHeadTailWriter(8, 8)
		writeInChunks(t, w, text, chunk)
		got := w.String()
		if !utf8.ValidString(got) {
			t.Errorf("chunks of %d: String() = %q is not valid UTF-8: a rune was cut", chunk, got)
		}
		if want := "1234567" + "abcdefg"; got != want {
			t.Errorf("chunks of %d: String() = %q, want %q (the rune at each cut is given up whole)", chunk, got, want)
		}
		if want := int64(len(text) - len(got)); w.Dropped() != want {
			t.Errorf("chunks of %d: Dropped() = %d, want %d: written = kept + dropped", chunk, w.Dropped(), want)
		}
	}
}

// What is not UTF-8 is kept as it comes: only a cut inside a valid sequence moves, and by at most the three bytes
// a rune can have before its last one.
func TestAHeadTailWriterKeepsBytesThatAreNotUTF8WithinTheLimit(t *testing.T) {
	text := strings.Repeat("\xff", 100)
	w := newHeadTailWriter(8, 8)
	writeInChunks(t, w, text, 0)
	if got := len(w.String()); got < 16-6 || got > 16 {
		t.Errorf("kept %d bytes of 100 undecodable ones, want 16 (a cut may give up at most 3 per side)", got)
	}
	if w.Dropped() != int64(100-len(w.String())) {
		t.Errorf("Dropped() = %d, want %d", w.Dropped(), 100-len(w.String()))
	}
}

func TestAHeadTailWriterAtTheSizeOfStandardError(t *testing.T) {
	const total = 3_000_000
	text := strings.Repeat("0123456789", total/10)
	w := newHeadTailWriter(stderrHead, stderrTail)
	writeInChunks(t, w, text, 4096)
	got := w.String()
	if len(got) != stderrHead+stderrTail {
		t.Fatalf("kept %d bytes, want %d", len(got), stderrHead+stderrTail)
	}
	if got[:stderrHead] != text[:stderrHead] {
		t.Error("the head is not the first 32 KiB")
	}
	if got[stderrHead:] != text[total-stderrTail:] {
		t.Error("the tail is not the last 32 KiB")
	}
	if want := int64(total - stderrHead - stderrTail); w.Dropped() != want {
		t.Errorf("Dropped() = %d, want %d", w.Dropped(), want)
	}
}

func TestLastLineReadsTheTailOfAHeadTailWriter(t *testing.T) {
	w := newHeadTailWriter(16, 64)
	writeInChunks(t, w, "the first line of a long report\n"+strings.Repeat("noise noise noise\n", 100)+"error: the last line\n", 0)
	if got := lastLine(w.String()); got != "error: the last line" {
		t.Errorf("lastLine = %q, want the last line of the command", got)
	}
}

// the commit of the view is the one command whose standard error is another program's: a hook that floods it
func floodingHook(lines int, last string) string {
	return fmt.Sprintf("#!/bin/sh\nseq 1 %d | sed 's/^/line /' >&2\necho %q >&2\nexit 1\n", lines, last)
}

// flooded is what floodingHook writes, for the test to compute what the head and the tail are.
func flooded(lines int, last string) string {
	var b strings.Builder
	for i := 1; i <= lines; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	b.WriteString(last + "\n")
	return b.String()
}

func TestRunKeepsTheHeadAndTheTailOfAHookThatFloodsStandardError(t *testing.T) {
	skip.OnWindows(t, "the hook is a POSIX shell script")
	useGlobalConfig(t, committer)
	const lines, last = 300_000, "final report: 3 problems"
	r := newRepo(t)
	r.WriteHook("pre-commit", floodingHook(lines, last))
	full := flooded(lines, last)

	res, err := Run(t.Context(), stagedCommitting(r, "flood"))
	var ee *ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("err = %v, want an *ExitError (the hook failed)", err)
	}
	if len(res.Stderr) != stderrHead+stderrTail {
		t.Fatalf("len(Stderr) = %d, want %d (a head and a tail of 32 KiB)", len(res.Stderr), stderrHead+stderrTail)
	}
	if want := full[:stderrHead] + full[len(full)-stderrTail:]; res.Stderr != want {
		t.Error("Stderr is not the first 32 KiB followed by the last 32 KiB of what the hook wrote")
	}
	if want := int64(len(full) - stderrHead - stderrTail); res.StderrDropped != want {
		t.Errorf("StderrDropped = %d, want %d", res.StderrDropped, want)
	}
	if ee.Detail != last {
		t.Errorf("Detail = %q, want the last line the hook wrote, %q (lastLine reads the tail)", ee.Detail, last)
	}
}

func TestRunLeavesStandardErrorAloneUnderTheLimit(t *testing.T) {
	skip.OnWindows(t, "the hook is a POSIX shell script")
	useGlobalConfig(t, committer)
	// 2 000 lines of 9 to 13 bytes: about 20 KiB, a lot under 64 KiB
	const lines, last = 2_000, "final report: ok"
	r := newRepo(t)
	r.WriteHook("pre-commit", floodingHook(lines, last))

	res, err := Run(t.Context(), stagedCommitting(r, "small"))
	if err == nil {
		t.Fatal("the hook failed: Run must say so")
	}
	if want := flooded(lines, last); res.Stderr != want {
		t.Errorf("Stderr was changed (%d bytes, want %d): under the limit nothing is cut or marked", len(res.Stderr), len(want))
	}
	if res.StderrDropped != 0 {
		t.Errorf("StderrDropped = %d, want 0", res.StderrDropped)
	}
}
