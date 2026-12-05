package gitgraph

import (
	"fmt"
	"reflect"
	"strconv"
	"testing"
	"time"
)

// dag builds a valid history from raw bytes: newest first, every parent later
// in the list, between zero and three parents each, no repeated parent.
func dag(data []byte) []Commit {
	if len(data) == 0 {
		return nil
	}
	n := 1 + int(data[0])%120
	commits := make([]Commit, n)
	pos := 1
	next := func() int {
		if len(data) == 0 {
			return 0
		}
		b := int(data[pos%len(data)])
		pos++
		return b
	}
	for i := range commits {
		commits[i].Hash = "h" + strconv.Itoa(i)
		if i == n-1 {
			continue
		}
		count := next() % 4
		if count == 3 && next()%4 != 0 {
			count = 2
		}
		for range count {
			p := "h" + strconv.Itoa(i+1+next()%(n-i-1))
			dup := false
			for _, q := range commits[i].Parents {
				dup = dup || q == p
			}
			if !dup {
				commits[i].Parents = append(commits[i].Parents, p)
			}
		}
	}
	return commits
}

// checkGeometry holds the shape of every row: its width, the horizontal
// strokes between the node and each Join, and the lane each stroke takes.
func checkGeometry(rows []Row) error {
	for i, r := range rows {
		if len(r.Cells) > MaxLanes || r.Width != len(r.Cells)+r.Hidden {
			return fmt.Errorf("row %d: width %d, %d cells, %d hidden", i, r.Width, len(r.Cells), r.Hidden)
		}
		if r.Hidden != 0 {
			continue
		}
		col := r.Column
		if col >= len(r.Cells) {
			return fmt.Errorf("row %d: node in column %d of %d", i, col, len(r.Cells))
		}
		// The width is the node's column or the last lane that stays open.
		want := col + 1
		lo, hi := col, col
		var joins []int
		for j, c := range r.Cells {
			if c.Flags&Down != 0 {
				want = max(want, j+1)
			}
			if c.Flags&Join != 0 && j == col {
				return fmt.Errorf("row %d: the node's own cell is a Join", i)
			}
			if c.Flags&Join != 0 && j != col {
				joins = append(joins, j)
				lo, hi = min(lo, j), max(hi, j)
			}
		}
		if r.Width != want {
			return fmt.Errorf("row %d: width %d, want %d", i, r.Width, want)
		}
		for j, c := range r.Cells {
			// A stroke goes from the node to the farthest Join, and nowhere else.
			if got, want := c.Flags&Right != 0, lo <= j && j < hi; got != want {
				return fmt.Errorf("row %d column %d: right stroke = %t, want %t", i, j, got, want)
			}
			if got, want := c.Flags&Left != 0, lo < j && j <= hi; got != want {
				return fmt.Errorf("row %d column %d: left stroke = %t, want %t", i, j, got, want)
			}
			// A stroke takes the lane of the first Join it reaches, going away
			// from the node; the node takes the nearest one, on the right first.
			var wantLink uint32
			if c.Flags&(Left|Right) != 0 {
				switch {
				case j > col:
					wantLink = r.Cells[firstAtOrAfter(joins, j)].Lane
				case j < col:
					wantLink = r.Cells[lastAtOrBefore(joins, j)].Lane
				case hi > col:
					wantLink = r.Cells[firstAtOrAfter(joins, col+1)].Lane
				default:
					wantLink = r.Cells[lastAtOrBefore(joins, col-1)].Lane
				}
			}
			if c.Link != wantLink {
				return fmt.Errorf("row %d column %d: link %d, want %d", i, j, c.Link, wantLink)
			}
		}
	}
	return nil
}

// firstAtOrAfter returns the first of the sorted columns at or after j.
func firstAtOrAfter(cols []int, j int) int {
	for _, c := range cols {
		if c >= j {
			return c
		}
	}
	return -1
}

// lastAtOrBefore returns the last of the sorted columns at or before j.
func lastAtOrBefore(cols []int, j int) int {
	for k := len(cols) - 1; k >= 0; k-- {
		if cols[k] <= j {
			return cols[k]
		}
	}
	return -1
}

