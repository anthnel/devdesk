package clusters

import (
	"os"
	"strings"
	"testing"
)

// The line "Add to KUBECONFIG" copies:
//
//	export KUBECONFIG="${KUBECONFIG:-$HOME/.kube/config}:"'<path>'
//
// The double-quoted half is read by the user's shell on purpose (the list in force, or the default kubectl
// reads when the variable is empty or unset); the path is the single-quoted half and is never read by it.
// The line is the same as the one "Use this cluster only" copies for what it refuses and for how it quotes.

// shellSafePaths are paths a POSIX shell can be given: every character it reads inside double quotes,
// after a dollar or as an operator is in one of them.
var shellSafePaths = []string{
	"/home/u/.kube/devdesk-dev.yaml",
	"/home/a b/.kube/x",
	"/home/o'neil/.kube/x",
	"/home/''/x",
	"/home/$HOME/x",
	"/home/$(touch pwned)/x",
	"/home/`touch pwned`/x",
	`/home/"x"/y`,
	"/home/a" + notTheListSeparator() + "b&c|d>e<f/y",
	"/home/*?[a]~!/y",
	"/home/josé/日本/y",
	"/home/${KUBECONFIG}/x",
}

// notTheListSeparator is a character a shell reads that is not the separator of KUBECONFIG on this platform:
// ';' where the separator is ':' and ':' where it is ';'.
func notTheListSeparator() string {
	if os.PathListSeparator == ';' {
		return ":"
	}
	return ";"
}

// unsafePaths are paths neither line may carry: a control or format character, a line or paragraph
// separator, bytes that are not UTF-8, the separator of the KUBECONFIG list and a backslash.
var unsafePaths = []struct{ name, path string }{
	{"an empty path", ""},
	{"bytes that are not UTF-8", "/home/a\xffb/.kube/x"},
	{"a new line", "/home/a\nb/.kube/x"},
	{"a carriage return", "/home/a\rb/.kube/x"},
	{"an escape", "/home/\x1b[31m/.kube/x"},
	{"a NUL", "/home/a\x00b/.kube/x"},
	{"a DEL", "/home/a\x7fb/.kube/x"},
	{"a C1 control", "/home/a\u0085b/.kube/x"},
	{"a bidirectional override", "/home/\u202eb/.kube/x"},
	{"a zero width space", "/home/a\u200bb/.kube/x"},
	{"a line separator", "/home/a\u2028b/.kube/x"},
	{"a paragraph separator", "/home/a\u2029b/.kube/x"},
	// KUBECONFIG is a list: kubectl would read "/home/a" and then the relative path "b/.kube/x".
	{"the path list separator", "/home/a" + string(os.PathListSeparator) + "b/.kube/devdesk-dev.yaml"},
	// Fish reads \' and \\ between apostrophes, so the POSIX quoting no longer protects the path.
	{"a backslash before an apostrophe", `/home/x\'; echo PWNED; #/.kube/x`},
	{"a backslash", `/home/a\b/.kube/x`},
	{"a trailing backslash", `/home/a\`},
	{"two backslashes", `/home/a\\b/.kube/x`},
}

// quoteForShell is the half of the line the shell never reads: the path between apostrophes, an apostrophe
// inside it closed, escaped and reopened.
func quoteForShell(path string) string {
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

func TestAddLineAppendsThePathToTheListInForce(t *testing.T) {
	for _, tc := range []struct{ name, path, want string }{
		{"a plain path", "/home/u/.kube/devdesk-dev.yaml",
			`export KUBECONFIG="${KUBECONFIG:-$HOME/.kube/config}:"'/home/u/.kube/devdesk-dev.yaml'`},
		{"a space", "/home/a b/.kube/devdesk-dev.yaml",
			`export KUBECONFIG="${KUBECONFIG:-$HOME/.kube/config}:"'/home/a b/.kube/devdesk-dev.yaml'`},
		// The apostrophe is closed, escaped and reopened inside the single-quoted half only.
		{"an apostrophe", "/home/o'neil/.kube/devdesk-dev.yaml",
			`export KUBECONFIG="${KUBECONFIG:-$HOME/.kube/config}:"'/home/o'\''neil/.kube/devdesk-dev.yaml'`},
		{"two apostrophes in a row", "/home/''/x",
			`export KUBECONFIG="${KUBECONFIG:-$HOME/.kube/config}:"'/home/'\'''\''/x'`},
		// Everything a shell reads stays in the single-quoted half, where it is read as text.
		{"a dollar", "/home/$HOME/.kube/x",
			`export KUBECONFIG="${KUBECONFIG:-$HOME/.kube/config}:"'/home/$HOME/.kube/x'`},
		{"a command substitution", "/home/$(touch pwned)/x",
			`export KUBECONFIG="${KUBECONFIG:-$HOME/.kube/config}:"'/home/$(touch pwned)/x'`},
		{"a backtick", "/home/`touch pwned`/x",
			"export KUBECONFIG=\"${KUBECONFIG:-$HOME/.kube/config}:\"'/home/`touch pwned`/x'"},
		{"a double quote", `/home/"x"/y`,
			`export KUBECONFIG="${KUBECONFIG:-$HOME/.kube/config}:"'/home/"x"/y'`},
		{"a bracketed variable", "/home/${KUBECONFIG}/x",
			`export KUBECONFIG="${KUBECONFIG:-$HOME/.kube/config}:"'/home/${KUBECONFIG}/x'`},
		{"letters that are not ASCII", "/home/josé/日本/y",
			`export KUBECONFIG="${KUBECONFIG:-$HOME/.kube/config}:"'/home/josé/日本/y'`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := addLine(tc.path)
			if !ok {
				t.Fatalf("addLine(%q) refused a path a shell can be given", tc.path)
			}
			if got != tc.want {
				t.Errorf("addLine(%q) =\n  %s\nwant\n  %s", tc.path, got, tc.want)
			}
		})
	}
}

