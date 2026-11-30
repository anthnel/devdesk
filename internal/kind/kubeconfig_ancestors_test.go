//go:build unix

package kind

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-59b3a (DEVDESK-970), step A2: the ancestors of ~/.kube (lot 5, point 5; plan E19 to E23).
//
// prepareKubeDir judged the directory of the dedicated file (owner, nobody else may write in it) but
// not what leads to it. An uid that can write in a PARENT of ~/.kube without a sticky bit can rename
// ~/.kube, put its own directory in its place between the check and the write of the tool, and the
// credentials of the cluster land in its hands. The rule is the StrictModes one of OpenSSH, on the
// RESOLVED path: every parent of ~/.kube, from its own parent to the root, is a real directory (a
// link there is a race: refused), owned by root or by the user, and, when somebody else may write in
// it (othersCanWrite), carries the sticky bit (/tmp stays acceptable). It holds whether ~/.kube is a
// link or not, and so for Create AND Delete. The refusal is cluster.ClassKubeconfigUnsafe, nothing
// is created, changed or started.
//
// What the code is expected to offer (kubeconfig.go), named in the plan and NOT called by name here:
//
//	func checkAncestors(p string) error       // every parent of p up to the root
//	func ownedByUserOrRoot(info fs.FileInfo) bool
//
// These tests drive prepareKubeDir and Delete only, so they fail by assertion (and not by a
// missing symbol) until the rule exists. The directories they build live under t.TempDir(), the
// test root: a parent above it (the temporary directory of the machine) is real and judged for
// real, and a test root whose own ancestors do not pass the rule skips (see requireSoundTestRoot).
//
// A foreign owner cannot be made without root: useOwnerFor answers for one directory by name.

// sharedDir is one directory of the chain between the test root and the home.
type sharedDir struct {
	name string
	mode fs.FileMode
}

// nestedHome makes <root>/<dirs...>/home (the directories outermost first, each with its mode, the
// home 0700), points HOME at it and returns the home, the dedicated path of cluster dev and the
// directories it made. The root is made 0700 so that it is never the reason of a refusal.
func nestedHome(t testing.TB, dirs ...sharedDir) (home, path string, made []string) {
	t.Helper()
	root := t.TempDir()
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	parent := root
	for _, d := range dirs {
		parent = filepath.Join(parent, d.name)
		mkdirMode(t, parent, d.mode)
		made = append(made, parent)
	}
	home = filepath.Join(parent, "home")
	mkdirMode(t, home, 0o700)
	t.Setenv("HOME", home)
	isolateGroups(t)
	path, err := cluster.KubeconfigPath(home, mustNewName(t, "dev"))
	if err != nil {
		t.Fatal(err)
	}
	return home, path, made
}

// requireSoundTestRoot skips the test when the parents of the test root themselves do not pass the
// rule on this machine (a TMPDIR under a directory another user can write in, no sticky bit): the
// result would be about the machine, not about the code. The control is the same call the tests
// make, on a chain with nothing shared in it.
func requireSoundTestRoot(t testing.TB) {
	t.Helper()
	_, path, _ := nestedHome(t)
	if err := prepareKubeDir(path); err != nil {
		// On CI a TMPDIR that does not pass the rule would turn every test below into a skip and the
		// suite into a green that proves nothing: it fails there. On a developer machine it skips.
		if os.Getenv("CI") != "" {
			t.Fatalf("the parents of the temporary directory do not pass the rule on this CI runner (%v): the ancestor tests would all be skipped", err)
		}
		t.Skipf("the parents of the temporary directory do not pass the rule on this machine (%v): nothing to say about the code", err)
	}
}

// modesOf records the mode of each directory, to prove nothing was changed.
func modesOf(t testing.TB, dirs []string) []fs.FileMode {
	t.Helper()
	out := make([]fs.FileMode, len(dirs))
	for i, d := range dirs {
		info, err := os.Lstat(d)
		if err != nil {
			t.Fatal(err)
		}
		out[i] = info.Mode()
	}
	return out
}

// svcOwner makes the directory called name look owned by uid (ok false: unreadable); every other
// file keeps its real owner.
func svcOwner(t testing.TB, name string, uid uint32, ok bool) {
	t.Helper()
	useOwnerFor(t, func(info fs.FileInfo) (uint32, bool, bool) {
		if info.Name() == name {
			return uid, ok, true
		}
		return 0, false, false
	})
}

func foreignUID() uint32 { return uint32(os.Getuid()) + 1 } //nolint:gosec // a uid is never negative