// checkRows holds a layout of a complete history to the properties the
// renderer relies on.
func checkRows(commits []Commit, rows []Row, end LaneState) error {
	if len(rows) != len(commits) {
		return fmt.Errorf("%d rows for %d commits", len(rows), len(commits))
	}
	if err := checkGeometry(rows); err != nil {
		return err
	}
	column := map[uint32]int{}
	waited := map[string]bool{}
	for i, r := range rows {
		com := commits[i]
		if r.Hash != com.Hash {
			return fmt.Errorf("row %d is for %q, want %q", i, r.Hash, com.Hash)
		}
		// A lane keeps its column for as long as it lives.
		for j, cell := range r.Cells {
			if cell.Flags&(Up|Down) == 0 {
				continue
			}
			if cell.Lane == 0 {
				return fmt.Errorf("row %d column %d: a lane with no identity", i, j)
			}
			if was, ok := column[cell.Lane]; ok && was != j {
				return fmt.Errorf("row %d: lane %d moved from column %d to %d", i, cell.Lane, was, j)
			}
			column[cell.Lane] = j
		}
		// No lane is lost between two rows, and none appears from nowhere.
		if i == 0 {
			for j, cell := range r.Cells {
				if cell.Flags&Up != 0 {
					return fmt.Errorf("row 0 column %d: a lane enters from an empty state", j)
				}
			}
		} else {
			prev := rows[i-1]
			for j := range max(len(prev.Cells), len(r.Cells)) {
				var down, up Flags
				var pl, l uint32
				if j < len(prev.Cells) {
					down, pl = prev.Cells[j].Flags&Down, prev.Cells[j].Lane
				}
				if j < len(r.Cells) {
					up, l = r.Cells[j].Flags&Up, r.Cells[j].Lane
				}
				if (down != 0) != (up != 0) {
					return fmt.Errorf("row %d column %d: down=%t above, up=%t here", i, j, down != 0, up != 0)
				}
				if down != 0 && pl != l {
					return fmt.Errorf("row %d column %d: lane %d became %d", i, j, pl, l)
				}
			}
		}
		// Every parent is linked, exactly once, and every commit is reached by
		// the lane of the child that named it.
		if r.Hidden == 0 {
			node := r.Cells[r.Column]
			if got, want := node.Flags&Up != 0, waited[com.Hash]; got != want {
				return fmt.Errorf("row %d (%s): lane arrives = %t, but it was named as a parent = %t", i, com.Hash, got, want)
			}
			links := 0
			for j, cell := range r.Cells {
				if j != r.Column && cell.Flags&Join != 0 {
					links++
				}
			}
			if node.Flags&Down != 0 {
				links++
			}
			if links != len(com.Parents) {
				return fmt.Errorf("row %d (%s): %d parent links drawn for %d parents", i, com.Hash, links, len(com.Parents))
			}
		}
		for _, p := range com.Parents {
			waited[p] = true
		}
	}
	if got := end.Pending(); len(got) != 0 {
		return fmt.Errorf("lanes left open at the root: %q", got)
	}
	return nil
}

func FuzzLayoutInvariants(f *testing.F) {
	f.Add([]byte{40, 1, 0, 2, 1, 3, 0, 1, 2, 2, 1, 0, 0, 3, 1, 1, 2, 1})
	f.Add([]byte{255, 3, 3, 3, 3, 3, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2})
	f.Add([]byte{1})
	f.Add([]byte{119, 2, 2, 2, 2, 2, 2, 2, 2, 1, 1, 1, 7, 8, 9, 0, 5, 5})
	f.Fuzz(func(t *testing.T, data []byte) {
		commits := dag(data)
		rows, end := Layout(commits, LaneState{})
		if err := checkRows(commits, rows, end); err != nil {
			t.Fatal(err)
		}

		// Two pages give the same rows and the same state as one call.
		cut := 0
		if len(commits) > 0 {
			cut = int(data[len(data)-1]) % (len(commits) + 1)
		}
		first, mid := Layout(commits[:cut], LaneState{})
		second, end2 := Layout(commits[cut:], mid)
		if got := append(first[:len(first):len(first)], second...); !reflect.DeepEqual(got, rows) {
			t.Fatalf("cut at %d: pages differ from the whole", cut)
		}
		if !reflect.DeepEqual(end, end2) {
			t.Fatalf("cut at %d: states differ", cut)
		}
	})
}

// The fuzz target runs as a plain test over a few hundred derived histories,
// so the properties are held on every run and not only when fuzzing.
func TestInvariantsOverDerivedHistories(t *testing.T) {
	for seed := range 300 {
		data := make([]byte, 64)
		x := uint32(seed)*2654435761 + 1
		for i := range data {
			x ^= x << 13
			x ^= x >> 17
			x ^= x << 5
			data[i] = byte(x)
		}
		commits := dag(data)
		rows, end := Layout(commits, LaneState{})
		if err := checkRows(commits, rows, end); err != nil {
			t.Fatalf("history %d: %v", seed, err)
		}
	}
}

