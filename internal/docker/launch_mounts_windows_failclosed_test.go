package docker

import (
	"errors"
	"strings"
	"testing"
)

// OC-87g (DEVDESK-986, S4), review: the cases where the Windows rules must fail closed. A fact the
// host does not give, a sensitive place that is a junction or an 8.3 name, a source form the rules
// do not read and a name that opens a stream are never "safe". The rules run on every platform
// through the seams; no t.Parallel.

// The facts come from the system first (an environment variable can be spoofed), the environment
// next, and a fact that is not a drive path is not used.
func TestWindowsFactsAreReadFromTheSystemFirst(t *testing.T) {
	oldProfile, oldWindows := profileDirectory, windowsDirectory
	t.Cleanup(func() { profileDirectory, windowsDirectory = oldProfile, oldWindows })
	tests := []struct {
		name                         string
		apiProfile, apiWindows       string
		apiProfileErr, apiWindowsErr error
		envProfile, envWindows       string
		wantProfile, wantWindows     string
	}{
		{"the system wins over the environment", `C:\Users\api`, `C:\Windows`, nil, nil, `C:\Users\spoof`, `D:\Fake`, `C:\Users\api`, `C:\Windows`},
		{"the environment when the system fails", "", "", errors.New("x"), errors.New("x"), `C:\Users\env`, `C:\WINNT`, `C:\Users\env`, `C:\WINNT`},
		{"a system answer that is not a drive path is skipped", `\\server\home\x`, `windows`, nil, nil, `C:\Users\env`, `C:\Windows`, `C:\Users\env`, `C:\Windows`},
		{"an environment value that is not a drive path is not used", "", "", errors.New("x"), errors.New("x"), `x`, `\Windows`, "", ""},
		{"nothing at all", "", "", errors.New("x"), errors.New("x"), "", "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			profileDirectory = func() (string, error) { return tt.apiProfile, tt.apiProfileErr }
			windowsDirectory = func() (string, error) { return tt.apiWindows, tt.apiWindowsErr }
			t.Setenv("USERPROFILE", tt.envProfile)
			t.Setenv("SystemRoot", tt.envWindows)
			f := readWindowsFacts()
			if f.UserProfile != tt.wantProfile || f.SystemRoot != tt.wantWindows {
				t.Errorf("facts = %q, %q; want %q, %q", f.UserProfile, f.SystemRoot, tt.wantProfile, tt.wantWindows)
			}
		})
	}
}

// With the profile or the system directory unknown, no drive path is safe; one that is sensitive by
// what is written still says so, and the root and the pipes are read as before.
func TestWindowsWithMissingFactsNothingIsSafe(t *testing.T) {
	for _, facts := range []windowsMountFacts{
		{},
		{UserProfile: `C:\Users\x`},              // no system directory
		{SystemRoot: `C:\Windows`},               // no profile
		{UserProfile: `x`, SystemRoot: `C:\Win`}, // a profile that is not a drive path
		{UserProfile: `C:\Users\x`, SystemRoot: ``, Cwd: `D:\proj`},
	} {
		useWindowsHost(t, facts, nil)
		got := SensitiveMounts(ContainerLaunchOptions{Image: "img", Volumes: []string{`D:\work:/w`}, Mounts: []string{`type=bind,source=E:\data,target=/d`}})
		if len(got) != 2 || got[0].Category != MountUnverified || got[1].Category != MountUnverified {
			t.Errorf("facts %+v: %+v, want both unverified", facts, got)
		}
		if _, sensitive := HostPathSensitivity(`D:\work`); !sensitive {
			t.Errorf("facts %+v: HostPathSensitivity(D:\\work) says harmless", facts)
		}
	}
	useWindowsHost(t, windowsMountFacts{UserProfile: `C:\Users\x`}, nil)
	if got := SensitiveMounts(ContainerLaunchOptions{Volumes: []string{`C:\Users\x\.ssh:/k`, `C:\:/r`}}); len(got) != 2 || got[0].Category != MountSSH || got[1].Category != MountRoot {
		t.Errorf("sensitive by what is written, without the system directory: %+v", got)
	}
}

