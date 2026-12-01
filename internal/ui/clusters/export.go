package clusters

import "github.com/anthnel/devdesk/internal/clipboard"

// OC-66 (DEVDESK-884). What follows is only what the tests need to compile: the clipboard seam, the
// message that reports the write and the quoting function. The behavior of `Y` is not written yet.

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
// the path holds a character that must never be pasted into a terminal.
func exportLine(string) (string, bool) { return "", false }
