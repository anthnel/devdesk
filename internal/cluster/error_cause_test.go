package cluster_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-59b3b (DEVDESK-970), review findings I2 and F3: a caller that has to add a note to the log of a
// failure it did not build (Create does, when the wait expired AND the kubeconfig could not be secured)
// must not cut LogText() apart by its separator. The cause that LogText() exposes gets an accessor:
//
//	func (e *Error) Cause() string
//
// It is the cause AS STORED by NewError: the first non-empty line of what the backend gave, redacted
// (logredact.Line), "" when there is none. LogText() is Error() when it is empty and
// Error() + ": " + Cause() otherwise, and neither Error() nor UserMessage() ever holds it.

func TestCauseIsTheRedactedFirstLine(t *testing.T) {
	dev := mustName(t, "dev")
	tests := []struct {
		name      string
		given     string
		want      string // the exact cause
		mustHold  []string
		mustLack  []string
		wantEmpty bool
	}{
		{name: "a plain line", given: "the dedicated kubeconfig is a link", want: "the dedicated kubeconfig is a link"},
		{name: "the first non-empty line only", given: "\n\n  first line  \nsecond line\n", want: "first line", mustLack: []string{"second"}},
		{name: "the credential of a URL is redacted", given: "ERROR: Get \"https://user:s3cretvalue@nexus.example.com:443/v2/\": EOF",
			mustHold: []string{"nexus.example.com:443"}, mustLack: []string{"s3cretvalue", "user:"}},
		{name: "nothing", given: "", wantEmpty: true},
		{name: "blanks", given: " \n\t \n", wantEmpty: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := cluster.NewError(cluster.ClassUnknown, cluster.OpCreate, dev, tt.given, nil)

			got := e.Cause()

			if tt.wantEmpty && got != "" {
				t.Errorf("Cause = %q, want \"\"", got)
			}
			if tt.want != "" && got != tt.want {
				t.Errorf("Cause = %q, want %q", got, tt.want)
			}
			for _, s := range tt.mustHold {
				if !strings.Contains(got, s) {
					t.Errorf("Cause = %q, want it to hold %q", got, s)
				}
			}
			for _, s := range tt.mustLack {
				if strings.Contains(got, s) {
					t.Errorf("Cause = %q holds %q", got, s)
				}
			}
			// LogText is Error() and the cause, exactly: the accessor says what the log says.
			wantLog := e.Error()
			if got != "" {
				wantLog += ": " + got
			}
			if e.LogText() != wantLog {
				t.Errorf("LogText = %q, want %q (Error() and Cause())", e.LogText(), wantLog)
			}
		})
	}
}

// The cause never reaches what a user reads, for any class, and Cause() does not change them.
func TestTheCauseNeverReachesTheSentences(t *testing.T) {
	dev := mustName(t, "dev")
	const words = "kind exploded in a way only the log may say"
	for _, class := range allClasses {
		with := cluster.NewError(class, cluster.OpCreate, dev, words, nil)
		without := cluster.NewError(class, cluster.OpCreate, dev, "", nil)

		if with.Cause() != words || without.Cause() != "" {
			t.Errorf("%s: Cause = %q and %q, want the words and \"\"", class, with.Cause(), without.Cause())
		}
		if with.Error() != without.Error() || with.UserMessage() != without.UserMessage() {
			t.Errorf("%s: the cause changed Error() (%q / %q) or UserMessage() (%q / %q)", class, with.Error(), without.Error(), with.UserMessage(), without.UserMessage())
		}
		for what, text := range map[string]string{"Error()": with.Error(), "UserMessage()": with.UserMessage()} {
			if strings.Contains(text, "exploded") || toolWord.MatchString(text) {
				t.Errorf("%s: %s = %q holds the cause or the word of the tool", class, what, text)
			}
		}
	}
}

// The accessor reads the *Error it is called on; the way to a wrapped one is errors.As, as for LogText.
func TestCauseOfAWrappedError(t *testing.T) {
	e := cluster.NewError(cluster.ClassKubeconfigUnsafe, cluster.OpCreate, mustName(t, "dev"), "a link", nil)
	var classified *cluster.Error
	if !errors.As(fmt.Errorf("creating: %w", e), &classified) || classified.Cause() != "a link" {
		t.Errorf("Cause through errors.As = %v, want a link", classified)
	}
}
