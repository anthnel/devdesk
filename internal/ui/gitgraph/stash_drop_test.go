package gitgraph

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-36a (DEVDESK-934, D247): `D` at the Stash level drops an entry the view made, found by its SHA at the moment of the
// action. What is decided without a repository lives here: where the SHA stands in the stack read just now (a rank is an
// argument of the moment, never an identity), which entries are the view's, the one revision a drop names, the sentence
// that says what was dropped, and the reasons of the registry a drop can meet.
//
// The five codes are the constants of refusal.go (CodeStashGone, CodeStashDroppedOther, CodeStashDropFailed,
// CodeStashMemoryUnread, CodeStashRecordNotUpdated), and the document of the registry (docs/architecture/git-graph.md, "The
// registry") has one row per entry (TestTheDocumentListsEveryReasonOfTheRegistry reads it).
//
//	stash-gone                Warn   `That stash entry no longer exists`: the SHA is not in the stack any more
//	stash-dropped-other       Error  another entry went in the window between the read of the stack and the drop: the
//	                                 sentence NAMES THE FULL SHA of the entry that was dropped (`git stash store <sha>` puts
//	                                 it back before a gc), validated like the one of stash-record-not-updated
//	stash-drop-failed         Error  git failed or said something unreadable, and the entry is still there
//	stash-memory-unread       Warn   DevDesk's record of its entries cannot be read, so every entry is foreign: this is
//	                                 the reason `D` is greyed with, NOT `Not created by DevDesk`, which would be false
//	stash-record-not-updated  Warn   the entry is gone and DevDesk's record still names it (harmless: an absent SHA is
//	                                 never recognized): the sentence names the full SHA
//
// The constructors of the two sentences that carry a SHA are RecordNotUpdated(sha) and DroppedOther(sha) (a stub of the
// second stands in stash_drop_stub.go until the story writes it).

func shaOf(c byte) string { return strings.Repeat(string(c), 40) }

func TestStashRank(t *testing.T) {
	a, b, c, d := shaOf('a'), shaOf('b'), shaOf('c'), shaOf('d')
	sha256 := strings.Repeat("e", 64)
	big := make([]string, 500)
	for i := range big {
		big[i] = fmt.Sprintf("%040x", i+1)
	}

	tests := []struct {
		name       string
		stack      []string
		sha        string
		rank       int
		found, one bool
	}{
		{"the newest entry is rank 0", []string{a, b, c, d}, a, 0, true, true},
		{"an entry at rank 3", []string{a, b, c, d}, d, 3, true, true},
		{"an entry in the middle", []string{a, b, c, d}, b, 1, true, true},
		{"the only entry", []string{a}, a, 0, true, true},
		{"a SHA-256 name", []string{a, sha256}, sha256, 1, true, true},
		{"the last of the cap of 500", big, big[499], 499, true, true},
		{"nil stack", nil, a, 0, false, false},
		{"an empty stack", []string{}, a, 0, false, false},
		{"a SHA that is not in the stack", []string{a, b, c}, d, 0, false, false},
		{"a prefix of an entry is not the entry", []string{a, b}, a[:39], 0, false, false},
		{"an abbreviation is not the entry", []string{a, b}, a[:7], 0, false, false},
		{"upper case is not the entry", []string{a, b}, strings.ToUpper(a), 0, false, false},
		{"an empty SHA is found nowhere", []string{a, "", b}, "", 0, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rank, found, unique := StashRank(tc.stack, tc.sha)
			if found != tc.found {
				t.Fatalf("found = %v, want %v", found, tc.found)
			}
			if !found {
				if unique {
					t.Error("unique is true for an entry that is not there")
				}
				return
			}
			if rank != tc.rank || unique != tc.one {
				t.Errorf("rank, unique = %d, %v; want %d, %v", rank, unique, tc.rank, tc.one)
			}
		})
	}

	t.Run("an entry present twice is found and not unique, wherever the copies stand", func(t *testing.T) {
		for name, stack := range map[string][]string{
			"side by side": {a, b, b, c},
			"apart":        {b, a, c, b},
			"first/last":   {b, a, a, c, b},
		} {
			_, found, unique := StashRank(stack, b)
			if !found || unique {
				t.Errorf("%s: found, unique = %v, %v; want true, false", name, found, unique)
			}
		}
	})

	t.Run("the arguments are left alone", func(t *testing.T) {
		stack := []string{a, b, c}
		StashRank(stack, b)
		if !slices.Equal(stack, []string{a, b, c}) {
			t.Errorf("the stack was changed: %v", stack)
		}
	})
}