// The sensitive places are resolved too, and compared as written and as resolved: a profile that
// is a junction to another drive, a profile given as an 8.3 name, a .ssh that is a link, a system
// directory that moved.
func TestWindowsSensitivePlacesAreComparedAsResolved(t *testing.T) {
	resolved := map[string]string{
		`C:\Users\x`:          `\\?\D:\profiles\x`,
		`C:\Users\DD~1`:       `\\?\C:\Users\dd`,
		`C:\Users\y\.ssh`:     `\\?\E:\dotfiles\ssh`,
		`C:\Windows`:          `\\?\X:\NT`,
		`C:\Users\z`:          `\\?\UNC\server\home\z`, // a profile on a share: nothing to compare
		`C:\Users\z\.ssh`:     `\\?\UNC\server\home\z\.ssh`,
		`C:\Users\z\.devdesk`: `\\?\UNC\server\home\z\.devdesk`,
	}
	resolve := func(w string) windowsMountPath {
		if r, ok := resolved[w]; ok {
			return windowsMountPath{Written: w, Resolved: r}
		}
		return windowsMountPath{Written: w, Resolved: w}
	}
	tests := []struct {
		name   string
		facts  windowsMountFacts
		source string
		want   MountCategory
	}{
		{"under .ssh of a profile that is a junction", windowsMountFacts{UserProfile: `C:\Users\x`, SystemRoot: `C:\Windows`}, `D:\profiles\x\.ssh`, MountSSH},
		{"the profile as resolved", windowsMountFacts{UserProfile: `C:\Users\x`, SystemRoot: `C:\Windows`}, `D:\profiles\x`, MountHome},
		{"an ancestor of the resolved profile", windowsMountFacts{UserProfile: `C:\Users\x`, SystemRoot: `C:\Windows`}, `D:\profiles`, MountHome},
		{"under .devdesk of the resolved profile", windowsMountFacts{UserProfile: `C:\Users\x`, SystemRoot: `C:\Windows`}, `D:\profiles\x\.devdesk\c`, MountDevDesk},
		{"the written profile is still sensitive", windowsMountFacts{UserProfile: `C:\Users\x`, SystemRoot: `C:\Windows`}, `C:\Users\x\.ssh`, MountSSH},
		{"a profile spelled as a short name", windowsMountFacts{UserProfile: `C:\Users\DD~1`, SystemRoot: `C:\Windows`}, `C:\Users\dd\.ssh`, MountSSH},
		{"a project under it is not", windowsMountFacts{UserProfile: `C:\Users\x`, SystemRoot: `C:\Windows`}, `D:\profiles\x\projects`, ""},
		{".ssh that is a link", windowsMountFacts{UserProfile: `C:\Users\y`, SystemRoot: `C:\Windows`}, `E:\dotfiles\ssh\keys`, MountSSH},
		{"a system directory that moved", windowsMountFacts{UserProfile: `C:\Users\x`, SystemRoot: `C:\Windows`}, `X:\NT\System32`, MountSystemConfig},
		{"a profile on a share leaves its written form", windowsMountFacts{UserProfile: `C:\Users\z`, SystemRoot: `C:\Windows`}, `C:\Users\z\.ssh`, MountSSH},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useWindowsHost(t, tt.facts, resolve)
			got := SensitiveMounts(ContainerLaunchOptions{Image: "img", Volumes: []string{tt.source + `:/x`}})
			switch {
			case tt.want == "" && len(got) != 0:
				t.Errorf("%q: %+v, want none", tt.source, got)
			case tt.want != "" && (len(got) != 1 || got[0].Category != tt.want):
				t.Errorf("%q: %+v, want %q", tt.source, got, tt.want)
			}
		})
	}
}

