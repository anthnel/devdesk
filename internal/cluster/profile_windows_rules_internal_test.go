package cluster

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// OC-87g (DEVDESK-986), criterion 4: the host path of a profile mount on Windows. The measurement
// (docs/measurements/2026-12-02-cluster-windows.md, "Mounts") shows `C:\...`, `C:/...` and a path
// with a space accepted and read in the node, the engine reporting the path exactly as given, while
// `\\?\C:\...` is refused (`invalid spec`) and a UNC path is refused by the daemon, both after the
// tool started. So DevDesk accepts the drive-letter forms as written and refuses the two others
// before the tool, with a sentence of its own.
//
// In-package on purpose: the rules are pure functions selected by the seam profileGOOS, so they
// are exercised on every platform and need no Windows machine. No t.Parallel (global seam).
//
// Expected production API (internal/cluster/profile_windows_rules.go):
//
//	const ReasonHostPathNotLocal = "must be a path on a local drive"
//	var profileGOOS = runtime.GOOS
//	func windowsAbs(s string) bool           // drive letter + separator, nothing else
//	func notLocalWindowsPath(s string) bool  // \\?\, \\.\ and UNC, backslashes or slashes
//
// validateContent reads the host path of a mount with windowsAbs when profileGOOS is "windows"
// (refusing notLocalWindowsPath first, with ReasonHostPathNotLocal) and with filepath.IsAbs
// otherwise; the node path stays a POSIX path of the node whatever the host.

