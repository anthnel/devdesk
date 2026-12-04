package kind

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// The kubeconfig of a cluster of a contract is written under a directory of the test (t.TempDir()), never
// under the home of the user of the VM: HOME is changed for the length of the contract. Changing HOME changes
// where rootless Podman keeps its images and containers (~/.local/share/containers) and its configuration
// (~/.config/containers): a cluster created in another store would be invisible to the engine reads and to the
// sentinel. So the two directories the engines derive from HOME are pinned to their real values BEFORE it moves:
//
//	func contractHomeEnv(getenv func(string) string, tempHome string) ([]string, error)
//
// It returns the "NAME=value" pairs the contract sets, sorted: HOME=<tempHome>, XDG_DATA_HOME and
// XDG_CONFIG_HOME, each the value the user has (absolute) or, as the XDG specification says for an unset or
// relative one, $HOME/.local/share and $HOME/.config of the REAL home. It reads the environment only through
// getenv and writes nothing. An error, and nothing set: no real HOME to pin them to, a temporary home that is
// not absolute, or that is the real home (a kubeconfig written under it would be the user's).

func TestTheContractHomeKeepsTheEngineStore(t *testing.T) {
	skip.OnWindows(t, "the cluster contract runs in the Linux test VMs; its paths are POSIX paths and its home rule reads them with filepath.IsAbs")
	const temp = "/tmp/TestLifecycle123/001"
	tests := []struct {
		name string
		env  map[string]string
		want []string
	}{
		{"nothing set: the defaults of the real home", map[string]string{"HOME": "/home/dd"},
			[]string{"HOME=" + temp, "XDG_CONFIG_HOME=/home/dd/.config", "XDG_DATA_HOME=/home/dd/.local/share"}},
		{"the user chose both", map[string]string{"HOME": "/home/dd", "XDG_DATA_HOME": "/data/dd", "XDG_CONFIG_HOME": "/etc/dd"},
			[]string{"HOME=" + temp, "XDG_CONFIG_HOME=/etc/dd", "XDG_DATA_HOME=/data/dd"}},
		{"one of them", map[string]string{"HOME": "/root", "XDG_DATA_HOME": "/data"},
			[]string{"HOME=" + temp, "XDG_CONFIG_HOME=/root/.config", "XDG_DATA_HOME=/data"}},
		{"a relative value is no value, as the specification says", map[string]string{"HOME": "/home/dd", "XDG_DATA_HOME": "data", "XDG_CONFIG_HOME": "./cfg"},
			[]string{"HOME=" + temp, "XDG_CONFIG_HOME=/home/dd/.config", "XDG_DATA_HOME=/home/dd/.local/share"}},
		{"an empty value is no value", map[string]string{"HOME": "/home/dd", "XDG_DATA_HOME": "", "XDG_CONFIG_HOME": ""},
			[]string{"HOME=" + temp, "XDG_CONFIG_HOME=/home/dd/.config", "XDG_DATA_HOME=/home/dd/.local/share"}},
		{"a trailing slash on the home", map[string]string{"HOME": "/home/dd/"},
			[]string{"HOME=" + temp, "XDG_CONFIG_HOME=/home/dd/.config", "XDG_DATA_HOME=/home/dd/.local/share"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := contractHomeEnv(func(name string) string { return tt.env[name] }, temp)

			if err != nil || !slices.Equal(got, tt.want) {
				t.Errorf("contractHomeEnv() = %q, %v, want %q", got, err, tt.want)
			}
		})
	}
}

func TestTheContractHomeRefusesWhatWouldPointItAtTheRealStore(t *testing.T) {
	skip.OnWindows(t, "the cluster contract runs in the Linux test VMs; its paths are POSIX paths and its home rule reads them with filepath.IsAbs")
	tests := []struct {
		name    string
		env     map[string]string
		temp    string
		wantErr string
	}{
		{"no real home to pin the store to", map[string]string{}, "/tmp/x", "HOME"},
		{"a real home that is relative", map[string]string{"HOME": "home/dd"}, "/tmp/x", "HOME"},
		{"a temporary home that is relative", map[string]string{"HOME": "/home/dd"}, "tmp/x", "absolute"},
		{"no temporary home", map[string]string{"HOME": "/home/dd"}, "", "absolute"},
		{"the temporary home is the real one", map[string]string{"HOME": "/home/dd"}, "/home/dd", "real"},
		{"the temporary home is the real one, spelled otherwise", map[string]string{"HOME": "/home/dd"}, "/home/dd/../dd/", "real"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := contractHomeEnv(func(name string) string { return tt.env[name] }, tt.temp)

			if err == nil || got != nil {
				t.Fatalf("contractHomeEnv() = %q, %v, want an error and nothing to set", got, err)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("contractHomeEnv() error = %q, want it to say %q", err, tt.wantErr)
			}
		})
	}
}

func TestTheContractHomeReadsNothingButTheEnvironmentItIsGiven(t *testing.T) {
	skip.OnWindows(t, "the cluster contract runs in the Linux test VMs; its paths are POSIX paths and its home rule reads them with filepath.IsAbs")
	t.Setenv("HOME", "/home/someone-else")
	t.Setenv("XDG_DATA_HOME", "/data/someone-else")

	got, err := contractHomeEnv(func(name string) string { return map[string]string{"HOME": "/home/dd"}[name] }, "/tmp/x")

	if err != nil || !slices.Contains(got, "XDG_DATA_HOME=/home/dd/.local/share") {
		t.Errorf("contractHomeEnv() = %q, %v: it read the environment of the process and not the one it was given", got, err)
	}
}
