package ociresources

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-47 (DEVDESK-858, requirement I9, S4), the form's half: the launch form offers
// a restart policy, two limits, a working directory and three hardening switches.
//
// These tests drive the form the way a user does (focus a field by walking the focus
// with the arrow keys until the focused row names it, then type, space or arrow) and
// read what the user sees (the rendered rows, the footer) and what leaves the form
// (the options of LaunchFormSubmitMsg, the argv the engine receives). They name no
// private field, no field index and no section, so the grouping of the form (criterion
// 5, "sections regroupées") is the coder's: what is pinned is
//
//   - the labels, as the story spells them: Restart, Memory, CPUs, Working dir,
//     Read-only root, Drop all capabilities, No new privileges;
//   - Restart is a closed-list field (Rule 132): ←→ cycles no, on-failure,
//     unless-stopped, always, wrapping; enter advances and never cycles (Rule 135);
//   - the three switches are checkboxes: space toggles, enter never does (Rule 135);
//   - Memory, CPUs and Working dir are text fields in the label-then-input layout of
//     Rule 113 and 120 (`Label 󰅂`, the input on the next row or after the label); an
//     invalid value is underlined and named in the footer at level Error, derived on
//     every render, after a refused submit only (Rule 140);
//   - nothing touched, nothing changed: the argv of a form the user did not alter is
//     exactly the argv of before (criterion 4).
//
// The options reach docker.ContainerLaunchOptions as Restart, Memory, CPUs, WorkDir,
// ReadOnly, DropAllCapabilities and NoNewPrivileges. A Restart left at "no" asks the
// engine for nothing; whether Opts.Restart is "" or "no" in that case is not pinned
// (the launch-level tests below read the argv).

const (
	labelRestart    = "Restart"
	labelMemory     = "Memory"
	labelCPUs       = "CPUs"
	labelWorkdir    = "Working dir"
	labelReadOnly   = "Read-only root"
	labelDropCaps   = "Drop all capabilities"
	labelNoNewPrivs = "No new privileges"
)

var limitsLabels = []string{labelRestart, labelMemory, labelCPUs, labelWorkdir, labelReadOnly, labelDropCaps, labelNoNewPrivs}

func newLimitsForm() *LaunchForm {
	return NewLaunchForm("api:v1", []string{"80/tcp"}, []docker.Network{{Name: "bridge"}}, 90)
}

// focusedRow returns the row the focus marker is on, with its markup stripped.
func focusedRow(f *LaunchForm) (string, bool) {
	for line := range strings.SplitSeq(ansi.Strip(f.View()), "\n") {
		if strings.HasPrefix(line, theme.IconCircleSmall+" ") {
			return line, true
		}
	}
	return "", false
}

// focusLabel presses ↓ until the focused row names label. The walk wraps, so one
// full turn visits every stop; a form with no such field fails here.
func focusLabel(t *testing.T, f *LaunchForm, label string) {
	t.Helper()
	for range 80 {
		if row, ok := focusedRow(f); ok && strings.Contains(row, label) {
			return
		}
		f.Update(testutil.Key("down"))
	}
	t.Fatalf("no field %q: the focus never landed on a row that names it; the form is:\n%s", label, ansi.Strip(f.View()))
}

// typeInto focuses the field and types text into it, as a user does.
func typeLimit(t *testing.T, f *LaunchForm, label, text string) {
	t.Helper()
	focusLabel(t, f, label)
	for _, msg := range testutil.Type(text) {
		f.Update(msg)
	}
}

// pressOn focuses the field and sends the keys.
func pressOn(t *testing.T, f *LaunchForm, label string, keys ...string) {
	t.Helper()
	focusLabel(t, f, label)
	for _, k := range keys {
		f.Update(testutil.Key(k))
	}
}

// rowOf returns the first row (markup stripped) that names label.
func rowOf(f *LaunchForm, label string) (string, bool) {
	for line := range strings.SplitSeq(ansi.Strip(f.View()), "\n") {
		if strings.Contains(line, label) {
			return line, true
		}
	}
	return "", false
}