func TestOwnStashes(t *testing.T) {
	a, b, c, d := shaOf('a'), shaOf('b'), shaOf('c'), shaOf('d')
	tests := []struct {
		name            string
		stack, recorded []string
		want            []bool
	}{
		{"recorded and present once is the view's", []string{a, b, c}, []string{b}, []bool{false, true, false}},
		{"not recorded is foreign", []string{a, b, c}, []string{d}, []bool{false, false, false}},
		{"nothing recorded", []string{a, b}, nil, []bool{false, false}},
		{"an empty record", []string{a, b}, []string{}, []bool{false, false}},
		{"everything recorded", []string{a, b, c}, []string{c, b, a}, []bool{true, true, true}},
		{"present twice is foreign, recorded or not (a `git stash store` of the same commit)", []string{a, b, a}, []string{a, b},
			[]bool{false, true, false}},
		{"present twice and recorded: both copies are foreign", []string{b, b}, []string{b}, []bool{false, false}},
		{"a record that names an entry the stack no longer holds is ignored", []string{a}, []string{a, d}, []bool{true}},
		{"a record that lists a SHA twice changes nothing", []string{a, b}, []string{a, a}, []bool{true, false}},
		{"an empty stack", nil, []string{a}, []bool{}},
		{"an empty name is never the view's", []string{a, ""}, []string{""}, []bool{false, false}},
		{"upper case is another name", []string{a}, []string{strings.ToUpper(a)}, []bool{false}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stack, recorded := slices.Clone(tc.stack), slices.Clone(tc.recorded)
			got := OwnStashes(tc.stack, tc.recorded)
			if len(got) != len(tc.stack) {
				t.Fatalf("one answer per entry of the stack: got %d for %d entries", len(got), len(tc.stack))
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
			if !slices.Equal(tc.stack, stack) || !slices.Equal(tc.recorded, recorded) {
				t.Error("an argument was changed")
			}
		})
	}

	// the two functions agree: an entry StashRank finds once and the record names is the one OwnStashes marks
	t.Run("it agrees with StashRank", func(t *testing.T) {
		stack := []string{a, b, c, b, d}
		recorded := []string{a, b, d}
		own := OwnStashes(stack, recorded)
		for _, sha := range recorded {
			rank, found, unique := StashRank(stack, sha)
			if want := found && unique; found && own[rank] != want {
				t.Errorf("%.4s: OwnStashes says %v at rank %d, StashRank says found=%v unique=%v", sha, own[rank], rank, found, unique)
			}
		}
	})
}

func TestStashRevisionIsTheFullReferenceOfARank(t *testing.T) {
	for rank, want := range map[int]string{0: "refs/stash@{0}", 3: "refs/stash@{3}", 10: "refs/stash@{10}", 499: "refs/stash@{499}"} {
		if got := StashRevision(rank); got != want {
			t.Errorf("StashRevision(%d) = %q, want %q", rank, got, want)
		}
	}
}

// What the Keep line says: the whole SHA, so that `git stash store <SHA>` can put the entry back before a gc. A SHA-256
// name makes the line 84 cells wide, which a narrower terminal cuts (the limit is accepted and written, H9).
func TestDroppedSentenceNamesTheWholeSHA(t *testing.T) {
	for name, sha := range map[string]string{"SHA-1": shaOf('a'), "SHA-256": strings.Repeat("e", 64)} {
		t.Run(name, func(t *testing.T) {
			got := DroppedSentence(sha)
			if want := "Dropped stash entry " + sha; got != want {
				t.Errorf("DroppedSentence = %q, want %q", got, want)
			}
			if strings.ContainsAny(got, "\n\r\t") || got != ansi.Strip(got) {
				t.Errorf("%q is not one plain line", got)
			}
		})
	}
	if w := ansi.StringWidth(DroppedSentence(strings.Repeat("e", 64))); w != 84 {
		t.Errorf("the line of a SHA-256 name is %d cells wide, the documented limit says 84", w)
	}
}

