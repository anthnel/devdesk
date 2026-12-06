package git

import (
	"fmt"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/loopback"
)

// A remote URL with credentials is masked in the error a failed sync returns, whatever shape git
// echoes it in (GG-21): the sync names its remote and not the URL, so the executor can only know the
// secrets by reading the remote's URL out of the configuration.
func TestAFailedSyncNeverShowsTheCredentialsOfTheRemoteURL(t *testing.T) {
	t.Setenv("NO_PROXY", "127.0.0.1")
	port := loopback.ReservePort(t)
	for name, url := range map[string]string{
		"http, a password": fmt.Sprintf("http://user:%s@127.0.0.1:%d/repo.git", canary.Value, port),
		"http, a token":    fmt.Sprintf("http://%s@127.0.0.1:%d/repo.git", canary.Value, port),
		"git, a password":  fmt.Sprintf("git://user:%s@127.0.0.1:%d/repo.git", canary.Value, port),
		"ssh, a password":  fmt.Sprintf("ssh://user:%s@127.0.0.1:%d/repo.git", canary.Value, port),
	} {
		t.Run(name, func(t *testing.T) {
			_, working := clonePair(t)
			working.Git("remote", "set-url", "origin", url)
			logs := canary.CaptureLog(t, "log")

			_, err := Sync(working.Root, SyncOptions{})
			if err == nil {
				t.Fatal("no error against a closed port")
			}
			canary.AssertAbsent(t, canary.Static("the error of the sync", err.Error()), logs)
			if strings.TrimSpace(err.Error()) == "" {
				t.Error("the error says nothing")
			}
		})
	}
}