// checked reads the box of the checkbox row that names label.
func checked(t *testing.T, f *LaunchForm, label string) bool {
	t.Helper()
	row, ok := rowOf(f, label)
	if !ok {
		t.Fatalf("no row names %q in:\n%s", label, ansi.Strip(f.View()))
	}
	switch {
	case strings.Contains(row, theme.IconChecked):
		return true
	case strings.Contains(row, theme.IconCheckbox):
		return false
	}
	t.Fatalf("the row of %q holds no checkbox: %q", label, row)
	return false
}

// underlined reports whether the field called label is drawn with the invalid
// style: on its label row or on the row under it, where its input is.
func underlined(f *LaunchForm, label string) bool {
	lines := strings.Split(f.View(), "\n")
	for i, line := range lines {
		if strings.Contains(ansi.Strip(line), label+" "+theme.IconChevronRight) {
			return strings.Contains(line, curlyUnderline) || (i+1 < len(lines) && strings.Contains(lines[i+1], curlyUnderline))
		}
	}
	return false
}

// limitsOpts submits the form and returns what it emitted.
func limitsOpts(t *testing.T, f *LaunchForm) docker.ContainerLaunchOptions {
	t.Helper()
	opts, ok := submitOpts(f)
	if !ok {
		t.Fatalf("the submit was refused: %+v", footerStatus(f))
	}
	return opts
}

// ── Criterion 1: the form offers them ────────────────────────────────────────

func TestTheLaunchFormOffersTheRestartLimitsAndHardeningFields(t *testing.T) {
	f := newLimitsForm()

	for _, label := range limitsLabels {
		if _, ok := rowOf(f, label); !ok {
			t.Errorf("the form has no %q row:\n%s", label, ansi.Strip(f.View()))
		}
	}
}

// Every one of them is a stop of the ↑↓ walk (Rule 103), reached by walking.
func TestEveryNewFieldIsAStopOfTheArrowWalk(t *testing.T) {
	for _, label := range limitsLabels {
		t.Run(label, func(t *testing.T) { focusLabel(t, newLimitsForm(), label) })
	}
}

// Restart is a closed list (Rule 132): the select icon, the current value, no
// checkbox and no input. It starts at "no".
func TestRestartIsACycleFieldThatStartsAtNo(t *testing.T) {
	f := newLimitsForm()

	row, ok := rowOf(f, labelRestart)
	if !ok {
		t.Fatalf("no Restart row:\n%s", ansi.Strip(f.View()))
	}
	if !strings.Contains(row, theme.IconSelect) || !strings.Contains(row, theme.IconChevronRight) {
		t.Errorf("Restart row = %q, want the cycle layout `Label %s %s value` (Rule 132)", row, theme.IconSelect, theme.IconChevronRight)
	}
	if !strings.HasSuffix(strings.TrimSpace(row), "no") {
		t.Errorf("Restart row = %q, want the value `no` at its end", row)
	}
	if strings.Contains(row, theme.IconCheckbox) || strings.Contains(row, theme.IconChecked) {
		t.Errorf("Restart row = %q, a closed list is not a checkbox", row)
	}
}

func TestTheRestartPolicyCyclesWithTheArrowsAndWraps(t *testing.T) {
	value := func(f *LaunchForm) string {
		row, _ := rowOf(f, labelRestart)
		fields := strings.Fields(row)
		return fields[len(fields)-1]
	}
	f := newLimitsForm()
	focusLabel(t, f, labelRestart)

	var forward []string
	for range 5 {
		f.Update(testutil.Key("right"))
		forward = append(forward, value(f))
	}
	var backward []string
	for range 5 {
		f.Update(testutil.Key("left"))
		backward = append(backward, value(f))
	}

	if want := []string{"on-failure", "unless-stopped", "always", "no", "on-failure"}; !slices.Equal(forward, want) {
		t.Errorf("→ five times gave %v, want %v (wrapping after always)", forward, want)
	}
	if want := []string{"no", "always", "unless-stopped", "on-failure", "no"}; !slices.Equal(backward, want) {
		t.Errorf("← five times gave %v, want %v (wrapping before no)", backward, want)
	}
}

