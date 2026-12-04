package clusters

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-87e, Rule 114: the help says what `Y` does on native Windows and the limits of the lines, and what it says
// is true: the lines are the ones copied, the shell is read from the program that started DevDesk, and the keys
// it names act in the states the help check tries (help_keys_test.go, windowsChoiceHelpStates).

func TestTheHelpHasASectionOnPastingTheLine(t *testing.T) {
	const title = "Pasting the line"
	body := sectionBody(t, title)

	// The four lines, as they are copied with the path left as a placeholder.
	for _, line := range []string{
		`$env:KUBECONFIG = '<path>'`,
		`$env:KUBECONFIG = $(if ($env:KUBECONFIG) { $env:KUBECONFIG } else { "$env:USERPROFILE\.kube\config" }) + ';' + '<path>'`,
		`set "KUBECONFIG=<path>"`,
		`if defined KUBECONFIG (set "KUBECONFIG=%KUBECONFIG%;<path>") else (set "KUBECONFIG=%USERPROFILE%\.kube\config;<path>")`,
	} {
		if !strings.Contains(body, line) {
			t.Errorf("the section %q does not show the line %q:\n%s", title, line, body)
		}
	}
	// The sentences of the limits, word for word.
	for _, sentence := range []string{
		"The shell is read from the program that started DevDesk. A line for another shell does nothing or fails.",
		"cmd: if KUBECONFIG already holds a double quote, paste nothing; set it yourself. Delayed expansion (cmd /v:on) is not handled.",
		"The line applies to that terminal window only; DevDesk reads and writes no file, and never reads your KUBECONFIG.",
	} {
		if !strings.Contains(body, sentence) {
			t.Errorf("the section %q does not say %q:\n%s", title, sentence, body)
		}
	}
	// What is refused, per shell, and what is not, and the choice of a shell.
	lower := strings.ToLower(body)
	for _, want := range []string{"percent sign", "double quote", "caret", "exclamation mark", "semicolon", "ampersand", "pipe", "dollar sign", "backtick", "typographic quote", "control character", "invisible character", "network path", "which shell", "powershell", "cmd", "nothing is copied", "one list of characters serves both shells", "a straight apostrophe, parentheses, an accent"} {
		if !strings.Contains(lower, want) {
			t.Errorf("the section %q does not say %q:\n%s", title, want, body)
		}
	}
	if toolWord.MatchString(body) {
		t.Errorf("the section names the cluster tool (guard G10):\n%s", body)
	}
	if strings.Contains(body, "tab") && strings.Contains(strings.ToLower(body), " tab ") {
		t.Errorf("the section cites tab, which is not how a choice is walked (Rule 135):\n%s", body)
	}
}

func TestTheBindingOfYSaysItAsksForTheShellOnWindows(t *testing.T) {
	var binding string
	for _, b := range loaded(t, threeClusters()...).GetHelpContent().KeyBindings {
		if b.Key == "Y" {
			binding = b.Description
		}
	}
	for _, want := range []string{"PowerShell or cmd", "asks first", "bash, zsh, dash, ksh"} {
		if !strings.Contains(binding, want) {
			t.Errorf("the binding of Y does not say %q: %q", want, binding)
		}
	}
	if toolWord.MatchString(binding) {
		t.Errorf("the binding of Y names the cluster tool: %q", binding)
	}
}

