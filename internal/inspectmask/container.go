package inspectmask

import (
	"strings"

	"github.com/anthnel/devdesk/internal/secretenv"
)

// Container replaces the value of every sensitive variable of Config.Env, and of the -e and
// --env options of Config.CreateCommand, in the output of `docker inspect` or `podman inspect`
// of a container, and returns how many it replaced (OC-13).
//
// CreateCommand is the argv of the `podman run` that made the container, so a value given with
// -e is there as well as in Env. The elements masked are the one after `-e` or `--env`, and the
// glued forms `--env=NAME=VALUE` and `-eNAME=VALUE`; `--env-file` and its path are left alone,
// a path is not a value. Everything else in the array (the image, the names, the other
// options) is untouched. An argument of the container's own command that looks like
// `-e NAME=VALUE` is masked too: a false positive hides a harmless value. Cmd, the labels and
// everything else are out of scope (OC-37 for the logs).
func Container(raw []byte, matcher *secretenv.Matcher) ([]byte, int, error) {
	return Walk(raw, func(stack []Frame, text string, isString bool) (string, int) {
		array := inConfigArray(stack)
		if array == "" {
			return "", 0
		}
		return containerElement(array, &stack[len(stack)-1], text, isString, matcher)
	})
}

// inConfigArray says which of the two arrays of a container's Config the token being read is an
// element of: "Env", "CreateCommand", or "" for anywhere else. The array is held under that key
// of the object held under "Config", whose own parent is the top-level array (or the document
// itself).
func inConfigArray(stack []Frame) string {
	n := len(stack)
	if n != 3 && n != 4 {
		return ""
	}
	if n == 4 && stack[0].Object {
		return ""
	}
	if stack[n-1].Object || !stack[n-2].Object || !stack[n-3].Object || stack[n-3].Key != "Config" {
		return ""
	}
	switch stack[n-2].Key {
	case "Env", "CreateCommand":
		return stack[n-2].Key
	}
	return ""
}

// containerElement handles one element of Config.Env or Config.CreateCommand.
func containerElement(array string, frame *Frame, text string, isString bool, matcher *secretenv.Matcher) (string, int) {
	if array == "Env" {
		if !isString {
			return "", 0
		}
		return maskEntry("", text, matcher)
	}
	// CreateCommand: the element after a bare -e or --env is the entry itself, the glued forms
	// carry it after their option, and nothing else is one.
	afterFlag := frame.afterFlag
	frame.afterFlag = false
	if !isString {
		return "", 0
	}
	switch {
	case afterFlag:
		return maskEntry("", text, matcher)
	case text == "-e" || text == "--env":
		frame.afterFlag = true
	case strings.HasPrefix(text, "--env="):
		return maskEntry("--env=", strings.TrimPrefix(text, "--env="), matcher)
	case strings.HasPrefix(text, "-e") && !strings.HasPrefix(text, "--"):
		return maskEntry("-e", strings.TrimPrefix(text, "-e"), matcher)
	}
	return "", 0
}
