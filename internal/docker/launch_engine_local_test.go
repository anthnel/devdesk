package docker

import (
	"os"
	"testing"
)

// OC-26 (DEVDESK-824), PR 2, step 5 (H6): the table of sockets of THIS machine says
// nothing about the ports a remote engine binds, so the launch form skips the check of
// the host ports when the environment says the engine is elsewhere.
//
// What the code is expected to offer (launch_bindings.go, today a stub):
//
//	// EnginePortsAreLocal reports whether the engine binds published ports on this
//	// machine as far as the environment says: false when DOCKER_HOST or CONTAINER_HOST
//	// names an endpoint that is not unix://, or DOCKER_CONTEXT or CONTAINER_CONNECTION
//	// is set. A remote `docker context use` is not seen (declared limit, as netdiag's).
//	func EnginePortsAreLocal() bool
//
// The list of variables is enginecontract.EngineEnvVars, duplicated on the production
// side (the production code does not import a test package). Empty means unset. The test
// sets every variable itself: a developer's own DOCKER_HOST must not decide the result.

var engineEnvVars = []string{"DOCKER_HOST", "CONTAINER_HOST", "DOCKER_CONTEXT", "CONTAINER_CONNECTION"}

// cleanEngineEnv unsets the four variables for the test and restores them after.
func cleanEngineEnv(t *testing.T) {
	t.Helper()
	for _, name := range engineEnvVars {
		t.Setenv(name, "") // registers the restore
		if err := os.Unsetenv(name); err != nil {
			t.Fatalf("unsetting %s: %v", name, err)
		}
	}
}

func TestEnginePortsAreLocal(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want bool
	}{
		{"nothing set", nil, true},
		{"DOCKER_HOST is a unix socket", map[string]string{"DOCKER_HOST": "unix:///run/docker.sock"}, true},
		{"CONTAINER_HOST is a unix socket", map[string]string{"CONTAINER_HOST": "unix:///run/user/1000/podman/podman.sock"}, true},
		{"a variable set to nothing is not set", map[string]string{"DOCKER_HOST": "", "DOCKER_CONTEXT": ""}, true},
		{"DOCKER_HOST is tcp", map[string]string{"DOCKER_HOST": "tcp://h:2376"}, false},
		{"DOCKER_HOST is ssh", map[string]string{"DOCKER_HOST": "ssh://user@h"}, false},
		{"CONTAINER_HOST is ssh", map[string]string{"CONTAINER_HOST": "ssh://user@h/run/podman/podman.sock"}, false},
		{"CONTAINER_HOST is tcp", map[string]string{"CONTAINER_HOST": "tcp://h:8080"}, false},
		{"DOCKER_CONTEXT is set", map[string]string{"DOCKER_CONTEXT": "remote"}, false},
		{"CONTAINER_CONNECTION is set", map[string]string{"CONTAINER_CONNECTION": "remote"}, false},
		{"a local socket and a context", map[string]string{"DOCKER_HOST": "unix:///run/docker.sock", "DOCKER_CONTEXT": "remote"}, false},
		{"a local DOCKER_HOST and a remote CONTAINER_HOST", map[string]string{"DOCKER_HOST": "unix:///run/docker.sock", "CONTAINER_HOST": "ssh://h"}, false},
		{"the scheme is read in any case", map[string]string{"DOCKER_HOST": "TCP://h:2376"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cleanEngineEnv(t)
			for name, value := range tt.env {
				t.Setenv(name, value)
			}
			if got := EnginePortsAreLocal(); got != tt.want {
				t.Errorf("EnginePortsAreLocal() = %v with %v, want %v", got, tt.env, tt.want)
			}
		})
	}
}
