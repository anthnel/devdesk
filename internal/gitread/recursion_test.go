package gitread

import (
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

func recursion(t *testing.T, r *gitrepo.Repo) bool {
	t.Helper()
	v, err := SubmoduleRecursion(t.Context(), r.Root)
	if err != nil {
		t.Fatalf("SubmoduleRecursion: %v", err)
	}
	return v
}

// The user's setting is read although the executor sets it to false in every command.
func TestTheUsersRecursionIsReadThroughTheExecutorsOwnValue(t *testing.T) {
	r := gitrepo.New(t)
	if recursion(t, r) {
		t.Error("nothing is set")
	}
	for value, want := range map[string]bool{
		"true": true, "yes": true, "on": true, "1": true, "2": true, "TRUE": true,
		"false": false, "no": false, "off": false, "0": false, "": false, "maybe": false,
	} {
		r.SetConfig("submodule.recurse", value)
		if got := recursion(t, r); got != want {
			t.Errorf("submodule.recurse=%q: %v, want %v", value, got, want)
		}
	}
}

func TestARecursionSetInTheGlobalFileOrLeftBareIsRead(t *testing.T) {
	userConfig(t, "[submodule]\n\trecurse = true\n")
	r := gitrepo.New(t)
	if !recursion(t, r) {
		t.Error("global true")
	}
	r.SetConfig("submodule.recurse", "false")
	if recursion(t, r) {
		t.Error("the repository's false is the last word")
	}
	userConfig(t, "[submodule]\n\trecurse\n")
	if !recursion(t, gitrepo.New(t)) {
		t.Error("a key with no value is true")
	}
}

func TestLastRecurseIgnoresTheCommandScope(t *testing.T) {
	for _, c := range []struct {
		out  string
		want bool
	}{
		{"", false},
		{"global\x00submodule.recurse\ntrue\x00command\x00submodule.recurse\nfalse\x00", true},
		{"global\x00submodule.recurse\ntrue\x00local\x00submodule.recurse\nfalse\x00command\x00submodule.recurse\ntrue\x00", false},
		{"global\x00submodule.recurse\x00", true},
		{"global\x00submodule.recurse\ntrue", false}, // cut: no record
	} {
		if got := lastRecurse(c.out); got != c.want {
			t.Errorf("lastRecurse(%q) = %v, want %v", c.out, got, c.want)
		}
	}
}

func FuzzLastRecurse(f *testing.F) {
	f.Add("global\x00submodule.recurse\ntrue\x00")
	f.Add("command\x00submodule.recurse\nfalse\x00local\x00submodule.recurse\x00")
	f.Fuzz(func(t *testing.T, s string) {
		_ = lastRecurse(s) // never panics, whatever git printed
	})
}
