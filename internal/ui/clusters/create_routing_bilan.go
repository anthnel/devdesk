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

// msgTimeoutNoRouting is the detail of a creation whose wait expired before the routing was installed.
const msgTimeoutNoRouting = cluster.MsgTimeoutLeft + suffixNoRouting

// suffixNoRouting ends the detail of a creation that failed before the routing could be installed.
const suffixNoRouting = "; Gateway API was not installed"

// minFooterCells is the narrowest footer the sentences are cut for.
const minFooterCells = 80

// routingShortReasons replace the reasons of a failure that are too long for the footer.
var routingShortReasons = map[cluster.RoutingFailure]string{
	cluster.RoutingFailureEngine: "the engine is unreachable",
}

// routingFooter is the footer sentence of detail, the detail of a failed creation; ok is false for a
// detail that says nothing of a routing. The name is cut so that what follows it is kept.
func (m Model) routingFooter(name, detail string) (string, bool) {
	var tail string
	switch {
	case detail == msgTimeoutNoRouting:
		tail = " left in place, not ready in time: Gateway API not installed"
	case strings.HasSuffix(detail, suffixNoRouting):
		tail = ": kubeconfig not secured, Gateway API not installed"
	case detail == cluster.RoutingFailedMessage(cluster.RoutingFailureNoAnswer):
		tail = " is ready, Gateway API installed, but the HTTP port did not answer"
	case cluster.IsRoutingFailedMessage(detail):
		_, why, _ := strings.Cut(detail, ": ")
		for failure, short := range routingShortReasons {
			if detail == cluster.RoutingFailedMessage(failure) {
				why = short
			}
		}
		tail = " is ready, Gateway API not installed: " + why
	default:
		return "", false
	}
	room := max(m.width, minFooterCells) - ansi.StringWidth("''"+tail)
	return "'" + theme.TruncateWidth(components.Printable(name), max(room, 2)) + "'" + tail, true
}

// failureDetail is the fixed sentence of a creation that failed: the one of the error's class, completed when
// a routing was to be installed and was not, the wait having expired or the kubeconfig not being secured.
func (m ClusterCreatedMsg) failureDetail() string {
	var classified *cluster.Error
	if errors.As(m.Err, &classified) && m.Routed && classified.Class == cluster.ClassTimeout && classified.ClusterLeft {
		return msgTimeoutNoRouting
	}
	if classified != nil && classified.RoutingSkipped {
		return classified.UserMessage() + suffixNoRouting
	}
	return cluster.UserMessage(m.Err)
}
