package cluster_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-65a (DEVDESK-883), step A1: the sentence of a deletion that ran out of time. The generic
// MsgTimeout says "did not become ready", which is false of a deletion; a deletion that stopped at its
// deadline may have left nodes behind, and deleting again finishes it (the tool is idempotent, OC-58).
//
// Needs, in internal/cluster/errors.go: (*Error).UserMessage reads Op for a ClassTimeout.

func TestATimedOutDeletionSaysItWasNotFullyDeleted(t *testing.T) {
	dev := mustName(t, "dev")
	for _, tc := range []struct {
		name string
		err  *cluster.Error
		want string
	}{
		{"a deletion", cluster.NewError(cluster.ClassTimeout, cluster.OpDelete, dev, "", context.DeadlineExceeded), cluster.MsgDeleteTimeout},
		{"a creation keeps its sentence", cluster.NewError(cluster.ClassTimeout, cluster.OpCreate, dev, "", context.DeadlineExceeded), cluster.MsgTimeout},
		{"a list keeps its sentence", cluster.NewError(cluster.ClassTimeout, cluster.OpList, cluster.Name{}, "", nil), cluster.MsgTimeout},
		{"a detection keeps its sentence", cluster.NewError(cluster.ClassTimeout, cluster.OpDetect, cluster.Name{}, "", nil), cluster.MsgTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.err.UserMessage(); got != tc.want {
				t.Errorf("UserMessage() = %q, want %q", got, tc.want)
			}
			if got := cluster.UserMessage(tc.err); got != tc.want {
				t.Errorf("cluster.UserMessage() = %q, want %q", got, tc.want)
			}
		})
	}

	// A creation that left its cluster in place keeps the sentence that says so.
	left := cluster.NewError(cluster.ClassTimeout, cluster.OpCreate, dev, "", nil)
	left.ClusterLeft = true
	if got := left.UserMessage(); got != cluster.MsgTimeoutLeft {
		t.Errorf("a creation that left its cluster says %q, want %q", got, cluster.MsgTimeoutLeft)
	}
	// A deletion never leaves a cluster "in place": the flag, set by mistake, does not change its sentence.
	incoherent := cluster.NewError(cluster.ClassTimeout, cluster.OpDelete, dev, "", nil)
	incoherent.ClusterLeft = true
	if got := incoherent.UserMessage(); got != cluster.MsgDeleteTimeout {
		t.Errorf("a deletion flagged ClusterLeft says %q, want %q", got, cluster.MsgDeleteTimeout)
	}
	// The timeout sentence belongs to the timeout: another class of a deletion keeps its own.
	other := cluster.NewError(cluster.ClassKubeconfigUnsafe, cluster.OpDelete, dev, "", nil)
	if got := other.UserMessage(); got != cluster.KubeconfigUnsafeMessage(dev) {
		t.Errorf("an unsafe kubeconfig on a deletion says %q, want %q", got, cluster.KubeconfigUnsafeMessage(dev))
	}
	if got := cluster.NewError(cluster.ClassUnknown, cluster.OpDelete, dev, "", nil).UserMessage(); got != cluster.MsgFailed {
		t.Errorf("an unknown failure of a deletion says %q, want %q", got, cluster.MsgFailed)
	}
}

// Only a *Error knows its operation: a bare deadline carries none and keeps the generic sentence.
// This is the written limit of the rule, so a later change of it is a decision and not a surprise.
func TestUserMessageOfAWrappedDeletionTimeout(t *testing.T) {
	timeout := cluster.NewError(cluster.ClassTimeout, cluster.OpDelete, mustName(t, "dev"), "", context.DeadlineExceeded)
	if got := cluster.UserMessage(fmt.Errorf("deleting: %w", timeout)); got != cluster.MsgDeleteTimeout {
		t.Errorf("a wrapped deletion timeout says %q, want %q", got, cluster.MsgDeleteTimeout)
	}
	if got := cluster.UserMessage(context.DeadlineExceeded); got != cluster.MsgTimeout {
		t.Errorf("a bare deadline says %q, want %q: only a *Error knows its operation", got, cluster.MsgTimeout)
	}
	if got := cluster.UserMessage(fmt.Errorf("deleting: %w", errors.Join(context.DeadlineExceeded))); got != cluster.MsgTimeout {
		t.Errorf("a wrapped bare deadline says %q, want %q", got, cluster.MsgTimeout)
	}
}

// The words are fixed (OC-65 criterion 4, plan 6.3): they are the ones the user reads and the docs quote.
func TestTheDeletionSentencesAreTheDocumentedOnes(t *testing.T) {
	for _, c := range []struct{ name, got, want string }{
		{"MsgDeleteTimeout", cluster.MsgDeleteTimeout, "Not fully deleted in time; delete it again"},
		{"ReasonDeleteNotOffered", cluster.ReasonDeleteNotOffered, "Deleting a cluster is not available yet"},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
}

// OC-65b (B0, U17 of the UX review): the failure line of a deletion is `Failed to delete cluster '<name>' — <this>`
// and the footer cuts the END of a line wider than the terminal, so the action the sentence gives must come
// before the cut. With the 33 cells of the prefix for a three-letter name, the sentence has 47 cells left at
// 80 columns. It names no key: it is read in :jobs and in the log too, where `D` is not the deletion of a
// cluster.
func TestTheDeletionTimeoutSentenceFitsTheFooterAndNamesNoKey(t *testing.T) {
	const prefix = "Failed to delete cluster 'dev' — "
	sentence := cluster.MsgDeleteTimeout
	if w := len([]rune(prefix + sentence)); w > 80 {
		t.Errorf("%q is %d cells wide: it does not fit an 80-column footer", prefix+sentence, w)
	}
	if !strings.Contains(sentence, "delete it again") {
		t.Errorf("%q does not say what to do", sentence)
	}
	for _, key := range []string{"press ", "Press ", " D ", " D."} {
		if strings.Contains(sentence, key) {
			t.Errorf("%q names a key (%q)", sentence, key)
		}
	}
}

// The net under guard G10 for the two new sentences: none is empty, none names the tool, none holds a path
// or an engine.
func TestTheDeletionSentencesNameNoToolAndNoPath(t *testing.T) {
	for name, text := range map[string]string{
		"MsgDeleteTimeout":       cluster.MsgDeleteTimeout,
		"ReasonDeleteNotOffered": cluster.ReasonDeleteNotOffered,
		"UserMessage of a deletion timeout": cluster.NewError(cluster.ClassTimeout, cluster.OpDelete,
			mustName(t, "dev"), "", nil).UserMessage(),
	} {
		if text == "" || toolWord.MatchString(text) {
			t.Errorf("%s = %q: empty or names the tool", name, text)
		}
		for _, leak := range []string{"/", ".yaml", "~", "docker", "podman"} {
			if strings.Contains(strings.ToLower(text), leak) {
				t.Errorf("%s = %q holds %q", name, text, leak)
			}
		}
	}
	if cluster.MsgDeleteTimeout == cluster.MsgTimeout || cluster.MsgDeleteTimeout == cluster.MsgFailed {
		t.Error("the deletion timeout has no sentence of its own")
	}
}
