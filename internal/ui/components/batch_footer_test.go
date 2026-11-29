package components

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
)

// OC-52 (DEVDESK-867), criteria 2 and 3: the footer sentences of an action on several
// containers. One progress line while it runs (`Stopping 2 of 4`, derived by the view on every
// frame, never a three-second message, Rule 128) and one bilan when it ends or is cut.
//
// What the code is expected to offer (batch_footer.go is a RED STUB today, every function
// returns nothing):
//
//	func BatchProgressLine(verb docker.BatchVerb, n, total int) string
//	func BatchSummary(verb docker.BatchVerb, report docker.RemovalReport, names map[string]string) string
//	func (f *FooterMessage) Batch(verb docker.BatchVerb, report docker.RemovalReport, names map[string]string) tea.Cmd
//
// names maps the target (the container ID of RemovalResult.Target) to the name to show; the
// engine's text never reaches a sentence (the reasons are DevDesk's words); names go through
// Printable and are cut at 40 cells like InUseRefusal's.
//
// The grammar (PROPOSED where the story is silent, see the report's questions):
//
//	all done                      `Stopped 4 of 4`                                        Info
//	gone, for stop and delete     counted as done, `Stopped 4 of 4 — 1 already gone`      Info
//	gone, for the other verbs     not counted:  `Started 3 of 4 — 1 already gone`         Info
//	some refused                  `Stopped 3 of 4 — 'api' could not be stopped`           Warning (the story's example)
//	more than three names         `... — 'a', 'b', 'c' and 2 more could not be stopped`
//	nothing done, some refused    same sentence, `Stopped 0 of 2 — ...`                   Error
//	cut by the user               `Stopped 2 of 4 — cancelled, 2 not processed`           Warning
//	engine unavailable            the fixed sentence of docker.UnavailableMessage, `2 not processed`   Warning if one was done, else Error
//	one container, done           `Stopped 'web'` (the OC-34 line)                        Info
//	delete refused because it runs again   `... could not be deleted (running)`
//
// Reasons: `(running)` is said only for the one reason that is the user's to fix and that the
// engine said in its own words for an `rm`; an unclassified failure says nothing more (the log
// has it): this follows the example of the story, which has no `(see logs)` suffix.

var batchNames = map[string]string{
	"1111aaaaaaaa": "web",
	"2222bbbbbbbb": "api",
	"3333cccccccc": "db",
	"4444dddddddd": "cache",
	"5555eeeeeeee": "queue",
	"6666ffffffff": "mail",
}

var batchOrder = []string{"1111aaaaaaaa", "2222bbbbbbbb", "3333cccccccc", "4444dddddddd", "5555eeeeeeee", "6666ffffffff"}

func done(i int) docker.RemovalResult {
	return docker.RemovalResult{Target: batchOrder[i], Status: docker.RemovalRemoved}
}

func goneAt(i int) docker.RemovalResult {
	return docker.RemovalResult{Target: batchOrder[i], Status: docker.RemovalGone}
}

func refusedAt(i int, reason docker.RefusalReason) docker.RemovalResult {
	return docker.RemovalResult{
		Target: batchOrder[i], Status: docker.RemovalRefused, Reason: reason,
		Err: errors.New("docker stop failed: ENGINE WORDS THAT MUST NOT SHOW"),
	}
}

func notProcessedAt(i int, err error) docker.RemovalResult {
	return docker.RemovalResult{Target: batchOrder[i], Status: docker.RemovalNotProcessed, Err: err}
}

