package kind

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/anthnel/devdesk/internal/cluster"
)

// A creation prints its progress on stderr, one line per step and per change of state:
//
//	 • Ensuring node image (kindest/node:v1.37.0) <emoji>  ...     started
//	 ✓ Ensuring node image (kindest/node:v1.37.0) <emoji>          done
//	 ✗ Starting control-plane <emoji>                              failed
//
// The text of a step is read between the mark and the first " (" or the first non-ASCII rune
// (the emoji, which changes between two versions of the tool, and the `≤` of the wait): the emoji
// is never read. Nothing in production calls the progress callback of Create until the streamed
// reading of stderr (OC-76a) is delivered: stderr is read at the end, so these are pure
// functions of text, tested as such.

// stepLine is one line of progress.
type stepLine struct {
	Text string // between the mark and " (" or the first non-ASCII rune, trimmed
	Mark rune   // '•' started, '✓' done, '✗' failed
}

// stepMarks are the three marks of a line of progress.
const stepMarks = "•✓✗"

// parseStepLine reads a line of progress: once trimmed, one of the three marks, a space, then a
// text. Anything else is not one.
func parseStepLine(line string) (stepLine, bool) {
	line = strings.TrimSpace(line)
	mark, size := utf8.DecodeRuneInString(line)
	if !strings.ContainsRune(stepMarks, mark) {
		return stepLine{}, false
	}
	text, found := strings.CutPrefix(line[size:], " ")
	if !found {
		return stepLine{}, false
	}
	if i := strings.Index(text, " ("); i >= 0 {
		text = text[:i]
	}
	if i := strings.IndexFunc(text, func(r rune) bool { return r > unicode.MaxASCII }); i >= 0 {
		text = text[:i]
	}
	if text = strings.TrimSpace(text); text == "" {
		return stepLine{}, false
	}
	return stepLine{Text: text, Mark: mark}, true
}

// stepTable maps the text of a step to the step DevDesk reports. Only measured texts are here
// (measurement section 1, probe sections 5 and 10); the step of the workers was never measured and
// is ignored like any text the table does not know.
var stepTable = map[string]cluster.Step{
	"Ensuring node image":                    cluster.StepPreparingImage,
	"Preparing nodes":                        cluster.StepPreparingImage,
	"Configuring the external load balancer": cluster.StepPreparingImage,
	"Writing configuration":                  cluster.StepPreparingImage,
	"Starting control-plane":                 cluster.StepStartingControlPlane,
	"Installing CNI":                         cluster.StepInstallingNetwork,
	"Installing StorageClass":                cluster.StepInstallingNetwork,
	"Waiting":                                cluster.StepWaiting,
}

// stepOf is the step a text stands for. A text the table does not know is no step, never a guess.
func stepOf(text string) (cluster.Step, bool) {
	step, ok := stepTable[text]
	return step, ok
}

// stepsIn is the steps a stderr reports, in order, a step that repeats at once (its start, its end
// or its failure) counted once.
func stepsIn(stderr []byte) []cluster.Step {
	var steps []cluster.Step
	for _, line := range stderrLines(stderr) {
		parsed, ok := parseStepLine(line)
		if !ok {
			continue
		}
		step, ok := stepOf(parsed.Text)
		if !ok || (len(steps) > 0 && steps[len(steps)-1] == step) {
			continue
		}
		steps = append(steps, step)
	}
	return steps
}
