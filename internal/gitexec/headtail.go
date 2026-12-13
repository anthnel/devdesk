package gitexec

import "unicode/utf8"

// headTailWriter keeps the first head bytes and the last tail bytes of what is written to it and counts the rest. It
// is the writer of standard error: a command whose report is longer than the allowance (a hook that floods it) keeps
// its first lines and, above all, its last ones, where `died of signal` and the summary of a linter are. Write never
// fails and never writes short, since a writer that fails would stop the command.
type headTailWriter struct {
	head, tail int
	headBuf    []byte
	tailBuf    []byte
	total      int64
}

func newHeadTailWriter(head, tail int) *headTailWriter {
	return &headTailWriter{head: head, tail: tail}
}

func (w *headTailWriter) Write(p []byte) (int, error) {
	n := len(p)
	w.total += int64(n)
	if room := w.head - len(w.headBuf); room > 0 {
		k := min(room, len(p))
		w.headBuf = append(w.headBuf, p[:k]...)
		p = p[k:]
	}
	if len(p) == 0 || w.tail <= 0 {
		return n, nil
	}
	w.tailBuf = append(w.tailBuf, p...)
	// the buffer may reach twice the tail before the front is given up, so the copy is amortised
	if len(w.tailBuf) > 2*w.tail {
		w.tailBuf = append(w.tailBuf[:0], w.tailBuf[len(w.tailBuf)-w.tail:]...)
	}
	return n, nil
}

// parts returns the kept head and tail. Under head+tail bytes nothing was dropped and nothing is trimmed; past it
// a cut never leaves half of a UTF-8 sequence: the head ends on its last whole rune and the tail starts on its first.
func (w *headTailWriter) parts() (head, tail []byte) {
	if w.total <= int64(w.head+w.tail) {
		return w.headBuf, w.tailBuf
	}
	head = w.headBuf
	for i := len(head) - 1; i >= 0 && i >= len(head)-utf8.UTFMax+1; i-- {
		if utf8.RuneStart(head[i]) {
			if !utf8.FullRune(head[i:]) {
				head = head[:i]
			}
			break
		}
	}
	tail = w.tailBuf
	if len(tail) > w.tail {
		tail = tail[len(tail)-w.tail:]
	}
	skip := 0
	for skip < len(tail) && skip < utf8.UTFMax-1 && !utf8.RuneStart(tail[skip]) {
		skip++
	}
	return head, tail[skip:]
}

// String is the head followed by the tail, with nothing between them.
func (w *headTailWriter) String() string {
	h, t := w.parts()
	return string(h) + string(t)
}

// Dropped is the number of bytes written and kept in neither part.
func (w *headTailWriter) Dropped() int64 {
	h, t := w.parts()
	return w.total - int64(len(h)) - int64(len(t))
}