// hostile builds a history that breaks every promise of a good one: hashes
// from a tiny alphabet, so they repeat, loop and point at themselves, empty
// hashes, parents anywhere in the list, any number of them.
func hostile(data []byte) []Commit {
	if len(data) == 0 {
		return nil
	}
	names := []string{"", "a", "b", "c", "d", "e", "f", "g", "h", "i"}
	pos := 0
	next := func() int {
		b := int(data[pos%len(data)])
		pos++
		return b
	}
	commits := make([]Commit, 1+next()%80)
	for i := range commits {
		commits[i].Hash = names[next()%len(names)]
		for range next() % 7 {
			commits[i].Parents = append(commits[i].Parents, names[next()%len(names)])
		}
	}
	return commits
}

// FuzzLayoutHostile feeds the layout input no git would print. It must not
// panic, must say the same thing twice and across pages, must draw rows that
// hold their shape, and must keep one lane per commit it waits for.
func FuzzLayoutHostile(f *testing.F) {
	f.Add([]byte{9, 1, 2, 1, 1, 1, 2, 2, 3, 0, 1, 1, 1, 5, 4, 3, 2, 1})
	f.Add([]byte{3, 0, 6, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 1, 1})
	f.Add([]byte{40, 1, 3, 2, 3, 3, 3, 1, 3, 2, 1, 1, 1, 2, 2, 2, 2})
	f.Fuzz(func(t *testing.T, data []byte) {
		commits := hostile(data)
		if len(commits) == 0 {
			return
		}
		rows, end := Layout(commits, LaneState{})
		again, end2 := Layout(commits, LaneState{})
		if !reflect.DeepEqual(rows, again) || !reflect.DeepEqual(end, end2) {
			t.Fatal("two runs differ")
		}
		if err := checkGeometry(rows); err != nil {
			t.Fatal(err)
		}
		pending := end.Pending()
		if len(pending) > LaneCap {
			t.Fatalf("%d lanes tracked", len(pending))
		}
		seen := map[string]bool{}
		for _, h := range pending {
			if h == "" || seen[h] {
				t.Fatalf("pending %q: an empty or repeated wait", pending)
			}
			seen[h] = true
		}
		cut := int(data[len(data)-1]) % (len(commits) + 1)
		first, mid := Layout(commits[:cut], LaneState{})
		second, end3 := Layout(commits[cut:], mid)
		if got := append(first[:len(first):len(first)], second...); !reflect.DeepEqual(got, rows) || !reflect.DeepEqual(end3, end) {
			t.Fatalf("cut at %d: pages differ from the whole", cut)
		}
	})
}

// A merge with a hundred thousand parents, distinct or all the same, is a
// booby-trapped repository: the work is bounded by what is looked at, the rest
// is counted in Dropped. The bound on time is wide and only keeps the suite from
// hanging; the point is that the call returns at once.
func TestAHugeMergeIsBoundedWork(t *testing.T) {
	const n = 100_000
	distinct := make([]string, n)
	same := make([]string, n)
	for i := range distinct {
		distinct[i] = "p" + strconv.Itoa(i)
		same[i] = "p"
	}
	tests := []struct {
		name        string
		parents     []string
		wantDropped int
		wantPending int
	}{
		{"distinct", distinct, n - LaneCap, LaneCap},
		{"the same one", same, n - 2*LaneCap, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			type result struct {
				rows []Row
				end  LaneState
			}
			done := make(chan result, 1)
			go func() {
				rows, end := Layout([]Commit{{Hash: "M", Parents: tt.parents}}, LaneState{})
				done <- result{rows, end}
			}()
			select {
			case got := <-done:
				if got.rows[0].Dropped != tt.wantDropped {
					t.Errorf("dropped = %d, want %d", got.rows[0].Dropped, tt.wantDropped)
				}
				if p := len(got.end.Pending()); p != tt.wantPending {
					t.Errorf("tracks %d lanes, want %d", p, tt.wantPending)
				}
				if err := checkGeometry(got.rows); err != nil {
					t.Error(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("the layout of one commit with a hundred thousand parents took more than 3 s")
			}
		})
	}
}
