package patch

import (
	"fmt"
	"strconv"
	"strings"
)

// UnifiedContext is the number of unchanged lines shown around a change, git's default.
const UnifiedContext = 3

const noNewlineMarker = `\ No newline at end of file`

// Unified is the change the edits make to content, as git diff would print it for one file:
// `diff --git a/<name> b/<name>`, `--- a/<name>`, `+++ b/<name>`, then hunks `@@ -a,b +c,d @@` with
// UnifiedContext lines of context. Two changes with 2*UnifiedContext unchanged lines or fewer between
// them are one hunk. It is computed from the same normalize and Rewrite as Rewrite and Diff, so it
// shows exactly what a write would do. An edit set that changes nothing gives "" (no header). The
// lines are the file's bytes (a CR is kept); a side whose last line has no line feed is followed by
// `\ No newline at end of file`. Errors are Rewrite's.
func Unified(name string, content []byte, edits []Edit) (string, error) {
	normalized, err := normalize(content, edits)
	if err != nil {
		return "", err
	}
	rewritten, err := Rewrite(content, edits)
	if err != nil {
		return "", err
	}
	before, after := linesWithEOL(content), linesWithEOL(rewritten)
	changes := lineChanges(before, after, editBlocks(content, normalized))
	if len(changes) == 0 {
		return "", nil
	}

	var b strings.Builder
	oldName, newName := quotePath("a/"+name), quotePath("b/"+name)
	fmt.Fprintf(&b, "diff --git %s %s\n--- %s\n+++ %s\n", oldName, newName, oldName, newName)
	for len(changes) > 0 {
		n := 1
		for n < len(changes) && changes[n].oldFrom-changes[n-1].oldTo <= 2*UnifiedContext {
			n++
		}
		writeHunk(&b, before, after, changes[:n])
		changes = changes[n:]
	}
	return b.String(), nil
}

// lineBlock is a run of old lines, [from, to), that edits touch, and the number of lines they add to
// it (negative when they remove some). to may be one past the last line of the file.
type lineBlock struct{ from, to, delta int }

// editBlocks gives the lines each edit covers, merging those that overlap or touch.
func editBlocks(content []byte, edits []Edit) []lineBlock {
	var blocks []lineBlock
	from, at := 0, 0 // the line of byte at, counted forward only: the edits are ordered
	lineOf := func(offset int) int {
		from += countNewlines(content[at:offset])
		at = offset
		return from
	}
	for _, e := range edits {
		block := lineBlock{from: lineOf(e.Span.Start), delta: strings.Count(e.New, "\n") - strings.Count(e.Old, "\n")}
		block.to = lineOf(e.Span.End) + 1
		if n := len(blocks); n > 0 && block.from <= blocks[n-1].to {
			blocks[n-1].to = block.to
			blocks[n-1].delta += block.delta
			continue
		}
		blocks = append(blocks, block)
	}
	return blocks
}

// lineChange says that the old lines [oldFrom, oldTo) become the new lines [newFrom, newTo).
type lineChange struct{ oldFrom, oldTo, newFrom, newTo int }

// lineChanges places each block on both sides and drops the lines the two share at its edges, which an
// edit that starts or ends mid-line leaves there. A block with nothing left is no change.
func lineChanges(before, after []string, blocks []lineBlock) []lineChange {
	var changes []lineChange
	shift := 0
	for _, block := range blocks {
		c := lineChange{
			oldFrom: min(block.from, len(before)), oldTo: min(block.to, len(before)),
			newFrom: min(block.from+shift, len(after)), newTo: min(block.to+shift+block.delta, len(after)),
		}
		shift += block.delta
		for c.oldFrom < c.oldTo && c.newFrom < c.newTo && before[c.oldFrom] == after[c.newFrom] {
			c.oldFrom, c.newFrom = c.oldFrom+1, c.newFrom+1
		}
		for c.oldFrom < c.oldTo && c.newFrom < c.newTo && before[c.oldTo-1] == after[c.newTo-1] {
			c.oldTo, c.newTo = c.oldTo-1, c.newTo-1
		}
		if c.oldFrom < c.oldTo || c.newFrom < c.newTo {
			changes = append(changes, c)
		}
	}
	return changes
}

// writeHunk writes changes that are close enough to share their context.
func writeHunk(b *strings.Builder, before, after []string, changes []lineChange) {
	first, last := changes[0], changes[len(changes)-1]
	oldFrom := max(first.oldFrom-UnifiedContext, 0)
	oldTo := min(last.oldTo+UnifiedContext, len(before))
	newFrom := first.newFrom - (first.oldFrom - oldFrom)
	newTo := last.newTo + (oldTo - last.oldTo)
	fmt.Fprintf(b, "@@ -%s +%s @@\n", hunkRange(oldFrom, oldTo), hunkRange(newFrom, newTo))

	at := oldFrom
	for _, c := range changes {
		writeLines(b, ' ', before[at:c.oldFrom])
		writeLines(b, '-', before[c.oldFrom:c.oldTo])
		writeLines(b, '+', after[c.newFrom:c.newTo])
		at = c.oldTo
	}
	writeLines(b, ' ', before[at:oldTo])
}

// hunkRange writes the lines [from, to) as git does: an empty range is named by the line before it,
// and a count of one is left out.
func hunkRange(from, to int) string {
	switch count := to - from; count {
	case 0:
		return strconv.Itoa(from) + ",0"
	case 1:
		return strconv.Itoa(from + 1)
	default:
		return strconv.Itoa(from+1) + "," + strconv.Itoa(count)
	}
}

func writeLines(b *strings.Builder, sign byte, lines []string) {
	for _, l := range lines {
		text, ended := strings.CutSuffix(l, "\n")
		b.WriteByte(sign)
		b.WriteString(text)
		b.WriteByte('\n')
		if !ended {
			b.WriteString(noNewlineMarker + "\n")
		}
	}
}

// linesWithEOL cuts b into lines that keep their line feed, so that two lines are equal only if they
// end the same way.
func linesWithEOL(b []byte) []string {
	// one conversion: the lines are substrings of it
	lines := strings.SplitAfter(string(b), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// quotePath writes a path as git does with core.quotePath: C-quoted as soon as it holds anything but
// printable ASCII, a double quote or a backslash.
func quotePath(path string) string {
	for i := 0; i < len(path); i++ {
		if c := path[i]; c < ' ' || c > '~' || c == '"' || c == '\\' {
			return strconv.Quote(path)
		}
	}
	return path
}