func TestPrepareKubeDirJudgesEveryAncestor(t *testing.T) {
	const shared = "shared"
	tests := []struct {
		name  string
		chain []sharedDir // between the test root and the home, outermost first
		arm   func(t testing.TB)
		want  bool // accepted
	}{
		{"a sound chain", []sharedDir{{shared, 0o755}}, nil, true},
		{"an ancestor that others can write in, no sticky bit", []sharedDir{{shared, 0o777}}, nil, false},
		{"the same with the sticky bit (/tmp style)", []sharedDir{{shared, fs.ModeSticky | 0o777}}, nil, true},
		{"0757, others can write", []sharedDir{{shared, 0o757}}, nil, false},
		{"0702, others can write, the group cannot", []sharedDir{{shared, 0o702}}, nil, false},
		{"0775 of the primary group of the user", []sharedDir{{shared, 0o775}}, nil, true},
		{"0775 of another group", []sharedDir{{shared, 0o775}}, func(t testing.TB) { useGroup(t, foreignGroup(), true) }, false},
		{"0775 of a group that cannot be read", []sharedDir{{shared, 0o775}}, func(t testing.TB) { useGroup(t, 0, false) }, false},
		{"0775 of another group, with the sticky bit", []sharedDir{{shared, fs.ModeSticky | 0o775}}, func(t testing.TB) { useGroup(t, foreignGroup(), true) }, true},
		{"an ancestor of another uid", []sharedDir{{shared, 0o755}}, func(t testing.TB) { svcOwner(t, shared, foreignUID(), true) }, false},
		{"an ancestor of another uid, even with the sticky bit", []sharedDir{{shared, fs.ModeSticky | 0o777}}, func(t testing.TB) { svcOwner(t, shared, foreignUID(), true) }, false},
		{"an ancestor of root", []sharedDir{{shared, 0o755}}, func(t testing.TB) { svcOwner(t, shared, 0, true) }, true},
		{"an ancestor of root that others can write in, with the sticky bit", []sharedDir{{shared, fs.ModeSticky | 0o777}}, func(t testing.TB) { svcOwner(t, shared, 0, true) }, true},
		{"an ancestor whose owner cannot be read", []sharedDir{{shared, 0o755}}, func(t testing.TB) { svcOwner(t, shared, 0, false) }, false},
		{"a shared ancestor above a sound one, not only the nearest parent", []sharedDir{{shared, 0o777}, {"inner", 0o755}}, nil, false},
		{"a sound ancestor above a shared one", []sharedDir{{"outer", 0o755}, {shared, 0o777}}, nil, false},
	}
	for _, tt := range tests {
		for _, existing := range []bool{false, true} {
			name := tt.name + ", ~/.kube missing"
			if existing {
				name = tt.name + ", ~/.kube existing"
			}
			t.Run(name, func(t *testing.T) {
				requireSoundTestRoot(t)
				_, path, made := nestedHome(t, tt.chain...)
				dir := filepath.Dir(path)
				if existing {
					mkdirMode(t, dir, 0o755)
				}
				if tt.arm != nil {
					tt.arm(t)
				}
				before := modesOf(t, made)

				err := prepareKubeDir(path)

				if tt.want && err != nil {
					t.Fatalf("prepareKubeDir = %v, want the chain accepted", err)
				}
				if !tt.want {
					wantUnsafe(t, err)
					if !existing {
						if _, err := os.Lstat(dir); !os.IsNotExist(err) {
							t.Errorf("~/.kube exists or cannot be read (%v): a refused chain creates nothing", err)
						}
					}
				}
				if got := modesOf(t, made); !slices.Equal(got, before) {
					t.Errorf("the modes of the ancestors went from %v to %v: they are judged, never changed", before, got)
				}
				switch {
				case tt.want && !existing:
					if got := modeOf(t, dir); got != 0o700 {
						t.Errorf("~/.kube has the mode %o, want 700 (created private)", got)
					}
				case tt.want && existing:
					if got := modeOf(t, dir); got != 0o755 {
						t.Errorf("an accepted ~/.kube went from 755 to %o: it is left as it is", got)
					}
				}
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Errorf("the dedicated file exists or cannot be read (%v): nothing is written", err)
				}
			})
		}
	}
}