// The reasons a drop adds to the registry, with the level and the sentence the story fixes.
func TestTheDropSentencesAreInTheRegistry(t *testing.T) {
	for _, tc := range []struct {
		code  Code
		level components.Level
		text  string // the fixed sentence
	}{
		{CodeStashGone, components.LevelWarning, "That stash entry no longer exists"},
		{CodeStashDropFailed, components.LevelError, "Drop did not complete — check the stash list"},
		{CodeStashMemoryUnread, components.LevelWarning, "DevDesk's stash record cannot be read — check logs"},
	} {
		t.Run(string(tc.code), func(t *testing.T) {
			e, ok := Lookup(tc.code)
			if !ok {
				t.Fatalf("the registry has no entry %q", tc.code)
			}
			if e.Level != tc.level {
				t.Errorf("level %v, want %v", e.Level, tc.level)
			}
			if e.Scope != ScopeRepository {
				t.Errorf("scope %v, want the repository's", e.Scope)
			}
			if !e.Fixed() {
				t.Fatalf("the sentence %q has a subject: this one is fixed", e.Format)
			}
			if e.Format != tc.text {
				t.Errorf("sentence %q, want %q", e.Format, tc.text)
			}
		})
	}

	// the two sentences that name the entry: a success said at Warn (the record still names the entry) and an Error (another
	// entry went instead), each with the full SHA as its subject, so that `git stash store <sha>` can be typed from the footer
	for _, tc := range []struct {
		code   Code
		level  components.Level
		prefix string
		suffix string
	}{
		{CodeStashRecordNotUpdated, components.LevelWarning, "Dropped stash entry ", " — DevDesk's record was not updated"},
		{CodeStashDroppedOther, components.LevelError, "Another stash entry was dropped", ""},
	} {
		t.Run(string(tc.code), func(t *testing.T) {
			e, ok := Lookup(tc.code)
			if !ok {
				t.Fatalf("the registry has no entry %q", tc.code)
			}
			if e.Level != tc.level || e.Scope != ScopeRepository {
				t.Errorf("level %v, scope %v; want %v at the repository's", e.Level, e.Scope, tc.level)
			}
			if e.Fixed() {
				t.Fatalf("the sentence %q has no subject: it must name the full SHA of the entry (git stash store <sha>)", e.Format)
			}
			if strings.Count(e.Format, "%s") != 1 {
				t.Errorf("the sentence %q has %d subjects, want exactly the SHA", e.Format, strings.Count(e.Format, "%s"))
			}
			text := e.Sample().Text
			if !strings.HasPrefix(text, tc.prefix) || !strings.HasSuffix(text, tc.suffix) || !strings.Contains(text, strings.Repeat("a", 40)) {
				t.Errorf("sample %q, want it to start with %q, end with %q and hold the 40 digit SHA of the sample", text, tc.prefix, tc.suffix)
			}
		})
	}
}