// The keys the help names for the choice of a shell are the keys that choice answers.
func TestTheKeysOfTheChoiceOfAShellAreBound(t *testing.T) {
	check := clustersHelpCheck(t)
	var state *testutil.HelpState
	for i := range check.States {
		if check.States[i].Name == shellChoiceHelpStateName {
			state = &check.States[i]
		}
	}
	if state == nil {
		t.Fatalf("the help check has no state %q", shellChoiceHelpStateName)
	}
	if m := state.Fresh(t).(Model); !shellChoiceIsOpen(m) {
		t.Fatal("the state of the help check does not open the choice of a shell")
	}
	for _, key := range []string{"enter", "left", "right", "esc"} {
		if !check.Acts(t, *state, key) {
			t.Errorf("%q does nothing in the choice of a shell", key)
		}
	}
	// No letter answers it (Rule 135), and tab does not move between its buttons.
	for _, key := range []string{"p", "c", "y", "tab"} {
		m := state.Fresh(t).(Model)
		before := m.Render()
		next, cmd := m.Update(testutil.Key(key))
		if cmd != nil || next.(Model).Render() != before {
			t.Errorf("%q does something in the choice of a shell", key)
		}
	}
}

// ── The canary ───────────────────────────────────────────────────────────────

// OC-23 for the four lines and the choice of a shell: the content of a kubeconfig, which holds the canary, is
// on no surface, and what the clipboard received are lines that point at the file, never its content.
func TestTheContentOfAKubeconfigIsOnNoSurfaceOfTheWindowsLines(t *testing.T) {
	home, _ := canary.Home(t)
	logs := canary.CaptureLog(t, "DevDesk log")
	rec := useWindows(t, shellUnknown)
	writeKubeconfigs(t, home, "dev")
	userConfig := home + "/.kube/config"
	if err := writeFile(userConfig, kubeconfigText); err != nil {
		t.Fatal(err)
	}
	canary.AssertPresent(t, canary.Static("the kubeconfig the test wrote", kubeconfigText))

	var cur Model
	var seen []string
	var surfaces canary.Surfaces
	surfaces.Add(
		logs, canary.Environ("DevDesk process environment"), rec.Surface("the clipboard"),
		canary.Text("body", func() string { return stripped(cur.Render()) }),
		canary.Text("raw body", func() string { return cur.Render() }),
		canary.Text("footer", func() string { return stripped(cur.RenderFooter(160)) }),
		canary.Lines("shortcuts", func() []string {
			var out []string
			for _, s := range cur.GetShortcuts() {
				out = append(out, s.Key, s.Description)
			}
			return out
		}),
		canary.Lines("help", func() []string { return helpText(cur.GetHelpContent()) }),
		canary.Lines("the messages the Cmds produced", func() []string { return seen }),
	)

	m := listedBy(t, modelAtHome(t), fakeBackend(clusterOf("dev", 1, 0)), prereqOK())
	cur = m
	surfaces.AssertAbsent(t)
	for _, walk := range []struct {
		name string
		keys []string
	}{
		{"PowerShell, add", append(append([]string{}, keysPowerShell...), keysAdd...)},
		{"PowerShell, only", append(append([]string{}, keysPowerShell...), keysOnly...)},
		{"cmd, add", append(append([]string{}, keysCmd...), keysAdd...)},
		{"cmd, only", append(append([]string{}, keysCmd...), keysOnly...)},
	} {
		m = yOpensShellChoice(t, m)
		cur = m
		surfaces.AssertAbsent(t) // the choice of a shell is on screen
		var msgs []tea.Msg
		m, msgs = answerChoice(t, m, walk.keys...)
		for _, msg := range msgs {
			seen = append(seen, sprintMsg(msg))
		}
		cur = m
		t.Logf("canary check after: %s", walk.name)
		surfaces.AssertAbsent(t)
	}

	want := []string{powerShellAddOf("dev"), powerShellOnlyOf("dev"), cmdAddOf("dev"), cmdOnlyOf("dev")}
	got := rec.Items()
	if len(got) != len(want) {
		t.Fatalf("the clipboard received %q, want exactly %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d = %q, want %q", i, got[i], want[i])
		}
		if strings.Contains(got[i], canary.Value) {
			t.Errorf("the line %q holds the canary", got[i])
		}
	}
	if content, err := readFile(userConfig); err != nil || content != kubeconfigText {
		t.Errorf("the user's kubeconfig changed: %q, %v", content, err)
	}
}
