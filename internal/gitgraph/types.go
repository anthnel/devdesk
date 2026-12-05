// Package gitgraph computes the lanes of a commit graph from the parents of
// each commit.
//
// The package is pure: it reads no file, starts no process and knows nothing of
// git's command line or of any view. A caller hands it commits, newest first
// (every parent after its children), and gets back one Row per commit, a
// drawing described by strokes and lane identities and not by glyphs or
// colours, which belong to the renderer. The package is held to that by a test
// of its imports.
//
// The algorithm is the one-row-per-commit "pipes" one: a lane is a column that
// waits for one commit. A merge is drawn on the row of the merge commit, with
// no connection row under it.
package gitgraph

// MaxLanes is the number of columns a Row describes. A row that spans more
// columns keeps the first MaxLanes in Cells and says how many it left out in
// Hidden, so that the renderer groups them (a "…") without cutting a lane.
const MaxLanes = 10

// LaneCap is the number of lanes a LaneState tracks. It bounds the work of a
// row and the size of the state on a history that opens a lane per commit.
// 66 parents is the widest merge the Linux kernel has, so the cap is well
// above anything real. A lane that would be the 257th is not tracked, and the
// row that asked for it says so in Dropped.
const LaneCap = 256

// Commit is one entry of a history: its hash and the hashes of its parents,
// first parent first, as `git log --format='%H %P'` prints them.
//
// A parent that is not in the list is allowed: a shallow clone, a filtered
// history or a page boundary all look like that. Its lane stays open in the
// LaneState; see LaneState.Pending.
type Commit struct {
	Hash    string
	Parents []string
}

// Flags says which strokes a Cell holds. A flag is a stroke that reaches the
// edge of the cell: Up the top, Down the bottom, Left and Right the sides.
type Flags uint8

const (
	// Up is a lane that comes from the row above.
	Up Flags = 1 << iota
	// Down is a lane that goes on to the row below.
	Down
	// Node is the commit of the row.
	Node
	// Left is a horizontal stroke to the cell on the left.
	Left
	// Right is a horizontal stroke to the cell on the right.
	Right
	// Join marks the cell where a connector of the commit reaches a lane: the
	// start of a new lane (Down, no Up) or a link to a lane already open (Up
	// and Down). A cell with Left and Right but no Join is a crossing.
	Join
)

// Cell is one column of one row.
type Cell struct {
	Flags Flags
	// Lane identifies the lane that runs through the cell vertically, or that
	// the commit of the row belongs to. It is stable from the row that opens a
	// lane to the row that ends it, and the first parent carries it on, so a
	// renderer that colours by Lane colours a lane the same along its whole
	// length. Lane identities start at 1; 0 means none.
	Lane uint32
	// Link identifies the lane of the connector that crosses the cell
	// horizontally: the first lane it reaches going away from the commit. It
	// is 0 when the cell has no connector.
	Link uint32
}

// Row is the drawing of one commit.
type Row struct {
	// Hash is the hash of the commit of the row.
	Hash string
	// Column is the column of the commit. It can be past the columns Cells
	// holds, and past LaneCap for a commit whose lane was not tracked.
	Column int
	// Width is the number of columns the row spans, whether or not Cells
	// holds them.
	Width int
	// Hidden is the number of columns past MaxLanes that Cells leaves out
	// (Width less len(Cells)). It is 0 on a row that is not grouped.
	Hidden int
	// Dropped is the number of parent links not drawn nor tracked because
	// LaneCap was reached, or because the commit has more than 2*LaneCap
	// parents (the ones past that are counted, not looked at). It is 0 on any
	// history that is not hostile.
	Dropped int
	// Cells holds the first MaxLanes columns of the row at most.
	Cells []Cell
}

// Grouped reports whether the row spans more than MaxLanes columns, so that
// the renderer has to group the ones Cells leaves out.
func (r Row) Grouped() bool { return r.Hidden > 0 }

// LaneState is the lanes open after a page of commits: for each column, the
// commit it waits for. Its zero value is the state before the first page.
//
// A LaneState is a value to pass on, not to change: Layout never modifies the
// one it is given.
type LaneState struct {
	slots []slot
	next  uint32
}

// slot is one column of a LaneState. An empty hash is a free column.
type slot struct {
	hash string
	id   uint32
}

// Pending returns the hashes the open lanes wait for, in column order and
// without the free columns. After the last page of a complete history it is
// empty; what is left is the parents that history does not hold (a shallow
// boundary, or a filter that cut the line).
func (s LaneState) Pending() []string {
	var out []string
	for _, sl := range s.slots {
		if sl.hash != "" {
			out = append(out, sl.hash)
		}
	}
	return out
}
