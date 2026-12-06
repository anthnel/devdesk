package gitread

// Depth is the length of the longest chain of commands in events where each one started after
// the one before it had ended: the number of commands a repository is waited for one after
// another, whether the wait is for the answer of a command a read needs or for a free slot
// (MaxInFlight). Commands that overlap in time are not in one chain. events is what Observe
// reported, in the order it reported it; a command with no end is taken as ended last.
func Depth(events []Event) int {
	return longest(events, func(Event) int { return 1 })
}

// ProcessDepth is Depth counted in git processes instead of commands: the processes of the
// commands of the longest chain, a command being as many as the executor started for it (a read
// that cannot start a filter driver reads no configuration, so it is two and not three). It is
// what a repository is waited for, one process after another, when the machine starts them one at
// a time. A command that has no end reported counts none.
func ProcessDepth(events []Event) int {
	return longest(events, func(end Event) int { return end.Processes })
}

// ProcessCount is the number of git processes the commands of events started, as the executor
// counted them (gitexec.Result.Processes): the sum over the commands that ended.
func ProcessCount(events []Event) int {
	n := 0
	for _, e := range events {
		if e.Done {
			n += e.Processes
		}
	}
	return n
}

// longest is the heaviest chain of commands where each started after the one before it ended;
// weight is given the end event of a command (the zero Event for a command with no end).
func longest(events []Event, weight func(end Event) int) int {
	type span struct {
		start, end int
		done       Event
	}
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
			s.done = e
		}
	}
	// order is the order of the starts, so a command's predecessors are before it
	depth := make(map[uint64]int, len(order))
	heaviest := 0
	for _, id := range order {
		before := 0
		for _, other := range order {
			if spans[other].end < spans[id].start {
				before = max(before, depth[other])
			}
		}
		depth[id] = before + weight(spans[id].done)
		heaviest = max(heaviest, depth[id])
	}
	return heaviest
}
