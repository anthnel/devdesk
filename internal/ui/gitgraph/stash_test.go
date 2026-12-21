package gitgraph

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-35 (DEVDESK-924, D246): what `N` at the Stash level can meet is declared in the registry, like every other action:
// the sentence of the key greyed on a tree with nothing to stash, and the sentences of a stash that ran and did not end
// as the story promises. The codes are named here as strings, so these tests stay red (no entry) until the story adds
// them to the registry; the story adds the constants and the entries with the sentences below.
//
// The four sentences, from the story's criteria 4 and 5:
//
//	nothing-to-stash         Warn   `Nothing to stash`: the key is greyed with it, and a write started on a tree that
//	                                became clean says it (the footer of a stash that made no entry is a success at Info,
//	                                the grey is the registry's)
//	stash-not-recorded       Warn   `Stashed, but the entry is not recorded as DevDesk's`: the entry exists, it holds the
//	                                untracked files, and it is foreign to the view (read-only for GG-36a and GG-36b)
//	stash-failed-unchanged   Error  the push failed and the work tree was read again as it was: the sentence says it is
//	                                unchanged
//	stash-failed-changed     Error  the push failed and the work tree is not as it was, or could not be read: the sentence
//	                                says to look at the files and the stash list, and never says "unchanged"

var stashCodes = struct {
	nothing, notRecorded, failedUnchanged, failedChanged Code
}{"nothing-to-stash", "stash-not-recorded", "stash-failed-unchanged", "stash-failed-changed"}

func TestTheStashSentencesAreInTheRegistry(t *testing.T) {
	for _, tc := range []struct {
		code  Code
		level components.Level
		text  string // the fixed sentence; "" when only the words below are held
		has   []string
		hasNo []string
	}{
		{stashCodes.nothing, components.LevelWarning, "Nothing to stash", nil, nil},
		{stashCodes.notRecorded, components.LevelWarning, "Stashed, but the entry is not recorded as DevDesk's", nil, nil},
		{stashCodes.failedUnchanged, components.LevelError, "", []string{"unchanged"}, []string{"recorded"}},
		{stashCodes.failedChanged, components.LevelError, "", []string{"stash"}, []string{"unchanged"}},
	} {
		t.Run(string(tc.code), func(t *testing.T) {
			e, ok := Lookup(tc.code)
			if !ok {
				t.Fatalf("the registry has no entry %q", tc.code)
			}
			if e.Level != tc.level {
				t.Errorf("level %v, want %v", e.Level, tc.level)
			}
			if !e.Fixed() {
				t.Fatalf("the sentence %q has a subject: the four of a stash are fixed", e.Format)
			}
			if tc.text != "" && e.Format != tc.text {
				t.Errorf("sentence %q, want %q", e.Format, tc.text)
			}
			for _, w := range tc.has {
				if !strings.Contains(strings.ToLower(e.Format), w) {
					t.Errorf("sentence %q does not say %q", e.Format, w)
				}
			}
			for _, w := range tc.hasNo {
				if strings.Contains(strings.ToLower(e.Format), w) {
					t.Errorf("sentence %q says %q", e.Format, w)
				}
			}
		})
	}
}

func TestStashDeclaresWhatItCanMeet(t *testing.T) {
	codes, ok := ActionRefusals(keymap.ActStash)
	if !ok {
		t.Fatal("ActStash is not declared")
	}
	for _, want := range []Code{
		CodeWritesNeedLinux, // the platform (D211), already part of every write
		CodeBareRepository,  // no work tree to stash
		CodeNoCommit,        // git has nothing to base an entry on before the first commit
		CodeLFSNotInstalled, // the filters of Git LFS convert the files a stash takes
		stashCodes.nothing, stashCodes.notRecorded, stashCodes.failedUnchanged, stashCodes.failedChanged,
	} {
		if !slices.Contains(codes, want) {
			t.Errorf("ActStash does not declare %q among what it can meet (has %v)", want, codes)
		}
	}
	// a stash is not refused for what it does not mind: a detached HEAD stashes (the message names the commit)
	if slices.Contains(codes, CodeHeadDetached) {
		t.Error("ActStash declares a detached HEAD as a refusal: a stash works there, and the entry is named after the commit")
	}
}

// The commands of the write are the one `stash push` of the WriteLocal profile; the reads that surround it (the head of
// refs/stash before, the reflog after) are the Read profile's and are no write of the table.
func TestStashRunsOneWriteOfTheTable(t *testing.T) {
	runs, ok := ActionRuns(keymap.ActStash)
	if !ok || len(runs) != 1 || runs[0].Sub != "stash push" {
		t.Errorf("ActionRuns(ActStash) = %v (%v), want the one `stash push`", runs, ok)
	}
}
