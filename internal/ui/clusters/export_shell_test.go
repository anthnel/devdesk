package clusters

import (
	"os"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-87e: `Y` on native Windows copies a PowerShell or a cmd line instead of a POSIX one. These tests are
// the pure half, run on every platform: the exact bytes of each line, what each shell refuses, and how the
// shell is read from the name of the parent program. The shells themselves run the lines in
// export_windows_test.go, which only builds on Windows.

const winDedicated = `C:\Users\dev\.kube\devdesk-dev.yaml`

func TestTheLineOfEachShellIsExactlyThis(t *testing.T) {
	for _, tc := range []struct {
		name    string
		shell   shellKind
		variant exportVariant
		path    string
		want    string
	}{
		{"PowerShell only", shellPowerShell, exportOnly, winDedicated,
			`$env:KUBECONFIG = 'C:\Users\dev\.kube\devdesk-dev.yaml'`},
		{"PowerShell add", shellPowerShell, exportAdd, winDedicated,
			`$env:KUBECONFIG = $(if ($env:KUBECONFIG) { $env:KUBECONFIG } else { "$env:USERPROFILE\.kube\config" }) + ';' + 'C:\Users\dev\.kube\devdesk-dev.yaml'`},
		{"cmd only", shellCmd, exportOnly, winDedicated,
			`set "KUBECONFIG=C:\Users\dev\.kube\devdesk-dev.yaml"`},
		{"cmd add", shellCmd, exportAdd, winDedicated,
			`if defined KUBECONFIG (set "KUBECONFIG=%KUBECONFIG%;C:\Users\dev\.kube\devdesk-dev.yaml") else (set "KUBECONFIG=%USERPROFILE%\.kube\config;C:\Users\dev\.kube\devdesk-dev.yaml")`},
		// An apostrophe is written twice inside the apostrophes of PowerShell; cmd has nothing to double.
		{"PowerShell only, apostrophe", shellPowerShell, exportOnly, `C:\Users\O'Neil\.kube\devdesk-dev.yaml`,
			`$env:KUBECONFIG = 'C:\Users\O''Neil\.kube\devdesk-dev.yaml'`},
		{"PowerShell add, apostrophe", shellPowerShell, exportAdd, `C:\Users\O'Neil\.kube\devdesk-dev.yaml`,
			`$env:KUBECONFIG = $(if ($env:KUBECONFIG) { $env:KUBECONFIG } else { "$env:USERPROFILE\.kube\config" }) + ';' + 'C:\Users\O''Neil\.kube\devdesk-dev.yaml'`},
		{"cmd only, apostrophe", shellCmd, exportOnly, `C:\Users\O'Neil\.kube\devdesk-dev.yaml`,
			`set "KUBECONFIG=C:\Users\O'Neil\.kube\devdesk-dev.yaml"`},
		// What stays in a path: a space, parentheses, an accent and a short 8.3 name are data in both shells.
		{"PowerShell only, characters of a profile", shellPowerShell, exportOnly, `C:\Users\Zoë O'Brien (Work)\PROGRA~1\.kube\devdesk-dev.yaml`,
			`$env:KUBECONFIG = 'C:\Users\Zoë O''Brien (Work)\PROGRA~1\.kube\devdesk-dev.yaml'`},
		{"cmd only, characters of a profile", shellCmd, exportOnly, `C:\Users\Zoë O'Brien (Work)\PROGRA~1\.kube\devdesk-dev.yaml`,
			`set "KUBECONFIG=C:\Users\Zoë O'Brien (Work)\PROGRA~1\.kube\devdesk-dev.yaml"`},
		// Forward slashes are a drive path too.
		{"cmd only, forward slashes", shellCmd, exportOnly, `C:/Users/dev/.kube/devdesk-dev.yaml`,
			`set "KUBECONFIG=C:/Users/dev/.kube/devdesk-dev.yaml"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, verdict := shellLine(tc.shell, tc.variant, tc.path)
			if verdict != pathOK {
				t.Fatalf("the path was refused (verdict %d)", verdict)
			}
			if got != tc.want {
				t.Errorf("line =\n%s\nwant\n%s", got, tc.want)
			}
			if toolWord.MatchString(got) {
				t.Errorf("the line names the cluster tool: %s", got)
			}
		})
	}
}

// A POSIX shell keeps the lines it always had, and the refusal it always had, whatever the platform.
func TestAPOSIXShellKeepsItsLinesAndItsRefusals(t *testing.T) {
	got, verdict := shellLine(shellPOSIX, exportOnly, "/home/you/.kube/devdesk-dev.yaml")
	if verdict != pathOK || got != "export KUBECONFIG='/home/you/.kube/devdesk-dev.yaml'" {
		t.Errorf("only = %q (verdict %d)", got, verdict)
	}
	got, verdict = shellLine(shellPOSIX, exportAdd, "/home/you/.kube/devdesk-dev.yaml")
	if verdict != pathOK || got != `export KUBECONFIG="${KUBECONFIG:-$HOME/.kube/config}:"'/home/you/.kube/devdesk-dev.yaml'` {
		t.Errorf("add = %q (verdict %d)", got, verdict)
	}
	// A backslash and the separator of the list are refused for a POSIX shell, as before.
	for _, path := range []string{`/home/a\b/.kube/x.yaml`, "/home/a" + string(os.PathListSeparator) + "b/.kube/x.yaml", "/home/a\nb/.kube/x.yaml", ""} {
		if got, verdict := shellLine(shellPOSIX, exportOnly, path); verdict == pathOK || got != "" {
			t.Errorf("POSIX accepted %q: %q", path, got)
		}
	}
	if msg := refusalMessage(shellPOSIX, pathUnsafe); msg != msgExportUnsafe {
		t.Errorf("the POSIX refusal is %q, want %q", msg, msgExportUnsafe)
	}
}

// The shell is only a guess from the parent process, so one list of characters serves both shells: a line for
// either must be safe if it is pasted into the other (a cmd line into PowerShell runs $(...) inside its double
// quotes, a PowerShell line into cmd runs what follows an &). Every path below is refused for both shells.
func TestEveryHostilePathIsRefusedForBothShells(t *testing.T) {
	const profile = `C:\Users\%s\.kube\devdesk-dev.yaml`
	with := func(s string) string { return strings.Replace(profile, "%s", s, 1) }
	for _, tc := range []struct {
		name string
		path string
		want pathVerdict
	}{
		{"command substitution", with("a$(calc)"), pathUnsafe},
		{"dollar", with("a$b"), pathUnsafe},
		{"backtick", with("a`b"), pathUnsafe},
		{"ampersand", with("a&calc"), pathUnsafe},
		{"pipe", with("a|b"), pathUnsafe},
		{"less than", with("a<b"), pathUnsafe},
		{"greater than", with("a>b"), pathUnsafe},
		{"double quote", with(`a"b`), pathUnsafe},
		{"percent", with("a%PATH%"), pathUnsafe},
		{"exclamation mark", with("a!x!"), pathUnsafe},
		{"caret", with("a^b"), pathUnsafe},
		{"semicolon", with("a;b"), pathUnsafe},
		{"left single quote", with("a\u2018b"), pathUnsafe},
		{"right single quote", with("a\u2019b"), pathUnsafe},
		{"low single quote", with("a\u201ab"), pathUnsafe},
		{"reversed single quote", with("a\u201bb"), pathUnsafe},
		{"left double quote", with("a\u201cb"), pathUnsafe},
		{"right double quote", with("a\u201db"), pathUnsafe},
		{"low double quote", with("a\u201eb"), pathUnsafe},
		{"reversed double quote", with("a\u201fb"), pathUnsafe},
		{"new line", with("a\nb"), pathUnsafe},
		{"carriage return", with("a\rb"), pathUnsafe},
		{"escape", with("a\x1bb"), pathUnsafe},
		{"next line", with("a\u0085b"), pathUnsafe},
		{"bidirectional override", with("a\u202eb"), pathUnsafe},
		{"zero width space", with("a\u200bb"), pathUnsafe},
		{"line separator", with("a\u2028b"), pathUnsafe},
		{"paragraph separator", with("a\u2029b"), pathUnsafe},
		{"no-break space", with("a\u00a0b"), pathUnsafe},
		{"ideographic space", with("a\u3000b"), pathUnsafe},
		{"en space", with("a\u2002b"), pathUnsafe},
		{"Hangul filler", with("a\u3164b"), pathUnsafe},
		{"Hangul choseong filler", with("a\u115fb"), pathUnsafe},
		{"Hangul jungseong filler", with("a\u1160b"), pathUnsafe},
		{"halfwidth Hangul filler", with("a\uffa0b"), pathUnsafe},
		{"variation selector", with("a\ufe0fb"), pathUnsafe},
		{"variation selector supplement", with("a\U000e0100b"), pathUnsafe},
		{"default ignorable code point", with("a\u034fb"), pathUnsafe},
		{"not UTF-8", with("a\xffb"), pathUnsafe},
		{"UNC", `\\srv\share\x`, pathNetwork},
		{"extended length", `\\?\C:\x`, pathNetwork},
		{"device path", `\\.\C:\x`, pathNetwork},
		{"UNC with forward slashes", `//srv/share/x`, pathNetwork},
		{"NT path", `\??\C:\x`, pathGeneric},
		{"drive relative", `C:x`, pathGeneric},
		{"relative", `.kube\x.yaml`, pathGeneric},
		{"rooted without a drive", `\Users\dev\x.yaml`, pathGeneric},
		{"POSIX path", "/home/you/x.yaml", pathGeneric},
		{"empty", "", pathGeneric},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := windowsPathVerdict(tc.path); got != tc.want {
				t.Errorf("verdict = %d, want %d", got, tc.want)
			}
			for _, shell := range []shellKind{shellPowerShell, shellCmd} {
				for _, variant := range []exportVariant{exportAdd, exportOnly} {
					if line, verdict := shellLine(shell, variant, tc.path); verdict != tc.want || line != "" {
						t.Errorf("shell %v variant %v: line %q verdict %d, want no line and %d", shell, variant, line, verdict, tc.want)
					}
				}
			}
		})
	}
}

