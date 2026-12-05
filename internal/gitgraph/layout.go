package gitgraph

// Layout draws commits, newest first, on top of the lanes state left open, and
// returns one Row per commit and the lanes left open after the last one.
//
// Two calls on consecutive pages give the same rows and the same state as one
// call on both pages together. The same input always gives the same output.
// The input is never modified, and neither is state.
//
// The commits must be in topological order, children before parents, as
// `git log --topo-order` prints them. A list that is not is drawn without a
// crash and with no promise on what the lanes mean.
//
// The rules, in the order a row applies them:
//
//   - A commit that a lane waits for sits in that lane's column and carries
//     its identity. Any other commit is a tip: it takes the first free column.
//   - Parents are read in order, repeats, empty hashes and the commit's own
//     hash left out. A parent that a lane already waits for is linked to that
//     lane by a connector on this row; a lane never waits for the same commit
//     twice.
//   - The first parent, when no lane waits for it, continues the commit's lane
//     in its column. Only the first parent does: when a lane already waits for
//     it, it is linked and the commit's lane ends, and a later parent that no
//     lane waits for opens a lane of its own (T waits for B, then C has
//     parents B and X: C links to B's lane and X opens a new one). Each such
//     parent opens its lane in the first free column to the right of the
//     commit, else in the first free one on its left, else in a new column:
//     holes are filled, so the width follows the lanes that are open and does
//     not creep.
//   - A commit with no parent, or whose first parent was linked, ends its
//     lane. A column freed on a row is not taken again on that row.
//   - Only the first 2*LaneCap parents are looked at; the others are counted
//     in Row.Dropped.
//   - A lane never changes column while it lives.
func Layout(commits []Commit, state LaneState) ([]Row, LaneState) {
	w := worker{
		slots: make([]slot, len(state.slots), len(state.slots)+8),
		next:  state.next,
		chunk: min(max(len(commits)*4, 64), 1<<16),
	}
	copy(w.slots, state.slots)
	rows := make([]Row, len(commits))
	for i := range commits {
		w.row(&rows[i], &commits[i])
	}
	return rows, LaneState{slots: w.slots, next: w.next}
}

// maxParents is how many parents of one commit are looked at. A parent past it
// is counted in Row.Dropped and read no further: with LaneCap lanes at most,
// twice that is room for every parent that can be drawn and for the repeats and
// empty hashes between them.
const maxParents = 2 * LaneCap

// target is a column a commit connects to on its own row.
type target struct {
	col int
	// fresh is true for a lane the commit opens, false for one already open.
	fresh bool
}

// worker is what one Layout call holds: the working lanes, an arena the cells
// of every row are cut from, and scratch space reused from row to row.
type worker struct {
	slots   []slot
	next    uint32
	arena   []Cell
	chunk   int
	targets []target
	// mark flags the columns of the targets of the row being drawn.
	mark [LaneCap + 1]bool
}

// find returns the column of the lane that waits for hash, or -1.
func (w *worker) find(hash string) int {
	for j := range w.slots {
		if w.slots[j].hash == hash {
			return j
		}
	}
	return -1
}

// firstFree returns the first free column at or after from. It can be
// len(w.slots), a column not opened yet, and it is LaneCap or more when no
// column is left.
func (w *worker) firstFree(from int) int {
	j := from
	for j < len(w.slots) && w.slots[j].hash != "" {
		j++
	}
	return j
}

// forkColumn returns the column for a lane that a commit in column col opens:
// the first free one to its right, else the first free one to its left, else
// the first one not opened yet. It is LaneCap or more when no column is left.
func (w *worker) forkColumn(col int) int {
	right := w.firstFree(col + 1)
	if right < len(w.slots) {
		return right
	}
	for j := 0; j < col && j < len(w.slots); j++ {
		if w.slots[j].hash == "" {
			return j
		}
	}
	return right
}

func (w *worker) set(col int, hash string, id uint32) {
	for len(w.slots) <= col {
		w.slots = append(w.slots, slot{})
	}
	w.slots[col] = slot{hash: hash, id: id}
}

func (w *worker) trim() {
	for n := len(w.slots); n > 0 && w.slots[n-1].hash == ""; n-- {
		w.slots = w.slots[:n-1]
	}
}