// Rule 135 and 132: enter advances to the next field and never cycles; space is
// not a cycle key.
func TestEnterAndSpaceNeverCycleTheRestartPolicy(t *testing.T) {
	f := newLimitsForm()
	focusLabel(t, f, labelRestart)
	before, _ := focusedRow(f)

	f.Update(testutil.Key("space"))
	f.Update(testutil.Key("enter"))

	if row, _ := rowOf(f, labelRestart); !strings.HasSuffix(strings.TrimSpace(row), "no") {
		t.Errorf("Restart row = %q, want it still at `no` after space and enter", row)
	}
	if after, ok := focusedRow(f); !ok || after == before {
		t.Errorf("enter left the focus on %q, want it advanced to the next field", after)
	}
}

// The three switches are checkboxes, off by default: space toggles, enter never does.
func TestTheHardeningSwitchesAreCheckboxesOffByDefault(t *testing.T) {
	for _, label := range []string{labelReadOnly, labelDropCaps, labelNoNewPrivs} {
		t.Run(label, func(t *testing.T) {
			f := newLimitsForm()
			if checked(t, f, label) {
				t.Fatalf("%q is ticked on a fresh form, want every switch off (criterion 4)", label)
			}

			pressOn(t, f, label, "space")
			if !checked(t, f, label) {
				t.Error("space did not tick the box")
			}
			pressOn(t, f, label, "space")
			if checked(t, f, label) {
				t.Error("a second space did not untick the box")
			}

			focusLabel(t, f, label)
			f.Update(testutil.Key("enter"))
			if checked(t, f, label) {
				t.Error("enter ticked the box (Rule 135: enter never toggles a checkbox)")
			}
		})
	}
}

// ── Criterion 2: what the form emits ─────────────────────────────────────────

// fillEveryNewField types criterion 2: 512m, 1.5, the working directory, the
// three switches, and the policy `always` (three → from `no`).
func fillEveryNewField(t *testing.T, f *LaunchForm) {
	t.Helper()
	typeLimit(t, f, labelMemory, "512m")
	typeLimit(t, f, labelCPUs, "1.5")
	typeLimit(t, f, labelWorkdir, "/app")
	pressOn(t, f, labelRestart, "right", "right", "right")
	for _, label := range []string{labelReadOnly, labelDropCaps, labelNoNewPrivs} {
		pressOn(t, f, label, "space")
	}
}

func TestTheSubmitCarriesEveryNewValue(t *testing.T) {
	f := newLimitsForm()
	fillEveryNewField(t, f)

	opts := limitsOpts(t, f)

	if opts.Memory != "512m" || opts.CPUs != "1.5" || opts.WorkDir != "/app" || opts.Restart != "always" {
		t.Errorf("Opts = {memory %q, cpus %q, workdir %q, restart %q}, want {512m, 1.5, /app, always}",
			opts.Memory, opts.CPUs, opts.WorkDir, opts.Restart)
	}
	if !opts.ReadOnly || !opts.DropAllCapabilities || !opts.NoNewPrivileges {
		t.Errorf("Opts switches = {read-only %v, drop-caps %v, no-new-privs %v}, want all true",
			opts.ReadOnly, opts.DropAllCapabilities, opts.NoNewPrivileges)
	}
}

// What is typed is trimmed, as the other text fields are.
func TestAValueTypedWithSpacesAroundItIsTrimmed(t *testing.T) {
	f := newLimitsForm()
	typeLimit(t, f, labelMemory, "  512m ")
	typeLimit(t, f, labelCPUs, " 1.5  ")
	typeLimit(t, f, labelWorkdir, " /app ")

	opts := limitsOpts(t, f)

	if opts.Memory != "512m" || opts.CPUs != "1.5" || opts.WorkDir != "/app" {
		t.Errorf("Opts = {memory %q, cpus %q, workdir %q}, want the trimmed values", opts.Memory, opts.CPUs, opts.WorkDir)
	}
}

// launchArgv runs the options through the real docker package against a fake engine
// (OC-02) and returns the argv the engine was started with.
func launchArgv(t *testing.T, name string, opts docker.ContainerLaunchOptions) []string {
	t.Helper()
	useEngineNamed(t, name)
	fake := installFakeTools(t, fakeScript{name + " run": {Stdout: "9f2c1d4e5b6a\n"}}, name)
	if _, err := docker.LaunchContainer(opts); err != nil {
		t.Fatalf("LaunchContainer() error = %v", err)
	}
	calls := fake.Invocations()
	if len(calls) != 1 {
		t.Fatalf("the engine was started %d times, want one run: %v", len(calls), calls)
	}
	return calls[0].Args
}

