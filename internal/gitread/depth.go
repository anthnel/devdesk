package gitread

// LaunchesPerRun is how many git processes one `gitexec.Run` of the Read profile starts, one
// after another: the check that the folder is the top of a repository, the reading of its
// configuration, then the command itself. It is a fact of the executor (a test of gitexec pins
// it), and the unit the timing tool and the tests count the opening of a repository in.
const LaunchesPerRun = 3

// Depth is the length of the longest chain of commands in events where each one started after
// the one before it had ended: the number of commands a repository is waited for one after
// another, whether the wait is for the answer of a command a read needs or for a free slot
// (MaxInFlight). Commands that overlap in time are not in one chain. events is what Observe
// reported, in the order it reported it; a command with no end is taken as ended last.
func Depth(events []Event) int {
	type span struct{ start, end int }
	spans := map[uint64]*span{}
	var order []uint64
	for i, e := range events {
		s := spans[e.ID]
		if s == nil {
			s = &span{start: i, end: len(events)}
			spans[e.ID] = s
			order = append(order, e.ID)
		}
		if e.Done {
			s.end = i
		}
	}
	// order is the order of the starts, so a command's predecessors are before it
	depth := make(map[uint64]int, len(order))
	longest := 0
	for _, id := range order {
		d := 1
		for _, other := range order {
			if spans[other].end < spans[id].start && depth[other]+1 > d {
				d = depth[other] + 1
			}
		}
		depth[id] = d
		longest = max(longest, d)
	}
	return longest
}

// Processes is the number of git processes a number of commands started.
func Processes(runs int) int { return runs * LaunchesPerRun }