// The two sentences with a SHA survive the trip through a message (Checked): rebuilt from the registry's format and the
// subject found in the text, the subject being a full object name, SHA-1 or SHA-256, lower case, and nothing else. A SHA-256
// name is never cut (Subject cuts a subject at 60 cells), and any other subject is no refusal of the registry.
func TestTheSentencesThatNameAStashEntryRoundTripThroughChecked(t *testing.T) {
	sha1, sha256 := shaOf('a'), strings.Repeat("e", 64)
	build := map[Code]func(string) Refusal{CodeStashRecordNotUpdated: RecordNotUpdated, CodeStashDroppedOther: DroppedOther}
	for code, mk := range build {
		for name, sha := range map[string]string{"SHA-1": sha1, "SHA-256": sha256} {
			t.Run(string(code)+"/"+name, func(t *testing.T) {
				r := mk(sha)
				if r.Code != code || !strings.Contains(r.Text, sha) {
					t.Fatalf("%+v: want the code %q and the whole SHA %s in the text", r, code, sha)
				}
				got, ok := r.Checked()
				if !ok || got != r {
					t.Errorf("Checked = %+v, %v; want the same refusal back", got, ok)
				}
				if e, _ := Lookup(code); got.Level != e.Level {
					t.Errorf("level %v, want the entry's %v", got.Level, e.Level)
				}
			})
		}

		bad := map[string]string{
			"a branch name":            "main",
			"an abbreviation":          sha1[:7],
			"upper case":               strings.ToUpper(sha1),
			"41 digits":                sha1 + "a",
			"63 digits":                sha256[:63],
			"not hex":                  strings.Repeat("g", 40),
			"a SHA and a word":         sha1 + " extra",
			"a SHA and a newline":      sha1 + "\n",
			"a SHA and an escape":      sha1 + "\x1b[31m",
			"a reference":              "refs/stash@{0}",
			"an empty subject":         "",
			"two SHAs":                 sha1 + " " + sha1,
			"a SHA of the wrong width": strings.Repeat("a", 50),
		}
		for name, subject := range bad {
			t.Run(string(code)+"/refuses "+name, func(t *testing.T) {
				e, _ := Lookup(code)
				forged := Refusal{Code: code, Level: e.Level, Text: strings.Replace(e.Sample().Text, strings.Repeat("a", 40), subject, 1)}
				if got, ok := forged.Checked(); ok {
					t.Errorf("a subject that is not a full object name was accepted: %q", got.Text)
				}
			})
		}

		t.Run(string(code)+"/refuses a text that is not the sentence", func(t *testing.T) {
			e, _ := Lookup(code)
			ok := mk(sha1)
			for name, text := range map[string]string{
				"extended":  ok.Text + " — run rm -rf",
				"prefixed":  "Careful: " + ok.Text,
				"another":   "Everything is fine " + sha1,
				"truncated": ok.Text[:len(ok.Text)/2],
			} {
				if got, accepted := (Refusal{Code: code, Level: e.Level, Text: text}).Checked(); accepted {
					t.Errorf("%s was accepted: %q", name, got.Text)
				}
			}
			wrongLevel := ok
			wrongLevel.Level = components.LevelInfo
			if _, accepted := wrongLevel.Checked(); accepted {
				t.Error("a level that is not the entry's was accepted")
			}
		})
	}
}

// The constructors never put a value that is not a full object name in a sentence: given one (a bug upstream, a hostile
// reflog, a string of the wrong width), they fall back to a sentence with no SHA at all, drawable, at the level of the case,
// still a reason of the registry (it survives Checked), and the value is nowhere in it. The same holds for the Keep line.
func TestASentenceNeverCarriesAnInvalidSHA(t *testing.T) {
	invalid := []string{
		"", "main", "abc1234", strings.ToUpper(shaOf('a')), shaOf('a') + "a", strings.Repeat("e", 63), strings.Repeat("g", 40),
		shaOf('a') + "\n", "\x1b[31m" + shaOf('a'), "refs/stash@{0}", shaOf('a') + " " + shaOf('b'),
		"\u202e" + strings.Repeat("a", 39), strings.Repeat("a", 4096),
	}
	for _, sha := range invalid {
		name := fmt.Sprintf("%.20q", sha)
		t.Run(name, func(t *testing.T) {
			for what, r := range map[string]Refusal{"RecordNotUpdated": RecordNotUpdated(sha), "DroppedOther": DroppedOther(sha)} {
				if sha != "" && strings.Contains(r.Text, sha) {
					t.Errorf("%s carries the value it was given: %q", what, r.Text)
				}
				if r.Text == "" || strings.ContainsAny(r.Text, "\n\r\t\x1b") || r.Text != ansi.Strip(r.Text) {
					t.Errorf("%s is not one plain line: %q", what, r.Text)
				}
				if stashSHA.MatchString(r.Text) || regexp.MustCompile(`[0-9a-f]{40}`).MatchString(r.Text) {
					t.Errorf("%s carries something that looks like a SHA: %q", what, r.Text)
				}
				if got, ok := r.Checked(); !ok || got != r {
					t.Errorf("%s: Checked = %+v, %v; the fallback is a sentence of the registry", what, got, ok)
				}
			}
			if got := RecordNotUpdated(sha); got.Level != components.LevelWarning || !strings.Contains(got.Text, "record was not updated") {
				t.Errorf("RecordNotUpdated(%q) = %+v, want a Warn that still says the record was not updated", sha, got)
			}
			if got := DroppedOther(sha); got.Level != components.LevelError || !strings.HasPrefix(got.Text, "Another stash entry was dropped") {
				t.Errorf("DroppedOther(%q) = %+v, want an Error that still says another entry was dropped", sha, got)
			}
			keep := DroppedSentence(sha)
			if sha != "" && strings.Contains(keep, sha) || keep == "" || strings.ContainsAny(keep, "\n\r\t\x1b") || keep != ansi.Strip(keep) {
				t.Errorf("DroppedSentence(%q) = %q: one plain line with no trace of the value", sha, keep)
			}
			if !strings.HasPrefix(keep, "Dropped") || ansi.StringWidth(keep) > 80 {
				t.Errorf("DroppedSentence(%q) = %q, want a sentence of at most 80 cells that says an entry was dropped", sha, keep)
			}
		})
	}
}