func TestTheFormLaunchesWithEveryOptionAsSeparateArgvWordsOnBothEngines(t *testing.T) {
	for _, name := range engine.Names() {
		t.Run(name, func(t *testing.T) {
			f := newLimitsForm()
			fillEveryNewField(t, f)
			opts := limitsOpts(t, f)

			argv := launchArgv(t, name, opts)

			for _, w := range [][]string{
				{"--memory", "512m"}, {"--cpus", "1.5"}, {"--workdir", "/app"}, {"--restart", "always"},
				{"--read-only"}, {"--cap-drop", "ALL"}, {"--security-opt", "no-new-privileges"},
			} {
				if !containsWords(argv, w...) {
					t.Errorf("argv = %q, want the consecutive elements %q", argv, w)
				}
			}
			if argv[len(argv)-1] != "api:v1" {
				t.Errorf("argv = %q, want the image last", argv)
			}
			for _, e := range argv {
				if e == "--privileged" || strings.HasPrefix(e, "--cap-add") || strings.HasPrefix(e, "--pid") {
					t.Errorf("argv holds %q, a privileged option nobody asked for", e)
				}
			}
		})
	}
}

func containsWords(argv []string, words ...string) bool {
	for i := 0; i+len(words) <= len(argv); i++ {
		if slices.Equal(argv[i:i+len(words)], words) {
			return true
		}
	}
	return false
}

// ── Criterion 4: nothing touched, nothing changed ────────────────────────────

// legacyFormArgv is the argv of a launch from a form the user did not alter, as it is
// today: detached, the one EXPOSE port on loopback, the bridge network.
var legacyFormArgv = []string{"run", "--pull=never", "-d", "-p", "127.0.0.1:80:80", "--network", "bridge", "api:v1"}

// Characterization, green today and what the change must keep: a launch from an
// untouched form is exactly the argv of before, on both engines.
func TestAnUntouchedFormKeepsTheExactArgvOfBefore(t *testing.T) {
	for _, name := range engine.Names() {
		t.Run(name, func(t *testing.T) {
			opts := limitsOpts(t, newLimitsForm())

			if argv := launchArgv(t, name, opts); !slices.Equal(argv, legacyFormArgv) {
				t.Errorf("argv = %q, want exactly %q", argv, legacyFormArgv)
			}
		})
	}
}

// Visiting every new field, cycling the policy all the way round and ticking then
// unticking the switches leaves the argv of before: only a value left in the form
// counts, not a trip through it.
func TestTouchingThenRestoringTheNewFieldsKeepsTheExactArgvOfBefore(t *testing.T) {
	for _, name := range engine.Names() {
		t.Run(name, func(t *testing.T) {
			f := newLimitsForm()
			pressOn(t, f, labelRestart, "right", "right", "right", "right") // a full turn, back to no
			for _, label := range []string{labelReadOnly, labelDropCaps, labelNoNewPrivs} {
				pressOn(t, f, label, "space", "space")
			}
			typeLimit(t, f, labelMemory, "512m")
			pressOn(t, f, labelMemory, "backspace", "backspace", "backspace", "backspace")
			opts := limitsOpts(t, f)

			if argv := launchArgv(t, name, opts); !slices.Equal(argv, legacyFormArgv) {
				t.Errorf("argv = %q, want exactly %q", argv, legacyFormArgv)
			}
		})
	}
}

// ── Criterion 3: an invalid value is underlined and named (Rule 140) ─────────

type limitField struct {
	label string
	typed func(t *testing.T, f *LaunchForm, v string)
}

var limitFields = []limitField{
	{labelMemory, func(t *testing.T, f *LaunchForm, v string) { typeLimit(t, f, labelMemory, v) }},
	{labelCPUs, func(t *testing.T, f *LaunchForm, v string) { typeLimit(t, f, labelCPUs, v) }},
	{labelWorkdir, func(t *testing.T, f *LaunchForm, v string) { typeLimit(t, f, labelWorkdir, v) }},
}

