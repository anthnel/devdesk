package gitview

import (
	"errors"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-31 (DEVDESK-923), criterion 6 [P], the half that builds on every platform: how a stage reads a failure on a path that
// is too long. NO text here is a measurement. The Windows probe (stage_probe_windows_test.go) has not run: what git for
// Windows prints for `add` of such a path is the open point of the story, and these two wordings are DERIVED, from the
// message of the C library of each platform for ENAMETOOLONG (`Filename too long` for the one of Windows, `File name too
// long` for the one of Linux) that git prints after `error: open("<path>"):`, the form of git's own `error: open(...)` line
// for a file it cannot read. They stay out of the dated table (measured_stage_test.go): when the probe has run, the text it
// observed replaces them here and goes into the note. Until then the sentence of the criterion (readable, naming the file,
// no partial staging) is tested on a failure worded like these.

const deepFile = "deep/dddddddddddddddddddddddddddddddddddddddd/dddddddddddddddddddddddddddddddddddddddd/dddddddddddddddddddddddddddddddddddddddd/dddddddddddddddddddddddddddddddddddddddd/file.txt"

func TestAPathThatIsTooLongIsReadInTheWordingOfEachPlatform(t *testing.T) {
	for _, wording := range []string{"Filename too long", "File name too long"} {
		t.Run(wording, func(t *testing.T) {
			stderr := "error: open(\"" + deepFile + "\"): " + wording + "\nerror: unable to index file '" + deepFile + "'\nfatal: adding files failed\n"
			orig := &gitexec.ExitError{Sub: "add", Code: 128, Detail: stderr}
			got := classifyStage(keymap.ActStage, gitexec.Result{Stderr: stderr}, orig)
			var refusal *refusalError
			if !errors.As(got, &refusal) {
				t.Fatalf("classifyStage returned %T (%v), want a refusal of the registry", got, got)
			}
			if refusal.refusal.Code != gitgraph.CodeStagePathTooLong {
				t.Fatalf("code %q, want %q", refusal.refusal.Code, gitgraph.CodeStagePathTooLong)
			}
			text := refusal.refusal.Text
			if !strings.HasPrefix(text, "Cannot stage ") || !strings.HasSuffix(text, "file.txt: its path is too long for this system") {
				t.Errorf("the sentence is %q: it names the file by its end", text)
			}
			if w := ansi.StringWidth(text); w > 80 {
				t.Errorf("the sentence is %d cells wide: %q", w, text)
			}
			if strings.Contains(text, wording) || strings.Contains(text, "fatal") || strings.Contains(text, "error:") {
				t.Errorf("git's words reached the sentence: %q", text)
			}
			if !strings.Contains(refusal.LogText(), wording) {
				t.Errorf("git's words are not in the log: %q", refusal.LogText())
			}
		})
	}
}