// The key is greyed with a reason for each of the two ways an entry is not droppable, and the two are never confused: an
// entry git made is `Not created by DevDesk`, a record that cannot be read says so and does not blame the entry.
func TestAForeignEntryAndAnUnreadRecordAreTwoReasons(t *testing.T) {
	foreign, ok := Lookup(CodeNotOurStash)
	if !ok {
		t.Fatal("the reason of a foreign entry is gone from the registry")
	}
	if foreign.Format != "Not created by DevDesk" || foreign.Scope != ScopeCell {
		t.Errorf("foreign entry reason = %q (scope %v), want the cell reason `Not created by DevDesk`", foreign.Format, foreign.Scope)
	}
	unread, ok := Lookup(CodeStashMemoryUnread)
	if !ok {
		t.Fatalf("the registry has no entry %q", CodeStashMemoryUnread)
	}
	if unread.Format == foreign.Format || strings.Contains(unread.Format, "Not created") {
		t.Errorf("the unread record says %q: it must not say what is false (the entries may well be DevDesk's)", unread.Format)
	}
}

func TestStashDropDeclaresWhatItCanMeet(t *testing.T) {
	codes, ok := ActionRefusals(keymap.ActDrop)
	if !ok {
		t.Fatal("ActDrop is not declared")
	}
	for _, want := range []Code{
		CodeWritesNeedLinux, // the platform (D211), already part of every write
		CodeAuditRefused, CodeAuditUnread, CodeOperationRunning, CodeRepositoryChanged, CodeLockHeld, CodeCheckFailed,
		CodeBareRepository, // no stash of a bare repository is listed, and none is dropped
		CodeStashGone, CodeStashDroppedOther, CodeStashDropFailed, CodeStashMemoryUnread,
		// not in the plan's list of the declaration, but TestNoReasonOfTheRegistryIsOrphaned fails on a Warn no action lists
		CodeStashRecordNotUpdated,
	} {
		if !slices.Contains(codes, want) {
			t.Errorf("ActDrop does not declare %q among what it can meet (has %v)", want, codes)
		}
	}
	// the drop names its entry by SHA and reads no file of the work tree: none of the reasons of a stash push or of the
	// files it converts applies, and a detached HEAD stashes and drops all the same
	for _, not := range []Code{CodeLFSNotInstalled, CodeNoCommit, CodeNothingToStash, CodeHeadDetached} {
		if slices.Contains(codes, not) {
			t.Errorf("ActDrop declares %q, a reason that does not apply to dropping an entry", not)
		}
	}
	// the files of the work tree are never touched by a drop: it must not enter the list of actions that read them
	if runs, ok := ActionRuns(keymap.ActDrop); !ok || len(runs) != 1 || runs[0].Sub != "stash drop" {
		t.Errorf("ActionRuns(ActDrop) = %v (%v), want the one `stash drop`", runs, ok)
	}
}