func TestBatchBilanGrammar(t *testing.T) {
	cancelled := context.Canceled
	tests := []struct {
		name   string
		verb   docker.BatchVerb
		report docker.RemovalReport
		level  Level
		text   string
	}{
		{"all done", docker.BatchStop, docker.RemovalReport{done(0), done(1), done(2), done(3)},
			LevelInfo, "Stopped 4 of 4"},
		{"a container gone counts as stopped", docker.BatchStop, docker.RemovalReport{done(0), done(1), done(2), goneAt(3)},
			LevelInfo, "Stopped 4 of 4 — 1 already gone"},
		{"a container gone counts as deleted", docker.BatchDelete, docker.RemovalReport{done(0), goneAt(1)},
			LevelInfo, "Deleted 2 of 2 — 1 already gone"},
		{"a container gone is not started", docker.BatchStart, docker.RemovalReport{done(0), done(1), done(2), goneAt(3)},
			LevelInfo, "Started 3 of 4 — 1 already gone"},
		{"a container gone is not paused", docker.BatchPause, docker.RemovalReport{done(0), goneAt(1)},
			LevelInfo, "Paused 1 of 2 — 1 already gone"},
		{"the story's example", docker.BatchStop, docker.RemovalReport{done(0), refusedAt(1, docker.ReasonOther), done(2), done(3)},
			LevelWarning, "Stopped 3 of 4 — 'api' could not be stopped"},
		{"two failures", docker.BatchRestart, docker.RemovalReport{done(0), refusedAt(1, docker.ReasonOther), refusedAt(2, docker.ReasonOther), done(3)},
			LevelWarning, "Restarted 2 of 4 — 'api', 'db' could not be restarted"},
		{"three failures are all named", docker.BatchStop, docker.RemovalReport{done(0), refusedAt(1, docker.ReasonOther), refusedAt(2, docker.ReasonOther), refusedAt(3, docker.ReasonOther)},
			LevelWarning, "Stopped 1 of 4 — 'api', 'db', 'cache' could not be stopped"},
		{"beyond three names, and N more", docker.BatchStop,
			docker.RemovalReport{done(0), refusedAt(1, docker.ReasonOther), refusedAt(2, docker.ReasonOther), refusedAt(3, docker.ReasonOther), refusedAt(4, docker.ReasonOther), refusedAt(5, docker.ReasonOther)},
			LevelWarning, "Stopped 1 of 6 — 'api', 'db', 'cache' and 2 more could not be stopped"},
		{"nothing done is an Error", docker.BatchStop, docker.RemovalReport{refusedAt(1, docker.ReasonOther), refusedAt(2, docker.ReasonOther)},
			LevelError, "Stopped 0 of 2 — 'api', 'db' could not be stopped"},
		{"a delete refused because it runs again", docker.BatchDelete, docker.RemovalReport{done(0), refusedAt(1, docker.ReasonRunning), done(2), done(3)},
			LevelWarning, "Deleted 3 of 4 — 'api' could not be deleted (running)"},
		{"cut by the user", docker.BatchStop, docker.RemovalReport{done(0), done(1), notProcessedAt(2, cancelled), notProcessedAt(3, cancelled)},
			LevelWarning, "Stopped 2 of 4 — cancelled, 2 not processed"},
		{"cut by the user, with a failure before", docker.BatchPause,
			docker.RemovalReport{done(0), refusedAt(1, docker.ReasonOther), notProcessedAt(2, cancelled), notProcessedAt(3, cancelled)},
			LevelWarning, "Paused 1 of 4 — 'api' could not be paused, cancelled, 2 not processed"},
		{"a single container", docker.BatchStop, docker.RemovalReport{done(0)}, LevelInfo, "Stopped 'web'"},
		{"a single container, resumed", docker.BatchUnpause, docker.RemovalReport{done(1)}, LevelInfo, "Resumed 'api'"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var f FooterMessage

			if cmd := f.Batch(tt.verb, tt.report, batchNames); cmd == nil {
				t.Error("the bilan has no expiry timer (Rule 128)")
			}

			if f.Text() != tt.text || f.Level() != tt.level {
				t.Errorf("footer = %q at %v, want %q at %v", f.Text(), f.Level(), tt.text, tt.level)
			}
			if got := BatchSummary(tt.verb, tt.report, batchNames); got != tt.text {
				t.Errorf("BatchSummary = %q, want %q", got, tt.text)
			}
			if strings.Contains(f.Text(), "ENGINE WORDS") {
				t.Errorf("footer = %q carries the engine's text", f.Text())
			}
		})
	}
}

// Criterion 2, second half: the engine cannot be asked. The line is the fixed sentence of
// docker.UnavailableMessage (never a fragment of the engine's text), says how many targets were
// not processed, and is an Error. Both engines have their own sentence.
func TestBatchBilanOfAnEngineThatWentAway(t *testing.T) {
	for _, name := range []string{"docker", "podman"} {
		t.Run(name, func(t *testing.T) {
			away := &docker.UnavailableError{Reason: docker.EngineUnreachable, Engine: name}
			sentence := away.UserMessage()
			report := docker.RemovalReport{
				done(0),
				{Target: batchOrder[1], Status: docker.RemovalRefused, Reason: docker.ReasonOther, Err: away},
				notProcessedAt(2, nil),
				notProcessedAt(3, nil),
			}
			var f FooterMessage

			f.Batch(docker.BatchStop, report, batchNames)

			// Changed by the review of OC-52: one target was done, so Warning (Error only when
			// nothing was done, see TestBatchBilanLevelFollowsWhatWasDone).
			if f.Level() != LevelWarning {
				t.Errorf("level = %v, want Warning", f.Level())
			}
			for _, want := range []string{sentence, "2 not processed"} {
				if !strings.Contains(f.Text(), want) {
					t.Errorf("footer = %q, want it to say %q", f.Text(), want)
				}
			}
			if strings.Contains(f.Text(), "cancelled") {
				t.Errorf("footer = %q says cancelled: nobody cancelled it", f.Text())
			}
		})
	}
}

