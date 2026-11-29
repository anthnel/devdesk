package cache

import (
	"strings"
	"testing"
)

// OC-47 (DEVDESK-858): the launch cache keeps the restart policy, the limits, the
// working directory and the three hardening switches of a launch, next to the
// fields it already keeps. A file written before OC-47 has none of them and still
// reads. Nothing in them is a secret (a policy, two limits, three booleans); the
// working directory is a path inside the container, and it is the only one of the
// new fields that can hold free text: the cache documents it as such.
//
// Expected production API, pinned here (stubs sit in launch_options.go):
//
//	LaunchOptionsEntry.Restart, Memory, CPUs, WorkDir string
//	LaunchOptionsEntry.ReadOnly, DropAllCapabilities, NoNewPrivileges bool

func fullLimitsEntry() LaunchOptionsEntry {
	return LaunchOptionsEntry{
		Detach: true, Restart: "unless-stopped", Memory: "512m", CPUs: "1.5", WorkDir: "/srv/app",
		ReadOnly: true, DropAllCapabilities: true, NoNewPrivileges: true,
	}
}

func TestTheNewFieldsSurviveAWriteAndAReopenedCache(t *testing.T) {
	_, file := isolatedHome(t)
	c, err := NewLaunchOptionsCache()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Set("api:v1", fullLimitsEntry()); err != nil {
		t.Fatalf("Set: %v", err)
	}

	reopened, err := NewLaunchOptionsCache()
	if err != nil {
		t.Fatal(err)
	}
	got := reopened.Get("api:v1")

	if got == nil {
		t.Fatalf("the entry is gone after reopening; file:\n%s", readCacheFile(t, file))
	}
	if got.Restart != "unless-stopped" || got.Memory != "512m" || got.CPUs != "1.5" || got.WorkDir != "/srv/app" {
		t.Errorf("restored {restart %q, memory %q, cpus %q, workdir %q}, want {unless-stopped, 512m, 1.5, /srv/app}",
			got.Restart, got.Memory, got.CPUs, got.WorkDir)
	}
	if !got.ReadOnly || !got.DropAllCapabilities || !got.NoNewPrivileges {
		t.Errorf("restored switches {read-only %v, drop-caps %v, no-new-privs %v}, want all true",
			got.ReadOnly, got.DropAllCapabilities, got.NoNewPrivileges)
	}
	assertMode(t, file, 0o600)
}

// A file written by an earlier build has none of the new keys: it reads, the old
// fields are intact and the new ones are at their zero value.
func TestAnOlderCacheFileWithoutTheNewFieldsStillReads(t *testing.T) {
	_, file := isolatedHome(t)
	writeCacheFile(t, file, `{"api:v1": {"entrypoint": "/bin/sh", "extra_ports": "9090:9090", "env_names": ["API_TOKEN"],
		"volumes": "data:/d", "user": "1000", "network": "bridge", "remove": false, "detach": true, "interactive": false,
		"port_mappings": {"80/tcp": {"host_port": "8080", "enabled": true}}}}`, 0o600)
	capturedLog(t)

	c, err := NewLaunchOptionsCache()
	if err != nil {
		t.Fatal(err)
	}
	got := c.Get("api:v1")

	if got == nil {
		t.Fatal("an older cache file was dropped")
	}
	if got.Entrypoint != "/bin/sh" || got.Volumes != "data:/d" || got.Network != "bridge" || !got.Detach ||
		got.PortMappings["80/tcp"].HostPort != "8080" || len(got.EnvNames) != 1 {
		t.Errorf("the old fields changed: %+v", got)
	}
	if got.Restart != "" || got.Memory != "" || got.CPUs != "" || got.WorkDir != "" ||
		got.ReadOnly || got.DropAllCapabilities || got.NoNewPrivileges {
		t.Errorf("an older file gave the new fields a value: %+v", got)
	}
}

// Reading must not rewrite a file that needs no migration, and writing one entry must
// keep the new fields of another.
func TestSavingOneImageKeepsTheNewFieldsOfAnother(t *testing.T) {
	isolatedHome(t)
	c, err := NewLaunchOptionsCache()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Set("api:v1", fullLimitsEntry()); err != nil {
		t.Fatal(err)
	}
	if err := c.Set("web:2", LaunchOptionsEntry{Detach: true}); err != nil {
		t.Fatal(err)
	}

	reopened, err := NewLaunchOptionsCache()
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.Get("api:v1"); got == nil || got.Memory != "512m" || !got.ReadOnly {
		t.Errorf("api:v1 = %+v, want its limits kept", got)
	}
	if got := reopened.Get("web:2"); got == nil || got.Memory != "" || got.ReadOnly {
		t.Errorf("web:2 = %+v, want no limit", got)
	}
}

// The file holds what the form asked for and nothing of an environment value, and
// the new fields do not drag one in (S9 still holds with OC-47).
func TestTheCacheFileWithTheNewFieldsHoldsNoEnvironmentValue(t *testing.T) {
	_, file := isolatedHome(t)
	c, err := NewLaunchOptionsCache()
	if err != nil {
		t.Fatal(err)
	}
	entry := fullLimitsEntry()
	entry.EnvNames = []string{"API_TOKEN=" + canary} // a caller that slips a value in
	if err := c.Set("api:v1", entry); err != nil {
		t.Fatal(err)
	}

	body := readCacheFile(t, file)

	if strings.Contains(body, canary) {
		t.Errorf("the file holds the value of an environment variable:\n%s", body)
	}
	for _, want := range []string{"512m", "1.5", "/srv/app", "unless-stopped"} {
		if !strings.Contains(body, want) {
			t.Errorf("the file does not hold %q:\n%s", want, body)
		}
	}
}
