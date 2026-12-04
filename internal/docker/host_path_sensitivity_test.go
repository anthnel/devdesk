package docker

import "testing"

// OC-60a (DEVDESK-875): a cluster profile mounts host directories, and cluster cannot import
// docker, so the router hands cluster.Checks.SensitiveMount this function. It is the S4
// classification of SensitiveMounts for one absolute host path (OC-20), the same categories and
// the same fixed sentences; the profile turns the answer into a Warn, never a refusal.
//
// Expected production API (internal/docker/launch_mounts.go):
//
//	func HostPathSensitivity(hostPath string) (reason string, sensitive bool)
func TestHostPathSensitivity(t *testing.T) {
	e := newMountEnv(t)
	tests := []struct {
		name string
		path string
		want MountCategory // "" = not sensitive
	}{
		{"the root", "/", MountRoot},
		{"HOME itself", "{home}", MountHome},
		{"~/.ssh", "{home}/.ssh", MountSSH},
		{"under ~/.ssh", "{home}/.ssh/keys", MountSSH},
		{"~/.devdesk", "{home}/.devdesk", MountDevDesk},
		{"/etc", "/etc", MountSystemConfig},
		{"under /etc", "/etc/ssl/certs", MountSystemConfig},
		{"the engine socket", "/var/run/docker.sock", MountEngineSocket},
		{"a rootless engine socket", "{xdg}/docker.sock", MountEngineSocket},
		{"a dot-dot into /etc", "/tmp/../etc", MountSystemConfig},
		{"a directory under HOME", "{home}/projects", ""},
		{"a directory of the scratch area", "{tmp}", ""},
		{"/etcetera is not /etc", "/etcetera", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reason, sensitive := HostPathSensitivity(e.expand(tt.path))
			if sensitive != (tt.want != "") {
				t.Fatalf("HostPathSensitivity(%q) sensitive = %v, want %v (reason %q)", tt.path, sensitive, tt.want != "", reason)
			}
			if tt.want == "" {
				if reason != "" {
					t.Errorf("reason %q for a path that is not sensitive", reason)
				}
				return
			}
			if want := mountReasons[tt.want]; reason != want {
				t.Errorf("reason = %q, want the fixed sentence of %q: %q", reason, tt.want, want)
			}
		})
	}
}

// The answer is the one of SensitiveMounts for the same path.
func TestHostPathSensitivityAgreesWithSensitiveMounts(t *testing.T) {
	e := newMountEnv(t)
	for _, p := range []string{"/", e.home, e.home + "/.ssh", "/etc", "/proc", e.home + "/projects", e.tmp} {
		got, sensitive := HostPathSensitivity(p)
		mounts := SensitiveMounts(ContainerLaunchOptions{Volumes: []string{p + ":/x"}})
		if sensitive != (len(mounts) > 0) {
			t.Errorf("%q: HostPathSensitivity = %v, SensitiveMounts = %+v", p, sensitive, mounts)
			continue
		}
		if sensitive && got != mounts[0].Reason {
			t.Errorf("%q: reason %q, SensitiveMounts says %q", p, got, mounts[0].Reason)
		}
	}
}

// Off Windows nothing changes: the classification of SensitiveMounts, project paths stay silent.
func TestHostPathSensitivityOffWindowsIsUnchanged(t *testing.T) {
	e := newMountEnv(t)
	for _, goos := range []string{"linux", "darwin"} {
		old := hostGOOS
		hostGOOS = goos
		if reason, sensitive := HostPathSensitivity(e.home + "/projects"); sensitive {
			t.Errorf("%s: a project directory is sensitive (%q)", goos, reason)
		}
		if _, sensitive := HostPathSensitivity("/etc"); !sensitive {
			t.Errorf("%s: /etc is not sensitive", goos)
		}
		hostGOOS = old
	}
}