// invalidLimitCases are values the form refuses. dash marks the ones that start with
// "-": their sentence is the fixed `<Label> cannot start with a dash` of OC-21.
var invalidLimitCases = []struct {
	label, value string
	dash         bool
}{
	{labelMemory, "abc", false}, {labelMemory, "512mm", false}, {labelMemory, "12 34", false}, {labelMemory, "512m;id", false},
	{labelMemory, "-512m", true}, {labelMemory, "--privileged", true},
	{labelCPUs, "0", false}, {labelCPUs, "abc", false}, {labelCPUs, "1,5", false}, {labelCPUs, "1.5.2", false},
	{labelCPUs, "-1", true}, {labelCPUs, "--cap-add=SYS_ADMIN", true},
	{labelWorkdir, "app", false}, {labelWorkdir, "./app", false}, {labelWorkdir, "~/app", false},
	{labelWorkdir, "-x", true}, {labelWorkdir, "--pid=host", true},
}

func TestAnInvalidValueRefusesTheSubmitUnderlinesTheFieldAndSaysSoInTheFooter(t *testing.T) {
	for _, tt := range invalidLimitCases {
		t.Run(tt.label+"/"+tt.value, func(t *testing.T) {
			f := newLimitsForm()
			for _, fld := range limitFields {
				if fld.label == tt.label {
					fld.typed(t, f, tt.value)
				}
			}

			f, submitted := submitLaunch(f)

			if submitted {
				t.Fatalf("a %s of %q produced LaunchFormSubmitMsg, want a refusal", tt.label, tt.value)
			}
			if !underlined(f, tt.label) {
				t.Errorf("the %s field is not underlined after the refused submit", tt.label)
			}
			for _, other := range limitFields {
				if other.label != tt.label && underlined(f, other.label) {
					t.Errorf("%s is underlined, only the faulty %s should be", other.label, tt.label)
				}
			}
			st := footerStatus(f)
			if st.Level != sharedcomponents.LevelError || st.Text == "" {
				t.Fatalf("formStatus() = {%q, level %v}, want an Error sentence", st.Text, st.Level)
			}
			if !strings.Contains(st.Text, tt.label) {
				t.Errorf("footer %q does not name the field %q", st.Text, tt.label)
			}
			if tt.dash && st.Text != tt.label+dashSuffix {
				t.Errorf("footer = %q, want %q", st.Text, tt.label+dashSuffix)
			}
			if len(tt.value) >= 3 && strings.Contains(st.Text, tt.value) {
				t.Errorf("footer %q repeats the typed value %q", st.Text, tt.value)
			}
		})
	}
}

// Nothing is invalid before the first refused submit (Rule 140, as for every field).
func TestNothingIsUnderlinedForAnInvalidLimitBeforeTheFirstSubmit(t *testing.T) {
	f := newLimitsForm()
	typeLimit(t, f, labelMemory, "abc")
	typeLimit(t, f, labelCPUs, "-1")
	typeLimit(t, f, labelWorkdir, "app")

	if strings.Contains(f.View(), curlyUnderline) {
		t.Error("a field is underlined before any submit")
	}
	if st := footerStatus(f); st.Text != "" {
		t.Errorf("formStatus().Text = %q before any submit, want empty", st.Text)
	}
}

// After a refusal every change revalidates: correcting the value clears both carriers
// on the next render and the submit goes through.
func TestCorrectingAnInvalidLimitClearsTheUnderlineAndTheFooter(t *testing.T) {
	for _, tt := range []struct{ label, bad, fix string }{
		{labelMemory, "abc", "512m"},
		{labelCPUs, "-1", "2"},
		{labelWorkdir, "app", "/app"},
	} {
		t.Run(tt.label, func(t *testing.T) {
			f := newLimitsForm()
			typeLimit(t, f, tt.label, tt.bad)
			f, _ = submitLaunch(f)
			if footerStatus(f).Text == "" || !underlined(f, tt.label) {
				t.Fatal("precondition: the refused submit must underline the field and set a footer error")
			}

			focusLabel(t, f, tt.label)
			for range len(tt.bad) {
				f.Update(testutil.Key("backspace"))
			}
			for _, msg := range testutil.Type(tt.fix) {
				f.Update(msg)
			}

			if strings.Contains(f.View(), curlyUnderline) {
				t.Error("the field is still underlined after the correction")
			}
			if st := footerStatus(f); st.Text != "" {
				t.Errorf("formStatus().Text = %q after the correction, want empty", st.Text)
			}
			if _, ok := submitLaunch(f); !ok {
				t.Error("the submit is still refused after the correction")
			}
		})
	}
}

