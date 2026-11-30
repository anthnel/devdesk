//go:build unix

package kind

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-59b3a, security review (LOW): when ~/.kube is a LINK, the parents of the RESOLVED path were
// judged (where the link leads) and the parents of the path as it is NOT. The home is then free to
// be writable by another uid: it can rename the link and put its own ~/.kube in its place between
// the check and the write of the tool. $HOME and every parent of the unresolved path are judged by
// the same rule (owner root or the user, not writable by others without the sticky bit, the group
// rule of the privacy of groups), in addition to what the link leads to.

// linkedKube makes ~/.kube a link to a directory of its own sound place (a second test root, nothing
// shared in it), under the home built by nestedHome(chain...). It returns the home, the dedicated
// path (through the link) and the target.
func linkedKube(t testing.TB, chain ...sharedDir) (home, path, target string) {
	t.Helper()
	home, path, _ = nestedHome(t, chain...)
	other := t.TempDir()
	if err := os.Chmod(other, 0o700); err != nil {
		t.Fatal(err)
	}
	target = filepath.Join(other, "kube")
	mkdirMode(t, target, 0o700)
	if err := os.Symlink(target, filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}
	return home, path, target
}

func TestAKubeLinkIsJudgedByTheHomeAndItsParents(t *testing.T) {
	tests := []struct {
		name  string
		chain []sharedDir
		arm   func(t testing.TB, home string)
		want  bool // accepted
	}{
		{"a sound home", nil, nil, true},
		{"a home others can write in, no sticky bit", nil, func(t testing.TB, home string) {
			if err := os.Chmod(home, 0o777); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"a home of 0757", nil, func(t testing.TB, home string) {
			if err := os.Chmod(home, 0o757); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"a home of another uid", nil, func(t testing.TB, home string) { svcOwner(t, "home", foreignUID(), true) }, false},
		{"a home whose owner cannot be read", nil, func(t testing.TB, home string) { svcOwner(t, "home", 0, false) }, false},
		{"a home of a group that is shared", nil, func(t testing.TB, home string) {
			if err := os.Chmod(home, 0o770); err != nil {
				t.Fatal(err)
			}
			useGroupPrivacy(t, func(uint32) bool { return false })
		}, false},
		{"a home of a private group", nil, func(t testing.TB, home string) {
			if err := os.Chmod(home, 0o770); err != nil {
				t.Fatal(err)
			}
			useGroupPrivacy(t, func(uint32) bool { return true })
		}, true},
		{"a parent of the home that others can write in", []sharedDir{{"shared", 0o777}}, nil, false},
		{"the same with the sticky bit", []sharedDir{{"shared", fs.ModeSticky | 0o777}}, nil, true},
		{"a parent of the home of another uid", []sharedDir{{"srv", 0o755}}, func(t testing.TB, home string) { svcOwner(t, "srv", foreignUID(), true) }, false},
		{"a sound parent above a shared one", []sharedDir{{"outer", 0o755}, {"shared", 0o777}}, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requireSoundTestRoot(t)
			home, path, target := linkedKube(t, tt.chain...)
			writeMode(t, filepath.Join(target, "keep"), "mine\n", 0o600)
			if tt.arm != nil {
				tt.arm(t, home)
			}
			homeMode, targetMode := modeOf(t, home), modeOf(t, target)

			err := prepareKubeDir(path)

			if tt.want && err != nil {
				t.Errorf("prepareKubeDir = %v, want the link accepted", err)
			}
			if !tt.want {
				wantUnsafe(t, err)
			}
			if !isLink(t, filepath.Dir(path)) {
				t.Error("~/.kube is not a link any more")
			}
			if got := modeOf(t, home); got != homeMode {
				t.Errorf("the home went from mode %o to %o", homeMode, got)
			}
			if got := modeOf(t, target); got != targetMode || readFile(t, filepath.Join(target, "keep")) != "mine\n" {
				t.Errorf("what the link leads to was touched (mode %o -> %o)", targetMode, got)
			}
		})
	}
}

func TestDeleteJudgesTheHomeBehindAKubeLink(t *testing.T) {
	for _, shared := range []bool{false, true} {
		name := "a sound home"
		if shared {
			name = "a home under a directory others can write in"
		}
		t.Run(name, func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				requireSoundTestRoot(t)
				var chain []sharedDir
				if shared {
					chain = []sharedDir{{"shared", 0o777}}
				}
				home, path, target := linkedKube(t, chain...)
				w := dedicatedWorld{home: home, dir: filepath.Dir(path), path: path, name: mustNewName(t, "dev")}
				writeMode(t, filepath.Join(target, filepath.Base(path)), measuredEmptiedKubeconfig, 0o600)
				var exchanges []fakecli.Exchange
				if !shared {
					exchanges = []fakecli.Exchange{kindExchange(w.argv("dev"), "", deleteStderr(shape, measuredDeleteOneNode), 0)}
				}
				fake := install(t, shape, exchanges)

				err := open(t, shape).Delete(context.Background(), w.name, w.path)

				if !shared {
					if err != nil {
						t.Fatalf("Delete = %v, want nil", err)
					}
					if w.exists() {
						t.Error("the kept file is still there")
					}
					return
				}
				classified := wantClass(t, err, cluster.ClassKubeconfigUnsafe, cluster.OpDelete)
				if got, want := classified.UserMessage(), msgKubeconfigUnsafe("dev"); got != want {
					t.Errorf("UserMessage = %q, want %q", got, want)
				}
				assertNeutral(t, err)
				if n := len(fake.Invocations()); n != 0 {
					t.Errorf("%d process(es) started, want none: the home of the link can be changed by another user", n)
				}
				if got := readFile(t, filepath.Join(target, filepath.Base(path))); got != measuredEmptiedKubeconfig {
					t.Errorf("the dedicated file is %q after a refusal, want it untouched", got)
				}
			})
		})
	}
}
