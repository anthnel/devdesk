package cluster_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-62 (DEVDESK-879), step 62a.1: where a listed cluster comes from, as far as the dedicated
// kubeconfig tells. cluster.ReadOrigin looks at <home>/.kube/devdesk-<name>.yaml with os.Lstat and
// never opens it (OC-66 criterion 4: DevDesk never reads a kubeconfig). The answer is a display,
// never a proof: anyone can create a file of that name.
//
// Needs, to compile:
//
//	type Origin int; const (OriginUnknown Origin = iota; OriginDevDesk; OriginOther)
//	func (Origin) String() string
//	func ReadOrigin(home string, ref Name) (Origin, string)

func dedicatedPath(home, name string) string {
	return filepath.Join(home, ".kube", "devdesk-"+name+".yaml")
}

// writeDedicated creates the dedicated file of name under home the way the tool leaves it.
func writeDedicated(t *testing.T, home, name string, mode os.FileMode) string {
	t.Helper()
	path := dedicatedPath(home, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("apiVersion: v1\nkind: Config\n"), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadOriginOfARegularFileIsDevDesk(t *testing.T) {
	home := t.TempDir()
	want := writeDedicated(t, home, "dev", 0o600)

	origin, path := cluster.ReadOrigin(home, mustName(t, "dev"))

	if origin != cluster.OriginDevDesk {
		t.Errorf("origin = %v, want OriginDevDesk: a regular file stands at the dedicated path", origin)
	}
	if path != want {
		t.Errorf("path = %q, want %q", path, want)
	}
}

// The path is the one cluster.KubeconfigPath computes: one source for the origin and for the path
// that PR 66 copies, so the two cannot drift.
func TestReadOriginReturnsTheDedicatedPathOfKubeconfigPath(t *testing.T) {
	home := t.TempDir()
	ref := mustName(t, "ci-2")
	want, err := cluster.KubeconfigPath(home, ref)
	if err != nil {
		t.Fatal(err)
	}

	for name, prepare := range map[string]func(){
		"absent":  func() {},
		"present": func() { writeDedicated(t, home, "ci-2", 0o600) },
	} {
		prepare()
		if _, path := cluster.ReadOrigin(home, ref); path != want {
			t.Errorf("%s: path = %q, want %q", name, path, want)
		}
	}
}

func TestReadOriginOfAnAbsentFileIsOther(t *testing.T) {
	ref := mustName(t, "dev")

	t.Run("~/.kube exists, the file does not", func(t *testing.T) {
		home := t.TempDir()
		if err := os.Mkdir(filepath.Join(home, ".kube"), 0o700); err != nil {
			t.Fatal(err)
		}
		origin, path := cluster.ReadOrigin(home, ref)
		if origin != cluster.OriginOther {
			t.Errorf("origin = %v, want OriginOther", origin)
		}
		if path != dedicatedPath(home, "dev") {
			t.Errorf("path = %q, want the dedicated one even when the file is absent", path)
		}
	})

	t.Run("~/.kube does not exist", func(t *testing.T) {
		home := t.TempDir()
		if origin, _ := cluster.ReadOrigin(home, ref); origin != cluster.OriginOther {
			t.Errorf("origin = %v, want OriginOther", origin)
		}
	})

	t.Run("the file of another cluster is not this one's", func(t *testing.T) {
		home := t.TempDir()
		writeDedicated(t, home, "ci", 0o600)
		if origin, _ := cluster.ReadOrigin(home, ref); origin != cluster.OriginOther {
			t.Errorf("origin of dev = %v, want OriginOther: only devdesk-ci.yaml exists", origin)
		}
	})
}

// A name DevDesk would not create has no dedicated file: no path is built, nothing is looked at.
func TestReadOriginOfAZeroNameIsOtherWithoutIO(t *testing.T) {
	home := t.TempDir()
	// A file that would be read if the zero name were turned into "devdesk-.yaml".
	writeDedicated(t, home, "", 0o600)

	origin, path := cluster.ReadOrigin(home, cluster.Name{})

	if origin != cluster.OriginOther || path != "" {
		t.Errorf("ReadOrigin(home, Name{}) = (%v, %q), want (OriginOther, \"\")", origin, path)
	}
}

// Not knowing is not knowing it is a no: a home that cannot be trusted is Unknown, and nothing is
// looked at (a relative path would be resolved against the working directory).
func TestReadOriginWithARelativeHomeIsUnknown(t *testing.T) {
	for _, home := range []string{"rel", "", "./home", "~"} {
		origin, path := cluster.ReadOrigin(home, mustName(t, "dev"))
		if origin != cluster.OriginUnknown || path != "" {
			t.Errorf("ReadOrigin(%q, dev) = (%v, %q), want (OriginUnknown, \"\")", home, origin, path)
		}
	}
}

func TestOriginStrings(t *testing.T) {
	for _, c := range []struct {
		origin cluster.Origin
		want   string
	}{
		{cluster.OriginDevDesk, "DevDesk"},
		{cluster.OriginOther, "other"},
		{cluster.OriginUnknown, ""},
	} {
		if got := c.origin.String(); got != c.want {
			t.Errorf("Origin(%d).String() = %q, want %q", int(c.origin), got, c.want)
		}
	}
}

// The zero value is the cautious one: a row built without a read says nothing about its origin.
func TestTheZeroOriginIsUnknown(t *testing.T) {
	var zero cluster.Origin
	if zero != cluster.OriginUnknown {
		t.Errorf("the zero Origin is %v, want OriginUnknown", zero)
	}
}

// What the file holds is never looked at: a file full of garbage, or one that holds a secret, is
// still the dedicated one.
func TestReadOriginDoesNotLookAtTheContent(t *testing.T) {
	home := t.TempDir()
	path := dedicatedPath(home, "dev")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte{0x00, 0xff, 0xfe, 'n', 'o', 't', ' ', 'y', 'a', 'm', 'l'}, 0o600); err != nil {
		t.Fatal(err)
	}
	if origin, _ := cluster.ReadOrigin(home, mustName(t, "dev")); origin != cluster.OriginDevDesk {
		t.Errorf("origin = %v, want OriginDevDesk whatever the file holds", origin)
	}
}
