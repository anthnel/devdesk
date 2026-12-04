package clusters

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-87e: the half of `Y` that the view does on native Windows, run on every platform by standing the seams
// on Windows (useWindows). The shell is deduced from the parent of DevDesk; a parent that is neither
// PowerShell nor cmd gets a choice of a shell first, with no default line and no refusal.

// The sentences of the choice of a shell and of the usual choice for a Windows shell.
var (
	shellChoiceLines = []string{
		"DevDesk cannot tell which shell you use.",
		"Which one will you paste the line in?",
	}
	powerShellLongForm = []string{
		"Copies a PowerShell line; paste it in your terminal. No file changes.",
		"Add to KUBECONFIG: adds this cluster to your current list.",
		"Use this cluster only: replaces your list with this cluster.",
	}
	cmdLongForm = []string{
		"Copies a cmd line; paste it in your terminal. No file changes.",
		"Add to KUBECONFIG: adds this cluster to your current list.",
		"Use this cluster only: replaces your list with this cluster.",
	}
	powerShellShortForm = []string{
		"PowerShell line; paste it in your terminal. No file changes.",
		"Add to KUBECONFIG keeps your list; Use this cluster only replaces it.",
	}
	cmdShortForm = []string{
		"cmd line; paste it in your terminal. No file changes.",
		"Add to KUBECONFIG keeps your list; Use this cluster only replaces it.",
	}
)

// shellChoiceIsOpen reports whether the choice of a shell is on screen and holds the keyboard.
func shellChoiceIsOpen(m Model) bool {
	return m.InEditMode() && strings.Contains(joined(m.Render()), "DevDesk cannot tell which shell you use.")
}

// yOpensShellChoice presses Y and requires the choice of a shell to be open.
func yOpensShellChoice(t testing.TB, m Model) Model {
	t.Helper()
	next, cmd := press(t, m, "Y")
	if !shellChoiceIsOpen(next) {
		t.Fatalf("Y opened no choice of a shell (footer %q at %v)", next.footer.Text(), next.footer.Level())
	}
	if cmd != nil {
		t.Errorf("Y returned a Cmd: the shell was read in Update, or something else was started (Rule 110)")
	}
	return next
}

func listedDev(t *testing.T, names ...string) Model {
	t.Helper()
	m, _ := listedWithKubeconfigs(t, append([]string{"dev"}, names...)...)
	return m
}

// ── A parent that is a shell ─────────────────────────────────────────────────

var knownShellCases = []struct {
	name   string
	shell  shellKind
	long   []string
	where  string
	only   func(string) string
	add    func(string) string
	footer func(variant, name string) string
}{
	{"PowerShell", shellPowerShell, powerShellLongForm, "PowerShell", powerShellOnlyOf, powerShellAddOf, nil},
	{"cmd", shellCmd, cmdLongForm, "cmd", cmdOnlyOf, cmdAddOf, nil},
}

func TestAParentThatIsAShellGivesTheUsualChoiceForIt(t *testing.T) {
	for _, tc := range knownShellCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := useWindows(t, tc.shell)
			m := yOpensChoice(t, listedDev(t))

			if shellChoiceIsOpen(m) {
				t.Fatal("the choice of a shell opened although the parent is a shell DevDesk knows")
			}
			lines := choiceLines(m.Render())
			if !holdsWhole(lines, tc.long) {
				t.Errorf("the choice does not say %q:\n%s", tc.long, stripped(m.Render()))
			}
			// The buttons are the same everywhere (Rule 101): the shell is named in the message, not in them.
			text := joined(m.Render())
			for _, want := range []string{"Use cluster 'dev' with kubectl", choiceAdd, choiceOnly, "Cancel"} {
				if !strings.Contains(text, want) {
					t.Errorf("the choice does not say %q", want)
				}
			}
			if enter, _ := shortcutByKey(m, "enter"); enter.Description != "Copy" {
				t.Errorf("enter says %q in the header, want Copy", enter.Description)
			}
			if got := rec.Items(); len(got) != 0 {
				t.Errorf("the clipboard was written before a pick: %q", got)
			}
		})
	}
}

