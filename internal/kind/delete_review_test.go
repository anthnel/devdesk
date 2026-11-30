//go:build unix

package kind

import (
	"context"
	"errors"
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

// OC-59b2 (DEVDESK-970): the findings of the code and security reviews of the delivered Delete,
// pinned as tests (M1, M2 and M4 of the security and code reviews, I1). Same conventions as
// delete_test.go: fakecli strict when the tool must not start (no exchange), stubRunner when the
// machine has to be read at the moment of the call.
//
// What the code is expected to offer on top of delete_test.go and kubeconfig_test.go:
//
//	var groupOf = func(info fs.FileInfo) (gid uint32, ok bool) // kubeconfig_unix.go, next to ownerOf
//
// Delete recomputes the dedicated path from os.UserHomeDir() and the name
// (cluster.KubeconfigPath) and refuses any other path with cluster.ErrKubeconfigPath, even one
// that passes cluster.CheckKubeconfig. The tests of delete_test.go build their path from the home
// they set in $HOME (kubeFixture does it).

// listing is the proof a refused Delete changed nothing: the names under dir and their
// modes, as they were.
func listing(t testing.TB, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, e.Name()+" "+info.Mode().String())
	}
	return out
}

// ── M2: the path is the one of the home of the user ─────────────────────────

// A path that passes cluster.CheckKubeconfig (absolute, clean, .../.kube/devdesk-<name>.yaml) but
// is not under the user's home is not the dedicated file: refused as every other path that is
// not, before anything is read, started or created.
func TestDeleteRefusesADedicatedPathOutsideTheHomeOfTheUser(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		w := newWorld(t)
		fake := install(t, shape, nil) // strict, no exchange
		b := open(t, shape)

		elsewhere := t.TempDir()
		kubeDir := filepath.Join(elsewhere, ".kube")
		mkdirMode(t, kubeDir, 0o700)
		residue := filepath.Join(kubeDir, "devdesk-dev.yaml")
		writeMode(t, residue, measuredEmptiedKubeconfig, 0o600)
		missing := filepath.Join(t.TempDir(), "not-created", ".kube", "devdesk-dev.yaml")

		for name, path := range map[string]string{
			"a directory that holds a residue":        residue,
			"a directory that does not exist":         missing,
			"the same home, written through its link": linkedHome(t, w.home),
		} {
			if err := cluster.CheckKubeconfig(w.name, path); err != nil {
				t.Fatalf("%s: the path must pass CheckKubeconfig to prove the recomputation is what refuses it: %v", name, err)
			}
			err := b.Delete(context.Background(), w.name, path)
			if !errors.Is(err, cluster.ErrKubeconfigPath) {
				t.Errorf("%s: Delete = %v, want an error that matches ErrKubeconfigPath", name, err)
			}
			if errors.As(err, new(*cluster.Error)) {
				t.Errorf("%s: %v is a classified failure, want the reason of the input", name, err)
			}
			assertNeutral(t, err)
		}
		if n := len(fake.Invocations()); n != 0 {
			t.Errorf("%d process(es) started, want none", n)
		}
		if got := readFile(t, residue); got != measuredEmptiedKubeconfig {
			t.Errorf("the file of another directory was touched: %q", got)
		}
		if _, err := os.Lstat(filepath.Dir(filepath.Dir(missing))); !os.IsNotExist(err) {
			t.Errorf("a directory was created for a path that is not the user's (%v)", err)
		}
		if _, err := os.Lstat(w.dir); !os.IsNotExist(err) {
			t.Errorf("~/.kube of the user was created for a refused path (%v)", err)
		}
	})
}

// linkedHome makes a second name for home (a symbolic link next to it) and returns the dedicated
// path written through it: the same directory, but not the path of $HOME.
func linkedHome(t testing.TB, home string) string {
	t.Helper()
	link := filepath.Join(t.TempDir(), "home-link")
	if err := os.Symlink(home, link); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(link, ".kube", "devdesk-dev.yaml")
}

// $HOME empty or relative gives no home to compare with: refused before any input or output.
// The reason is not pinned (an error of the input, or a classified failure), the neutrality and
// the absence of effects are.
func TestDeleteRefusesWhenTheHomeIsNotAnAbsolutePath(t *testing.T) {
	for name, home := range map[string]string{"empty": "", "relative": "relative-home", "dot": "."} {
		t.Run(name, func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				w := newWorld(t)
				t.Setenv("HOME", home)
				fake := install(t, shape, nil)

				err := open(t, shape).Delete(context.Background(), w.name, w.path)

				if err == nil {
					t.Fatal("Delete accepted a dedicated path with no absolute home to check it against")
				}
				assertNeutral(t, err)
				if n := len(fake.Invocations()); n != 0 {
					t.Errorf("%d process(es) started, want none", n)
				}
				if _, err := os.Lstat(w.dir); !os.IsNotExist(err) {
					t.Errorf("~/.kube was created (%v)", err)
				}
				if home != "" && home != "." {
					if _, err := os.Lstat(home); !os.IsNotExist(err) {
						t.Errorf("a directory named after the relative home was created in the working directory (%v)", err)
					}
				}
			})
		})
	}
}

