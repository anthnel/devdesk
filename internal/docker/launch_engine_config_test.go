package docker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// OC-26 (DEVDESK-824): the docker client configuration can say the engine is elsewhere
// without any variable (`docker context use remote` writes `currentContext`), and the
// table of sockets of this machine says nothing about the ports such an engine binds.
// A file that is missing, unreadable, oversized or not JSON says nothing: the ports are
// checked (a false "remote" would switch the check off, a false "local" is caught by
// the engine's own refusal).
//
// The reader of the file is a seam; the tests of this package never read the real
// ~/.docker/config.json of the developer: init replaces the seam with "no file", and
// a test that wants the real reader isolates HOME and DOCKER_CONFIG and puts it back.

// realReadDockerConfig is the production reader, captured before init replaces it.
var realReadDockerConfig = readDockerConfig

func init() {
	readDockerConfig = func(string) ([]byte, error) { return nil, os.ErrNotExist }
}

// useRealConfigReader installs the production reader for one test, with the four
// engine variables unset and HOME and DOCKER_CONFIG pointing at fresh directories.
// It returns the directory DOCKER_CONFIG names.
func useRealConfigReader(t *testing.T) string {
	t.Helper()
	cleanEngineEnv(t)
	previous := readDockerConfig
	readDockerConfig = realReadDockerConfig
	t.Cleanup(func() { readDockerConfig = previous })
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	dir := t.TempDir()
	t.Setenv("DOCKER_CONFIG", dir)
	return dir
}

func writeConfig(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(body), 0o600); err != nil {
		t.Fatalf("writing config.json: %v", err)
	}
}

func TestEnginePortsAreLocalReadsTheCurrentDockerContext(t *testing.T) {
	tests := []struct {
		name string
		body string // "" writes no file
		want bool
	}{
		{"a remote context", `{"currentContext":"remote"}`, false},
		{"a context of a desktop", `{"currentContext":"desktop-linux"}`, false},
		{"the default context", `{"currentContext":"default"}`, true},
		{"an empty context", `{"currentContext":""}`, true},
		{"no context at all", `{"auths":{}}`, true},
		{"a context with blanks around it", `{"currentContext":" remote "}`, false},
		{"no file", "", true},
		{"a file that is not JSON", `currentContext: remote`, true},
		{"a context that is not a string", `{"currentContext":3}`, true},
		{"a file over the cap", `{"currentContext":"remote","pad":"` + strings.Repeat("x", maxDockerConfigSize) + `"}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := useRealConfigReader(t)
			if tt.body != "" {
				writeConfig(t, dir, tt.body)
			}
			if got := EnginePortsAreLocal(); got != tt.want {
				t.Errorf("EnginePortsAreLocal() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestEnginePortsAreLocalFallsBackToTheHomeDirectory(t *testing.T) {
	useRealConfigReader(t)
	t.Setenv("DOCKER_CONFIG", "")
	home := os.Getenv("HOME")
	if err := os.MkdirAll(filepath.Join(home, ".docker"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeConfig(t, filepath.Join(home, ".docker"), `{"currentContext":"remote"}`)

	if EnginePortsAreLocal() {
		t.Error("EnginePortsAreLocal() = true with a remote currentContext in ~/.docker/config.json, want false")
	}
}

// DOCKER_CONFIG decides which file is read: a remote context in ~/.docker is not
// the one the client uses when DOCKER_CONFIG names another directory.
func TestEnginePortsAreLocalHonoursDockerConfig(t *testing.T) {
	dir := useRealConfigReader(t)
	home := os.Getenv("HOME")
	if err := os.MkdirAll(filepath.Join(home, ".docker"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeConfig(t, filepath.Join(home, ".docker"), `{"currentContext":"remote"}`)
	writeConfig(t, dir, `{"currentContext":"default"}`)

	if !EnginePortsAreLocal() {
		t.Error("EnginePortsAreLocal() = false: the file of ~/.docker was read although DOCKER_CONFIG names another directory")
	}
}

// An unreadable file (a directory where the file should be) says nothing.
func TestEnginePortsAreLocalIgnoresAnUnreadableConfig(t *testing.T) {
	dir := useRealConfigReader(t)
	if err := os.Mkdir(filepath.Join(dir, "config.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if !EnginePortsAreLocal() {
		t.Error("EnginePortsAreLocal() = false for a config.json that cannot be read, want true (the ports are checked)")
	}
}

// The environment still wins over a local file: a variable says remote whatever the file says.
func TestAnEnvironmentVariableStillSaysRemoteWithALocalContext(t *testing.T) {
	dir := useRealConfigReader(t)
	writeConfig(t, dir, `{"currentContext":"default"}`)
	t.Setenv("DOCKER_HOST", "tcp://h:2376")
	if EnginePortsAreLocal() {
		t.Error("EnginePortsAreLocal() = true with DOCKER_HOST over tcp, want false")
	}
}