// windowsToolWord is guard G10's word: no sentence DevDesk writes holds it.
var windowsToolWord = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])kind([^\p{L}\p{N}_]|$)`)

func windowsRequest(t *testing.T, p Profile) Request {
	t.Helper()
	name, err := ParseNewName("dev")
	if err != nil {
		t.Fatal(err)
	}
	path, err := KubeconfigPath(t.TempDir(), name)
	if err != nil {
		t.Fatal(err)
	}
	return Request{Name: name, Profile: p, Kubeconfig: path}
}

func useProfileGOOS(t *testing.T, goos string) {
	t.Helper()
	old := profileGOOS
	profileGOOS = goos
	t.Cleanup(func() { profileGOOS = old })
}

func TestWindowsAbs(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{`C:\`, true},
		{`C:\data`, true},
		{`c:\Users\dd\my data`, true},
		{`C:/`, true},
		{`C:/data`, true},
		{`D:\a b\c`, true},
		{`C:\data\`, true},
		{`C:`, false},     // the current directory of a drive
		{`C:data`, false}, // relative to it
		{`data\x`, false}, // relative
		{`.\x`, false},    // relative
		{`\data`, false},  // rooted on the current drive: not a drive letter
		{`/data`, false},  // a POSIX path is not a Windows host path
		{`/c/Users/x`, false},
		{`~\x`, false}, // never expanded in a profile
		{`\\server\share`, false},
		{`\\?\C:\x`, false},
		{`\\.\pipe\x`, false},
		{`1:\x`, false}, // a drive letter is a letter
		{``, false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := windowsAbs(tt.path); got != tt.want {
				t.Errorf("windowsAbs(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestNotLocalWindowsPath(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{`\\?\C:\x`, true},
		{`\\?\UNC\server\share`, true},
		{`//?/C:/x`, true},
		{`\\.\pipe\docker_engine`, true},
		{`//./pipe/docker_engine`, true},
		{`\\localhost\C$\x`, true},
		{`\\server\share`, true},
		{`//server/share/x`, true},
		{`C:\data`, false},
		{`C:/data`, false},
		{`/data`, false},
		{`data`, false},
		{``, false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := notLocalWindowsPath(tt.path); got != tt.want {
				t.Errorf("notLocalWindowsPath(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func profileMounting(host, node string) Profile {
	return Profile{Name: "dev", Mounts: []Mount{{HostPath: host, NodePath: node}}}
}

// Accepted as written: a drive letter with backslashes, with slashes, in any case, with a space.
func TestWindowsProfileHostPathIsAcceptedAsWritten(t *testing.T) {
	useProfileGOOS(t, "windows")
	for _, host := range []string{
		`C:\data`, `C:/data`, `c:\Users\dd\my data`, `D:\work\project`, `C:\`, `C:/Users/dd/data`,
	} {
		t.Run(host, func(t *testing.T) {
			p := profileMounting(host, "/data")
			if err := p.Validate(); err != nil {
				t.Fatalf("Validate = %v, want nil", err)
			}
			if err := windowsRequest(t, p).Validate(); errors.Is(err, ErrInvalidProfile) {
				t.Errorf("Request.Validate refuses it too: %v", err)
			}
			if p.Mounts[0].HostPath != host {
				t.Errorf("host path = %q, want it unchanged: %q goes to the tool as written", p.Mounts[0].HostPath, host)
			}
		})
	}
}

// Refused before the tool with the sentence of DevDesk: \\?\, UNC and device paths. The reason is
// fixed, holds neither the path nor the word of the tool, and the field is the host path's.
func TestWindowsProfileRefusesVerbatimUNCAndDevicePaths(t *testing.T) {
	useProfileGOOS(t, "windows")
	for _, host := range []string{
		`\\?\C:\ddmeasure\work\mnt`, `\\?\UNC\server\share`, `//?/C:/x`,
		`\\localhost\C$\ddmeasure\work\mnt`, `\\server\share\dir`, `//server/share/x`,
		`\\.\pipe\docker_engine`, `//./pipe/dockerDesktopLinuxEngine`,
	} {
		t.Run(host, func(t *testing.T) {
			err := profileMounting(host, "/data").ValidateAt("kubernetes.profiles[0]")
			var perr *ProfileError
			if !errors.As(err, &perr) {
				t.Fatalf("Validate = %v, want a *ProfileError", err)
			}
			if perr.Field != "kubernetes.profiles[0].mounts[0].host_path" {
				t.Errorf("Field = %q", perr.Field)
			}
			if perr.Reason != ReasonHostPathNotLocal {
				t.Errorf("Reason = %q, want the fixed sentence %q", perr.Reason, ReasonHostPathNotLocal)
			}
			if !errors.Is(err, ErrInvalidProfile) {
				t.Errorf("errors.Is(err, ErrInvalidProfile) = false")
			}
			if strings.Contains(perr.Reason, host) || windowsToolWord.MatchString(perr.Reason) {
				t.Errorf("Reason %q holds the path or the tool's name", perr.Reason)
			}
			if err := windowsRequest(t, profileMounting(host, "/data")).Validate(); !errors.Is(err, ErrInvalidProfile) {
				t.Errorf("Request.Validate = %v, want the same refusal at the choke point every backend calls", err)
			}
		})
	}
}

func TestWindowsProfileKeepsTheGeneralHostPathSentenceForTheRest(t *testing.T) {
	useProfileGOOS(t, "windows")
	for _, host := range []string{
		``, `data\x`, `.\x`, `C:`, `C:data`, `\data`, `/c/Users/x`, `~\x`,
		"C:\\x\ny", "C:\\x\x00y", "C:\\x\u202ey", "C:\\x\u2028y", `C:\x` + "\r\n" + `extraMounts: y`,
	} {
		t.Run(host, func(t *testing.T) {
			err := profileMounting(host, "/data").Validate()
			var perr *ProfileError
			if !errors.As(err, &perr) {
				t.Fatalf("Validate = %v, want a refusal", err)
			}
			if perr.Field != "mounts[0].host_path" || perr.Reason != ReasonProfileHostPath {
				t.Errorf("refusal = %q / %q, want mounts[0].host_path / the general sentence", perr.Field, perr.Reason)
			}
		})
	}
}

// The node side is a path of the node (Linux) whatever the host: a drive letter there is refused.
func TestWindowsProfileNodePathStaysAPosixPath(t *testing.T) {
	useProfileGOOS(t, "windows")
	if err := profileMounting(`C:\data`, "/data").Validate(); err != nil {
		t.Errorf("a POSIX node path is refused on Windows: %v", err)
	}
	err := profileMounting(`C:\data`, `C:\data`).Validate()
	var perr *ProfileError
	if !errors.As(err, &perr) || perr.Field != "mounts[0].node_path" || perr.Reason != ReasonProfileNodePath {
		t.Errorf("a drive-letter node path: %v, want mounts[0].node_path refused", err)
	}
}

// Off Windows nothing changes: POSIX host paths accepted, Windows forms refused with the general
// sentence, never with the Windows one.
func TestPosixProfileHostPathIsUnchanged(t *testing.T) {
	skip.OnWindows(t, "these cases name POSIX host paths")
	for _, goos := range []string{"linux", "darwin"} {
		t.Run(goos, func(t *testing.T) {
			useProfileGOOS(t, goos)
			if err := profileMounting("/srv/data", "/data").Validate(); err != nil {
				t.Errorf("/srv/data: %v", err)
			}
			for _, host := range []string{`C:\data`, `C:/data`, `\\?\C:\x`, `\\server\share`, `data`} {
				err := profileMounting(host, "/data").Validate()
				var perr *ProfileError
				if !errors.As(err, &perr) || perr.Reason != ReasonProfileHostPath {
					t.Errorf("%q on %s: %v, want the general host path sentence", host, goos, err)
				}
			}
		})
	}
}