// ── M1: a directory others can write in ─────────────────────────────────────

func TestDeleteRefusesAKubeDirectoryOthersCanWriteIn(t *testing.T) {
	tests := []struct {
		name  string
		mode  fs.FileMode
		group func(testing.TB)
		link  bool // ~/.kube is a link to the directory
	}{
		{"0777", 0o777, nil, false},
		{"0777 and sticky", fs.ModeSticky | 0o777, nil, false},
		{"0757", 0o757, nil, false},
		{"0775 of another group", 0o775, func(t testing.TB) { useGroup(t, foreignGroup(), true) }, false},
		{"0775 of a group that cannot be read", 0o775, func(t testing.TB) { useGroup(t, 0, false) }, false},
		{"a link to a 0777 directory", 0o777, nil, true},
		{"a link to a 0775 directory of another group", 0o775, func(t testing.TB) { useGroup(t, foreignGroup(), true) }, true},
	}
	for _, tt := range tests {
		forEachEngine(t, func(t *testing.T, shape engine.Shape) {
			t.Run(tt.name, func(t *testing.T) {
				w := newWorld(t)
				real := w.dir
				if tt.link {
					real = filepath.Join(w.home, "dotfiles-kube")
					if err := os.Symlink(real, w.dir); err != nil {
						t.Fatal(err)
					}
				}
				mkdirMode(t, real, tt.mode)
				before, modeBefore := listing(t, real), modeOf(t, real)
				if tt.group != nil {
					tt.group(t)
				}
				fake := install(t, shape, nil) // the tool must not start

				err := open(t, shape).Delete(context.Background(), w.name, w.path)

				classified := wantClass(t, err, cluster.ClassKubeconfigUnsafe, cluster.OpDelete)
				if got, want := classified.UserMessage(), msgKubeconfigUnsafe("dev"); got != want {
					t.Errorf("UserMessage = %q, want %q", got, want)
				}
				assertNeutral(t, err)
				if n := len(fake.Invocations()); n != 0 {
					t.Errorf("%d process(es) started, want none: a directory others write in is not handed to the tool", n)
				}
				if got := listing(t, real); !slices.Equal(got, before) {
					t.Errorf("the directory went from %q to %q: nothing is written", before, got)
				}
				if got := modeOf(t, real); got != modeBefore {
					t.Errorf("the mode of the directory went from %o to %o", modeBefore, got)
				}
			})
		})
	}
}

// 0775 of the user's own primary group is what Ubuntu gives and stays accepted: the delete goes
// through, the mode is left alone.
func TestDeleteAcceptsAKubeDirectoryOfTheUsersOwnGroup(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		w := newWorld(t)
		mkdirMode(t, w.dir, 0o775)
		writeMode(t, w.path, measuredEmptiedKubeconfig, 0o600)
		install(t, shape, []fakecli.Exchange{kindExchange(w.argv("dev"), "", deleteStderr(shape, measuredDeleteOneNode), 0)})

		if err := open(t, shape).Delete(context.Background(), w.name, w.path); err != nil {
			t.Fatalf("Delete = %v, want nil", err)
		}
		if got := modeOf(t, w.dir); got != 0o775 {
			t.Errorf("~/.kube went from 775 to %o: an accepted directory is left as it is", got)
		}
		if w.exists() {
			t.Error("the kept file is still there")
		}
	})
}

// ── M2 b: a link is never a reason to change a mode ─────────────────────────

// ~/.kube is a link to a directory of 0755: the delete goes through and the directory behind the
// link is still 0755 (the file layer made no chmod through the link), the link still a link.
func TestDeleteLeavesTheModeOfTheDirectoryBehindAKubeLink(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		w := newWorld(t)
		real := filepath.Join(w.home, "dotfiles", "kube")
		if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
			t.Fatal(err)
		}
		mkdirMode(t, real, 0o755)
		if err := os.Symlink(real, w.dir); err != nil {
			t.Fatal(err)
		}
		install(t, shape, []fakecli.Exchange{kindExchange(w.argv("dev"), "", deleteStderr(shape, measuredDeleteUnknown), 0)})

		if err := open(t, shape).Delete(context.Background(), w.name, w.path); err != nil {
			t.Fatalf("Delete = %v, want nil", err)
		}
		if got := modeOf(t, real); got != 0o755 {
			t.Errorf("the directory behind the ~/.kube link went from 755 to %o", got)
		}
		if !isLink(t, w.dir) {
			t.Error("~/.kube is not a link any more")
		}
	})
}