// What is legitimate in a profile folder is accepted by both shells, and the lines hold it as it is.
func TestALegitimatePathIsAcceptedForBothShells(t *testing.T) {
	for _, path := range []string{
		`C:\Users\Zoë O'Brien\.kube\devdesk-dev.yaml`,
		`C:\Users\John (Work)\.kube\devdesk-dev.yaml`,
		`C:\PROGRA~1\x\.kube\devdesk-dev.yaml`,
		`C:\Users\O'Brien\.kube\devdesk-dev.yaml`,
		`d:\Users\dev\x.yaml`,
		`C:/Users/dev/x.yaml`,
		`C:\Users\a:b\x.yaml`,
		`C:\Users\日本語\x.yaml`,
		`C:\Users\a b\x.yaml`,
	} {
		for _, shell := range []shellKind{shellPowerShell, shellCmd} {
			if got := windowsPathVerdict(path); got != pathOK {
				t.Errorf("%q refused (verdict %d)", path, got)
			}
			if line, verdict := shellLine(shell, exportOnly, path); verdict != pathOK || !strings.Contains(line, strings.ReplaceAll(path, "'", map[shellKind]string{shellPowerShell: "''", shellCmd: "'"}[shell])) {
				t.Errorf("shell %v: line %q verdict %d for %q", shell, line, verdict, path)
			}
		}
	}
}