// The home is the first ancestor of ~/.kube and is judged like the others.
func TestPrepareKubeDirJudgesTheHomeItself(t *testing.T) {
	for name, tt := range map[string]struct {
		mode fs.FileMode
		want bool
	}{
		"0700":                 {0o700, true},
		"0755":                 {0o755, true},
		"0777 without sticky":  {0o777, false},
		"0757 without sticky":  {0o757, false},
		"0777 with the sticky": {fs.ModeSticky | 0o777, true},
	} {
		t.Run(name, func(t *testing.T) {
			requireSoundTestRoot(t)
			home, path, _ := nestedHome(t)
			if err := os.Chmod(home, tt.mode); err != nil {
				t.Fatal(err)
			}
			err := prepareKubeDir(path)
			if tt.want && err != nil {
				t.Errorf("prepareKubeDir = %v, want a home of mode %v accepted", err, tt.mode)
			}
			if !tt.want {
				wantUnsafe(t, err)
				if _, err := os.Lstat(filepath.Dir(path)); !os.IsNotExist(err) {
					t.Errorf("~/.kube exists or cannot be read (%v)", err)
				}
			}
		})
	}
}

// A refusal explains itself in the log and never names a path in the sentence or in Error().
func TestAnAncestorRefusalIsInTheLogOnly(t *testing.T) {
	requireSoundTestRoot(t)
	_, path, made := nestedHome(t, sharedDir{"shared", 0o777})

	err := prepareKubeDir(path)

	wantUnsafe(t, err)
	classified := wantClass(t, err, cluster.ClassKubeconfigUnsafe, "")
	if !strings.Contains(classified.LogText(), "a parent of the kubeconfig directory can be changed by another user") {
		t.Errorf("LogText = %q, want the reason of lot 5 in it", classified.LogText())
	}
	for _, text := range []string{classified.Error(), classified.UserMessage()} {
		if strings.Contains(text, made[0]) || strings.Contains(text, "shared") || strings.Contains(text, "/") {
			t.Errorf("%q names a path: the cause is for the log", text)
		}
	}
}

// ── ~/.kube is a link: the RESOLVED path is judged, ancestors included (E19) ────

func TestPrepareKubeDirJudgesTheAncestorsOfWhatALinkReaches(t *testing.T) {
	t.Run("a link to a directory under a shared ancestor", func(t *testing.T) {
		requireSoundTestRoot(t)
		_, path, made := nestedHome(t, sharedDir{"shared", 0o777})
		target := filepath.Join(made[0], "kube")
		mkdirMode(t, target, 0o700)
		writeMode(t, filepath.Join(target, "keep"), "mine\n", 0o600)
		if err := os.Symlink(target, filepath.Dir(path)); err != nil {
			t.Fatal(err)
		}
		before := modeOf(t, target)

		wantUnsafe(t, prepareKubeDir(path))

		if got := modeOf(t, target); got != before {
			t.Errorf("the target went from mode %o to %o", before, got)
		}
		if readFile(t, filepath.Join(target, "keep")) != "mine\n" {
			t.Error("the content behind the link was touched")
		}
		if !isLink(t, filepath.Dir(path)) {
			t.Error("~/.kube is not a link any more")
		}
	})
	t.Run("the same under a sticky ancestor", func(t *testing.T) {
		requireSoundTestRoot(t)
		_, path, made := nestedHome(t, sharedDir{"shared", fs.ModeSticky | 0o777})
		target := filepath.Join(made[0], "kube")
		mkdirMode(t, target, 0o700)
		if err := os.Symlink(target, filepath.Dir(path)); err != nil {
			t.Fatal(err)
		}
		if err := prepareKubeDir(path); err != nil {
			t.Errorf("prepareKubeDir = %v, want a link under a sticky ancestor accepted", err)
		}
		if !isLink(t, filepath.Dir(path)) {
			t.Error("~/.kube is not a link any more")
		}
	})
	t.Run("a link to a directory under a sound ancestor", func(t *testing.T) {
		requireSoundTestRoot(t)
		home, path, _ := nestedHome(t)
		target := filepath.Join(home, "dotfiles", "kube")
		if err := os.MkdirAll(target, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Dir(path)); err != nil {
			t.Fatal(err)
		}
		if err := prepareKubeDir(path); err != nil {
			t.Errorf("prepareKubeDir = %v, want a link into the home accepted", err)
		}
	})
	t.Run("a link that cannot be resolved", func(t *testing.T) {
		requireSoundTestRoot(t)
		home, path, _ := nestedHome(t)
		missing := filepath.Join(home, "missing")
		if err := os.Symlink(missing, filepath.Dir(path)); err != nil {
			t.Fatal(err)
		}

		err := prepareKubeDir(path)

		wantUnsafe(t, err)
		classified := wantClass(t, err, cluster.ClassKubeconfigUnsafe, "")
		if !strings.Contains(classified.LogText(), "the directory of the kubeconfig cannot be resolved") {
			t.Errorf("LogText = %q, want `the directory of the kubeconfig cannot be resolved`", classified.LogText())
		}
		if _, err := os.Lstat(missing); !os.IsNotExist(err) {
			t.Errorf("the target of the dangling link now exists (%v)", err)
		}
	})
	t.Run("a home reached through a link: the real chain is judged", func(t *testing.T) {
		requireSoundTestRoot(t)
		_, _, made := nestedHome(t, sharedDir{"shared", 0o777})
		realHome := filepath.Join(made[0], "home")
		// HOME is a link, in a place nobody else can write in, to the real home.
		linkRoot := t.TempDir()
		if err := os.Chmod(linkRoot, 0o700); err != nil {
			t.Fatal(err)
		}
		linkHome := filepath.Join(linkRoot, "home-link")
		if err := os.Symlink(realHome, linkHome); err != nil {
			t.Fatal(err)
		}
		t.Setenv("HOME", linkHome)
		path, err := cluster.KubeconfigPath(linkHome, mustNewName(t, "dev"))
		if err != nil {
			t.Fatal(err)
		}

		wantUnsafe(t, prepareKubeDir(path))
		if _, err := os.Lstat(filepath.Join(realHome, ".kube")); !os.IsNotExist(err) {
			t.Errorf("~/.kube was created behind the link (%v)", err)
		}
	})
}