// ── M4: a file with another name ─────────────────────────────────────────────

func TestDeleteRefusesADedicatedFileThatIsAHardLinkToAnotherFile(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		w := newWorld(t)
		mkdirMode(t, w.dir, 0o700)
		config := filepath.Join(w.dir, "config")
		writeMode(t, config, "users: [me]\n", 0o600)
		if err := os.Link(config, w.path); err != nil {
			t.Skipf("no hard link here: %v", err)
		}
		fake := install(t, shape, nil)

		err := open(t, shape).Delete(context.Background(), w.name, w.path)

		classified := wantClass(t, err, cluster.ClassKubeconfigUnsafe, cluster.OpDelete)
		if got, want := classified.UserMessage(), msgKubeconfigUnsafe("dev"); got != want {
			t.Errorf("UserMessage = %q, want %q", got, want)
		}
		assertNeutral(t, err)
		if n := len(fake.Invocations()); n != 0 {
			t.Errorf("%d process(es) started, want none: the tool would rewrite the user's own config through that name", n)
		}
		if got := readFile(t, config); got != "users: [me]\n" || modeOf(t, config) != 0o600 {
			t.Errorf("the other name of the file was touched: %q", got)
		}
		if !w.exists() {
			t.Error("the dedicated name was removed: a file that is not ours is left alone")
		}
	})
}

// ── I1: a failure of the file system is a failure, not a statement about the file ──

// ~/.kube that cannot be searched, and a home that cannot be written to: ClassUnknown (the
// generic sentence), the operation set, the tool not started, no path in what is shown. The
// reason goes to the log.
func TestDeleteAnIOErrorIsAnUnknownFailureAndStartsNothing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every directory: there is no permission error to provoke")
	}
	setups := map[string]func(t *testing.T, w dedicatedWorld){
		"~/.kube of mode 000": func(t *testing.T, w dedicatedWorld) {
			mkdirMode(t, w.dir, 0o700)
			chmodUntilCleanup(t, w.dir, 0o000)
		},
		"~/.kube of mode 600 (no search permission)": func(t *testing.T, w dedicatedWorld) {
			mkdirMode(t, w.dir, 0o700)
			chmodUntilCleanup(t, w.dir, 0o600)
		},
		"a home that cannot be written to": func(t *testing.T, w dedicatedWorld) {
			chmodUntilCleanup(t, w.home, 0o500)
		},
	}
	for name, setup := range setups {
		t.Run(name, func(t *testing.T) {
			forEachEngine(t, func(t *testing.T, shape engine.Shape) {
				w := newWorld(t)
				setup(t, w)
				fake := install(t, shape, nil)

				err := open(t, shape).Delete(context.Background(), w.name, w.path)

				classified := wantClass(t, err, cluster.ClassUnknown, cluster.OpDelete)
				if got, want := classified.Error(), "cluster delete failed: unknown"; got != want {
					t.Errorf("Error() = %q, want the fixed %q", got, want)
				}
				if classified.UserMessage() != cluster.MsgFailed {
					t.Errorf("UserMessage = %q, want %q", classified.UserMessage(), cluster.MsgFailed)
				}
				for _, shown := range []string{classified.Error(), classified.UserMessage()} {
					if strings.Contains(shown, w.home) {
						t.Errorf("%q holds a path", shown)
					}
				}
				assertNeutral(t, err)
				if n := len(fake.Invocations()); n != 0 {
					t.Errorf("%d process(es) started, want none", n)
				}
			})
		})
	}
}

// chmodUntilCleanup sets a mode on path and puts a usable one back before the temporary
// directory is removed.
func chmodUntilCleanup(t *testing.T, path string, mode fs.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
}

// The file the tool was going to leave behind was removed by someone else while it ran: it is
// gone, which is what the delete wanted. nil.
func TestDeleteWhenAThirdPartyRemovesTheFileWhileTheToolRuns(t *testing.T) {
	shape := useEngine(t, engine.Docker)
	w := newWorld(t)
	w.residue(t)
	stub := &stubRunner{fn: func(context.Context, []string, invocation) (outcome, error) {
		if err := os.Remove(w.path); err != nil {
			t.Error(err)
		}
		return outcome{Stderr: []byte(measuredDeleteOneNode)}, nil
	}}
	useRunner(t, stub)

	if err := open(t, shape).Delete(context.Background(), w.name, w.path); err != nil {
		t.Errorf("Delete = %v, want nil: a file that is already gone is a success", err)
	}
	if len(stub.calls) != 1 {
		t.Errorf("the tool ran %d times, want once", len(stub.calls))
	}
}
