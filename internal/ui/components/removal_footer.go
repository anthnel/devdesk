package components

import (
	"fmt"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/docker"
)

// ItemKind is what a removal removed, so its bilan can name the type ("3 containers").
type ItemKind int

const (
	ItemContainer ItemKind = iota
	ItemImage
	ItemVolume
	ItemNetwork
	// ItemCluster is a local Kubernetes cluster (OC-65a): "Deleted cluster 'dev'".
	ItemCluster
)

// NothingToPrune is the Info of a P that found nothing to remove (OC-27 c2, OC-28 c3).
const NothingToPrune = "Nothing to prune"

// noun is the plural name of what a removal removed, "container" for one.
func (k ItemKind) noun(n int) string {
	name := "container"
	switch k {
	case ItemImage:
		name = "image"
	case ItemVolume:
		name = "volume"
	case ItemNetwork:
		name = "network"
	case ItemCluster:
		name = "cluster"
	}
	if n != 1 {
		name += "s"
	}
	return name
}

// RemovalSummary is the one-line bilan of a removal, P or D (OC-27). With r removed,
// k refused, g already gone and n = r + k + g it reads `Removed n <type>` when
// everything went, `Removed r of n <type> — <tail>` when part did, and the tail alone
// (`k <type> could not be removed (running), g already gone`) when nothing did. The tail
// is `k could not be removed (<reasons>)` then `g already gone`, the reasons being
// running, in use and see logs, in that order. upTo is a formatted size, shown as
// "(up to ...)" after the head when something was removed; "" omits it. No word of the
// engine's text, no target, reaches the sentence.
func RemovalSummary(kind ItemKind, report docker.RemovalReport, upTo string) string {
	size := ""
	if upTo != "" {
		size = " (up to " + upTo + ")"
	}
	return removalSummary(kind, report, size)
}

// RemovalSummaryAbout is RemovalSummary with ` (about <size>)` instead of the upper bound:
// the sizes of volumes are read before the confirmation opens, so they can be out of date
// and the sum is an estimate, not a bound (OC-45). "" omits it.
func RemovalSummaryAbout(kind ItemKind, report docker.RemovalReport, about string) string {
	size := ""
	if about != "" {
		size = " (about " + about + ")"
	}
	return removalSummary(kind, report, size)
}

// removalSummary is the bilan with its already-formatted size mark ("" for none).
func removalSummary(kind ItemKind, report docker.RemovalReport, size string) string {
	removed := report.Count(docker.RemovalRemoved)
	refused := report.Count(docker.RemovalRefused)
	gone := report.Count(docker.RemovalGone)
	total := removed + refused + gone
	if total == 0 {
		return "Nothing removed"
	}
	if removed == total {
		return fmt.Sprintf("Removed %d %s%s", removed, kind.noun(removed), size)
	}

	// Each part of the tail is a count and what it says, so that with nothing removed
	// the noun can follow the first number.
	type part struct {
		n    int
		text string
	}
	var tail []part
	if refused > 0 {
		var why []string
		if report.CountRefused(docker.ReasonRunning) > 0 {
			why = append(why, string(docker.ReasonRunning))
		}
		if report.CountRefused(docker.ReasonInUse) > 0 {
			why = append(why, string(docker.ReasonInUse))
		}
		if report.CountRefused(docker.ReasonOther) > 0 {
			why = append(why, "see logs")
		}
		tail = append(tail, part{refused, fmt.Sprintf("could not be removed (%s)", strings.Join(why, ", "))})
	}
	if gone > 0 {
		tail = append(tail, part{gone, "already gone"})
	}
	words := make([]string, len(tail))
	for i, p := range tail {
		words[i] = fmt.Sprintf("%d %s", p.n, p.text)
	}
	if removed > 0 {
		return fmt.Sprintf("Removed %d of %d %s%s — %s", removed, total, kind.noun(total), size, strings.Join(words, ", "))
	}
	words[0] = fmt.Sprintf("%d %s %s", tail[0].n, kind.noun(tail[0].n), tail[0].text)
	return strings.Join(words, ", ")
}

// Removal sets the footer to the outcome of a batch removal (OC-22) and returns its
// expiry timer. Everything removed or already gone is Info; a refusal the engine
// explained (running, in use) is a Warning, nothing failed; a refusal DevDesk could
// not explain is an Error (Rule 128).
func (f *FooterMessage) Removal(kind ItemKind, report docker.RemovalReport) tea.Cmd {
	return f.RemovalUpTo(kind, report, "")
}

// RemovalUpTo is Removal with the upper bound of the space the removed images held.
func (f *FooterMessage) RemovalUpTo(kind ItemKind, report docker.RemovalReport, upTo string) tea.Cmd {
	return f.removalLine(report, RemovalSummary(kind, report, upTo))
}

// RemovalAbout is Removal with the estimate of the space the removed volumes held (OC-45).
func (f *FooterMessage) RemovalAbout(kind ItemKind, report docker.RemovalReport, about string) tea.Cmd {
	return f.removalLine(report, RemovalSummaryAbout(kind, report, about))
}