// An invalid limit is refused whatever else is in the form, and a fault in two fields
// underlines both and names the first on screen (the rule of OC-21).
func TestTwoInvalidLimitsUnderlineBothAndTheFooterNamesTheFirstOnScreen(t *testing.T) {
	f := newLimitsForm()
	typeLimit(t, f, labelMemory, "abc")
	typeLimit(t, f, labelCPUs, "abc")

	f, submitted := submitLaunch(f)

	if submitted {
		t.Fatal("two invalid limits were accepted")
	}
	if !underlined(f, labelMemory) || !underlined(f, labelCPUs) {
		t.Error("both faulty fields must be underlined")
	}
	if st := footerStatus(f); !strings.Contains(st.Text, labelMemory) {
		t.Errorf("footer = %q, want the first faulty field in screen order (Memory)", st.Text)
	}
}

// ── The preview and ctrl+y show the new flags (OC-16) ────────────────────────

func TestThePreviewAndTheCopiedCommandShowTheNewFlags(t *testing.T) {
	f := NewLaunchForm("api:v1", nil, nil, 120)
	fillEveryNewField(t, f)

	copied := f.buildCommandString()
	column := ansi.Strip(strings.Join(f.commandPreviewLines(), "\n"))

	for name, text := range map[string]string{"ctrl+y copy": copied, "preview column": column} {
		for _, want := range []string{
			"--memory 512m", "--cpus 1.5", "--workdir /app", "--restart always",
			"--read-only", "--cap-drop ALL", "--security-opt no-new-privileges",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("%s = %q, want it to show %q", name, text, want)
			}
		}
	}
}

func TestThePreviewOfAnUntouchedFormShowsNoNewFlag(t *testing.T) {
	f := NewLaunchForm("api:v1", nil, nil, 120)

	text := f.buildCommandString()

	for _, flag := range []string{"--memory", "--cpus", "--workdir", "--restart", "--read-only", "--cap-drop", "--security-opt"} {
		if strings.Contains(text, flag) {
			t.Errorf("the preview of an untouched form shows %q: %q", flag, text)
		}
	}
}

// ctrl+y writes that same string through the clipboard seam.
func TestCtrlYCopiesTheNewFlags(t *testing.T) {
	written := withClipboard(t)
	f := NewLaunchForm("api:v1", nil, nil, 120)
	typeLimit(t, f, labelMemory, "512m")
	pressOn(t, f, labelReadOnly, "space")

	_, cmd := f.Update(testutil.Key("ctrl+y"))
	testutil.Msgs(cmd)

	if len(*written) != 1 || !strings.Contains((*written)[0], "--memory 512m") || !strings.Contains((*written)[0], "--read-only") {
		t.Errorf("clipboard = %q, want one command holding --memory 512m and --read-only", *written)
	}
}

// ── Shortcuts and help (Rule 114, 130, 135; Rule 111: no new key) ────────────

func focusedModelAt(t *testing.T, label string) Model {
	t.Helper()
	m := launchingModel(t, "80/tcp")
	focusLabel(t, m.launchForm, label)
	return m
}

// The header lists the same keys on every field (Rule 130): the new fields add no key,
// they only change which ones are lit.
func TestTheHeaderKeepsTheSameKeysOnEveryNewField(t *testing.T) {
	base := launchingModel(t, "80/tcp")
	want := testutil.ShortcutKeys(base.GetShortcuts())
	if !slices.Equal(want, []string{"space", "←→", "enter", "ctrl+y", "esc"}) {
		t.Fatalf("precondition: the launch form lists %v, want space, ←→, enter, ctrl+y, esc (no new key, Rule 111)", want)
	}

	for _, label := range limitsLabels {
		m := focusedModelAt(t, label)
		if got := testutil.ShortcutKeys(m.GetShortcuts()); !slices.Equal(got, want) {
			t.Errorf("on %s the header lists %v, want the same keys %v", label, got, want)
		}
	}
}

