package clusters

import (
	"path"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The shell `Y` writes its line for. Off Windows it is always a POSIX shell and nothing here changes what
// `Y` copies. On native Windows there is no `export`: the line is PowerShell or cmd, and the shell is
// deduced from the program that started DevDesk, never set by the user and never persisted. A parent that is
// neither (a terminal host, a Unix shell, a script, a program that is gone or that cannot be read) is
// "unknown": `Y` asks which shell first, with no default line and no refusal.

// shellKind is the shell a line is written for. The zero value is POSIX, so a message or a target built
// without one keeps the behavior it had before native Windows.
type shellKind int

const (
	shellPOSIX shellKind = iota
	shellPowerShell
	shellCmd
	shellUnknown // Windows only: the parent is not a shell DevDesk knows
)

// exportGOOS is the platform `Y` writes for, a variable so a test can stand on another one.
var exportGOOS = runtime.GOOS

// parentShell is what the program that started DevDesk was. It is read once, when the process starts, by the
// Windows file of this package (never in Update, Rule 110) and stays unknown everywhere else, where it is not
// used.
var parentShell = shellUnknown

// exportShell is the shell `Y` writes for on this machine: POSIX off Windows, the parent's on Windows.
func exportShell() shellKind {
	if exportGOOS != "windows" {
		return shellPOSIX
	}
	return parentShell
}

// shellOfImage reads the file name of a program as a shell: pwsh.exe and powershell.exe are PowerShell,
// cmd.exe is cmd, anything else is unknown. The directory is not read: a name is all the process snapshot
// gives, and the answer is only a suggestion the user can see in the message of the choice.
func shellOfImage(image string) shellKind {
	name := strings.ToLower(path.Base(strings.ReplaceAll(image, `\`, "/")))
	switch name {
	case "pwsh.exe", "powershell.exe":
		return shellPowerShell
	case "cmd.exe":
		return shellCmd
	}
	return shellUnknown
}

// where is how the footer names the place to paste the line.
func (s shellKind) where() string {
	switch s {
	case shellPowerShell:
		return "PowerShell"
	case shellCmd:
		return "cmd"
	}
	return "your terminal"
}

// pathVerdict says why a path cannot be pasted, or that it can.
type pathVerdict int

const (
	pathOK      pathVerdict = iota
	pathUnsafe              // a character the shell would read, or that would hide what is pasted
	pathNetwork             // a network or extended-length path
	pathGeneric             // not an absolute path, or nothing to write: no more precise sentence
)

// Sentences of a refused path. None holds the path, the cluster tool or the list of characters: the help
// says which characters, and the footer only says that one is there. The one list of characters is common to
// both Windows shells, so the sentence does not name one.
const (
	msgNotCopiedNetwork = "Not copied: the kubeconfig path is a network or extended-length path"
	msgNotCopiedUnsafe  = "Not copied: the kubeconfig path has a character unsafe in Windows shells"
)

// refusalMessage is the Warn a refused path gets. A POSIX shell keeps its one sentence.
func refusalMessage(shell shellKind, v pathVerdict) string {
	switch {
	case shell != shellPowerShell && shell != shellCmd:
		return msgExportUnsafe
	case v == pathNetwork:
		return msgNotCopiedNetwork
	case v == pathUnsafe:
		return msgNotCopiedUnsafe
	}
	return msgExportUnsafe
}

// windowsShellSpecials are the characters of the one list both Windows shells refuse. The shell is only a
// guess from the parent process, so a line must be safe in the other one too (a cmd line pasted into
// PowerShell runs $(...) inside its double quotes; a PowerShell line pasted into cmd runs what follows an &):
//   - % ^ ! " : cmd's expansion, escape, delayed expansion and the quote that closes its quoting;
//   - & | < > : cmd's operators, live as soon as the quoting is not cmd's;
//   - $ and the backtick : what PowerShell expands inside double quotes;
//   - ; : the separator of the KUBECONFIG list on Windows, and a statement separator.
const windowsShellSpecials = "%^!\"&|<>$`;"

// windowsPathVerdict judges a path for pasting into PowerShell or cmd, with one list for both. Every refusal
// is a way for the pasted line to do something else than set the variable to this path:
//   - the characters of windowsShellSpecials;
//   - a control character (a new line would run the next command), a format or line-separator character (a
//     bidirectional mark reorders what the user reads), bytes that are not UTF-8, and what hides in a name
//     without showing: a space other than U+0020, a default-ignorable code point, the Hangul fillers, a
//     variation selector;
//   - the typographic quotes U+2018 to U+201F, which PowerShell reads as quotes;
//   - a network (UNC) or extended-length (\\?\) path, which the shells and kubectl do not read alike;
//   - a path that is not a drive letter followed by a separator (a relative path would be read from the working
//     directory of the terminal).
//
// A backslash, the drive letter, a space, a straight apostrophe (written twice by the PowerShell lines),
// parentheses, an accent and a short 8.3 name are never refused. The rules of a POSIX shell are quotedPath's
// and do not change.
func windowsPathVerdict(p string) pathVerdict {
	switch {
	case p == "":
		return pathGeneric
	case !utf8.ValidString(p):
		return pathUnsafe
	case len(p) >= 2 && isWindowsSeparator(p[0]) && isWindowsSeparator(p[1]):
		return pathNetwork
	case len(p) < 3 || !isASCIILetter(p[0]) || p[1] != ':' || !isWindowsSeparator(p[2]):
		return pathGeneric
	}
	for _, r := range p {
		if isUnsafeInWindowsShells(r) {
			return pathUnsafe
		}
	}
	return pathOK
}

// isUnsafeInWindowsShells reports whether a character of a path is refused for both Windows shells.
func isUnsafeInWindowsShells(r rune) bool {
	switch {
	case strings.ContainsRune(windowsShellSpecials, r):
		return true
	case unicode.IsControl(r), unicode.Is(unicode.Cf, r), unicode.Is(unicode.Zl, r), unicode.Is(unicode.Zp, r):
		return true
	case unicode.Is(unicode.Zs, r) && r != ' ':
		return true
	case unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r):
		return true
	case r >= '\u2018' && r <= '\u201F':
		return true
	case r == '\u3164', r == '\u115F', r == '\u1160', r == '\uFFA0':
		return true
	case r >= '\uFE00' && r <= '\uFE0F', r >= 0xE0100 && r <= 0xE01EF:
		return true
	}
	return false
}

func isWindowsSeparator(b byte) bool { return b == '\\' || b == '/' }

func isASCIILetter(b byte) bool { return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' }

// powerShellOnlyLine is the line "Use this cluster only" copies for PowerShell: the list becomes this cluster.
// The path is between apostrophes, where PowerShell expands nothing, and an apostrophe is written twice.
func powerShellOnlyLine(p string) string {
	return "$env:KUBECONFIG = '" + strings.ReplaceAll(p, "'", "''") + "'"
}

// powerShellAddLine is the line "Add to KUBECONFIG" copies for PowerShell: the cluster goes after the list in
// force, or after the default kubectl reads when the variable is empty or unset (an empty value is false, so
// it falls back as well). PowerShell 5.1 has no ??, hence the if. The USERPROFILE half is expanded by
// PowerShell on purpose; the path is the apostrophe half and is never expanded.
func powerShellAddLine(p string) string {
	return `$env:KUBECONFIG = $(if ($env:KUBECONFIG) { $env:KUBECONFIG } else { "$env:USERPROFILE\.kube\config" }) + ';' + '` +
		strings.ReplaceAll(p, "'", "''") + "'"
}

// cmdOnlyLine is the line "Use this cluster only" copies for cmd. The quotes around the whole assignment
// protect a space, &, |, < and > in the path; the characters they do not protect are refused.
func cmdOnlyLine(p string) string { return `set "KUBECONFIG=` + p + `"` }

// cmdAddLine is the line "Add to KUBECONFIG" copies for cmd. cmd leaves %X% as it is when X is not defined,
// so `if defined` chooses the default kubectl reads. %KUBECONFIG% is expanded when the line is read, which is
// the limit the help states: a value that already holds a double quote breaks the line.
func cmdAddLine(p string) string {
	return `if defined KUBECONFIG (set "KUBECONFIG=%KUBECONFIG%;` + p + `") else (set "KUBECONFIG=%USERPROFILE%\.kube\config;` + p + `")`
}

// shellLine is the line of a variant for a shell and the verdict on the path. A POSIX shell goes through
// quotedPath (exportLine, addLine) unchanged; its only refusal is the generic one.
func shellLine(shell shellKind, v exportVariant, p string) (string, pathVerdict) {
	if shell == shellPowerShell || shell == shellCmd {
		if verdict := windowsPathVerdict(p); verdict != pathOK {
			return "", verdict
		}
		switch {
		case shell == shellPowerShell && v == exportOnly:
			return powerShellOnlyLine(p), pathOK
		case shell == shellPowerShell:
			return powerShellAddLine(p), pathOK
		case v == exportOnly:
			return cmdOnlyLine(p), pathOK
		}
		return cmdAddLine(p), pathOK
	}
	build := addLine
	if v == exportOnly {
		build = exportLine
	}
	line, ok := build(p)
	if !ok {
		return "", pathGeneric
	}
	return line, pathOK
}
