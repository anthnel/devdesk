//go:build unix

package kind

import (
	"context"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-59b3a, security review (MEDIUM): a group write bit is not "the user's own".
//
// othersCanWrite accepted a group write bit whenever the group of the directory was the primary
// group of the user. On a machine whose users all share one primary group (`users`,
// `domain users`) that lets every other user of the machine write in ~/.kube, in $HOME and in
// their parents. The bit is now accepted, on ~/.kube, on $HOME and on the ancestors alike, only when
//
//	the group of the directory is the primary group of the user  AND  that group is PRIVATE
//
// where private is the convention of the private groups: the group is named like the user. The seam
// is a variable, so that a test can say what the machine's groups are:
//
//	var groupIsPrivate = func(gid uint32) bool   // kubeconfig_unix.go (kubeconfig_other.go: false), next to groupOf
//
// A shared primary group with a 0775 or 0770 directory is ClassKubeconfigUnsafe and the tool is not
// started; a group that cannot be read with the bit set stays a refusal; the sticky bit still excuses
// a writable ANCESTOR (not ~/.kube itself, which the tool writes into); a mode with no group write
// bit (0755, 0750, 0700) is not concerned by the seam at all.

func TestGroupWriteBitIsJudgedByThePrivacyOfTheGroup(t *testing.T) {
	type place struct {
		name  string
		build func(t testing.TB, mode fs.FileMode) (path string, judged string) // judged: the directory that carries the mode
	}
	places := []place{
		{"~/.kube", func(t testing.TB, mode fs.FileMode) (string, string) {
			_, path, _ := nestedHome(t)
			mkdirMode(t, filepath.Dir(path), mode)
			return path, filepath.Dir(path)
		}},
		{"the home", func(t testing.TB, mode fs.FileMode) (string, string) {
			home, path, _ := nestedHome(t)
			if err := os.Chmod(home, mode); err != nil {
				t.Fatal(err)
			}
			return path, home
		}},
		{"an ancestor of the home", func(t testing.TB, mode fs.FileMode) (string, string) {
			_, path, made := nestedHome(t, sharedDir{"shared", mode})
			return path, made[0]
		}},
		{"an ancestor above ~/.kube existing", func(t testing.TB, mode fs.FileMode) (string, string) {
			_, path, made := nestedHome(t, sharedDir{"shared", mode})
			mkdirMode(t, filepath.Dir(path), 0o755)
			return path, made[0]
		}},
	}
	for _, p := range places {
		for _, mode := range []fs.FileMode{0o775, 0o770, 0o720} {
			for _, private := range []bool{true, false} {
				name := p.name + ", " + mode.String()
				if private {
					name += ", a private group"
				} else {
					name += ", a shared group"
				}
				t.Run(name, func(t *testing.T) {
					requireSoundTestRoot(t)
					path, judged := p.build(t, mode)
					useGroupPrivacy(t, func(uint32) bool { return private })
					before := modeOf(t, judged)

					err := prepareKubeDir(path)

					if private && err != nil {
						t.Errorf("prepareKubeDir = %v, want the private group of the user accepted", err)
					}
					if !private {
						wantUnsafe(t, err)
						if _, statErr := os.Lstat(path); !os.IsNotExist(statErr) {
							t.Errorf("the dedicated file exists or cannot be read (%v)", statErr)
						}
					}
					if got := modeOf(t, judged); got != before {
						t.Errorf("the mode of the directory went from %o to %o: it is judged, never changed", before, got)
					}
				})
			}
		}
	}
}

// Without a group write bit the group does not matter: the seam is not what decides.
func TestAModeWithoutAGroupWriteBitIsAcceptedWhateverTheGroup(t *testing.T) {
	for _, mode := range []fs.FileMode{0o755, 0o750, 0o700, 0o705} {
		t.Run(mode.String(), func(t *testing.T) {
			requireSoundTestRoot(t)
			home, path, _ := nestedHome(t, sharedDir{"shared", mode | 0o700})
			mkdirMode(t, filepath.Dir(path), mode|0o700)
			if err := os.Chmod(home, mode|0o700); err != nil {
				t.Fatal(err)
			}
			useGroupPrivacy(t, func(uint32) bool { return false })

			if err := prepareKubeDir(path); err != nil {
				t.Errorf("prepareKubeDir = %v, want a directory with no group write bit accepted on a shared group", err)
			}
		})
	}
}

// The sticky bit excuses a writable ancestor, as before, whatever its group; it never excuses
// ~/.kube itself, the directory the tool writes its file into.
func TestTheStickyBitStillExcusesAnAncestorAndNeverTheKubeDirectory(t *testing.T) {
	t.Run("an ancestor of a shared group with the sticky bit", func(t *testing.T) {
		requireSoundTestRoot(t)
		_, path, _ := nestedHome(t, sharedDir{"shared", fs.ModeSticky | 0o775})
		useGroupPrivacy(t, func(uint32) bool { return false })
		if err := prepareKubeDir(path); err != nil {
			t.Errorf("prepareKubeDir = %v, want a sticky ancestor accepted", err)
		}
	})
	t.Run("~/.kube of a shared group with the sticky bit", func(t *testing.T) {
		requireSoundTestRoot(t)
		_, path, _ := nestedHome(t)
		mkdirMode(t, filepath.Dir(path), fs.ModeSticky|0o775)
		useGroupPrivacy(t, func(uint32) bool { return false })
		wantUnsafe(t, prepareKubeDir(path))
	})
	t.Run("~/.kube of a private group with the sticky bit", func(t *testing.T) {
		requireSoundTestRoot(t)
		_, path, _ := nestedHome(t)
		mkdirMode(t, filepath.Dir(path), fs.ModeSticky|0o775)
		useGroupPrivacy(t, func(uint32) bool { return true })
		if err := prepareKubeDir(path); err != nil {
			t.Errorf("prepareKubeDir = %v, want a private group accepted", err)
		}
	})
}

// A group that cannot be read, with the bit set, is a refusal wherever the directory is, the seam
// saying private or not.
func TestAGroupThatCannotBeReadIsRefusedWhereverItIs(t *testing.T) {
	for name, build := range map[string]func(t testing.TB) string{
		"~/.kube": func(t testing.TB) string {
			_, path, _ := nestedHome(t)
			mkdirMode(t, filepath.Dir(path), 0o775)
			return path
		},
		"the home": func(t testing.TB) string {
			home, path, _ := nestedHome(t)
			if err := os.Chmod(home, 0o775); err != nil {
				t.Fatal(err)
			}
			return path
		},
		"an ancestor": func(t testing.TB) string {
			_, path, _ := nestedHome(t, sharedDir{"shared", 0o775})
			return path
		},
	} {
		t.Run(name, func(t *testing.T) {
			requireSoundTestRoot(t)
			path := build(t)
			useGroupPrivacy(t, func(uint32) bool { return true })
			// The group is unreadable, and what it would have said (the primary one) must not be assumed.
			useGroup(t, uint32(os.Getgid()), false) //nolint:gosec // a gid is never negative
			wantUnsafe(t, prepareKubeDir(path))
		})
	}
}

// A private group that is not the primary group of the user is not "the user's own".
func TestAPrivateGroupThatIsNotThePrimaryGroupIsRefused(t *testing.T) {
	requireSoundTestRoot(t)
	_, path, _ := nestedHome(t)
	mkdirMode(t, filepath.Dir(path), 0o775)
	useGroup(t, foreignGroup(), true)
	useGroupPrivacy(t, func(uint32) bool { return true })
	wantUnsafe(t, prepareKubeDir(path))
}

// The same decision for Delete: the tool is not started for a ~/.kube or a home a shared group can
// write in, and it is for a private one.
func TestDeleteJudgesTheGroupOfTheKubeDirectoryAndOfTheHome(t *testing.T) {
	for _, where := range []string{"~/.kube", "the home"} {
		for _, private := range []bool{true, false} {
			name := where + ", a shared group"
			if private {
				name = where + ", a private group"
			}
			t.Run(name, func(t *testing.T) {
				forEachEngine(t, func(t *testing.T, shape engine.Shape) {
					requireSoundTestRoot(t)
					w := ancestorWorld(t)
					w.residue(t)
					if where == "~/.kube" {
						if err := os.Chmod(w.dir, 0o770); err != nil {
							t.Fatal(err)
						}
					} else if err := os.Chmod(w.home, 0o770); err != nil {
						t.Fatal(err)
					}
					useGroupPrivacy(t, func(uint32) bool { return private })
					var exchanges []fakecli.Exchange
					if private {
						exchanges = []fakecli.Exchange{kindExchange(w.argv("dev"), "", deleteStderr(shape, measuredDeleteOneNode), 0)}
					}
					fake := install(t, shape, exchanges)

					err := open(t, shape).Delete(context.Background(), w.name, w.path)

					if private {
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
						t.Errorf("%d process(es) started, want none: a shared group can write there", n)
					}
					if got := readFile(t, w.path); got != measuredEmptiedKubeconfig {
						t.Errorf("the dedicated file is %q after a refusal, want it untouched", got)
					}
				})
			})
		}
	}
}

// The default reading of the seam is the convention of the private groups: the primary group is
// private when it is named like the user (Debian and Ubuntu create one per user), shared otherwise
// (`users`, `domain users`). Any other group is not private as far as the user is concerned. The
// expectation is computed here from the same two lookups, whatever the machine calls its groups.
func TestTheDefaultPrivacyOfAGroupIsItsNameBeingTheNameOfTheUser(t *testing.T) {
	u, err := user.Current()
	if err != nil {
		t.Skipf("no current user here: %v", err)
	}
	primary := uint32(os.Getgid()) //nolint:gosec // a gid is never negative
	want := false
	if g, err := user.LookupGroupId(strconv.FormatUint(uint64(primary), 10)); err == nil {
		want = g.Name == u.Username
	}
	if got := groupIsPrivate(primary); got != want {
		t.Errorf("groupIsPrivate(%d) = %v, want %v (the user is %q)", primary, got, want, u.Username)
	}
	if groupIsPrivate(primary + 1234567) {
		t.Error("groupIsPrivate of a group that does not exist is true: an unknown group is not private")
	}
}
