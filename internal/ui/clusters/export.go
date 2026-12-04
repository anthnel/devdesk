package clusters

import (
	"log"
	"os"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/clipboard"
	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// `Y` copies a line that points the user's KUBECONFIG at the dedicated kubeconfig of the selected cluster,
// never the content of the file: neither the file nor ~/.kube/config is opened, written or even looked at
// (the Origin the list read is what greys the key). The user picks the line (see copy_choice.go) and pastes it
// in a terminal; kubectl does the merging.

const (
	// msgExportUnsafe is the refusal of a path that cannot be pasted into a terminal as one plain line.
	msgExportUnsafe = "The kubeconfig path cannot be copied safely"
	// msgClipboard is the failure of the write; the cause is in the log, never the line.
	msgClipboard = "Could not reach the clipboard — check logs"

	// copiedNameCells is the width a cluster name keeps in the footer after a copy and in the title of the choice.
	copiedNameCells = 20
)

// writeClipboard is the clipboard write, a variable so a test can take it: the real one writes to the
// machine's clipboard, which is neither the test's to take nor available on a headless runner.
var writeClipboard = clipboard.WriteAll

// SwapClipboardForTest replaces the clipboard write and returns the previous one. It panics outside a test
// binary, like SwapSettleWaitForTest; internal/app's tests call it, they cannot reach the unexported seam.
func SwapClipboardForTest(f func(string) error) func(string) error {
	if !testing.Testing() {
		panic("clusters: SwapClipboardForTest is reserved for tests")
	}
	previous := writeClipboard
	writeClipboard = f
	return previous
}

// KubeconfigExportCopiedMsg reports the clipboard write of `Y`. It carries the name of the cluster and the
// kind of line for the footer, never the line that was copied.
type KubeconfigExportCopiedMsg struct {
	Cluster string
	Variant exportVariant
	Shell   shellKind // the zero value is a POSIX shell, the footer's "your terminal"
	Err     error
}

// quotedPath is the dedicated path between apostrophes, for a POSIX shell; false when the path cannot be
// pasted into a terminal as one plain line:
//   - a control character (a new line would run the next command on paste), a format or line-separator
//     character (a bidirectional mark reorders what the user reads), or bytes that are not UTF-8;
//   - os.PathListSeparator: KUBECONFIG is a list, kubectl splits it on that separator, so the path would
//     become two entries and the second one would be read relative to the working directory;
//   - a backslash: fish reads \' and \\ between apostrophes, so the POSIX quoting no longer protects the
//     path there (an apostrophe closed with a backslash would end the string early).
func quotedPath(path string) (string, bool) {
	if path == "" || !utf8.ValidString(path) {
		return "", false
	}
	if strings.ContainsRune(path, os.PathListSeparator) || strings.ContainsRune(path, '\\') {
		return "", false
	}
	for _, r := range path {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return "", false
		}
	}
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'", true
}

// exportLine is the line "Use this cluster only" copies: the KUBECONFIG list becomes the dedicated file.
func exportLine(path string) (string, bool) {
	q, ok := quotedPath(path)
	if !ok {
		return "", false
	}
	return "export KUBECONFIG=" + q, true
}

// addLine is the line "Add to KUBECONFIG" copies: the dedicated file goes after the list the user's shell
// holds, or after the default kubectl reads (~/.kube/config) when the variable is empty or unset. The
// double-quoted half is expanded by that shell on purpose, as kubectl would read it; the path is the
// single-quoted half and is never expanded. The cluster goes last so that the current-context and, as long
// as another file of the list exists before it, what kubectl and other tools write stay in the user's files:
// they write new entries into the first file of the list that exists, which is the cluster's, removed with it
// by a deletion, when no earlier file exists; if no file of the list exists, kubectl creates the first one.
func addLine(path string) (string, bool) {
	q, ok := quotedPath(path)
	if !ok {
		return "", false
	}
	return `export KUBECONFIG="${KUBECONFIG:-$HOME/.kube/config}:"` + q, true
}

// kubeconfigPathOf is cluster.KubeconfigPath, a variable so a test that stands on Windows can give the path
// a Windows machine would (the real one refuses a home that is not absolute for the platform running it).
var kubeconfigPathOf = cluster.KubeconfigPath

// copyExport copies the line of the variant the user picked, for the cluster the choice was opened on and the
// shell it was opened for. It computes the dedicated path again from the home of this machine and the
// validated name of that cluster (never the row's own path), and hands the line to a Cmd: the clipboard is
// written there, never in Update (Rule 110). The cluster may have left the list since the choice opened; the
// line only names a path.
func (m Model) copyExport(t copyTarget, v exportVariant) (tea.Model, tea.Cmd) {
	home, err := userHomeDir()
	if err != nil {
		return m, m.footer.Warn(refusalMessage(t.shell, pathGeneric))
	}
	path, err := kubeconfigPathOf(home, t.ref)
	if err != nil {
		return m, m.footer.Warn(refusalMessage(t.shell, pathGeneric))
	}
	line, verdict := shellLine(t.shell, v, path)
	if verdict != pathOK {
		return m, m.footer.Warn(refusalMessage(t.shell, verdict))
	}
	return m, copyExportCmd(t.name, v, t.shell, line)
}

// copyExportCmd writes the line to the clipboard and reports who and whether, never what.
func copyExportCmd(name string, v exportVariant, shell shellKind, line string) tea.Cmd {
	return func() tea.Msg {
		return KubeconfigExportCopiedMsg{Cluster: name, Variant: v, Shell: shell, Err: writeClipboard(line)}
	}
}

// handleExportCopied is the answer of the write: an Info naming the cluster, the kind of line and where to
// paste it, or an Error with the cause in the log only (the cause of a clipboard tool can hold its own text,
// never the line). The name is cut so that the advice to paste, at the end, survives an 80-column footer.
func (m Model) handleExportCopied(msg KubeconfigExportCopiedMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		log.Printf("ERROR [ui/clusters] copy kubeconfig export: %v", msg.Err)
		return m, m.footer.Error(msgClipboard)
	}
	name := theme.TruncateWidth(components.Printable(msg.Cluster), copiedNameCells)
	where := " — paste it in " + msg.Shell.where()
	if msg.Variant == exportOnly {
		return m, m.footer.Info("Copied: only '" + name + "' in KUBECONFIG" + where)
	}
	return m, m.footer.Info("Copied: adds '" + name + "' to KUBECONFIG" + where)
}