// alloc returns n zeroed cells that nothing else can append to.
func (w *worker) alloc(n int) []Cell {
	if cap(w.arena)-len(w.arena) < n {
		w.arena = make([]Cell, 0, max(w.chunk, n))
	}
	start := len(w.arena)
	w.arena = w.arena[:start+n]
	return w.arena[start : start+n : start+n]
}

// row draws one commit and moves the lanes past it.
func (w *worker) row(r *Row, com *Commit) {
	col := -1
	if com.Hash != "" {
		col = w.find(com.Hash)
	}
	tip := col < 0
	var id uint32
	if tip {
		col = w.firstFree(0)
	}
	tracked := col < LaneCap
	switch {
	case !tracked:
	case tip:
		w.next++
		id = w.next
	default:
		id = w.slots[col].id
	}

	targets := w.targets[:0]
	dropped := 0
	continued := false
	first := true
	parents := com.Parents
	if len(parents) > maxParents {
		// Nothing past the cap is looked at, only counted: a commit with a
		// million parents costs what one with 512 does.
		dropped = len(parents) - maxParents
		parents = parents[:maxParents]
	}
	for _, p := range parents {
		if p == "" || p == com.Hash {
			continue
		}
		if !tracked {
			dropped++
			continue
		}
		q := w.find(p)
		// A lane that waits for p in this commit's own column is the one the
		// first parent just continued: a repeat, left out. A repeat of a parent
		// linked or opened by this row meets the same lane again and draws the
		// same connector over itself.
		if q == col {
			continue
		}
		switch {
		case q >= 0:
			targets = append(targets, target{col: q})
		case first:
			w.set(col, p, id)
			continued = true
		default:
			nc := w.forkColumn(col)
			if nc >= LaneCap {
				dropped++
				break
			}
			w.next++
			w.set(nc, p, w.next)
			targets = append(targets, target{col: nc, fresh: true})
		}
		first = false
	}
	if tracked && !tip && !continued {
		w.slots[col] = slot{}
	}
	w.trim()
	w.targets = targets

	width := max(len(w.slots), col+1)
	n := min(width, MaxLanes)
	cells := w.alloc(n)
	for j := range n {
		if j < len(w.slots) && w.slots[j].hash != "" {
			cells[j] = Cell{Flags: Up | Down, Lane: w.slots[j].id}
		}
	}
	for _, t := range targets {
		if t.fresh && t.col < n {
			cells[t.col].Flags &^= Up
		}
	}
	if col < n {
		f := Node
		if !tip {
			f |= Up
		}
		if continued {
			f |= Down
		}
		cells[col] = Cell{Flags: f, Lane: id}
	}
	w.connect(cells, col, targets)

	*r = Row{Hash: com.Hash, Column: col, Width: width, Hidden: width - n, Dropped: dropped, Cells: cells}
}

// connect draws the horizontal strokes from the commit's column to each
// target, and gives every stroke the identity of the first lane it reaches.
func (w *worker) connect(cells []Cell, col int, targets []target) {
	if len(targets) == 0 {
		return
	}
	n := len(cells)
	lo, hi := col, col
	for _, t := range targets {
		lo, hi = min(lo, t.col), max(hi, t.col)
		w.mark[t.col] = true
		if t.col < n {
			cells[t.col].Flags |= Join
		}
	}
	for j := lo; j < hi; j++ {
		if j < n {
			cells[j].Flags |= Right
		}
		if j+1 < n {
			cells[j+1].Flags |= Left
		}
	}
	var cur uint32
	for j := hi; j > col; j-- {
		if w.mark[j] {
			cur = w.slots[j].id
		}
		if j < n {
			cells[j].Link = cur
		}
	}
	nearest := cur
	cur = 0
	for j := lo; j < col; j++ {
		if w.mark[j] {
			cur = w.slots[j].id
		}
		if j < n {
			cells[j].Link = cur
		}
	}
	if nearest == 0 {
		nearest = cur
	}
	if col < n {
		cells[col].Link = nearest
	}
	for _, t := range targets {
		w.mark[t.col] = false
	}
}
