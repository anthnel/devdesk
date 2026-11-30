//go:build unix

package clusters

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/canary"
)

// OC-63a2 (DEVDESK-880), review finding 4: the list reads ~/.kube for the form. When it cannot, the failure
// is logged and never shown, but the log is a surface too, and an *fs.PathError carries the path it
// failed on: the home directory, and with it the name of the user. The line keeps a fixed word for the
// operation and the errno, and nothing of the path.

func TestAnUnreadableKubeDirectoryIsLoggedWithoutTheHomePath(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every directory, so the test proves nothing")
	}
	username := "alice"
	if u, err := user.Current(); err == nil && u.Username != "" {
		username = u.Username
	}
	// The path holds the name of the user and the canary: a leak is a leak of either.
	home := filepath.Join(t.TempDir(), canary.Value, username)
	kube := filepath.Join(home, ".kube")
	if err := os.MkdirAll(kube, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(kube, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(kube, 0o700) })
	logs := canary.CaptureLog(t, "DevDesk log")

	if got := dedicatedOrNil(home, nil); got != nil {
		t.Fatalf("an unreadable ~/.kube gave %v, want nothing: not knowing is not knowing it is empty", got)
	}

	parts, err := logs.Read()
	if err != nil || len(parts) != 1 {
		t.Fatalf("the log surface reads %v, %v", parts, err)
	}
	text := parts[0].Text
	if text == "" {
		t.Fatal("nothing was logged for a ~/.kube that cannot be read")
	}
	for _, leak := range []string{home, kube, filepath.Dir(home)} {
		if strings.Contains(text, leak) {
			t.Errorf("the log holds the path %q: %q", leak, text)
		}
	}
	if len(username) >= 5 && strings.Contains(text, username) {
		t.Errorf("the log holds the name of the user: %q", text)
	}
	canary.AssertAbsent(t, logs)

	lower := strings.ToLower(text)
	if !strings.Contains(lower, "dedicated kubeconfigs") {
		t.Errorf("the log %q lost the fixed word of the operation", text)
	}
	if !strings.Contains(lower, "permission denied") && !strings.Contains(lower, "eacces") {
		t.Errorf("the log %q lost the errno", text)
	}
}
