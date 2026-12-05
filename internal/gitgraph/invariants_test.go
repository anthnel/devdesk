package gitgraph

import (
	"fmt"
	"reflect"
	"strconv"
	"testing"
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

// checkRows holds a layout of a complete history to the properties the
// renderer relies on.
func checkRows(commits []Commit, rows []Row, end LaneState) error {
	if len(rows) != len(commits) {
		return fmt.Errorf("%d rows for %d commits", len(rows), len(commits))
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
