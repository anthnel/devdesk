package inspectmask

import (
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
			masked, n := command(text, matcher)
			if n == 0 {
				return "", 0
			}
			return masked, n
		}
		return "", 0
	})
}

// imageSpot says what the string being read is in an image's inspect.
type imageSpot int

const (
	imageOther       imageSpot = iota // anything the masking does not read
	imageEnv                          // an element of Config.Env or ContainerConfig.Env
	imageInstruction                  // text that repeats an instruction of the build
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
		return imageInstruction
	}
	return imageOther
}