// The path is quoted the same way in both lines: what follows the expanded half of the one is what follows
// the name of the variable in the other.
func TestAddLineQuotesThePathAsExportLineDoes(t *testing.T) {
	for _, path := range shellSafePaths {
		add, ok := addLine(path)
		if !ok {
			t.Errorf("addLine(%q) refused a path a shell can be given", path)
			continue
		}
		only, ok := exportLine(path)
		if !ok {
			t.Errorf("exportLine(%q) refused a path a shell can be given", path)
			continue
		}
		quoted := strings.TrimPrefix(only, "export KUBECONFIG=")
		if quoted != quoteForShell(path) {
			t.Errorf("exportLine(%q) quotes the path as %s, want %s", path, quoted, quoteForShell(path))
		}
		if !strings.HasSuffix(add, quoted) || !strings.HasPrefix(add, addPrefix) {
			t.Errorf("addLine(%q) = %s: want %s followed by %s", path, add, addPrefix, quoted)
		}
		if strings.Count(add, "\n") != 0 {
			t.Errorf("addLine(%q) is more than one line", path)
		}
	}
}

func TestAddLineRefusesWhatExportLineRefuses(t *testing.T) {
	for _, tc := range unsafePaths {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := addLine(tc.path)
			if ok || got != "" {
				t.Errorf("addLine(%q) = %q, %v: a path that cannot be pasted safely must be refused with no text to copy", tc.path, got, ok)
			}
		})
	}
}

// Both lines accept and refuse the same paths: the rule is one, whatever the line.
func TestBothLinesAcceptAndRefuseTheSamePaths(t *testing.T) {
	paths := append([]string(nil), shellSafePaths...)
	for _, tc := range unsafePaths {
		paths = append(paths, tc.path)
	}
	for _, path := range paths {
		_, addOK := addLine(path)
		_, onlyOK := exportLine(path)
		if addOK != onlyOK {
			t.Errorf("for %q addLine says %v and exportLine says %v: the two lines share one rule", path, addOK, onlyOK)
		}
	}
}

// Nothing of the path reaches the half the shell expands: the expanded half is the same constant for every
// path (a path that is spliced into it would be read by the shell).
func TestTheExpandedHalfOfTheAddLineDoesNotDependOnThePath(t *testing.T) {
	for _, path := range shellSafePaths {
		add, ok := addLine(path)
		if !ok {
			continue
		}
		head, _, found := strings.Cut(add, `:"'`)
		if !found || head+`:"` != addPrefix {
			t.Errorf("addLine(%q) = %s: the part the shell expands is %q, want %q", path, add, head+`:"`, addPrefix)
		}
	}
}