func TestTheRefusalNamesNeitherThePathNorTheCharactersNorTheTool(t *testing.T) {
	for _, tc := range []struct {
		shell   shellKind
		verdict pathVerdict
		want    string
	}{
		{shellCmd, pathUnsafe, "Not copied: the kubeconfig path has a character unsafe in Windows shells"},
		{shellPowerShell, pathUnsafe, "Not copied: the kubeconfig path has a character unsafe in Windows shells"},
		{shellCmd, pathNetwork, "Not copied: the kubeconfig path is a network or extended-length path"},
		{shellPowerShell, pathNetwork, "Not copied: the kubeconfig path is a network or extended-length path"},
		{shellCmd, pathGeneric, msgExportUnsafe},
		{shellPowerShell, pathGeneric, msgExportUnsafe},
	} {
		got := refusalMessage(tc.shell, tc.verdict)
		if got != tc.want {
			t.Errorf("refusalMessage(%v, %d) = %q, want %q", tc.shell, tc.verdict, got, tc.want)
		}
		if w := theme.StringWidth(got); w > 78 {
			t.Errorf("%q is %d cells wide, the footer holds 78", got, w)
		}
		if toolWord.MatchString(got) || strings.ContainsAny(got, `%^!;"\`) {
			t.Errorf("%q names the tool or lists characters", got)
		}
	}
}

func TestTheShellIsReadFromTheNameOfTheParentProgram(t *testing.T) {
	for image, want := range map[string]shellKind{
		"pwsh.exe":                    shellPowerShell,
		"powershell.exe":              shellPowerShell,
		"PowerShell.EXE":              shellPowerShell,
		`C:\Windows\System32\cmd.exe`: shellCmd,
		"cmd.exe":                     shellCmd,
		"CMD.EXE":                     shellCmd,
		`C:\Program Files\x\pwsh.exe`: shellPowerShell,
		// The terminal hosts, the Unix shells and the other programs that can start DevDesk.
		"WindowsTerminal.exe": shellUnknown,
		"bash.exe":            shellUnknown,
		"mintty.exe":          shellUnknown,
		"wsl.exe":             shellUnknown,
		"powershell_ise.exe":  shellUnknown,
		"conhost.exe":         shellUnknown,
		"explorer.exe":        shellUnknown,
		"code.exe":            shellUnknown,
		"python.exe":          shellUnknown,
		// A name that only looks like one.
		"cmd":                        shellUnknown,
		"pwsh":                       shellUnknown,
		"notcmd.exe":                 shellUnknown,
		"cmd.exe.bak":                shellUnknown,
		"pwsh-preview.exe":           shellUnknown,
		"cmd.exe ":                   shellUnknown,
		"powershell.exe\x00pwsh.exe": shellUnknown,
		"":                           shellUnknown,
	} {
		if got := shellOfImage(image); got != want {
			t.Errorf("shellOfImage(%q) = %v, want %v", image, got, want)
		}
	}
}

func TestTheFooterNamesTheShellInsteadOfYourTerminal(t *testing.T) {
	for shell, want := range map[shellKind]string{
		shellPOSIX:      "your terminal",
		shellPowerShell: "PowerShell",
		shellCmd:        "cmd",
		shellUnknown:    "your terminal",
	} {
		if got := shell.where(); got != want {
			t.Errorf("where(%v) = %q, want %q", shell, got, want)
		}
	}
}

// Off Windows nothing is deduced: whatever the parent was, the shell is POSIX.
func TestOffWindowsTheShellIsAlwaysPOSIX(t *testing.T) {
	for _, goos := range []string{"linux", "darwin", "freebsd"} {
		for _, parent := range []shellKind{shellUnknown, shellPowerShell, shellCmd} {
			useShell(t, goos, parent)
			if got := exportShell(); got != shellPOSIX {
				t.Errorf("on %s with parent %v the shell is %v, want POSIX", goos, parent, got)
			}
		}
	}
	useShell(t, "windows", shellCmd)
	if got := exportShell(); got != shellCmd {
		t.Errorf("on windows with a cmd parent the shell is %v", got)
	}
}
