package clusters

import (
	"maps"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/jobs"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// What `:clusters` says about a creation the user asked to stop (OC-64a2). The facts come from the outcome of
// the creation (ClusterCreatedMsg), from the registry copy and from the list in memory; every sentence about
// what may be left is derived at each render from them and from the one availability of `D` (Rule 130), so it
// is true of the state on screen and has no timer.

// shownName is a cluster name as a sentence shows it: printable and cut, so a long one leaves the rest of the
// sentence on a narrow footer.
func shownName(name string) string {
	return theme.TruncateWidth(components.Printable(name), maxNameCells)
}

// cancelledBilan is the Info that closes a stop which left nothing behind.
func cancelledBilan(name cluster.Name) string {
	return "Cancelled the creation of cluster '" + shownName(name.String()) + "'"
}

// handleCompensated is the bilan of a stop whose compensating delete ran. The list is read now, and again
// later, since the engine may still be bringing up or removing nodes the tool had begun. A clean-up that
// worked says one Info and waits for that delayed read, which says so if the cluster came back; one that
// failed says nothing timed: the cursor goes to what is left once the list comes back, and failureLine says
// the rest (leftoverSentence) until the user has read it.
func (m Model) handleCompensated(msg ClusterCreatedMsg) (tea.Model, tea.Cmd) {
	name := msg.Name.String()
	var notice tea.Cmd
	if msg.UndoErr != nil {
		m.leftoverClass = withValue(m.leftoverClass, name, cluster.ClassOf(msg.UndoErr))
	} else {
		m.leftoverClass = withoutValue(m.leftoverClass, name)
		m.awaitingReturn = withValue(m.awaitingReturn, name, 0)
		notice = m.footer.Info(cancelledBilan(msg.Name))
	}
	read := m.startList()
	if read != nil && msg.UndoErr != nil {
		m.selectAfterList = name
	}
	return m, tea.Batch(notice, read, relistLaterCmd(relistAfter, msg.Name))
}

// leftoverSentence says what to do about a cluster whose clean-up after a stop failed, and whether the name is
// one it can speak of. In this order: a kubeconfig that is not safe (nothing `D` can do, the cause is said);
// `D` lit for that cluster and a row to act on; no row yet, and nothing greying `D` globally; else `D` is
// greyed and the user waits. `D` is read through deleteAvailabilityFor, the computation the header, the key and
// the confirmation read, so the sentence never promises a key that is greyed.
func (m Model) leftoverSentence(name string) (string, bool) {
	ref, err := cluster.ParseName(name)
	if err != nil {
		return "", false
	}
	if m.unsafeKubeconfig(name) {
		return cluster.KubeconfigUnsafeMessage(ref), true
	}
	lead := "Cluster '" + shownName(name) + "' may be partially deleted — "
	switch {
	case !m.deleteAvailabilityFor(ref).Enabled():
		return lead + "delete it once " + keymap.Delete + " is available", true
	case m.isListed(name):
		return lead + "press " + keymap.Delete + " to finish", true
	}
	return lead + "press " + keymap.Refresh + ", then " + keymap.Delete + " on it", true
}

// unsafeKubeconfig reports a dedicated kubeconfig that DevDesk refused to touch: the clean-up said so, or the
// list found the file in a state it does not delete.
func (m Model) unsafeKubeconfig(name string) bool {
	return m.leftoverClass[name] == cluster.ClassKubeconfigUnsafe || m.dedicated[name] == cluster.DedicatedOther
}

// isListed reports whether the list in memory holds a cluster of that name, whatever the filter shows.
func (m Model) isListed(name string) bool {
	return slices.ContainsFunc(m.table.Items(), func(r ClusterRow) bool { return r.Cluster.Name == name })
}

// latestRunCancelled reports whether the latest creation run of that name in that context was asked to stop:
// an older run of the same name that ended does not count.
func (m Model) latestRunCancelled(name, contextName string) bool {
	var latest jobs.Run
	found := false
	for _, run := range m.runs {
		if run.Kind != jobs.KindProvision || run.Context != contextName || (found && run.ID < latest.ID) {
			continue
		}
		if slices.ContainsFunc(run.Items, func(it jobs.Item) bool { return it.Target == clusterPrefix+name }) {
			latest, found = run, true
		}
	}
	return found && latest.Cancelled()
}

// noteReturns settles the memory of a compensation that worked, at the first read that WORKED from the delayed
// one on (its number is the entry's, and a later read has a higher one: the delayed read itself may have been
// replaced before it answered, and one that failed says nothing about the clusters): a name the answer lists
// came back, the cursor goes onto it, and one it does not list is forgotten either way. A name whose row is
// gone leaves the state of having come back. Update only; it runs before the rows are replaced, so
// selectAfterList is still pending.
func (m *Model) noteReturns(msg ClustersListedMsg) {
	listed := func(name string) bool {
		return slices.ContainsFunc(msg.Rows, func(r ClusterRow) bool { return r.Cluster.Name == name })
	}
	for name, seq := range m.awaitingReturn {
		if seq == 0 || msg.Seq < seq { // the delayed read has not started, or this read is older than it
			continue
		}
		m.awaitingReturn = withoutValue(m.awaitingReturn, name)
		if listed(name) {
			m.cameBack = withValue(m.cameBack, name, true)
			m.selectAfterList = name
		}
	}
	for name := range m.cameBack {
		if !listed(name) {
			m.cameBack = withoutValue(m.cameBack, name)
		}
	}
}

// forgetGoneLeftovers drops the class kept of a clean-up that failed for a cluster that the previous list held
// and this one, which worked, does not: the cluster is gone, so what was said about its kubeconfig goes with it.
// A name that was never listed keeps it (the clean-up may have failed with nothing to list), and a read that
// failed never reaches here. Update only; it runs before the rows are replaced.
func (m *Model) forgetGoneLeftovers(msg ClustersListedMsg) {
	for name := range m.leftoverClass {
		if m.isListed(name) && !slices.ContainsFunc(msg.Rows, func(r ClusterRow) bool { return r.Cluster.Name == name }) {
			m.leftoverClass = withoutValue(m.leftoverClass, name)
		}
	}
}

// cameBackName is the first cluster, in name order, that came back after a clean-up that said it removed
// everything and that is listed now.
func (m Model) cameBackName() (string, bool) {
	for _, name := range slices.Sorted(maps.Keys(m.cameBack)) {
		if m.isListed(name) {
			return name, true
		}
	}
	return "", false
}

// cameBackLine says that a cluster whose clean-up worked is listed again at the delayed read. It is a Warn
// (nothing failed, the user must act), derived with no timer, and read once: a key takes it away
// (acknowledgeShownReturn). Like leftoverSentence it speaks of `D` only when `D` is lit for that cluster.
func (m Model) cameBackLine() (components.Status, bool) {
	name, ok := m.cameBackName()
	if !ok {
		return components.Status{}, false
	}
	ref, err := cluster.ParseName(name)
	if err != nil {
		return components.Status{}, false
	}
	text := cluster.KubeconfigUnsafeMessage(ref)
	if !m.unsafeKubeconfig(name) {
		text = "Cluster '" + shownName(name) + "' came back after the cancellation — "
		if m.deleteAvailabilityFor(ref).Enabled() {
			text += "press " + keymap.Delete + " to delete it"
		} else {
			text += "delete it once " + keymap.Delete + " is available"
		}
	}
	return components.Status{Text: text, Level: components.LevelWarning}, true
}

// acknowledgeShownReturn marks the cluster that came back as read, but only when the line the screen showed
// (shown, the text of status() taken before the key changed anything) is that one: a failure or the state of
// the engine in front of it was not read, so a key must not take it away. Update only.
func (m *Model) acknowledgeShownReturn(shown string) {
	name, ok := m.cameBackName()
	if !ok {
		return
	}
	if line, _ := m.cameBackLine(); shown == line.Text {
		m.cameBack = withoutValue(m.cameBack, name)
	}
}

// withValue returns a copy of the map with key set. The maps of the model are copied on write, as a Model is
// copied by value.
func withValue[K comparable, V any](set map[K]V, key K, value V) map[K]V {
	out := maps.Clone(set)
	if out == nil {
		out = map[K]V{}
	}
	out[key] = value
	return out
}

// withoutValue returns a copy of the map without key.
func withoutValue[K comparable, V any](set map[K]V, key K) map[K]V {
	out := maps.Clone(set)
	delete(out, key)
	return out
}
