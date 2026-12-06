package diffview

import "github.com/charmbracelet/x/ansi"

// The comparison of two lines, grapheme by grapheme, is bounded on every side: a diff of a minified
// file or of a generated one must not make opening it slow.
const (
	// maxIntraBytes is the longest line (in bytes) the comparison looks at. A longer one is shown
	// with its whole line coloured and no inner highlight.
	maxIntraBytes = 4000
	// maxIntraCells is the most the table of the comparison may hold for one pair of lines, once
	// the graphemes the two lines share at both ends are set aside (n x m, so 200 x 200). Past it
	// the whole stretch between the shared ends is marked changed, which is cheap and true.
	maxIntraCells = 40_000
	// intraBudget is the work, in table cells and graphemes read, a whole document may spend. A
	// diff that exhausts it keeps its inner highlights up to there and marks the stretch between
	// shared ends changed for every pair after it.
	intraBudget = 20_000_000
	// minSimilarityDen: a pair whose shared graphemes are less than 1/minSimilarityDen of the
	// longer line is two different lines, and an inner highlight of it would colour nearly all of
	// both: it is left to the line colour.
	minSimilarityDen = 4
	// mergeGap: two changed stretches separated by this many shared graphemes or fewer are one
	// highlight, because a single letter in common between two edits is a coincidence.
	mergeGap = 1
)

// scratch is the memory the comparison reuses from one pair to the next.
type scratch struct {
	a, b   []int    // byte offsets of the graphemes of each line, plus the end
	ka, kb []uint32 // what each grapheme is, so two are compared as two numbers
	dp     []uint16
	ca     []bool
	cb     []bool
}

// keys fills ka and kb: a grapheme of one byte is that byte, any other is a number from 256 up, the
// same for the same text on both lines. The comparison is exact, not a hash.
func (s *scratch) keys(a, b string) {
	var ids map[string]uint32
	key := func(text string) uint32 {
		if len(text) == 1 {
			return uint32(text[0])
		}
		if ids == nil {
			ids = make(map[string]uint32)
		}
		id, ok := ids[text]
		if !ok {
			id = 256 + uint32(len(ids))
			ids[text] = id
		}
		return id
	}
	s.ka, s.kb = s.ka[:0], s.kb[:0]
	for i := 0; i+1 < len(s.a); i++ {
		s.ka = append(s.ka, key(a[s.a[i]:s.a[i+1]]))
	}
	for i := 0; i+1 < len(s.b); i++ {
		s.kb = append(s.kb, key(b[s.b[i]:s.b[i+1]]))
	}
}

// changed finds the ranges of a and of b that differ, comparing graphemes. A nil answer for both
// means the lines are the same or have too little in common for a highlight to say anything.
func (p *parser) changed(a, b string) (as, bs []Span) {
	if a == b || len(a) > maxIntraBytes || len(b) > maxIntraBytes {
		return nil, nil
	}
	s := &p.scratch
	s.a = graphemeOffsets(s.a[:0], a)
	s.b = graphemeOffsets(s.b[:0], b)
	na, nb := len(s.a)-1, len(s.b)-1
	p.budget -= na + nb
	s.keys(a, b)

	// The graphemes the two lines share at their ends are not changed, whatever comes between.
	pre := 0
	for pre < na && pre < nb && s.ka[pre] == s.kb[pre] {
		pre++
	}
	suf := 0
	for suf < na-pre && suf < nb-pre && s.ka[na-suf-1] == s.kb[nb-suf-1] {
		suf++
	}
	n, m := na-pre-suf, nb-pre-suf

	s.ca = resetFlags(s.ca, na)
	s.cb = resetFlags(s.cb, nb)
	common := pre + suf
	switch {
	case n == 0 || m == 0:
		fill(s.ca, pre, pre+n)
		fill(s.cb, pre, pre+m)
	case n*m > maxIntraCells || n*m > p.budget:
		fill(s.ca, pre, pre+n)
		fill(s.cb, pre, pre+m)
	default:
		p.budget -= n * m
		common += s.lcs(pre, n, m)
	}
	if common*minSimilarityDen < max(na, nb) {
		return nil, nil
	}
	return spansOf(s.ca, s.a), spansOf(s.cb, s.b)
}

// lcs marks, between the shared ends, the graphemes that are not in a longest common subsequence
// of the two middles, and returns the length of that subsequence.
func (s *scratch) lcs(pre, n, m int) int {
	w := m + 1
	size := (n + 1) * w
	if cap(s.dp) < size {
		s.dp = make([]uint16, size)
	}
	dp := s.dp[:size]
	clear(dp)
	ka, kb := s.ka[pre:pre+n], s.kb[pre:pre+m]
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			switch {
			case ka[i] == kb[j]:
				dp[i*w+j] = dp[(i+1)*w+j+1] + 1
			case dp[(i+1)*w+j] >= dp[i*w+j+1]:
				dp[i*w+j] = dp[(i+1)*w+j]
			default:
				dp[i*w+j] = dp[i*w+j+1]
			}
		}
	}
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case ka[i] == kb[j]:
			i++
			j++
		case dp[(i+1)*w+j] >= dp[i*w+j+1]:
			s.ca[pre+i] = true
			i++
		default:
			s.cb[pre+j] = true
			j++
		}
	}
	fill(s.ca, pre+i, pre+n)
	fill(s.cb, pre+j, pre+m)
	return int(dp[0])
}

func resetFlags(flags []bool, n int) []bool {
	if cap(flags) < n {
		return make([]bool, n)
	}
	flags = flags[:n]
	clear(flags)
	return flags
}

func fill(flags []bool, from, to int) {
	for i := from; i < to; i++ {
		flags[i] = true
	}
}

// graphemeOffsets appends the byte offset where each grapheme cluster of s starts, then len(s).
func graphemeOffsets(dst []int, s string) []int {
	for off := 0; off < len(s); {
		dst = append(dst, off)
		if c := s[off]; c >= 0x20 && c < 0x7f && (off+1 == len(s) || s[off+1] < 0x80) {
			off++
			continue
		}
		cluster, _ := ansi.FirstGraphemeCluster(s[off:], ansi.GraphemeWidth)
		if cluster == "" {
			cluster = s[off : off+1]
		}
		off += len(cluster)
	}
	return append(dst, len(s))
}

// spansOf turns per-grapheme flags into byte ranges, joining stretches separated by mergeGap
// graphemes or fewer. It returns nil when nothing is flagged.
func spansOf(flags []bool, offs []int) []Span {
	var out []Span
	prevEnd := -1 // index of the grapheme after the last stretch
	for i := 0; i < len(flags); i++ {
		if !flags[i] {
			continue
		}
		j := i
		for j < len(flags) && flags[j] {
			j++
		}
		if prevEnd >= 0 && i-prevEnd <= mergeGap {
			out[len(out)-1].End = offs[j]
		} else {
			out = append(out, Span{Start: offs[i], End: offs[j]})
		}
		prevEnd = j
		i = j
	}
	return out
}
