package inspectmask

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/anthnel/devdesk/internal/secretenv"
)

// CommandMasker hides the sensitive values an instruction of a build assigns (ENV, ARG, the
// `|N NAME=value` prefix of a RUN) and returns the instruction and how many values it hid. The
// rules are those of the layers of an image (OC-41), which live with that view.
type CommandMasker func(command string, matcher *secretenv.Matcher) (string, int)

// Image replaces, in the output of `docker image inspect` or `podman image inspect`, the value of
// every sensitive variable of Config.Env and of ContainerConfig.Env (the classic image store of
// Docker keeps the build container's configuration there), and, with command, the instructions
// of the build the document repeats: History[].created_by (Podman), ContainerConfig.Cmd (the
// last `#(nop) ENV ...` of the classic builder) and Config.OnBuild. It returns how many values it
// hid (OC-42).
//
// Config.Cmd, Config.Entrypoint and the labels are out of scope, like the labels and the Cmd of
// a container's inspect (OC-13): a label or an argument of a command can carry a value, and
// nothing says which. The same limit as the layers holds for the instructions: only the
// assignments of ENV, ARG and the `|N` prefix are read, never the text of a RUN.
func Image(raw []byte, matcher *secretenv.Matcher, command CommandMasker) ([]byte, int, error) {
	return Walk(raw, func(stack []Frame, text string, isString bool) (string, int) {
		if !isString {
			return "", 0
		}
		switch imageString(stack) {
		case imageEnv:
			return maskEntry("", text, matcher)
		case imageInstruction:
			return maskInstruction(text, matcher, command)
		case imageArgv:
			return maskArgvElement(&stack[len(stack)-1], text, matcher, command)
		}
		return "", 0
	})
}

// imageSpot says what the string being read is in an image's inspect.
type imageSpot int

const (
	imageOther       imageSpot = iota // anything the masking does not read
	imageEnv                          // an element of Config.Env or ContainerConfig.Env
	imageInstruction                  // text that repeats an instruction of the build, whole
	imageArgv                         // one element of an argv that repeats an instruction (ContainerConfig.Cmd)
)

// imageString classifies the string being read. The image is the object of the top-level array
// (or the document itself), and every place read is two levels under it: an element of an array
// held by a section object (Config.Env), or the created_by of an entry of History.
func imageString(stack []Frame) imageSpot {
	if len(stack) > 0 && !stack[0].Object {
		stack = stack[1:]
	}
	if len(stack) != 3 || !stack[0].Object {
		return imageOther
	}
	image, middle, leaf := stack[0], stack[1], stack[2]
	if image.Key == "History" {
		if !middle.Object && leaf.Object && leaf.Key == "created_by" {
			return imageInstruction
		}
		return imageOther
	}
	if !middle.Object || leaf.Object {
		return imageOther
	}
	switch {
	case (image.Key == "Config" || image.Key == "ContainerConfig") && middle.Key == "Env":
		return imageEnv
	case (image.Key == "Config" || image.Key == "ContainerConfig") && middle.Key == "OnBuild":
		return imageInstruction
	case image.Key == "ContainerConfig" && middle.Key == "Cmd":
		return imageArgv
	}
	return imageOther
}

// maskInstruction hides what the command masker finds in one whole instruction.
func maskInstruction(text string, matcher *secretenv.Matcher, command CommandMasker) (string, int) {
	masked, n := command(text, matcher)
	if n == 0 {
		return "", 0
	}
	return masked, n
}

// assignment is a NAME=VALUE element: a build argument or a variable on its own.
var assignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*=`)

// maskArgvElement handles one element of ContainerConfig.Cmd, the argv of the build container.
// The classic builder records a RUN with build arguments as the elements `|N`, N assignments,
// then the shell (`["|1","API_TOKEN=x","/bin/sh","-c","make"]`), so the array is read as a whole:
// the N elements after `|N` are NAME=VALUE entries whatever they look like, and an element that is
// a NAME=VALUE on its own is one too. A `|N` that announces more than what follows hides what
// follows: it fails closed. An element that is an instruction (`#(nop) ENV A=b`, or `ENV A=b`
// after a `#(nop) ` element) goes to the command masker.
func maskArgvElement(frame *Frame, text string, matcher *secretenv.Matcher, command CommandMasker) (string, int) {
	if frame.pending > 0 {
		frame.pending--
		return maskEntry("", text, matcher)
	}
	if n, ok := buildArgCount(text); ok {
		frame.pending = n
		return "", 0
	}
	if masked, n := maskInstruction(text, matcher, command); n > 0 {
		return masked, n
	}
	if assignment.MatchString(text) {
		return maskEntry("", text, matcher)
	}
	return "", 0
}

// buildArgCount reads the `|N` element that announces N build arguments. A count too large for
// an int is as large as can be: the elements that follow are all read.
func buildArgCount(text string) (int, bool) {
	digits, ok := strings.CutPrefix(text, "|")
	if !ok || digits == "" {
		return 0, false
	}
	for _, c := range digits {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(digits)
	if err != nil {
		return math.MaxInt, true
	}
	return n, n > 0
}
