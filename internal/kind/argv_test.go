package kind

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-59b3a (DEVDESK-970), step A5: the argv of a creation (plan E3, E4).
//
//	func createArgv(n cluster.Name, kubeconfig, wait string) []string
//	func waitArg(d time.Duration) string // d <= 0: cluster.DefaultWait; d.String()
//
// createArgv is the one function that spells `create cluster`, one literal, like deleteArgv. The
// name and the dedicated kubeconfig are both given (guard G4), the configuration comes on standard
// input (`--config -`, probe section 7), the wait is the readiness wait the tool applies after its
// own steps (probe section 5: a Go duration, `5s` accepted). Never `--image` (one image for every
// node would contradict the profile; the image is in the configuration), never `--retain` (a
// failed creation must leave no node) and never a word that carries a value of the user.

func TestCreateArgv(t *testing.T) {
	const kubeconfig = "/h/.kube/devdesk-dev.yaml"
	got := createArgv(mustNewName(t, "dev"), kubeconfig, "5m0s")
	want := []string{"create", "cluster", "--name", "dev", "--kubeconfig", kubeconfig, "--config", "-", "--wait", "5m0s"}
	if !slices.Equal(got, want) {
		t.Errorf("createArgv = %q, want %q", got, want)
	}
}

func TestCreateArgvHasEveryOptionOnceAndNothingElse(t *testing.T) {
	got := createArgv(mustNewName(t, "dev"), "/h/.kube/devdesk-dev.yaml", waitArg(2*time.Minute))
	count := func(word string) int {
		n := 0
		for _, w := range got {
			if w == word {
				n++
			}
		}
		return n
	}
	for _, option := range []string{"--name", "--kubeconfig", "--config", "--wait"} {
		if n := count(option); n != 1 {
			t.Errorf("%d `%s` words, want exactly one: %q", n, option, got)
		}
	}
	for _, refused := range []string{"--image", "--retain", "--all", "--quiet", "-q", "--verbosity", "-v"} {
		if n := count(refused); n != 0 {
			t.Errorf("createArgv holds `%s`: %q", refused, got)
		}
	}
	if i := slices.Index(got, "--config"); i < 0 || i+1 >= len(got) || got[i+1] != "-" {
		t.Errorf("`--config` is not followed by `-` (standard input): %q", got)
	}
	if i := slices.Index(got, "--wait"); i < 0 || i+1 >= len(got) || got[i+1] != "2m0s" {
		t.Errorf("`--wait` is not followed by the duration: %q", got)
	}
	for _, w := range got {
		if strings.HasPrefix(w, "--name=") || strings.HasPrefix(w, "--kubeconfig=") {
			t.Errorf("glued option %q: the guard counts separate words", w)
		}
	}
}

func TestCreateArgvTakesTheNameAndThePathAsTheyAre(t *testing.T) {
	a := createArgv(mustNewName(t, "dev"), "/h/.kube/devdesk-dev.yaml", "5m0s")
	b := createArgv(mustNewName(t, "a-much-longer-name"), "/other/.kube/devdesk-a-much-longer-name.yaml", "30s")
	if len(a) != len(b) {
		t.Fatalf("the shape depends on the values: %d and %d words", len(a), len(b))
	}
	if b[slices.Index(b, "--name")+1] != "a-much-longer-name" || b[slices.Index(b, "--kubeconfig")+1] != "/other/.kube/devdesk-a-much-longer-name.yaml" || b[slices.Index(b, "--wait")+1] != "30s" {
		t.Errorf("createArgv = %q", b)
	}
}

// It is not deleteArgv: the two verbs are spelled in two places (guard G3 keys on delete).
func TestCreateArgvIsNotTheDeleteArgv(t *testing.T) {
	n := mustNewName(t, "dev")
	if slices.Contains(createArgv(n, "/h/.kube/devdesk-dev.yaml", "5m0s"), "delete") {
		t.Error("createArgv holds `delete`")
	}
	if slices.Contains(deleteArgv(n, "/h/.kube/devdesk-dev.yaml"), "create") {
		t.Error("deleteArgv holds `create`")
	}
}

func TestWaitArg(t *testing.T) {
	for _, tt := range []struct {
		name string
		d    time.Duration
		want string
	}{
		{"zero is the default", 0, "5m0s"},
		{"negative is the default", -time.Second, "5m0s"},
		{"a very negative one", -time.Hour, "5m0s"},
		{"two minutes", 2 * time.Minute, "2m0s"},
		{"five seconds, the probe's own", 5 * time.Second, "5s"},
		{"the default itself", cluster.DefaultWait, "5m0s"},
		{"an hour and a half", 90 * time.Minute, "1h30m0s"},
		{"a fraction", 1500 * time.Millisecond, "1.5s"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := waitArg(tt.d); got != tt.want {
				t.Errorf("waitArg(%v) = %q, want %q", tt.d, got, tt.want)
			}
		})
	}
}

// The tool reads the flag as a Go duration (probe section 5: `5s` was accepted; `5m0s` was not tried,
// plan E4 hypothesis). What can be proven here is that the text round-trips through Go's own parser,
// to the duration asked for, or to the default for a duration that asks for nothing.
func TestWaitArgRoundTripsThroughTheGoParser(t *testing.T) {
	for _, d := range []time.Duration{0, -1, -time.Minute, time.Nanosecond, time.Millisecond, time.Second, 5 * time.Second, 59 * time.Second, time.Minute,
		90 * time.Second, 5 * time.Minute, time.Hour, 25*time.Hour + 3*time.Minute + 7*time.Second + 400*time.Millisecond} {
		want := d
		if d <= 0 {
			want = cluster.DefaultWait
		}
		got, err := time.ParseDuration(waitArg(d))
		if err != nil || got != want {
			t.Errorf("ParseDuration(waitArg(%v) = %q) = (%v, %v), want %v", d, waitArg(d), got, err, want)
		}
	}
}
