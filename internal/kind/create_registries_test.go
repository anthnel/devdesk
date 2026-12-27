//go:build unix

package kind

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/canary"
)

// OC-90: a registry directory that is missing or is not a directory refuses the creation, judged by
// Lstat, before the tool is started. Measured: rootful Docker creates a missing directory on the host, owned
// by root, and succeeds; rootless Podman fails.

func registriesProfile(dirs ...string) cluster.Profile {
	p := cluster.Profile{}
	for i, d := range dirs {
		p.Registries = append(p.Registries, cluster.Registry{Host: "reg" + strings.Repeat("a", i), ConfigDir: d})
	}
	return p
}

func TestCreateRefusesARegistryDirectoryThatCannotBeMounted(t *testing.T) {
	for _, tt := range []struct {
		name   string
		make   func(t *testing.T, path string)
		reason string
	}{
		{"missing", func(*testing.T, string) {}, cluster.ReasonRegistryDirMissing},
		{"a file", func(t *testing.T, path string) { writeMode(t, path, "x", 0o600) }, cluster.ReasonRegistryDirNotDir},
	} {
		t.Run(tt.name, func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				w := newWorld(t)
				engineOnly(t, shape)
				stub := useCreateStub(t, "", toolWrites(w.path, 0o600, successText(shape)))
				good := filepath.Join(w.home, "good")
				mkdirMode(t, good, 0o755)
				bad := filepath.Join(w.home, "bad-"+canary.Value)
				tt.make(t, bad)

				err := open(t, shape).Create(context.Background(), w.request(registriesProfile(good, bad), 0), nil)

				var refused *cluster.ProfileError
				if !errors.As(err, &refused) || refused.Field != "registries[1].config_dir" || refused.Reason != tt.reason {
					t.Fatalf("Create = %v, want registries[1].config_dir: %s", err, tt.reason)
				}
				if got := cluster.UserMessage(err); got != tt.reason {
					t.Errorf("UserMessage = %q, want the fixed reason", got)
				}
				canary.AssertAbsent(t,
					canary.Text("Error()", err.Error),
					canary.Text("LogText()", func() string { return cluster.LogText(err) }))
				if len(stub.calls) != 0 {
					t.Errorf("%d call(s) of the tool, want nothing launched: %v", len(stub.calls), stub.calls)
				}
				if w.kubeDirExists() {
					t.Error("~/.kube was created by a refused creation")
				}
				if tt.reason == cluster.ReasonRegistryDirMissing {
					if _, err := os.Lstat(bad); !os.IsNotExist(err) {
						t.Errorf("the missing directory exists now (%v)", err)
					}
				}
			})
		})
	}
}

// Lstat, never Stat: a link is not judged by what it leads to; the form warns, the creation goes on.
func TestCreateDoesNotFollowALinkedRegistryDirectory(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	w := newWorld(t)
	engineOnly(t, shape)
	stub := useCreateStub(t, "", toolWrites(w.path, 0o600, successText(shape)))
	target := filepath.Join(w.home, "real")
	mkdirMode(t, target, 0o755)
	link := filepath.Join(w.home, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	if err := open(t, shape).Create(context.Background(), w.request(registriesProfile(link), 0), nil); err != nil {
		t.Fatalf("Create = %v, want nil", err)
	}
	if n := len(stub.creates()); n != 1 {
		t.Fatalf("%d creation(s), want one", n)
	}
}

// The path of a registry directory is on the tool's standard input only, and its content nowhere.
func TestCreateKeepsTheRegistryDirectoryOnStdinOnly(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	w := newWorld(t)
	engineOnly(t, shape)
	stub := useCreateStub(t, "", func(context.Context, []string, invocation) (outcome, error) {
		return outcome{Stderr: []byte("ERROR: failed to create cluster: boom\n"), ExitCode: 1}, nil
	})
	dir := filepath.Join(w.home, canary.Value)
	mkdirMode(t, dir, 0o700)
	const content = "zzz-content-of-hosts-toml-zzz"
	writeMode(t, filepath.Join(dir, "hosts.toml"), content, 0o600)

	err := open(t, shape).Create(context.Background(), w.request(registriesProfile(dir), 0), nil)

	classified := wantClass(t, err, cluster.ClassUnknown, cluster.OpCreate)
	creates := stub.creates()
	if len(creates) != 1 {
		t.Fatalf("%d creations, want one", len(creates))
	}
	stdin := string(creates[0].Stdin)
	canary.AssertPresent(t, canary.Text("stdin of the tool", func() string { return stdin }))
	if strings.Contains(stdin, content) {
		t.Error("the content of hosts.toml is on stdin")
	}
	canary.AssertAbsent(t,
		canary.Lines("argv of the tool", func() []string { return creates[0].Args }),
		canary.Lines("environment of the tool", stub.createEnv),
		canary.Text("Error()", classified.Error),
		canary.Text("UserMessage()", classified.UserMessage),
		canary.Text("LogText()", classified.LogText),
	)
}
