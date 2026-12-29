package clusters

import (
	"errors"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// What the view says when a creation with a routing ends without it (DEVDESK-1081). The footer has its own
// short sentences, so that the reason stays on screen at 80 columns: `:jobs` keeps the full ones.

// suffixNoRouting ends the detail of a creation that failed before the routing of mode could be installed.
func suffixNoRouting(mode cluster.RoutingMode) string {
	return "; " + mode.Label() + " was not installed"
}

// msgTimeoutNoRouting is the detail of a creation whose wait expired before the routing of mode was installed.
func msgTimeoutNoRouting(mode cluster.RoutingMode) string {
	return cluster.MsgTimeoutLeft + suffixNoRouting(mode)
}

// minFooterCells is the narrowest footer the sentences are cut for.
const minFooterCells = 80

// routingShortReasons replace the reasons of a failure that are too long for the footer.
var routingShortReasons = map[cluster.RoutingFailure]string{
	cluster.RoutingFailureEngine: "the engine is unreachable",
}

// routingFooter is the footer sentence of detail, the detail of a failed creation; ok is false for a
// detail that says nothing of a routing. The name is cut so that what follows it is kept.
func (m Model) routingFooter(name, detail string) (string, bool) {
	tail, ok := routingTail(detail)
	if !ok {
		return "", false
	}
	room := max(m.width, minFooterCells) - ansi.StringWidth("''"+tail)
	return "'" + theme.TruncateWidth(components.Printable(name), max(room, 2)) + "'" + tail, true
}

// routingTail is what follows the name in routingFooter. The mode is read from detail, which is all that
// is left of a remembered failure.
func routingTail(detail string) (string, bool) {
	if mode, why, ok := cluster.ParseRoutingFailedMessage(detail); ok {
		if why == cluster.RoutingFailureNoAnswer {
			return " is ready, " + mode.Label() + " installed, but the HTTP port did not answer", true
		}
		reason, short := routingShortReasons[why]
		if !short {
			_, reason, _ = strings.Cut(detail, ": ")
		}
		return " is ready, " + mode.Label() + " not installed: " + reason, true
	}
	for _, mode := range cluster.RoutingModes() {
		switch {
		case detail == msgTimeoutNoRouting(mode):
			return " left in place, not ready in time: " + mode.Label() + " not installed", true
		case strings.HasSuffix(detail, suffixNoRouting(mode)):
			return ": kubeconfig not secured, " + mode.Label() + " not installed", true
		}
	}
	return "", false
}

// failureDetail is the fixed sentence of a creation that failed: the one of the error's class, completed when
// a routing was to be installed and was not, the wait having expired or the kubeconfig not being secured.
func (m ClusterCreatedMsg) failureDetail() string {
	var classified *cluster.Error
	routed := m.Routing != cluster.RoutingNone
	if errors.As(m.Err, &classified) && routed && classified.Class == cluster.ClassTimeout && classified.ClusterLeft {
		return msgTimeoutNoRouting(m.Routing)
	}
	if classified != nil && classified.RoutingSkipped {
		return classified.UserMessage() + suffixNoRouting(m.Routing)
	}
	return cluster.UserMessage(m.Err)
}
