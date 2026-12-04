//go:build unix

package clusters

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

// The line "Add to KUBECONFIG" copies, read back by real shells: the strongest proof that the half the shell
// expands is the half kubectl reads, and that the path stays text. A shell that is not on the machine skips
// its case.

// listsInForce are the values KUBECONFIG may hold in the shell the line is pasted into: unset, empty (kubectl
// reads its default for both) and a list, one of them with what a shell would read if it read it twice.
var listsInForce = []struct {
	name string
	env  []string // the entry that sets the variable, none when it is unset
	list string   // what the list in force is, "" for the default of kubectl
}{
	{"unset", nil, ""},
	{"empty", []string{"KUBECONFIG="}, ""},
	{"a list", []string{"KUBECONFIG=/a:/b"}, "/a:/b"},
	{"a list with what a shell reads", []string{"KUBECONFIG=/a b:/it's:/$HOME/$(touch pwned2):`x`"}, "/a b:/it's:/$HOME/$(touch pwned2):`x`"},
}

// homes are the values of $HOME in the shell: the half of the line the shell expands reads it as kubectl does,
// and nothing in it is read a second time.
var homes = []string{
	"/home/u",
	"/h o/$(touch pwned)",
	"/h'o/`touch pwned`",
	`/h"o/$HOME`,
}

// checkAddLineIn runs the line of every safe path against every list in force and every home, in shell.
func checkAddLineIn(t *testing.T, shell string) {
	t.Helper()
	if _, err := exec.LookPath(shell); err != nil {
		t.Skipf("no %s on this machine", shell)
	}
	for _, path := range shellSafePaths {
		line, ok := addLine(path)
		if !ok {
			t.Errorf("addLine(%q) refused a path a shell can be given", path)
			continue
		}
		for _, list := range listsInForce {
			for _, home := range homes {
				env := append([]string{"HOME=" + home}, list.env...)
				want := list.list
				if want == "" {
					want = home + "/.kube/config"
				}
				want += ":" + path
				if got := shellRuns(t, shell, env, line); got != want {
					t.Errorf("%s, KUBECONFIG %s, HOME %q: running %q leaves KUBECONFIG = %q, want %q",
						shell, list.name, home, line, got, want)
				}
			}
		}
	}
}

func TestTheAddLineIsReadBackByAShell(t *testing.T) { checkAddLineIn(t, "sh") }

func TestTheAddLineMeansTheSameInEveryPOSIXShell(t *testing.T) {
	for _, shell := range []string{"dash", "bash", "zsh", "ksh"} {
		t.Run(shell, func(t *testing.T) { checkAddLineIn(t, shell) })
	}
}

// Pasting the line twice changes nothing: kubectl reads the list without its duplicates, and the line only
// appends. What the test holds is that the second paste still reads as text, not as a different list shape.
func TestTheAddLineIsReadBackAfterItWasPastedTwice(t *testing.T) {
	line, ok := addLine("/home/u/.kube/devdesk-dev.yaml")
	if !ok {
		t.Fatal("addLine refused a plain path")
	}
	got := shellRuns(t, "sh", []string{"HOME=/home/u"}, line+"; "+line)
	want := "/home/u/.kube/config:/home/u/.kube/devdesk-dev.yaml:/home/u/.kube/devdesk-dev.yaml"
	if got != want {
		t.Errorf("a shell that runs the line twice reads KUBECONFIG = %q, want %q", got, want)
	}
}

// Fish reads ${ as an error and rejects the whole line before anything runs: the line fails and creates no
// file, whatever the path holds. The user page says so and gives the line to write by hand. Skipped where
// fish is not installed.
func TestTheAddLineRunsNothingInFish(t *testing.T) {
	line, ok := addLine("/home/o'neil/$(touch pwned)/.kube/devdesk-dev.yaml")
	if !ok {
		t.Fatal("addLine refused a path a shell can be given")
	}
	out, created, err := runInShell(t, "fish", []string{"HOME=/home/u"}, line)
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Errorf("fish ran %q without refusing it (error %v): the line must fail there, before anything runs", line, err)
	}
	if len(created) != 0 {
		t.Errorf("fish created %v: a command ran", created)
	}
	if strings.Contains(out, ".kube") {
		t.Errorf("fish set KUBECONFIG although the line is not fish's: %q", out)
	}
}