func TestEachButtonCopiesTheLineOfItsShell(t *testing.T) {
	for _, tc := range knownShellCases {
		for _, variant := range []struct {
			name string
			keys []string
			line func(string) string
			tail string
		}{
			{"add", keysAdd, tc.add, "Copied: adds 'dev' to KUBECONFIG — paste it in " + tc.where},
			{"only", keysOnly, tc.only, "Copied: only 'dev' in KUBECONFIG — paste it in " + tc.where},
		} {
			t.Run(tc.name+" "+variant.name, func(t *testing.T) {
				rec := useWindows(t, tc.shell)
				m := yOpensChoice(t, listedDev(t))

				m, cmd := pickedCmd(t, m, variant.keys...)
				if got := rec.Items(); len(got) != 0 {
					t.Fatalf("the clipboard was written in Update: %q (Rule 110)", got)
				}
				m, seen := deliverAll(t, m, cmd, nil)

				if got, want := rec.Items(), []string{variant.line("dev")}; !reflect.DeepEqual(got, want) {
					t.Errorf("the clipboard received %q, want exactly %q", got, want)
				}
				if got := m.footer.Text(); got != variant.tail {
					t.Errorf("footer = %q, want %q", got, variant.tail)
				}
				if m.footer.Level() != components.LevelInfo {
					t.Errorf("footer level = %v, want Info", m.footer.Level())
				}
				for _, secret := range []string{`C:\`, ".kube", "KUBECONFIG=", "$env", "set "} {
					if strings.Contains(m.footer.Text(), secret) && secret != "KUBECONFIG=" {
						t.Errorf("the footer %q holds %q: it says which line, never the line or the path", m.footer.Text(), secret)
					}
				}
				if toolWord.MatchString(m.footer.Text()) {
					t.Errorf("the footer %q names the cluster tool (guard G10)", m.footer.Text())
				}
				copied, ok := firstOf[KubeconfigExportCopiedMsg](seen)
				if !ok || copied.Shell != tc.shell || copied.Cluster != "dev" || copied.Err != nil {
					t.Errorf("the report of the write is %+v (found %v)", copied, ok)
				}
				if choiceIsOpen(m) {
					t.Error("the choice is still open after a pick")
				}
			})
		}
	}
}

// ── A parent that is not a shell ─────────────────────────────────────────────

func TestAnUnknownParentAsksWhichShellBeforeAnything(t *testing.T) {
	rec := useWindows(t, shellUnknown)
	m := yOpensShellChoice(t, listedDev(t))

	if !holdsWhole(choiceLines(m.Render()), shellChoiceLines) {
		t.Errorf("the choice does not say %q:\n%s", shellChoiceLines, stripped(m.Render()))
	}
	text := joined(m.Render())
	for _, want := range []string{"Use cluster 'dev' with kubectl", labelPowerShell, labelCmd, "Cancel"} {
		if !strings.Contains(text, want) {
			t.Errorf("the choice of a shell does not say %q:\n%s", want, stripped(m.Render()))
		}
	}
	if strings.Contains(text, choiceAdd) || strings.Contains(text, choiceOnly) {
		t.Errorf("the choice of a shell already offers a line:\n%s", stripped(m.Render()))
	}
	// PowerShell has the focus, cmd is one step to the right, Cancel is the last; the buttons come in this order.
	powerShell, cmd, cancel := strings.LastIndex(text, labelPowerShell), strings.LastIndex(text, labelCmd), strings.LastIndex(text, "Cancel")
	if powerShell >= cmd || cmd >= cancel {
		t.Errorf("the buttons are not PowerShell, cmd, Cancel in this order:\n%s", stripped(m.Render()))
	}
	if got := m.copyChoice.Choices(); !reflect.DeepEqual(got, []string{labelPowerShell, labelCmd}) || m.copyChoice.Focus() != 0 {
		t.Errorf("choices %q focus %d, want PowerShell and cmd with the focus on PowerShell", got, m.copyChoice.Focus())
	}
	// Nothing is copied, said or refused before a shell is picked: no default line.
	if got := rec.Items(); len(got) != 0 {
		t.Errorf("the clipboard was written by the choice of a shell: %q", got)
	}
	if m.footer.Text() != "" {
		t.Errorf("the footer says %q before anything was picked", m.footer.Text())
	}
	// The header: enter continues, esc cancels, the arrows choose.
	if enter, _ := shortcutByKey(m, "enter"); enter.Description != "Continue" {
		t.Errorf("enter says %q in the header, want Continue", enter.Description)
	}
	if esc, ok := shortcutByKey(m, "esc"); !ok || esc.Description != "Cancel" {
		t.Errorf("esc is %+v in the header, want Cancel", esc)
	}
	if arrows, ok := shortcutByKey(m, "←→"); !ok || arrows.Description != "Choose" {
		t.Errorf("←→ is %+v in the header, want Choose", arrows)
	}
	for _, s := range m.GetShortcuts() {
		if s.Disabled {
			t.Errorf("%q is greyed in the choice of a shell, where every key acts", s.Key)
		}
	}
}

func TestPickingAShellOpensTheUsualChoiceAndCopiesNothing(t *testing.T) {
	for _, tc := range []struct {
		name  string
		keys  []string
		lines []string
	}{
		{"PowerShell", keysPowerShell, powerShellLongForm},
		{"cmd", keysCmd, cmdLongForm},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := useWindows(t, shellUnknown)
			m := yOpensShellChoice(t, listedDev(t))

			m, seen := answerChoice(t, m, tc.keys...)

			if shellChoiceIsOpen(m) || !choiceIsOpen(m) {
				t.Fatalf("after the pick the choice of a shell is %v and the usual choice %v:\n%s",
					shellChoiceIsOpen(m), choiceIsOpen(m), stripped(m.Render()))
			}
			if !holdsWhole(choiceLines(m.Render()), tc.lines) {
				t.Errorf("the usual choice does not say %q:\n%s", tc.lines, stripped(m.Render()))
			}
			if got := m.copyChoice.Focus(); got != 0 {
				t.Errorf("the focus is on %d, want the addition", got)
			}
			if enter, _ := shortcutByKey(m, "enter"); enter.Description != "Copy" {
				t.Errorf("enter says %q after the shell was picked, want Copy", enter.Description)
			}
			if got := rec.Items(); len(got) != 0 {
				t.Errorf("picking a shell wrote to the clipboard: %q", got)
			}
			for _, msg := range seen {
				if _, ok := msg.(KubeconfigExportCopiedMsg); ok {
					t.Errorf("picking a shell produced %+v", msg)
				}
			}
			if m.footer.Text() != "" {
				t.Errorf("the footer says %q after picking a shell", m.footer.Text())
			}
		})
	}
}

// The whole path: the shell is picked, then the line, and the clipboard and the footer are those of that shell.
func TestAnUnknownParentThenAShellThenALine(t *testing.T) {
	for _, tc := range []struct {
		name  string
		shell []string
		line  []string
		want  string
		tail  string
	}{
		{"PowerShell add", keysPowerShell, keysAdd, powerShellAddOf("dev"), "Copied: adds 'dev' to KUBECONFIG — paste it in PowerShell"},
		{"PowerShell only", keysPowerShell, keysOnly, powerShellOnlyOf("dev"), "Copied: only 'dev' in KUBECONFIG — paste it in PowerShell"},
		{"cmd add", keysCmd, keysAdd, cmdAddOf("dev"), "Copied: adds 'dev' to KUBECONFIG — paste it in cmd"},
		{"cmd only", keysCmd, keysOnly, cmdOnlyOf("dev"), "Copied: only 'dev' in KUBECONFIG — paste it in cmd"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := useWindows(t, shellUnknown)
			m := yOpensShellChoice(t, listedDev(t))

			m, _ = answerChoice(t, m, append(append([]string{}, tc.shell...), tc.line...)...)

			if got, want := rec.Items(), []string{tc.want}; !reflect.DeepEqual(got, want) {
				t.Errorf("the clipboard received %q, want %q", got, want)
			}
			if got := m.footer.Text(); got != tc.tail {
				t.Errorf("footer = %q, want %q", got, tc.tail)
			}
			if choiceIsOpen(m) || shellChoiceIsOpen(m) {
				t.Error("a choice is still open after the line was copied")
			}
		})
	}
}

// Nothing is remembered: the next Y asks again, so a user who opens another terminal is not given the line of
// the last one.
func TestTheShellPickedIsNotRemembered(t *testing.T) {
	rec := useWindows(t, shellUnknown)
	m := yOpensShellChoice(t, listedDev(t))
	m, _ = answerChoice(t, m, append(append([]string{}, keysCmd...), keysOnly...)...)

	m = yOpensShellChoice(t, m)
	answerChoice(t, m, append(append([]string{}, keysPowerShell...), keysOnly...)...)

	want := []string{cmdOnlyOf("dev"), powerShellOnlyOf("dev")}
	if got := rec.Items(); !reflect.DeepEqual(got, want) {
		t.Errorf("the clipboard received %q, want %q", got, want)
	}
}

// Cancel, esc and more presses of right give up at either step: nothing is copied and nothing is said.
func TestGivingUpAtEitherStepCopiesNothing(t *testing.T) {
	for name, keys := range map[string][]string{
		"esc at the shell":               {"esc"},
		"Cancel at the shell":            {"right", "right", "enter"},
		"right past Cancel at the shell": {"right", "right", "right", "enter"},
		"esc at the line":                {"enter", "esc"},
		"Cancel at the line":             {"enter", "right", "right", "enter"},
		"esc after moving at the line":   {"right", "enter", "right", "esc"},
	} {
		t.Run(name, func(t *testing.T) {
			rec := useWindows(t, shellUnknown)
			m := yOpensShellChoice(t, listedDev(t))

			m, seen := answerChoice(t, m, keys...)

			if got := rec.Items(); len(got) != 0 {
				t.Errorf("the clipboard received %q", got)
			}
			if choiceIsOpen(m) || shellChoiceIsOpen(m) {
				t.Error("a choice is still open")
			}
			if m.footer.Text() != "" {
				t.Errorf("the footer says %q, want nothing", m.footer.Text())
			}
			for _, msg := range seen {
				if _, ok := msg.(KubeconfigExportCopiedMsg); ok {
					t.Errorf("giving up produced %+v", msg)
				}
			}
		})
	}
}

// ── A path that cannot be pasted ─────────────────────────────────────────────

func TestAPathTheShellCannotTakeIsRefusedAndNothingIsCopied(t *testing.T) {
	const profile = `C:\Users\%s\.kube\devdesk-dev.yaml`
	with := func(s string) string { return strings.Replace(profile, "%s", s, 1) }
	for _, tc := range []struct {
		name  string
		shell shellKind
		path  string
		want  string
	}{
		{"cmd: percent", shellCmd, with("A%B"), msgNotCopiedUnsafe},
		{"cmd: caret", shellCmd, with("A^B"), msgNotCopiedUnsafe},
		{"cmd: exclamation mark", shellCmd, with("A!B"), msgNotCopiedUnsafe},
		{"cmd: semicolon", shellCmd, with("A;B"), msgNotCopiedUnsafe},
		{"PowerShell: semicolon", shellPowerShell, with("A;B"), msgNotCopiedUnsafe},
		{"PowerShell: typographic apostrophe", shellPowerShell, with("A\u2019B"), msgNotCopiedUnsafe},
		{"PowerShell: new line", shellPowerShell, with("A\nB"), msgNotCopiedUnsafe},
		{"PowerShell: UNC", shellPowerShell, `\\server\share\.kube\devdesk-dev.yaml`, "Not copied: the kubeconfig path is a network or extended-length path"},
		{"cmd: extended length", shellCmd, `\\?\C:\Users\dev\.kube\devdesk-dev.yaml`, "Not copied: the kubeconfig path is a network or extended-length path"},
		{"cmd: relative", shellCmd, `.kube\devdesk-dev.yaml`, msgExportUnsafe},
	} {
		for _, keys := range [][]string{keysAdd, keysOnly} {
			t.Run(tc.name+" "+strings.Join(keys, ","), func(t *testing.T) {
				rec := useWindows(t, tc.shell)
				usePath(t, tc.path)
				m := listedDev(t)

				m = refusedAtThePick(t, m, keys...)

				if got := rec.Items(); len(got) != 0 {
					t.Errorf("the clipboard received %q for a path that cannot be pasted", got)
				}
				if got := m.footer.Text(); got != tc.want {
					t.Errorf("footer = %q, want %q", got, tc.want)
				}
				if m.footer.Level() != components.LevelWarning {
					t.Errorf("footer level = %v, want Warn", m.footer.Level())
				}
				for _, leaked := range []string{`C:\`, `\\`, ".kube", "devdesk-dev", "A%B", "A^B", "A!B", "A;B", "\u2019"} {
					if strings.Contains(m.footer.Text(), leaked) {
						t.Errorf("the footer %q holds %q: neither the path nor the characters", m.footer.Text(), leaked)
					}
				}
				if toolWord.MatchString(m.footer.Text()) {
					t.Errorf("the footer %q names the cluster tool (guard G10)", m.footer.Text())
				}
			})
		}
	}
}

// One path, one answer: a path that holds a caret, a dollar or an ampersand is refused by both shells, since
// the shell is only a guess and the line must be safe in the other one.
func TestAPathOneShellWouldRefuseIsRefusedByTheOther(t *testing.T) {
	for _, shell := range []shellKind{shellCmd, shellPowerShell} {
		for _, hostile := range []string{`a^b`, `a$(calc)`, `a&calc`} {
			t.Run(shell.where()+" "+hostile, func(t *testing.T) {
				rec := useWindows(t, shell)
				usePath(t, `C:\Users\`+hostile+`\.kube\devdesk-dev.yaml`)
				refusedAtThePick(t, listedDev(t), keysOnly...)
				if got := rec.Items(); len(got) != 0 {
					t.Errorf("%s copied %q", shell.where(), got)
				}
			})
		}
	}
}

// A home that cannot be read, or that is relative, is the generic refusal, whatever the shell.
func TestAHomeThatCannotBeUsedIsTheGenericRefusal(t *testing.T) {
	for _, shell := range []shellKind{shellPowerShell, shellCmd} {
		rec := useWindows(t, shell)
		useHome(t, "", cluster.ErrKubeconfigPath)
		m := refusedAtThePick(t, listedDev(t), keysOnly...)
		if got := m.footer.Text(); got != msgExportUnsafe {
			t.Errorf("footer = %q, want %q", got, msgExportUnsafe)
		}
		if got := rec.Items(); len(got) != 0 {
			t.Errorf("the clipboard received %q", got)
		}
	}
}

// ── What fits ────────────────────────────────────────────────────────────────

// At 80x24 the usable frame is 78 cells wide and 12 lines high (the short form of the message is the one that
// fits there); where there is room the long form is used and none of its sentences is wider than 69 cells.
// Every step fits, with a name of 20 cells in the title and the longest name the rule allows cut to 20.
func TestEveryStepFitsTheFrame(t *testing.T) {
	for _, size := range []struct{ width, height, widest int }{{80, 12, 78}, {120, 30, 69}} {
		for _, name := range []string{"dev", longName(20), longName(cluster.MaxNameLength)} {
			for _, parent := range []shellKind{shellUnknown, shellPowerShell, shellCmd} {
				t.Run(fmt.Sprintf("%dx%d %s %s", size.width, size.height, name, parent.where()), func(t *testing.T) {
					useWindows(t, parent)
					m, _ := listedWithKubeconfigs(t, name)
					m = feed(t, m, testutil.Resize(size.width, size.height))
					m, _ = press(t, m, "Y")

					steps := []Model{m}
					if parent == shellUnknown {
						next, _ := answerChoice(t, m, keysCmd...)
						steps = append(steps, next)
					}
					for i, step := range steps {
						if h := lipgloss.Height(step.Render()); h > size.height {
							t.Errorf("step %d is %d lines high, the frame holds %d:\n%s", i, h, size.height, stripped(step.Render()))
						}
						for _, line := range choiceLines(step.Render()) {
							if title := strings.HasPrefix(line, "Use cluster '"); !title && lineWidth(line) > size.widest &&
								!strings.Contains(line, labelAdd+"  ") { // the line of buttons is the modal's own
								t.Errorf("step %d: %q is %d cells wide, the limit is %d", i, line, lineWidth(line), size.widest)
							}
							if w := lineWidth(line); w > 78 {
								t.Errorf("step %d: %q is %d cells wide, the frame holds 78", i, line, w)
							}
						}
						if !strings.Contains(joined(step.Render()), "Use cluster '"+theme.TruncateWidth(name, copiedNameCells)+"' with kubectl") {
							t.Errorf("step %d lost its title:\n%s", i, stripped(step.Render()))
						}
						if size.height == 30 && parent != shellUnknown && i == 0 {
							long := map[shellKind][]string{shellPowerShell: powerShellLongForm, shellCmd: cmdLongForm}[parent]
							if !holdsWhole(choiceLines(step.Render()), long) {
								t.Errorf("with room the long form is expected:\n%s", stripped(step.Render()))
							}
						}
					}
				})
			}
		}
	}
}

// The short form is the one that fits where the height is short, for each shell, and is whole.
func TestTheShortFormIsWholeForEachShell(t *testing.T) {
	for _, tc := range []struct {
		parent shellKind
		short  []string
	}{{shellPowerShell, powerShellShortForm}, {shellCmd, cmdShortForm}} {
		useWindows(t, tc.parent)
		m, _ := listedWithKubeconfigs(t, "dev")
		m = feed(t, m, testutil.Resize(80, 12))
		m = yOpensChoice(t, m)
		if !holdsWhole(choiceLines(m.Render()), tc.short) {
			t.Errorf("%s: the short form is not whole:\n%s", tc.parent.where(), stripped(m.Render()))
		}
	}
}

// The footer after a copy and after a refusal fits 78 cells with a long name, and its end survives.
func TestTheFooterAfterACopyForAWindowsShellFits(t *testing.T) {
	name := longName(cluster.MaxNameLength)
	for _, tc := range knownShellCases {
		t.Run(tc.name, func(t *testing.T) {
			useWindows(t, tc.shell)
			m, _ := listedWithKubeconfigs(t, name)
			m = feed(t, m, testutil.Resize(80, 12))

			m, _ = answerChoice(t, yOpensChoice(t, m), keysOnly...)

			want := "Copied: only '" + theme.TruncateWidth(name, 20) + "' in KUBECONFIG — paste it in " + tc.where
			if got := m.footer.Text(); got != want {
				t.Errorf("footer = %q, want %q", got, want)
			}
			if w := lineWidth(m.footer.Text()); w > 78 {
				t.Errorf("the footer is %d cells wide, the usable width is 78", w)
			}
			lines := strings.Split(stripped(m.RenderFooter(80)), "\n")
			if last := strings.TrimSpace(lines[len(lines)-1]); !strings.HasSuffix(last, "paste it in "+tc.where) {
				t.Errorf("the footer line %q lost its end at 80 columns", last)
			}
		})
	}
}

// A window that changes size under either choice keeps the focus where the user put it.
func TestAResizeKeepsTheFocusInBothSteps(t *testing.T) {
	rec := useWindows(t, shellUnknown)
	m := yOpensShellChoice(t, listedDev(t))
	m, _ = press(t, m, "right") // cmd
	m = feed(t, m, testutil.Resize(100, 20))
	m = feed(t, m, testutil.Resize(80, 12))
	if got := m.copyChoice.Focus(); got != 1 {
		t.Fatalf("the focus is on %d after a resize, want cmd (1)", got)
	}
	m, _ = answerChoice(t, m, "enter") // cmd picked: the usual choice, for cmd
	m, _ = press(t, m, "right")        // Use this cluster only
	m = feed(t, m, testutil.Resize(120, 30))
	if enter, _ := shortcutByKey(m, "enter"); enter.Description != "Copy" {
		t.Errorf("enter says %q after the resize", enter.Description)
	}
	answerChoice(t, m, "enter")
	if got, want := rec.Items(), []string{cmdOnlyOf("dev")}; !reflect.DeepEqual(got, want) {
		t.Errorf("the clipboard received %q, want %q: the shell or the focus was lost", got, want)
	}
}

// ── What the shell does not change ───────────────────────────────────────────

// Off Windows a parent that would be PowerShell changes nothing: the POSIX choice, the POSIX lines.
func TestOffWindowsThePOSIXChoiceIsUntouched(t *testing.T) {
	rec := useClipboard(t, nil)
	useShell(t, "linux", shellCmd)
	m, home := listedWithKubeconfigs(t, "dev")
	m = yOpensChoice(t, m)
	if !holdsWhole(choiceLines(m.Render()), choiceLongForm) {
		t.Errorf("the POSIX choice changed:\n%s", stripped(m.Render()))
	}
	answerChoice(t, m, keysOnly...)
	if got, want := rec.Items(), []string{exportOf(home, "dev")}; !reflect.DeepEqual(got, want) {
		t.Errorf("the clipboard received %q, want %q", got, want)
	}
}

// `Y` is lit and says what it did before: the shell is a matter of the choice, not of the header.
func TestTheHeaderOfTheListIsTheSameOnWindows(t *testing.T) {
	useClipboard(t, nil)
	posix := listedDev(t)
	useWindows(t, shellUnknown)
	windows := listedDev(t)

	a, _ := shortcutByKey(posix, "Y")
	b, ok := shortcutByKey(windows, "Y")
	if !ok || a != b || b.Disabled {
		t.Errorf("Y is %+v on Windows and %+v elsewhere, want the same and lit", b, a)
	}
}

// ── A frozen target ──────────────────────────────────────────────────────────

// The cluster is frozen when `Y` opens the first choice: a ctrl+r, a new list that puts another cluster under
// the cursor and a new answer of the router, while the choice of a shell or the choice of a line is open,
// change neither the cluster nor the shell that is copied.
func TestAReadAgainDoesNotMoveTheTargetOfEitherChoice(t *testing.T) {
	for _, tc := range []struct {
		name  string
		start shellKind
		keys  []string // the keys that follow the interruption
		want  func(string) string
		tail  string
	}{
		{"the choice of a shell", shellUnknown, append(append([]string{}, keysCmd...), keysOnly...), cmdOnlyOf, "Copied: only 'dev' in KUBECONFIG — paste it in cmd"},
		{"the choice of a line", shellPowerShell, keysAdd, powerShellAddOf, "Copied: adds 'dev' to KUBECONFIG — paste it in PowerShell"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := useWindows(t, tc.start)
			m, _ := listedWithKubeconfigs(t, "dev", "ci")
			m = selectName(t, m, "dev")
			m, _ = press(t, m, "Y")
			if !choiceIsOpen(m) && !shellChoiceIsOpen(m) {
				t.Fatal("Y opened no choice")
			}

			// ctrl+r goes to the choice, which ignores it: nothing is read and the choice stays.
			m, cmd := press(t, m, "ctrl+r")
			if cmd != nil {
				t.Errorf("ctrl+r returned a Cmd under the choice")
			}
			if !choiceIsOpen(m) && !shellChoiceIsOpen(m) {
				t.Fatal("ctrl+r closed the choice")
			}
			// The router answers again and the list is read again, with the other cluster first.
			m = listedBy(t, m, fakeBackend(clusterOf("ci", 1, 0), clusterOf("dev", 1, 0)), prereqOK())
			if !choiceIsOpen(m) && !shellChoiceIsOpen(m) {
				t.Fatal("a new list closed the choice")
			}

			answerChoice(t, m, tc.keys...)

			if got, want := rec.Items(), []string{tc.want("dev")}; !reflect.DeepEqual(got, want) {
				t.Errorf("the clipboard received %q, want %q: the target moved with the list", got, want)
			}
		})
	}
}
