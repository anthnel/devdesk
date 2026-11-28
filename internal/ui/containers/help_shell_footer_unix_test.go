//go:build unix

package containers

import (
	"errors"
	"strings"
	"testing"
	"time"

	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-32 (DEVDESK-830), criterion 2: the footer after T in a new window cites T and the setting
// that decides it, app.terminal_new_window, and never the retired `[s]`.
//
// With app.terminal_new_window on and no terminal emulator to open, the one message the view
// can show is the Warn below. A window that opens says nothing
// (TestShellWindowSuccessSaysNothing), and one that fails to start is the generic Error.

// wantTerminalNotDetected is the exact line. It names the key that was pressed and the setting
// that turns the window off; the old line named neither the key nor, in earlier builds, the
// setting (it said `[s]`).
const wantTerminalNotDetected = "Terminal not detected for T — turn off app.terminal_new_window for an in-place shell"

// noTerminalEnvironment clears every variable terminal.ForCmd reads, so no emulator is detected.
func noTerminalEnvironment(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"WT_SESSION", "KITTY_WINDOW_ID", "WEZTERM_PANE", "WEZTERM_UNIX_SOCKET",
		"ALACRITTY_SOCKET", "XDG_CURRENT_DESKTOP", "VTE_VERSION",
	} {
		t.Setenv(name, "")
	}
}

func TestShellWindowNotDetectedNamesTheKeyAndTheSetting(t *testing.T) {
	fake := shellTools(t, webID, true) // a fake docker that has bash; the fake kitty is never reached
	noTerminalEnvironment(t)
	m := runningWeb(t, true)

	m, cmd := updateWithin(t, m, testutil.Key(keymap.Terminal), 5*time.Second)
	if cmd == nil {
		t.Fatal("T returned no command: the shell detection has nowhere to run")
	}
	m, _ = step(t, m, cmd()) // the ShellDetectedMsg; the returned Cmd is only the footer timer

	footerIsExactly(t, m, sharedcomponents.LevelWarning, wantTerminalNotDetected)
	if got := journalOf(fake, "kitty"); len(got) != 0 {
		t.Errorf("no terminal was detected, yet %d window(s) were started", len(got))
	}
}

// The constant the view is meant to read says the same thing as the footer.
func TestReasonTerminalNotDetectedIsTheExactLine(t *testing.T) {
	if reasonTerminalNotDetected != wantTerminalNotDetected {
		t.Errorf("reasonTerminalNotDetected = %q, want exactly %q", reasonTerminalNotDetected, wantTerminalNotDetected)
	}
}

// The other footer a new window can leave behind never speaks of the retired key either.
func TestNoFooterAfterTNamesTheRetiredKey(t *testing.T) {
	m := feed(t, loadedModel(t), ShellWindowOpenedMsg{Err: errors.New("no terminal emulator")})
	if strings.Contains(m.footer.Text(), "[s]") {
		t.Errorf("footer = %q names the retired [s]", m.footer.Text())
	}
	for _, text := range []string{reasonTerminalNotDetected, wantTerminalNotDetected} {
		if strings.Contains(text, "[s]") {
			t.Errorf("%q names the retired [s]", text)
		}
	}
}