// ── Delete: the same rule, one function (E20, E23) ──────────────────────────

func ancestorWorld(t testing.TB, dirs ...sharedDir) dedicatedWorld {
	t.Helper()
	home, path, _ := nestedHome(t, dirs...)
	return dedicatedWorld{home: home, dir: filepath.Dir(path), path: path, name: mustNewName(t, "dev")}
}

func TestDeleteRefusesAHomeUnderASharedDirectory(t *testing.T) {
	for _, existing := range []bool{false, true} {
		name := "~/.kube missing"
		if existing {
			name = "~/.kube holding the residue of the tool"
		}
		t.Run(name, func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				requireSoundTestRoot(t)
				w := ancestorWorld(t, sharedDir{"shared", 0o777})
				if existing {
					w.residue(t)
				}
				fake := install(t, shape, nil) // the tool must not start

				err := open(t, shape).Delete(context.Background(), w.name, w.path)

				classified := wantClass(t, err, cluster.ClassKubeconfigUnsafe, cluster.OpDelete)
				if got, want := classified.UserMessage(), msgKubeconfigUnsafe("dev"); got != want {
					t.Errorf("UserMessage = %q, want %q", got, want)
				}
				if classified.Name != w.name {
					t.Errorf("Name = %q, want %q", classified.Name, w.name)
				}
				assertNeutral(t, err)
				if n := len(fake.Invocations()); n != 0 {
					t.Errorf("%d process(es) started, want none: a home under a shared directory is not handed to the tool", n)
				}
				if existing {
					if got := readFile(t, w.path); got != measuredEmptiedKubeconfig {
						t.Errorf("the dedicated file is %q after a refusal, want it untouched", got)
					}
				} else if _, err := os.Lstat(w.dir); !os.IsNotExist(err) {
					t.Errorf("~/.kube exists or cannot be read (%v): a refused home creates nothing", err)
				}
			})
		})
	}
}

// The sticky bit is what makes a shared ancestor acceptable, for Delete as for the rest, and the
// delete then goes through as it did before the rule.
func TestDeleteAcceptsAHomeUnderAStickyDirectory(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		requireSoundTestRoot(t)
		w := ancestorWorld(t, sharedDir{"shared", fs.ModeSticky | 0o777})
		w.residue(t)
		install(t, shape, []fakecli.Exchange{kindExchange(w.argv("dev"), "", deleteStderr(shape, measuredDeleteOneNode), 0)})

		if err := open(t, shape).Delete(context.Background(), w.name, w.path); err != nil {
			t.Fatalf("Delete = %v, want nil", err)
		}
		if w.exists() {
			t.Error("the kept file is still there")
		}
	})
}

// A directory of a service uid above the home is refused for Delete too (E23: accepted change).
func TestDeleteRefusesAHomeUnderADirectoryOfAnotherUser(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		requireSoundTestRoot(t)
		w := ancestorWorld(t, sharedDir{"srv", 0o755})
		w.residue(t)
		svcOwner(t, "srv", foreignUID(), true)
		fake := install(t, shape, nil)

		err := open(t, shape).Delete(context.Background(), w.name, w.path)

		_ = wantClass(t, err, cluster.ClassKubeconfigUnsafe, cluster.OpDelete)
		assertNeutral(t, err)
		if n := len(fake.Invocations()); n != 0 {
			t.Errorf("%d process(es) started, want none", n)
		}
	})
}
