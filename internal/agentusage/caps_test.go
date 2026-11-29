package agentusage

import "testing"

// loweredCap is the cap the tests that only need the mechanism of a table cap run
// with. Proving a cap at its production value of 100000 entries costs 7 to 20 s
// per test under -race (DEVDESK-958); TestToolEntriesAreCapped and
// TestNoIDEntriesCapped keep the full size, the others check the same behavior
// at a cap a few thousand lines deep.
const loweredCap = 5000

// lowerCaps sets both table caps to loweredCap until the test ends. The caps are
// package variables, so no test that calls it may run in parallel.
func lowerCaps(t *testing.T) {
	t.Helper()
	noID, tools := maxNoIDEntries, maxToolEntries
	maxNoIDEntries, maxToolEntries = loweredCap, loweredCap
	t.Cleanup(func() { maxNoIDEntries, maxToolEntries = noID, tools })
}

// The production caps are the documented ones, and a lowered cap never leaks
// out of the test that lowered it.
func TestTheTableCapsKeepTheirProductionValue(t *testing.T) {
	if maxNoIDEntries != 100000 || maxToolEntries != 100000 {
		t.Errorf("maxNoIDEntries = %d, maxToolEntries = %d, want 100000 each", maxNoIDEntries, maxToolEntries)
	}
	t.Run("lowered", func(t *testing.T) { lowerCaps(t) })
	if maxNoIDEntries != 100000 || maxToolEntries != 100000 {
		t.Errorf("after lowerCaps: maxNoIDEntries = %d, maxToolEntries = %d, want 100000 each", maxNoIDEntries, maxToolEntries)
	}
}
