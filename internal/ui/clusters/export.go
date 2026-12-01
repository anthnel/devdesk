package clusters

import (
	"log"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/clipboard"
	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/components"
)

// OC-66 (DEVDESK-884). `Y` copies `export KUBECONFIG='<dedicated path>'` for the selected cluster, never
// the content of the file: the file is not opened, not even looked at (the Origin the list read is what
// greys the key).

const (
	// msgExportUnsafe is the refusal of a path that cannot be pasted into a terminal as one plain line.
	msgExportUnsafe = "The kubeconfig path cannot be copied safely"
	// msgClipboard is the failure of the write; the cause is in the log, never the line.
	msgClipboard = "Could not reach the clipboard — check logs"
)

// writeClipboard is the clipboard write, a variable so a test can take it: the real one writes to the
// machine's clipboard, which is neither the test's to take nor available on a headless runner.
var writeClipboard = clipboard.WriteAll

// KubeconfigExportCopiedMsg reports the clipboard write of `Y`. It carries the name of the cluster for
// the footer, never the line that was copied.
type KubeconfigExportCopiedMsg struct {
	Cluster string
	Err     error
}

// exportLine is the line `Y` copies for a dedicated kubeconfig path, quoted for a POSIX shell; false when
// the path cannot be pasted into a terminal as one plain line:
//   - a control character (a new line would run the next command on paste), a format or line-separator
//     character (a bidirectional mark reorders what the user reads), or bytes that are not UTF-8;
//   - os.PathListSeparator: KUBECONFIG is a list, kubectl splits it on that separator, so the path would
//     become two entries and the second one would be read relative to the working directory;
//   - a backslash: fish reads \' and \\ between apostrophes, so the POSIX quoting no longer protects the
//     path there (an apostrophe closed with a backslash would end the string early).
func exportLine(path string) (string, bool) {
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
	return "export KUBECONFIG='" + strings.ReplaceAll(path, "'", `'\''`) + "'", true
}

// copyExport is `Y`. It computes the dedicated path again from the home of this machine and the validated
// name of the selected cluster (never the row's own path), and hands the line to a Cmd: the clipboard is
// written there, never in Update (Rule 110). It reads the same availability the header does (Rule 130).
func (m Model) copyExport() (tea.Model, tea.Cmd) {
	if a := m.availability().Copy; !a.Enabled() {
		return m.refuse(a)
	}
	row, _ := m.table.Selected()
	home, err := userHomeDir()
	if err != nil {
		return m, m.footer.Warn(msgExportUnsafe)
	}
	path, err := cluster.KubeconfigPath(home, row.Cluster.Ref)
	if err != nil {
		return m, m.footer.Warn(msgExportUnsafe)
	}
	line, ok := exportLine(path)
	if !ok {
		return m, m.footer.Warn(msgExportUnsafe)
	}
	return m, copyExportCmd(row.Cluster.Name, line)
}

// copyExportCmd writes the line to the clipboard and reports who and whether, never what.
func copyExportCmd(name, line string) tea.Cmd {
	return func() tea.Msg {
		return KubeconfigExportCopiedMsg{Cluster: name, Err: writeClipboard(line)}
	}
}

// handleExportCopied is the answer of the write: an Info naming the cluster, or an Error with the cause in
// the log only (the cause of a clipboard tool can hold its own text, never the line).
func (m Model) handleExportCopied(msg KubeconfigExportCopiedMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		log.Printf("ERROR [ui/clusters] copy kubeconfig export: %v", msg.Err)
		return m, m.footer.Error(msgClipboard)
	}
	return m, m.footer.Info("Copied the KUBECONFIG export of '" + components.Printable(msg.Cluster) + "'")
}
