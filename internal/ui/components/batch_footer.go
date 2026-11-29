package components

import (
	"context"
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
)

// OC-52 (DEVDESK-867): the footer sentences of an action applied to several containers. One
// progress line while it runs (derived by the view on every frame, never a timed message,
// Rule 128) and one bilan when it ends or is cut. Grammar proposed where the story is silent:
// see docs/architecture/network.md, "Actions on several containers".

// batchWords are the past tense (bilan), the present participle (progress) and the
// infinitive (what could not be done) of each verb. Resume is `unpause`.
var batchWords = map[docker.BatchVerb]struct{ past, present, bare string }{
	docker.BatchStop:    {"Stopped", "Stopping", "stopped"},
	docker.BatchStart:   {"Started", "Starting", "started"},
	docker.BatchRestart: {"Restarted", "Restarting", "restarted"},
	docker.BatchPause:   {"Paused", "Pausing", "paused"},
	docker.BatchUnpause: {"Resumed", "Resuming", "resumed"},
	docker.BatchDelete:  {"Deleted", "Deleting", "deleted"},
}

// batchNamesShown is how many names a bilan lists before "and N more".
const batchNamesShown = 3

// BatchProgressLine is the footer line while a batch runs: `Stopping 2 of 4`. It is a
// count and a total, never a name.
func BatchProgressLine(verb docker.BatchVerb, n, total int) string {
	return fmt.Sprintf("%s %d of %d", batchWords[verb].present, n, total)
}

// BatchRunLabel names a batch in `:jobs`: `Stopping 4 containers`.
func BatchRunLabel(verb docker.BatchVerb, total int) string {
	return fmt.Sprintf("%s %d %s", batchWords[verb].present, total, ItemContainer.noun(total))
}

// BatchSummary is the bilan of a finished (or cut) batch. names maps a container ID (the
// Target of a result) to the name to show; the engine's text never reaches the sentence.
func BatchSummary(verb docker.BatchVerb, report docker.RemovalReport, names map[string]string) string {
	text, _ := batchBilan(verb, report, names)
	return text
}

// Batch sets the footer to the bilan of a batch and returns its expiry timer. The bilan
// survives the list refresh the view asks for right after (ClearUnlessRemoval), like the
// one of a removal. Everything done is Info; a failure, a cut or an engine that went away with
// something done is a Warning; with nothing done, a failure or an engine that went away is an
// Error; nothing done and nothing failed (all already gone, for a verb that does not count it)
// is a Warning.
func (f *FooterMessage) Batch(verb docker.BatchVerb, report docker.RemovalReport, names map[string]string) tea.Cmd {
	text, level := batchBilan(verb, report, names)
	var cmd tea.Cmd
	switch level {
	case LevelError:
		cmd = f.Error(text)
	case LevelWarning:
		cmd = f.Warn(text)
	default:
		cmd = f.Info(text)
	}
	f.removal = true
	return cmd
}

// batchBilan is the sentence of a report and the level it calls for.
func batchBilan(verb docker.BatchVerb, report docker.RemovalReport, names map[string]string) (string, Level) {
	words := batchWords[verb]
	if len(report) == 1 && report[0].Status == docker.RemovalRemoved {
		return SuccessLine(words.past, ItemContainer, batchName(report[0].Target, names)), LevelInfo
	}

	// "Already gone" is done for a verb whose goal is the container being absent or
	// stopped, and only information for the others.
	goneIsDone := verb == docker.BatchStop || verb == docker.BatchDelete
	done := report.Count(docker.RemovalRemoved)
	if goneIsDone {
		done += report.Count(docker.RemovalGone)
	}

	away, unavailable := batchUnavailable(report)
	var failed []string
	running, cancelled, notProcessed := 0, false, 0
	for _, r := range report {
		switch r.Status {
		case docker.RemovalRefused:
			if docker.Unavailable(r.Err) {
				continue
			}
			failed = append(failed, "'"+batchName(r.Target, names)+"'")
			if r.Reason == docker.ReasonRunning {
				running++
			}
		case docker.RemovalNotProcessed:
			notProcessed++
			cancelled = cancelled || errors.Is(r.Err, context.Canceled)
		}
	}

	parts := batchFailureParts(words.bare, failed, running)
	if gone := report.Count(docker.RemovalGone); gone > 0 {
		parts = append(parts, fmt.Sprintf("%d already gone", gone))
	}
	switch {
	case unavailable:
		parts = append(parts, away)
		if notProcessed > 0 {
			parts = append(parts, fmt.Sprintf("%d not processed", notProcessed))
		}
	case cancelled:
		parts = append(parts, fmt.Sprintf("cancelled, %d not processed", notProcessed))
	case notProcessed > 0:
		parts = append(parts, fmt.Sprintf("%d not processed", notProcessed))
	}

	text := fmt.Sprintf("%s %d of %d", words.past, done, len(report))
	if len(parts) > 0 {
		text += " — " + strings.Join(parts, ", ")
	}
	switch {
	case unavailable && done == 0, len(failed) > 0 && done == 0 && !cancelled:
		return text, LevelError
	case unavailable, len(failed) > 0, notProcessed > 0:
		return text, LevelWarning
	case done == 0:
		// Nothing was done and nothing failed (every container was already gone, for a verb
		// that does not count that as done): Info would say a thing happened.
		return text, LevelWarning
	}
	return text, LevelInfo
}

// batchUnavailable returns the fixed sentence of the engine that went away, when one result
// says so.
func batchUnavailable(report docker.RemovalReport) (string, bool) {
	for _, r := range report {
		if message, ok := docker.UnavailableMessage(r.Err); ok {
			return message, true
		}
	}
	return "", false
}

// batchFailureParts is `'a', 'b', 'c' and 2 more could not be stopped`, with ` (running)`
// when every refusal is the container running again (the one reason that is the user's to
// fix and that the engine said in its own words). An unclassified failure says nothing
// more: the log has it.
func batchFailureParts(bare string, failed []string, running int) []string {
	if len(failed) == 0 {
		return nil
	}
	list := strings.Join(failed[:min(len(failed), batchNamesShown)], ", ")
	if more := len(failed) - batchNamesShown; more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	text := fmt.Sprintf("%s could not be %s", list, bare)
	if running == len(failed) {
		text += " (running)"
	}
	return []string{text}
}

// batchName is a container's name, drawn through Printable and cut like the
// names of InUseRefusal; the ID stands in for a name nobody gave.
func batchName(id string, names map[string]string) string {
	name := names[id]
	if name == "" {
		name = id
	}
	return ansi.Truncate(Printable(name), inUseNameWidth, "…")
}
