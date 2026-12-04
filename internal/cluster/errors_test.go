package cluster_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// toolWord is the word no text written by DevDesk may hold (guard G10 is the static half; this
// is the net over the fixed sentences). The test file is outside G10's perimeter.
var toolWord = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])kind([^\p{L}\p{N}_]|$)`)

func mustName(t testing.TB, s string) cluster.Name {
	t.Helper()
	n, err := cluster.ParseNewName(s)
	if err != nil {
		t.Fatalf("ParseNewName(%q): %v", s, err)
	}
	return n
}

var allClasses = []cluster.Class{
	cluster.ClassUnknown, cluster.ClassToolNotFound, cluster.ClassEngineUnavailable, cluster.ClassRootlessDelegation,
	cluster.ClassNameTaken, cluster.ClassPortTaken, cluster.ClassImagePull, cluster.ClassTimeout,
	cluster.ClassUnsupportedCluster, // OC-70
	cluster.ClassKubeconfigInUse,    // OC-87c
}

func TestTheFixedSentencesAreTheDocumentedOnes(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		// OC-61a criterion 2 (61a-D13): the sentence points to the Clusters page of the documentation,
		// which names the tool; the sentence itself never does.
		{cluster.MsgToolNotFound, "No cluster tool found on this machine — see the Clusters page of the documentation"},
		{cluster.MsgRootlessDelegation, "The container engine cannot run a cluster as a regular user (CPU limits are not delegated)"},
		{cluster.MsgPortTaken, "A port the cluster needs is already in use"},
		{cluster.MsgImagePull, "The node image could not be pulled"},
		{cluster.MsgTimeout, "The cluster did not become ready in time"},
		{cluster.MsgTimeoutLeft, "The cluster did not become ready in time; it was left in place"},
		{cluster.MsgFailed, "The cluster operation failed — check logs"},
		{cluster.MsgEngineUnavailable, "The cluster tool could not reach the container engine — check logs"},
	} {
		if c.got != c.want {
			t.Errorf("sentence %q, want %q", c.got, c.want)
		}
	}
	if got, want := cluster.NameTakenMessage(mustName(t, "dev")), "A cluster named 'dev' already exists"; got != want {
		t.Errorf("NameTakenMessage = %q, want %q", got, want)
	}
}

// OC-59b3a (lot 5, point 2): the fallback sentence of an engine the TOOL could not reach. The
// sentence of the engine layer, relayed when DevDesk itself could not reach the engine, is not
// replaced (the "relayed" subtests of the engine-unavailable tests below, unchanged).
func TestTheFallbackSentenceOfAnUnreachableEngineSaysItIsTheToolThatCouldNotReachIt(t *testing.T) {
	const want = "The cluster tool could not reach the container engine — check logs"
	if cluster.MsgEngineUnavailable != want {
		t.Errorf("MsgEngineUnavailable = %q, want %q", cluster.MsgEngineUnavailable, want)
	}
	// An error the tool's own output produced wraps nothing: the sentence of the class.
	e := cluster.NewError(cluster.ClassEngineUnavailable, cluster.OpCreate, mustName(t, "dev"), "Cannot connect to the daemon", nil)
	if got := e.UserMessage(); got != want {
		t.Errorf("UserMessage() with nothing to relay = %q, want %q", got, want)
	}
	if got := cluster.UserMessage(fmt.Errorf("creating: %w", e)); got != want {
		t.Errorf("UserMessage(wrapped) = %q, want %q", got, want)
	}
	if got := e.Error(); got != "cluster create failed: engine unavailable" {
		t.Errorf("Error() = %q: the fixed words of the class must not change", got)
	}
	if toolWord.MatchString(want) {
		t.Errorf("%q names the tool", want)
	}
}

func TestClassUserMessage(t *testing.T) {
	dev := mustName(t, "dev")
	tests := []struct {
		class cluster.Class
		want  string
	}{
		{cluster.ClassToolNotFound, cluster.MsgToolNotFound},
		{cluster.ClassRootlessDelegation, cluster.MsgRootlessDelegation},
		{cluster.ClassNameTaken, "A cluster named 'dev' already exists"},
		{cluster.ClassPortTaken, cluster.MsgPortTaken},
		{cluster.ClassImagePull, cluster.MsgImagePull},
		{cluster.ClassTimeout, cluster.MsgTimeout},
		{cluster.ClassUnknown, cluster.MsgFailed},
		{cluster.ClassEngineUnavailable, cluster.MsgEngineUnavailable}, // nothing to relay: the sentence of the class, not the generic one
	}
	for _, tt := range tests {
		t.Run(tt.class.String(), func(t *testing.T) {
			e := cluster.NewError(tt.class, cluster.OpCreate, dev, "the tool said something", nil)
			if got := e.UserMessage(); got != tt.want {
				t.Errorf("UserMessage = %q, want %q", got, tt.want)
			}
			// The package function reads the same sentence, through any wrapping.
			if got := cluster.UserMessage(fmt.Errorf("creating: %w", e)); got != tt.want {
				t.Errorf("UserMessage(wrapped) = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestEveryClassHasLogWordsAndAnError(t *testing.T) {
	dev := mustName(t, "dev")
	words := map[string]cluster.Class{}
	for _, c := range allClasses {
		w := c.String()
		if w == "" {
			t.Errorf("class %d has no words", c)
			continue
		}
		if w != strings.ToLower(w) {
			t.Errorf("class %d words %q are not lower case", c, w)
		}
		if other, dup := words[w]; dup {
			t.Errorf("classes %d and %d share the words %q", other, c, w)
		}
		words[w] = c

		e := cluster.NewError(c, cluster.OpCreate, dev, "", nil)
		if want := "cluster create failed: " + w; e.Error() != want {
			t.Errorf("Error() = %q, want %q", e.Error(), want)
		}
	}
	if got := cluster.ClassNameTaken.String(); got != "name taken" {
		t.Errorf("ClassNameTaken words = %q, want %q", got, "name taken")
	}
	if got := cluster.ClassToolNotFound.String(); got != "tool not found" {
		t.Errorf("ClassToolNotFound words = %q, want %q", got, "tool not found")
	}
}

func TestAnErrorNamesItsOperation(t *testing.T) {
	for _, op := range []cluster.Operation{cluster.OpDetect, cluster.OpList, cluster.OpCreate, cluster.OpDelete} {
		e := cluster.NewError(cluster.ClassToolNotFound, op, cluster.Name{}, "", nil)
		if want := "cluster " + string(op) + " failed: tool not found"; e.Error() != want {
			t.Errorf("Error() = %q, want %q", e.Error(), want)
		}
	}
}

func TestAnErrorIsMatchedByItsClassSentinelOnly(t *testing.T) {
	sentinels := map[cluster.Class]error{
		cluster.ClassToolNotFound:       cluster.ErrToolNotFound,
		cluster.ClassEngineUnavailable:  cluster.ErrEngineUnavailable,
		cluster.ClassRootlessDelegation: cluster.ErrRootlessDelegation,
		cluster.ClassNameTaken:          cluster.ErrNameTaken,
		cluster.ClassPortTaken:          cluster.ErrPortTaken,
		cluster.ClassImagePull:          cluster.ErrImagePull,
		cluster.ClassTimeout:            cluster.ErrTimeout,
	}
	for _, c := range allClasses {
		e := cluster.NewError(c, cluster.OpCreate, mustName(t, "dev"), "x", nil)
		wrapped := fmt.Errorf("one: %w", fmt.Errorf("two: %w", e))
		for class, sentinel := range sentinels {
			if got, want := errors.Is(wrapped, sentinel), class == c; got != want {
				t.Errorf("class %v: errors.Is(%v) = %v, want %v", c, sentinel, got, want)
			}
		}
	}
}

// toolExit stands for an *exec.ExitError (whose Error() needs a real process state).
type toolExit struct{ code int }

func (e *toolExit) Error() string { return fmt.Sprintf("exit status %d", e.code) }

func TestAnErrorKeepsTheErrorItWraps(t *testing.T) {
	exit := &toolExit{code: 1}
	e := cluster.NewError(cluster.ClassPortTaken, cluster.OpCreate, mustName(t, "dev"), "cause", exit)
	var got *toolExit
	if !errors.As(fmt.Errorf("x: %w", e), &got) || got != exit {
		t.Error("errors.As cannot reach the error the backend wrapped (an *exec.ExitError in production)")
	}
	e = cluster.NewError(cluster.ClassToolNotFound, cluster.OpDetect, cluster.Name{}, "", fs.ErrNotExist)
	if !errors.Is(e, fs.ErrNotExist) || errors.Unwrap(e) == nil {
		t.Error("the wrapped error is not reachable through Unwrap")
	}
	if cluster.NewError(cluster.ClassUnknown, cluster.OpList, cluster.Name{}, "", nil).Unwrap() != nil {
		t.Error("Unwrap of an error that wraps nothing is not nil")
	}
}

func TestTheCauseIsInTheLogTextAndNowhereElse(t *testing.T) {
	const cause = "SECRET=canary dial https://u:p@h/x \x1b[31mred\x00"
	e := cluster.NewError(cluster.ClassPortTaken, cluster.OpCreate, mustName(t, "dev"), cause, errors.New("exit status 1"))

	// Error() is fixed: no byte of the cause, class words only.
	if got, want := e.Error(), "cluster create failed: port taken"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	for _, shown := range []string{e.Error(), e.UserMessage(), cluster.UserMessage(e)} {
		for _, leak := range []string{"canary", "SECRET", "u:p", "https://", "dial"} {
			if strings.Contains(shown, leak) {
				t.Errorf("%q leaks %q of the cause", shown, leak)
			}
		}
	}

	// LogText() is Error() plus the redacted cause.
	log := e.LogText()
	if !strings.HasPrefix(log, e.Error()+": ") {
		t.Errorf("LogText = %q, want it to start with %q", log, e.Error()+": ")
	}
	for _, want := range []string{"SECRET=canary", "https://***@h/x"} {
		if !strings.Contains(log, want) {
			t.Errorf("LogText = %q, want it to hold %q", log, want)
		}
	}
	if strings.Contains(log, "u:p") {
		t.Errorf("LogText = %q holds the credentials of a URL", log)
	}
	for _, r := range log {
		if r < 0x20 || r == 0x7f {
			t.Errorf("LogText = %q holds the control character %U", log, r)
		}
	}
	if got := cluster.LogText(fmt.Errorf("wrapped: %w", e)); got != log {
		t.Errorf("LogText(wrapped) = %q, want the LogText of the *Error: %q", got, log)
	}
}

func TestTheCauseIsCutAt200Bytes(t *testing.T) {
	e := cluster.NewError(cluster.ClassUnknown, cluster.OpCreate, cluster.Name{}, strings.Repeat("é", 300), nil)
	prefix := e.Error() + ": "
	log := e.LogText()
	if !strings.HasPrefix(log, prefix) {
		t.Fatalf("LogText = %q, want the prefix %q", log, prefix)
	}
	if cause := strings.TrimPrefix(log, prefix); len(cause) == 0 || len(cause) > 200 {
		t.Errorf("the cause is %d bytes, want 1 to 200", len(cause))
	}
}

func TestWithoutACauseLogTextIsError(t *testing.T) {
	e := cluster.NewError(cluster.ClassTimeout, cluster.OpCreate, cluster.Name{}, "", nil)
	if e.LogText() != e.Error() {
		t.Errorf("LogText = %q, want %q", e.LogText(), e.Error())
	}
}

// relay stands for a *docker.UnavailableError: any error that carries a UserMessage.
type relay struct{ message string }

func (r relay) Error() string       { return "engine says: SECRET=canary" }
func (r relay) UserMessage() string { return r.message }

func TestAnUnreachableEngineRelaysTheSentenceOfTheEngineLayer(t *testing.T) {
	const sentence = "Cannot reach the Docker daemon — is it running?"
	dev := mustName(t, "dev")

	t.Run("relayed", func(t *testing.T) {
		e := cluster.NewError(cluster.ClassEngineUnavailable, cluster.OpCreate, dev, "cause", relay{sentence})
		if got := e.UserMessage(); got != sentence {
			t.Errorf("UserMessage = %q, want %q", got, sentence)
		}
		if got := cluster.UserMessage(fmt.Errorf("x: %w", e)); got != sentence {
			t.Errorf("UserMessage(wrapped) = %q, want %q", got, sentence)
		}
		if strings.Contains(e.Error(), "canary") {
			t.Errorf("Error() = %q holds the text of the wrapped error", e.Error())
		}
	})
	t.Run("relayed from further down the chain", func(t *testing.T) {
		deep := fmt.Errorf("a: %w", fmt.Errorf("b: %w", relay{sentence}))
		e := cluster.NewError(cluster.ClassEngineUnavailable, cluster.OpList, cluster.Name{}, "", deep)
		if got := e.UserMessage(); got != sentence {
			t.Errorf("UserMessage = %q, want %q", got, sentence)
		}
	})
	t.Run("nothing to relay", func(t *testing.T) {
		e := cluster.NewError(cluster.ClassEngineUnavailable, cluster.OpCreate, dev, "cause", errors.New("plain"))
		if got := e.UserMessage(); got != cluster.MsgEngineUnavailable {
			t.Errorf("UserMessage = %q, want %q", got, cluster.MsgEngineUnavailable)
		}
	})
	t.Run("an empty sentence is not relayed", func(t *testing.T) {
		e := cluster.NewError(cluster.ClassEngineUnavailable, cluster.OpCreate, dev, "cause", relay{""})
		if got := e.UserMessage(); got != cluster.MsgEngineUnavailable {
			t.Errorf("UserMessage = %q, want %q", got, cluster.MsgEngineUnavailable)
		}
	})
	t.Run("only that class relays", func(t *testing.T) {
		e := cluster.NewError(cluster.ClassPortTaken, cluster.OpCreate, dev, "cause", relay{sentence})
		if got := e.UserMessage(); got != cluster.MsgPortTaken {
			t.Errorf("UserMessage = %q, want %q", got, cluster.MsgPortTaken)
		}
	})
}

func TestUserMessageOfAnythingElse(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"a cancellation says nothing", context.Canceled, ""},
		{"a wrapped cancellation says nothing", fmt.Errorf("creating: %w", context.Canceled), ""},
		{"an unclassified error", errors.New("x"), cluster.MsgFailed},
		{"a wrapped unclassified error", fmt.Errorf("a: %w", errors.New("x")), cluster.MsgFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cluster.UserMessage(tt.err); got != tt.want {
				t.Errorf("UserMessage = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLogTextOfAnythingElse(t *testing.T) {
	if got, want := cluster.LogText(errors.New("dial https://u:p@h")), "dial https://***@h"; got != want {
		t.Errorf("LogText = %q, want %q", got, want)
	}
	if got := cluster.LogText(fmt.Errorf("x: %w", errors.New("dial https://u:p@h/p?t=1"))); strings.Contains(got, "u:p") || strings.Contains(got, "t=1") {
		t.Errorf("LogText = %q holds what a URL carries", got)
	}
}

func TestClassOf(t *testing.T) {
	dev := mustName(t, "dev")
	tests := []struct {
		name string
		err  error
		want cluster.Class
	}{
		{"a classified error", cluster.NewError(cluster.ClassNameTaken, cluster.OpCreate, dev, "", nil), cluster.ClassNameTaken},
		{"a wrapped one", fmt.Errorf("x: %w", cluster.NewError(cluster.ClassImagePull, cluster.OpCreate, dev, "", nil)), cluster.ClassImagePull},
		{"the deadline of the caller", context.DeadlineExceeded, cluster.ClassTimeout},
		{"the deadline, wrapped", fmt.Errorf("x: %w", context.DeadlineExceeded), cluster.ClassTimeout},
		{"a cancellation is no failure", context.Canceled, cluster.ClassUnknown},
		{"anything else", errors.New("x"), cluster.ClassUnknown},
		{"nil", nil, cluster.ClassUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cluster.ClassOf(tt.err); got != tt.want {
				t.Errorf("ClassOf = %v, want %v", got, tt.want)
			}
		})
	}
}

// The net under guard G10: none of the fixed texts of the package names the tool, and none
// is empty (an empty text would pass the word check for nothing).
func TestNoFixedTextNamesTheTool(t *testing.T) {
	dev := mustName(t, "dev")
	texts := map[string]string{
		"MsgToolNotFound": cluster.MsgToolNotFound, "MsgRootlessDelegation": cluster.MsgRootlessDelegation,
		"MsgPortTaken": cluster.MsgPortTaken, "MsgImagePull": cluster.MsgImagePull, "MsgTimeout": cluster.MsgTimeout, "MsgTimeoutLeft": cluster.MsgTimeoutLeft,
		"MsgFailed": cluster.MsgFailed, "MsgEngineUnavailable": cluster.MsgEngineUnavailable, "NameTakenMessage": cluster.NameTakenMessage(dev),
		"MsgEngineNotSupported": cluster.MsgEngineNotSupported, "KubeconfigUnsafeMessage": cluster.KubeconfigUnsafeMessage(dev),
		"KubeconfigUnsafeMessage(zero)": cluster.KubeconfigUnsafeMessage(cluster.Name{}),
		"ReasonNameEmpty":               cluster.ReasonNameEmpty, "ReasonNameStart": cluster.ReasonNameStart,
		"ReasonNameCharacters": cluster.ReasonNameCharacters, "ReasonNameEnd": cluster.ReasonNameEnd,
		"ReasonNameTooLong": cluster.ReasonNameTooLong, "ReasonNameUnsafe": cluster.ReasonNameUnsafe,
	}
	for _, s := range cluster.Steps() {
		texts[fmt.Sprintf("Step(%d)", s)] = s.String()
	}
	for _, c := range allClasses {
		texts["Class "+fmt.Sprint(int(c))] = c.String()
		e := cluster.NewError(c, cluster.OpCreate, dev, "", nil)
		texts[fmt.Sprintf("Error() of class %d", c)] = e.Error()
		texts[fmt.Sprintf("UserMessage() of class %d", c)] = e.UserMessage()
	}
	if len(cluster.Steps()) == 0 {
		t.Error("no step to check")
	}
	for name, text := range texts {
		if text == "" {
			t.Errorf("%s is empty", name)
		}
		if toolWord.MatchString(text) {
			t.Errorf("%s = %q names the tool", name, text)
		}
	}
}

// The sentence of an unreachable engine names neither the tool nor an engine: the engine
// layer's own sentences (relayed) do, and they are not written here.
func TestTheFixedSentencesNameNoEngine(t *testing.T) {
	engineWord := regexp.MustCompile(`(?i)(docker|podman)`)
	for name, text := range map[string]string{
		"MsgToolNotFound": cluster.MsgToolNotFound, "MsgRootlessDelegation": cluster.MsgRootlessDelegation,
		"MsgPortTaken": cluster.MsgPortTaken, "MsgImagePull": cluster.MsgImagePull, "MsgTimeout": cluster.MsgTimeout,
		"MsgFailed": cluster.MsgFailed, "MsgEngineUnavailable": cluster.MsgEngineUnavailable,
	} {
		if text == "" || engineWord.MatchString(text) {
			t.Errorf("%s = %q, want a sentence that names no engine", name, text)
		}
	}
	if cluster.MsgEngineUnavailable == cluster.MsgFailed {
		t.Error("an unreachable engine says the generic failure sentence: it has a sentence of its own")
	}
}