// A --mount of a bind kind whose source the rules do not read is unverified, never dropped as a
// volume name; an empty source and the other types are as before. Off Windows nothing changes.
func TestWindowsBindSourceThatIsNotARecognizedPathIsUnverified(t *testing.T) {
	useWindowsHost(t, winFacts, nil)
	for _, spec := range []string{
		`type=bind,source=C:Users\dd,target=/x`, `type=bind,source=C:,target=/x`, `type=bind,source=data\x,target=/x`,
		`type=glob,src=data\x,dst=/x`, `type=npipe,source=pipe,target=\\.\pipe\x`, `TYPE=BIND,SOURCE=myvol,TARGET=/x`,
	} {
		got := SensitiveMounts(ContainerLaunchOptions{Image: "img", Mounts: []string{spec}})
		if len(got) != 1 || got[0].Category != MountUnverified || got[0].Reason != mountReasons[MountUnverified] {
			t.Errorf("%q: %+v, want one unverified", spec, got)
		}
	}
	for _, spec := range []string{`type=bind,target=/x`, `type=bind,source=,target=/x`, `type=volume,source=myvol,target=/x`, `type=tmpfs,target=/x`} {
		if got := SensitiveMounts(ContainerLaunchOptions{Image: "img", Mounts: []string{spec}}); len(got) != 0 {
			t.Errorf("%q: %+v, want none", spec, got)
		}
	}
	if got := mountSources(`type=bind,source=data,target=/x`, false); len(got) != 0 {
		t.Errorf("off Windows a bind source that is no path is not read: %+v", got)
	}
}

// A colon outside the drive letter opens a stream of the object (an alternate data stream such as
// "::$INDEX_ALLOCATION" reads the directory), and < > " | * ? and the control characters are not
// part of a name: none of them is read as a path, so the source is unverified.
func TestWindowsNamesThatAreNotReadAreUnverified(t *testing.T) {
	for _, p := range []string{
		`C:\Users\x\.ssh::$INDEX_ALLOCATION`, `D:\work\a:stream`, `D:\work\a<b`, `D:\work\a>b`, `D:\work\a"b`, `D:\work\a|b`,
		`D:\work\a*b`, `D:\work\a?b`, "D:\\work\\a\tb",
	} {
		if got, ok := normalizeWindowsPath(p); ok {
			t.Errorf("normalizeWindowsPath(%q) = %q, want not read", p, got)
		}
		useWindowsHost(t, winFacts, nil)
		// A --mount carries the source whole (a -v entry would cut it at the colon).
		got := SensitiveMounts(ContainerLaunchOptions{Image: "img", Mounts: []string{"type=bind,source=" + p + ",target=/x"}})
		if len(got) != 1 || got[0].Category != MountUnverified {
			t.Errorf("%q: %+v, want unverified", p, got)
		}
	}
	if got, ok := normalizeWindowsPath(`C:\Users\x`); !ok || got != `C:\Users\x` {
		t.Errorf("the drive colon is not a stream: %q %v", got, ok)
	}
}

// The POSIX socket of an engine is one whichever way it is written on Windows.
func TestWindowsBackslashedEngineSocketIsAnEngineSocket(t *testing.T) {
	useWindowsHost(t, winFacts, nil)
	for _, p := range []string{`\var\run\docker.sock`, `\VAR\run\Docker.sock`, `/var/run/../run/docker.sock`, `\run\podman\podman.sock`} {
		got := SensitiveMounts(ContainerLaunchOptions{Image: "img", Volumes: []string{p + `:/x`}})
		if len(got) != 1 || got[0].Category != MountEngineSocket || !got[0].EngineSocket {
			t.Errorf("%q: %+v, want the engine socket", p, got)
		}
		if reason, sensitive := HostPathSensitivity(p); !sensitive || reason != mountReasons[MountEngineSocket] {
			t.Errorf("HostPathSensitivity(%q) = %q, %v", p, reason, sensitive)
		}
	}
	// Another POSIX path is not an engine socket, and is never harmless.
	got := SensitiveMounts(ContainerLaunchOptions{Image: "img", Volumes: []string{`\var\data:/x`}})
	if len(got) != 1 || got[0].Category != MountUnverified || strings.Contains(string(got[0].Category), "socket") {
		t.Errorf("\\var\\data: %+v, want unverified", got)
	}
}