func TestTheArrowsAreLitOnTheRestartPolicyAndSpaceOnTheSwitches(t *testing.T) {
	tests := []struct {
		label         string
		arrows, space bool
	}{
		{labelRestart, true, false},
		{labelMemory, false, false}, {labelCPUs, false, false}, {labelWorkdir, false, false},
		{labelReadOnly, false, true}, {labelDropCaps, false, true}, {labelNoNewPrivs, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.label, func(t *testing.T) {
			sc := focusedModelAt(t, tt.label).GetShortcuts()

			if got := testutil.ShortcutEnabled(sc, "←→"); got != tt.arrows {
				t.Errorf("←→ lit = %v on %s, want %v", got, tt.label, tt.arrows)
			}
			if got := testutil.ShortcutEnabled(sc, "space"); got != tt.space {
				t.Errorf("space lit = %v on %s, want %v", got, tt.label, tt.space)
			}
			if testutil.ShortcutEnabled(sc, "enter") {
				t.Errorf("enter (Launch) is lit on %s, want it lit on the button only", tt.label)
			}
		})
	}
}

// Rule 114: the help of the launch form says what the new fields are, in the section
// that already describes the form.
func TestTheLaunchFormHelpDescribesTheNewFields(t *testing.T) {
	var body string
	for _, s := range loadedModel(t).GetHelpContent().Sections {
		if s.Title == "Launch Form" {
			body = s.Body
		}
	}
	if body == "" {
		t.Fatal("the help has no Launch Form section")
	}

	for _, want := range append([]string{"--restart", "--memory", "--cpus"}, limitsLabels...) {
		if !strings.Contains(body, want) && !strings.Contains(strings.ToLower(body), strings.ToLower(want)) {
			t.Errorf("the Launch Form help does not mention %q", want)
		}
	}
}

// ── The cache (OC-17): the new fields come back, an older file still reads ───

func TestTheCacheEntryHoldsTheNewFieldsAndTheFormRestoresThem(t *testing.T) {
	f := newLimitsForm()
	fillEveryNewField(t, f)

	entry := f.ToCacheEntry()

	if entry.Memory != "512m" || entry.CPUs != "1.5" || entry.WorkDir != "/app" || entry.Restart != "always" ||
		!entry.ReadOnly || !entry.DropAllCapabilities || !entry.NoNewPrivileges {
		t.Fatalf("ToCacheEntry() = %+v, want every new field kept", entry)
	}

	g := newLimitsForm()
	g.ApplyCached(entry)
	opts := limitsOpts(t, g)
	if opts.Memory != "512m" || opts.CPUs != "1.5" || opts.WorkDir != "/app" || opts.Restart != "always" ||
		!opts.ReadOnly || !opts.DropAllCapabilities || !opts.NoNewPrivileges {
		t.Errorf("a form reopened from the cache submits %+v, want the same options", opts)
	}
	if !checked(t, g, labelReadOnly) || !checked(t, g, labelDropCaps) || !checked(t, g, labelNoNewPrivs) {
		t.Error("the restored switches are not drawn ticked")
	}
	if row, _ := rowOf(g, labelRestart); !strings.HasSuffix(strings.TrimSpace(row), "always") {
		t.Errorf("the restored Restart row is %q, want it at always", row)
	}
}

// A launch saved to the real file (isolated HOME) and the form reopened through the view.
func TestTheNewFieldsComeBackFromTheCacheFileOfTheLastLaunch(t *testing.T) {
	cacheHome(t)
	f := newLimitsForm()
	fillEveryNewField(t, f)
	run(t, saveLaunchOptionsCmd("api:v1", f.ToCacheEntry()))

	m := reopened(t)
	opts := limitsOpts(t, m.launchForm)

	if opts.Memory != "512m" || opts.CPUs != "1.5" || opts.WorkDir != "/app" || opts.Restart != "always" ||
		!opts.ReadOnly || !opts.DropAllCapabilities || !opts.NoNewPrivileges {
		t.Errorf("the reopened form submits %+v, want the options of the last launch", opts)
	}
}

