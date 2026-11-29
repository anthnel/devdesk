package app

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/canary"
)

// OC-50 (DEVDESK-865), criterion 2, the reusable half: a decoy working directory.
//
// A repository the user opens can hold a .env and Compose files, and S7 says DevDesk
// reads none of them. The static guard (internal/engineguard/compose_guard_test.go,
// TestNoComposeFileIsRead) proves the module never spells such a name; this decoy is the
// run-time proof that, with those files sitting in the current directory, the value
// SECRET=canary reaches no cache, log, message, screen, clipboard, argv or child
// environment while the view runs its actions.
//
// composeDecoyDir(t) is the helper the later stories reuse (OC-53 and OC-54 run `K` and
// `D` on a Compose project, OC-51 shows its name): create the decoy, run the story's
// actions, then assert the surfaces of canary.Surfaces are clean AND decoy.AssertUntouched.
// It is declared here, in a _test.go file, and not in internal/testutil/canary on purpose:
// a non-test file that writes ".env" and "compose.yaml" would be a site of the guard itself
// (it scans every non-test .go file of the module) and would need an exception. This is the copy of the
// helper declared, with the same name, in internal/ui/containers/compose_decoy_test.go (the view's half); moving
// both to one shared place is an open question of OC-50.
//
// What the decoy does NOT prove: that nothing read the files. Reading leaves no trace the
// test could see (atime is not reliable), and a read that shows nothing is the static
// guard's business. It proves that what was read did not travel.

// decoyFiles are the files the decoy holds, with the content of each. Every one carries
// the canary, in the place a real file would hold a secret or a name DevDesk could show:
// an environment entry, an image, a service, a label, a container name.
var decoyFiles = map[string]string{
	".env":                        canary.Entry + "\n",
	".env.local":                  canary.Entry + "\nOTHER=" + canary.Value + "\n",
	".env.production":             "export " + canary.Entry + "\n",
	"compose.yaml":                composeBody("web"),
	"podman-compose.yaml":         composeBody("pod"),
	"compose.override.yaml":       composeBody("web-override"),
	"docker-compose.yml":          composeBody("legacy"),
	"docker-compose.override.yml": composeBody("legacy-override"),
}

// composeBody is a Compose file that names the canary as an image, a service, a container
// name, an environment value and a label: everything a Compose reader could surface.
func composeBody(service string) string {
	return "name: " + canary.Value + "-project\n" +
		"services:\n" +
		"  " + service + ":\n" +
		"    image: " + canary.Value + "/" + service + ":latest\n" +
		"    container_name: " + canary.Value + "-" + service + "\n" +
		"    environment:\n" +
		"      - " + canary.Entry + "\n" +
		"    labels:\n" +
		"      com.docker.compose.project: " + canary.Value + "\n"
}

// composeDecoy is the decoy directory: where it is and what it held when it was made.
type composeDecoy struct {
	Dir   string
	files map[string]decoyStat
}

type decoyStat struct {
	body string
	mode os.FileMode
	mod  int64
}

// composeDecoyDir creates a temporary directory holding decoyFiles and makes it the
// current directory of the test until it ends (t.Chdir: no t.Parallel). The directory is
// not named after the test, so its path never holds the value for nothing (the same habit
// as canary.Home), and it is removed at the end.
func composeDecoyDir(t *testing.T) *composeDecoy {
	t.Helper()
	dir, err := os.MkdirTemp("", "dd-decoy-")
	if err != nil {
		t.Fatalf("decoy: creating a directory: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	d := &composeDecoy{Dir: dir, files: map[string]decoyStat{}}
	for name, body := range decoyFiles {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatalf("decoy: writing %s: %v", name, err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("decoy: %v", err)
		}
		d.files[name] = decoyStat{body: body, mode: info.Mode(), mod: info.ModTime().UnixNano()}
	}
	t.Chdir(dir)
	return d
}

// Surface is every file name and content of the decoy: the value IS there (that is the
// point), so it is for canary.AssertPresent, never for AssertAbsent.
func (d *composeDecoy) Surface() canary.Surface { return canary.Files("decoy directory", d.Dir) }

// Problems lists what differs from the decoy as it was made: a file removed, renamed,
// rewritten or re-moded, or added (a cache DevDesk wrote next to the repository's own files
// is a leak of its own kind). Empty means untouched.
func (d *composeDecoy) Problems() []string {
	entries, err := os.ReadDir(d.Dir)
	if err != nil {
		return []string{"cannot read the decoy directory: " + err.Error()}
	}
	var got, want []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	for name := range d.files {
		want = append(want, name)
	}
	sort.Strings(got)
	sort.Strings(want)
	var out []string
	if !slices.Equal(got, want) {
		out = append(out, fmt.Sprintf("the decoy directory holds %q, want exactly %q: a file was added, removed or renamed", got, want))
	}
	for name, was := range d.files {
		path := filepath.Join(d.Dir, name)
		body, err := os.ReadFile(path)
		if err != nil {
			continue // already reported as a removed file
		}
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		if !bytes.Equal(body, []byte(was.body)) || info.Mode() != was.mode || info.ModTime().UnixNano() != was.mod {
			out = append(out, "decoy file "+name+" was written to or changed")
		}
	}
	sort.Strings(out)
	return out
}

// AssertUntouched fails the test when Problems is not empty.
func (d *composeDecoy) AssertUntouched(t *testing.T) {
	t.Helper()
	for _, p := range d.Problems() {
		t.Error(p)
	}
}