// removalLine sets the bilan text at the level its report calls for.
func (f *FooterMessage) removalLine(report docker.RemovalReport, text string) tea.Cmd {
	var cmd tea.Cmd
	switch {
	case report.CountRefused(docker.ReasonOther) > 0:
		cmd = f.Error(text)
	case report.Count(docker.RemovalRefused) > 0:
		cmd = f.Warn(text)
	default:
		cmd = f.Info(text)
	}
	f.removal = true
	return cmd
}

// SuccessLine is the line an action that worked ends with (OC-34): `<Past> '<name>'`,
// the name drawn through Printable, or `<Past> the <type>` when nothing printable is
// left of it, never an empty pair of quotes.
func SuccessLine(past string, kind ItemKind, name string) string {
	if name = Printable(name); name == "" {
		return past + " the " + kind.noun(1)
	}
	return past + " '" + name + "'"
}

// Succeeded sets the Info line of an action that worked (`Stopped 'web'`, `Deleted 'api'`)
// and returns its expiry timer. It is set when the engine answers, never when the action
// starts, and it is protected from the list refresh that follows (ClearUnlessRemoval).
// It replaces an Info (the bilan of a P included) but never a Warning or an Error still
// on screen (Rule 128): then it sets nothing and returns nil, so no second timer is armed.
func (f *FooterMessage) Succeeded(past string, kind ItemKind, name string) tea.Cmd {
	if f.text != "" && f.level != LevelInfo {
		return nil
	}
	cmd := f.Info(SuccessLine(past, kind, name))
	f.success = true
	return cmd
}

// removalPreviewItems is how many items a removal confirmation lists before "and N more".
const removalPreviewItems = 8

// Printable makes text that came from the engine safe to draw: escape sequences are
// stripped, and the control, format and line-separator characters that remain become
// '?', so a container named with a terminal sequence or a bidirectional mark shows
// what it is and draws nothing else.
func Printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return '?'
		}
		return r
	}, ansi.Strip(s))
}

// RemovalPreview is the text of a confirmation that removes a frozen list (OC-22):
// it says what will go, `what` being a plural noun ("stopped containers"), and that
// the list is the whole of it, the items it does not show included. It never says
// "all". Names go through Printable.
func RemovalPreview(what string, items []string) string {
	return RemovalPreviewWarning(what, items, "")
}

// RemovalPreviewWarning is RemovalPreview with one more sentence for what the removal
// costs (OC-28: `Their data cannot be recovered.`), on a line of its own after the
// items and before the closing statement, whether or not some items are hidden. An
// empty warning gives exactly RemovalPreview. The warning is written by the caller, not
// by the engine, so it is not passed through Printable.
func RemovalPreviewWarning(what string, items []string, warning string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Remove these %d %s?\n\n", len(items), what)
	shown := min(len(items), removalPreviewItems)
	for _, item := range items[:shown] {
		fmt.Fprintf(&b, "%s\n", Printable(item))
	}
	hidden := len(items) - shown
	if hidden > 0 {
		fmt.Fprintf(&b, "and %d more (not shown)\n", hidden)
	}
	b.WriteString("\n")
	if warning != "" {
		b.WriteString(warning + "\n\n")
	}
	if hidden > 0 {
		fmt.Fprintf(&b, "These %d will be removed, including the %d not shown.", len(items), hidden)
	} else {
		b.WriteString("Exactly the items listed above will be removed.")
	}
	return b.String()
}

// RefusalKind is what `D` was asked to delete when it refuses because containers use it.
type RefusalKind int

const (
	RefusalImage RefusalKind = iota
	RefusalVolume
	RefusalNetwork
)

const (
	// inUseNames is how many container names the refusal lists before "and N more".
	inUseNames = 3
	// inUseNameWidth is the most cells one name, or the item itself, takes, so a single
	// long name (an anonymous volume is 64 characters) cannot push the other names and
	// what to do off the footer.
	inUseNameWidth = 40
)

// InUseRefusal is the footer line of `D` on an item containers use (OC-25), for the
// caller to show at level Warning. Names keep the order given (the caller sorted
// them), go through Printable, are cut to 40 cells with an ellipsis, and beyond three
// become "and N more". An image adds what to do, the other kinds do not.
//
// With no user there is nothing to refuse, and a sentence that says "used by" nobody
// would be false: it returns "" and the caller shows nothing (and so does not start the
// deletion's refusal). Showing it is the caller's mistake, not a message.
func InUseRefusal(kind RefusalKind, item string, users []string) string {
	if len(users) == 0 {
		return ""
	}
	shown := users[:min(len(users), inUseNames)]
	names := make([]string, 0, len(shown))
	for _, u := range shown {
		names = append(names, ansi.Truncate(Printable(u), inUseNameWidth, "…"))
	}
	list := strings.Join(names, ", ")
	if more := len(users) - len(shown); more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	item = ansi.Truncate(Printable(item), inUseNameWidth, "…")
	switch kind {
	case RefusalVolume:
		return fmt.Sprintf("Cannot delete volume %s: used by %s", item, list)
	case RefusalNetwork:
		return fmt.Sprintf("Cannot delete network %s: used by %s", item, list)
	default:
		first := "them"
		if len(users) == 1 {
			first = "it"
		}
		return fmt.Sprintf("Cannot delete %s: used by %s — delete %s first", item, list, first)
	}
}