// An entry written before OC-47 has none of them: the form opens with every default,
// and its argv is the one of before (criterion 4 with a cache).
func TestAnOlderCacheEntryLeavesTheNewFieldsAtTheirDefaults(t *testing.T) {
	f := newLimitsForm()
	f.ApplyCached(cache.LaunchOptionsEntry{Detach: true, Network: "bridge"})

	opts := limitsOpts(t, f)

	if opts.Memory != "" || opts.CPUs != "" || opts.WorkDir != "" || opts.ReadOnly || opts.DropAllCapabilities || opts.NoNewPrivileges {
		t.Errorf("an older entry gave the new fields a value: %+v", opts)
	}
	if row, _ := rowOf(f, labelRestart); !strings.HasSuffix(strings.TrimSpace(row), "no") {
		t.Errorf("Restart row = %q, want `no` for an entry that holds no policy", row)
	}
	for _, name := range engine.Names() {
		t.Run(name, func(t *testing.T) {
			if argv := launchArgv(t, name, opts); !slices.Equal(argv, legacyFormArgv) {
				t.Errorf("argv = %q, want exactly %q", argv, legacyFormArgv)
			}
		})
	}
}

// The cache file is the user's to edit: a policy outside the closed list never reaches
// the engine, and a value that reads as a flag is refused at the submit like a typed one.
func TestAHandEditedCacheEntryCannotSmuggleAFlag(t *testing.T) {
	t.Run("a restart policy outside the list falls back to no", func(t *testing.T) {
		f := newLimitsForm()
		f.ApplyCached(cache.LaunchOptionsEntry{Detach: true, Restart: "--privileged"})

		opts, ok := submitOpts(f)

		if ok && opts.Restart != "" && opts.Restart != "no" {
			t.Errorf("Opts.Restart = %q from a hand-edited cache, want no policy", opts.Restart)
		}
		if row, _ := rowOf(f, labelRestart); strings.Contains(row, "privileged") {
			t.Errorf("Restart row = %q, want a value of the closed list", row)
		}
	})
	for _, tt := range []struct {
		label string
		entry cache.LaunchOptionsEntry
	}{
		{labelMemory, cache.LaunchOptionsEntry{Memory: "--privileged"}},
		{labelCPUs, cache.LaunchOptionsEntry{CPUs: "--cap-add=SYS_ADMIN"}},
		{labelWorkdir, cache.LaunchOptionsEntry{WorkDir: "--pid=host"}},
	} {
		t.Run(tt.label+" that reads as a flag", func(t *testing.T) {
			f := newLimitsForm()
			f.ApplyCached(tt.entry)
			if strings.Contains(f.View(), curlyUnderline) {
				t.Error("the form flags a restored value at opening: nothing is validated until the submit (as for the other fields)")
			}

			f, submitted := submitLaunch(f)

			if submitted {
				t.Fatalf("a hand-edited %s of %+v was submitted", tt.label, tt.entry)
			}
			if st := footerStatus(f); st.Text != tt.label+dashSuffix || st.Level != sharedcomponents.LevelError {
				t.Errorf("formStatus() = {%q, %v}, want {%q, Error}", st.Text, st.Level, tt.label+dashSuffix)
			}
		})
	}
}

// ── The router: the submit of the new options reaches the engine (model level) ──

func TestTheModelLaunchesTheNewOptionsOnBothEngines(t *testing.T) {
	for _, name := range engine.Names() {
		t.Run(name, func(t *testing.T) {
			useEngineNamed(t, name)
			fake := installFakeTools(t, fakeScript{name + " run": {Stdout: "9f2c1d4e5b6a\n"}}, name)
			m := launchingModel(t, "80/tcp")
			fillEveryNewField(t, m.launchForm)
			opts := limitsOpts(t, m.launchForm)

			var cmd tea.Cmd
			_, cmd = step(t, m, LaunchFormSubmitMsg{Opts: opts})
			done, ok := run(t, cmd).(ContainerLaunchCompleteMsg)

			if !ok || done.Err != nil {
				t.Fatalf("the launch ended with %+v, want a started container", done)
			}
			calls := fake.Invocations()
			if len(calls) != 1 || !containsWords(calls[0].Args, "--memory", "512m") || !containsWords(calls[0].Args, "--cap-drop", "ALL") {
				t.Errorf("journal = %v, want one run with --memory 512m and --cap-drop ALL", calls)
			}
		})
	}
}