// Each action has its past tense (the bilan) and its present participle (the progress), the
// words of K (lifecycleWords) and of D. Resume is `unpause`.
func TestBatchWordsPerAction(t *testing.T) {
	tests := []struct {
		verb          docker.BatchVerb
		past, present string
	}{
		{docker.BatchStop, "Stopped", "Stopping"},
		{docker.BatchStart, "Started", "Starting"},
		{docker.BatchRestart, "Restarted", "Restarting"},
		{docker.BatchPause, "Paused", "Pausing"},
		{docker.BatchUnpause, "Resumed", "Resuming"},
		{docker.BatchDelete, "Deleted", "Deleting"},
	}
	for _, tt := range tests {
		t.Run(string(tt.verb), func(t *testing.T) {
			report := docker.RemovalReport{done(0), done(1)}

			if got, want := BatchSummary(tt.verb, report, batchNames), tt.past+" 2 of 2"; got != want {
				t.Errorf("BatchSummary = %q, want %q", got, want)
			}
			if got, want := BatchProgressLine(tt.verb, 2, 4), tt.present+" 2 of 4"; got != want {
				t.Errorf("BatchProgressLine = %q, want %q", got, want)
			}
		})
	}
}

// The progress is a count and a total, nothing else: no name, no engine word.
func TestBatchProgressLine(t *testing.T) {
	tests := []struct {
		n, total int
		want     string
	}{
		{1, 4, "Stopping 1 of 4"},
		{2, 4, "Stopping 2 of 4"},
		{4, 4, "Stopping 4 of 4"},
		{1, 120, "Stopping 1 of 120"},
	}
	for _, tt := range tests {
		if got := BatchProgressLine(docker.BatchStop, tt.n, tt.total); got != tt.want {
			t.Errorf("BatchProgressLine(%d, %d) = %q, want %q", tt.n, tt.total, got, tt.want)
		}
	}
}

// A name is drawn through Printable and cut at 40 cells, like InUseRefusal's: a container named
// with a terminal sequence or a 64-character name cannot break the footer.
func TestBatchBilanDrawsNamesSafely(t *testing.T) {
	long := strings.Repeat("x", 60)
	names := map[string]string{
		batchOrder[0]: "web",
		batchOrder[1]: "we\x1b[31mird\x07",
		batchOrder[2]: long,
	}
	report := docker.RemovalReport{done(0), refusedAt(1, docker.ReasonOther), refusedAt(2, docker.ReasonOther)}

	got := BatchSummary(docker.BatchStop, report, names)

	want := "Stopped 1 of 3 — 'weird?', '" + strings.Repeat("x", 39) + "…' could not be stopped"
	if got != want {
		t.Errorf("BatchSummary = %q, want %q", got, want)
	}
	if strings.ContainsAny(got, "\x1b\x07") {
		t.Errorf("BatchSummary = %q holds a control character", got)
	}
}

// The bilan is protected from the list refresh the view asks for right after (like a removal
// bilan, ClearUnlessRemoval): it must not vanish with the first reload.
func TestBatchBilanSurvivesTheListRefresh(t *testing.T) {
	var f FooterMessage
	f.Batch(docker.BatchStop, docker.RemovalReport{done(0), refusedAt(1, docker.ReasonOther)}, batchNames)

	f.ClearUnlessRemoval()

	if f.Text() != "Stopped 1 of 2 — 'api' could not be stopped" {
		t.Errorf("footer = %q after the refresh, want the bilan kept", f.Text())
	}
}

// Review of OC-52: the level follows what was done. An engine that went away after some targets
// were done is a Warning, as a cut is; with nothing done it is an Error. A batch that did nothing
// and failed nothing (every container already gone, for a verb that does not count that as done)
// is not an Info: nothing happened.
func TestBatchBilanLevelFollowsWhatWasDone(t *testing.T) {
	away := &docker.UnavailableError{Reason: docker.EngineUnreachable, Engine: "docker"}
	refusedAway := func(i int) docker.RemovalResult {
		return docker.RemovalResult{Target: batchOrder[i], Status: docker.RemovalRefused, Reason: docker.ReasonOther, Err: away}
	}
	tests := []struct {
		name   string
		verb   docker.BatchVerb
		report docker.RemovalReport
		level  Level
	}{
		{"engine away after one done", docker.BatchStop, docker.RemovalReport{done(0), refusedAway(1), notProcessedAt(2, nil)}, LevelWarning},
		{"engine away at the first", docker.BatchStop, docker.RemovalReport{refusedAway(0), notProcessedAt(1, nil)}, LevelError},
		{"nothing done, all gone, start", docker.BatchStart, docker.RemovalReport{goneAt(0)}, LevelWarning},
		{"nothing done, all gone, pause", docker.BatchPause, docker.RemovalReport{goneAt(0), goneAt(1)}, LevelWarning},
		{"all gone for a stop is done", docker.BatchStop, docker.RemovalReport{goneAt(0), goneAt(1)}, LevelInfo},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var f FooterMessage

			f.Batch(tt.verb, tt.report, batchNames)

			if f.Level() != tt.level {
				t.Errorf("footer = %q at %v, want level %v", f.Text(), f.Level(), tt.level)
			}
		})
	}
}
