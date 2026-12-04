package docker

import (
	"fmt"
	"strings"
	"testing"
)

// OC-87g (DEVDESK-986, S4): the classification of a bind source on Windows. The measurement
// (docs/measurements/2026-12-02-cluster-windows.md, "Mounts" and "Machine") gives the forms the
// engine takes (a drive letter with backslashes or slashes, reported as written), the forms it
// refuses (\\?\ and UNC) and the endpoints of the engines (`\\.\pipe\docker_engine`,
// `\\.\pipe\dockerDesktopLinuxEngine`, `\\.\pipe\podman-machine-default`). Open there: links,
// junctions, 8.3 names, mapped network drives and the `/c/...` form: none of them is ever read as
// harmless without a reading.
//
// The rules are pure and selected by the seam hostGOOS, so these tests run on Linux with the host
// facts and the reading of a path injected (never the real environment or file system): no
// t.Parallel (the seams are package variables).
//
// Expected production API (internal/docker/launch_mounts_windows_rules.go, no build tag):
//
//	type windowsMountFacts struct{ UserProfile, SystemRoot, Cwd string }
//	type windowsMountPath struct{ Written, Resolved string; Missing, Remote, Unreadable bool }
//	var readWindowsFacts func() windowsMountFacts                    // seam
//	var resolveWindowsPath func(written string) windowsMountPath     // seam, called for drive paths only
//	func normalizeWindowsPath(s string) (string, bool)
//	func classifyWindowsMount(f windowsMountFacts, p windowsMountPath) (MountCategory, bool)
//	func windowsHostSource(spec string) (string, bool)
//	func isWindowsHostPath(source string) bool
//
// and, in launch_mounts.go: SensitiveMounts and HostPathSensitivity select these rules when
// hostGOOS is "windows" (SensitiveMounts reads hostGOOS, not runtime.GOOS), with the same fixed
// sentences (mountReasons) as on Linux. A launch on Windows asks the same questions.
//
// Decisions the tests pin:
//   - The root of a drive is MountRoot with EngineSocket false: named pipes are not under a drive.
//   - A named pipe (`\\.\pipe\...` or `//./pipe/...`, any case) is an engine socket, whatever its name,
//     as any socket file is on Linux; so are the POSIX paths of the engines (`/var/run/docker.sock`).
//   - A sensitive reading (written or resolved) wins over unverified, as on Linux.
//   - \\?\, UNC, a network drive, the `/c/...` form, a component that cannot be read and a path whose
//     reading failed are MountUnverified. A path that does not exist is compared as written.

var winFacts = windowsMountFacts{UserProfile: `C:\Users\x`, SystemRoot: `C:\Windows`, Cwd: `D:\proj`}

// useWindowsHost makes the classification answer for Windows with injected facts and reading.
// resolve nil means every drive path resolves to itself (it exists, no link, no short name).
func useWindowsHost(t *testing.T, facts windowsMountFacts, resolve func(string) windowsMountPath) {
	t.Helper()
	oldGOOS, oldFacts, oldResolve := hostGOOS, readWindowsFacts, resolveWindowsPath
	hostGOOS = "windows"
	readWindowsFacts = func() windowsMountFacts { return facts }
	if resolve == nil {
		resolve = func(w string) windowsMountPath { return windowsMountPath{Written: w, Resolved: w} }
	}
	resolveWindowsPath = resolve
	t.Cleanup(func() { hostGOOS, readWindowsFacts, resolveWindowsPath = oldGOOS, oldFacts, oldResolve })
}

func TestNormalizeWindowsPath(t *testing.T) {
	tests := []struct {
		in   string
		want string // "" = not an absolute drive path
	}{
		{`C:\`, `C:\`},
		{`c:\`, `C:\`},
		{`C:/`, `C:\`},
		{`c:/users/x`, `C:\users\x`}, // slashes, the drive in capitals, the case of the rest kept
		{`C:\Users\x\`, `C:\Users\x`},
		{`C:\Users\\x\.\y`, `C:\Users\x\y`},
		{`C:\Users\x\..\y`, `C:\Users\y`},
		{`C:\..\..`, `C:\`},                  // never above the root
		{`C:\Users\x.\y`, `C:\Users\x\y`},    // a trailing dot of a component goes (Win32)
		{`C:\Users\x \y`, `C:\Users\x\y`},    // so does a trailing space
		{`C:\Users\x. . \y`, `C:\Users\x\y`}, // and any mix of them
		{`C:\My Documents\x`, `C:\My Documents\x`},
		{`C:`, ``},
		{`C:x`, ``},
		{`\x`, ``},
		{`x`, ``},
		{``, ``},
		{`\\server\share`, ``},
		{`\\?\C:\x`, ``},
		{`\\.\pipe\x`, ``},
		{`/c/Users`, ``},
		{`1:\x`, ``},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, ok := normalizeWindowsPath(tt.in)
			if ok != (tt.want != "") || got != tt.want {
				t.Errorf("normalizeWindowsPath(%q) = (%q, %v), want (%q, %v)", tt.in, got, ok, tt.want, tt.want != "")
			}
		})
	}
}

func TestWindowsMountCategories(t *testing.T) {
	type in struct {
		written, resolved       string // resolved "" = the same as written (a path that exists and leads nowhere else)
		unresolved              bool   // the reading found nothing: Resolved ""
		missing, remote, locked bool
	}
	tests := []struct {
		name string
		in   in
		want MountCategory // "" = nothing sensitive
	}{
		// The root of a drive.
		{"the system drive root", in{written: `C:\`}, MountRoot},
		{"another drive root", in{written: `D:\`}, MountRoot},
		{"a drive root with slashes", in{written: `d:/`}, MountRoot},
		// The profile, its ancestors and what it holds.
		{"the profile, slashes and case", in{written: `c:/users/x`}, MountHome},
		{"the profile as the facts spell it", in{written: `C:\Users\x`}, MountHome},
		{"an ancestor of the profile", in{written: `C:\Users`}, MountHome},
		{"the profile with a trailing dot", in{written: `C:\Users\x.`}, MountHome},
		{"under .ssh", in{written: `C:\Users\x\.ssh\id`}, MountSSH},
		{".ssh itself, any case", in{written: `C:\USERS\X\.SSH`}, MountSSH},
		{".devdesk itself", in{written: `C:\Users\x\.devdesk`}, MountDevDesk},
		{"under .devdesk", in{written: `C:\Users\x\.devdesk\cache`}, MountDevDesk},
		{"a project under the profile", in{written: `C:\Users\x\projects`}, ""},
		{".sshx is not .ssh", in{written: `C:\Users\x\.sshx`}, ""},
		{"a profile whose name starts the same", in{written: `C:\Users\xavier`}, ""},
		{"the other user", in{written: `C:\Users\other`}, ""},
		// The system root.
		{"the system root", in{written: `C:\Windows`}, MountSystemConfig},
		{"under the system root", in{written: `C:\Windows\System32`}, MountSystemConfig},
		{"under the system root, other case and slash", in{written: `c:\WINDOWS\system32\`}, MountSystemConfig},
		{"a name that starts like the system root", in{written: `C:\Windowsfoo`}, ""},
		// Named pipes and the engine's POSIX paths: an engine socket, whatever the name.
		{"the Docker pipe", in{written: `\\.\pipe\docker_engine`}, MountEngineSocket},
		{"the Docker Desktop pipe, slashes", in{written: `//./pipe/dockerDesktopLinuxEngine`}, MountEngineSocket},
		{"the Podman pipe", in{written: `\\.\pipe\podman-machine-default`}, MountEngineSocket},
		{"any pipe is an engine socket", in{written: `\\.\PIPE\whatever`}, MountEngineSocket},
		{"the POSIX socket of the engine", in{written: `/var/run/docker.sock`}, MountEngineSocket},
		{"the POSIX socket of Podman", in{written: `/run/podman/podman.sock`}, MountEngineSocket},
		// What cannot be verified.
		{"a UNC path", in{written: `\\server\share`}, MountUnverified},
		{"a UNC path with slashes", in{written: `//server/share/dir`}, MountUnverified},
		{"a verbatim path", in{written: `\\?\C:\x`}, MountUnverified},
		{"the /c/ form (not measured)", in{written: `/c/Users`}, MountUnverified},
		{"another POSIX path", in{written: `/mnt/c/data`}, MountUnverified},
		{"a device path that is not a pipe", in{written: `\\.\C:\x`}, MountUnverified},
		{"a network drive", in{written: `Z:\share`, remote: true}, MountUnverified},
		{"a component that cannot be read", in{written: `D:\locked\x`, locked: true}, MountUnverified},
		// A sensitive reading wins over unverified.
		{"locked but under the system root", in{written: `C:\Windows\x`, locked: true}, MountSystemConfig},
		// Nothing sensitive.
		{"a work directory on another drive", in{written: `D:\work`}, ""},
		{"a directory with a space", in{written: `D:\work\sub dir`}, ""},
		{"a directory of the system drive", in{written: `C:\data`}, ""},
		{"a path that does not exist, as written", in{written: `D:\work\new`, missing: true}, ""},
		{"a missing path under .ssh", in{written: `C:\Users\x\.ssh\newkey`, missing: true}, MountSSH},
		{"a missing path under the system root", in{written: `C:\Windows\New`, missing: true}, MountSystemConfig},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := windowsMountPath{Written: tt.in.written, Resolved: tt.in.resolved, Missing: tt.in.missing, Remote: tt.in.remote, Unreadable: tt.in.locked}
			if p.Resolved == "" && !tt.in.unresolved && !tt.in.missing {
				p.Resolved = tt.in.written
			}
			got, flagged := classifyWindowsMount(winFacts, p)
			if flagged != (tt.want != "") || got != tt.want {
				t.Errorf("classifyWindowsMount(%q) = (%q, %v), want (%q, %v)", tt.in.written, got, flagged, tt.want, tt.want != "")
			}
		})
	}
}

// The path is read both ways, as the Linux rule does: what was written and what it resolves to
// (short names, junctions, links, case); either may be the sensitive one.
func TestWindowsMountComparesWhatWasWrittenWithWhatItResolvesTo(t *testing.T) {
	tests := []struct {
		name              string
		written, resolved string
		want              MountCategory
	}{
		{"a short name resolves to .ssh", `C:\Users\X~1\.ssh`, `C:\Users\x\.ssh`, MountSSH},
		{"a junction to the profile", `D:\work\link`, `C:\Users\x`, MountHome},
		{"the Win32 prefix of the resolved form is stripped", `D:\link`, `\\?\C:\Users\x`, MountHome},
		{"a junction to the system directory", `D:\work\link`, `C:\Windows\System32`, MountSystemConfig},
		{"written sensitive, resolved elsewhere (a link out of .ssh)", `C:\Users\x\.ssh`, `D:\elsewhere`, MountSSH},
		{"the case is the one the disk has", `c:\users\X`, `C:\Users\x`, MountHome},
		{"a junction to the root of a drive", `D:\whole`, `C:\`, MountRoot},
		{"a mapped drive resolves to a UNC path", `Z:\share`, `\\?\UNC\server\share`, MountUnverified},
		{"a volume GUID the code cannot compare", `D:\mnt`, `\\?\Volume{1b2c3d4e-0000-0000-0000-100000000000}\x`, MountUnverified},
		{"a harmless junction", `D:\work\link`, `E:\other`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, flagged := classifyWindowsMount(winFacts, windowsMountPath{Written: tt.written, Resolved: tt.resolved})
			if flagged != (tt.want != "") || got != tt.want {
				t.Errorf("written %q, resolved %q: (%q, %v), want (%q, %v)", tt.written, tt.resolved, got, flagged, tt.want, tt.want != "")
			}
		})
	}
}

// Criterion 2: never "safe" without a reading. A path whose reading gave nothing, though it was
// not found missing, is unverified, the short-name form included.
func TestAPathThatWasNotResolvedIsNeverSafe(t *testing.T) {
	for _, written := range []string{`D:\work`, `C:\PROGRA~1\app`, `D:\LONGFI~1.TXT`, `E:\data\sub`} {
		t.Run(written, func(t *testing.T) {
			got, flagged := classifyWindowsMount(winFacts, windowsMountPath{Written: written})
			if !flagged || got != MountUnverified {
				t.Errorf("an unresolved %q = (%q, %v), want MountUnverified", written, got, flagged)
			}
		})
	}
	// ...while a path found missing is compared as written (nothing to resolve), and one that
	// resolved to itself is harmless.
	if got, flagged := classifyWindowsMount(winFacts, windowsMountPath{Written: `D:\work`, Missing: true}); flagged {
		t.Errorf("a missing path = (%q, %v), want nothing", got, flagged)
	}
	if got, flagged := classifyWindowsMount(winFacts, windowsMountPath{Written: `D:\work`, Resolved: `D:\work`}); flagged {
		t.Errorf("a resolved path = (%q, %v), want nothing", got, flagged)
	}
}

// With no facts at all (USERPROFILE and SystemRoot unset or not drive paths) the rules that need
// them cannot say a path is harmless: a drive path that is not sensitive by itself is unverified,
// never "safe" (the root of a drive and the pipes are still read, and never panic).
func TestWindowsMountWithoutFacts(t *testing.T) {
	var none windowsMountFacts
	if got, ok := classifyWindowsMount(none, windowsMountPath{Written: `C:\`, Resolved: `C:\`}); !ok || got != MountRoot {
		t.Errorf("the root without facts = (%q, %v)", got, ok)
	}
	if got, ok := classifyWindowsMount(none, windowsMountPath{Written: `\\.\pipe\x`}); !ok || got != MountEngineSocket {
		t.Errorf("a pipe without facts = (%q, %v)", got, ok)
	}
	if got, ok := classifyWindowsMount(none, windowsMountPath{Written: `D:\work`, Resolved: `D:\work`}); !ok || got != MountUnverified {
		t.Errorf("a work directory without facts = (%q, %v), want unverified", got, ok)
	}
}

func TestWindowsHostSource(t *testing.T) {
	tests := []struct {
		spec   string
		source string // "" = not a host path
	}{
		{`C:\data:/data`, `C:\data`},
		{`C:\data:/data:ro`, `C:\data`},
		{`c:/data:/data`, `c:/data`},
		{`C:\my data:/d`, `C:\my data`},
		{`C:\:/host`, `C:\`},
		{`C:\data:C:\target`, `C:\data`},
		{`\\.\pipe\docker_engine:\\.\pipe\docker_engine`, `\\.\pipe\docker_engine`},
		{`//./pipe/docker_engine://./pipe/docker_engine`, `//./pipe/docker_engine`},
		{`\\server\share\dir:/x`, `\\server\share\dir`},
		{`\\?\C:\x:/y`, `\\?\C:\x`},
		{`/var/run/docker.sock:/var/run/docker.sock`, `/var/run/docker.sock`},
		{`~\.ssh:/k:ro`, `~\.ssh`},
		{`~/.ssh:/k`, `~/.ssh`},
		{`.\work:/w`, `.\work`},
		{`..\work:/w`, `..\work`},
		{`myvol:/data`, ``},
		{`myvol:C:\data`, ``},
		{`/data`, ``},   // an anonymous volume: the one path is the container's
		{`C:\data`, ``}, // the same, on a drive path
		{``, ``},
	}
	for _, tt := range tests {
		t.Run(tt.spec, func(t *testing.T) {
			got, ok := windowsHostSource(tt.spec)
			if ok != (tt.source != "") || got != tt.source {
				t.Errorf("windowsHostSource(%q) = (%q, %v), want (%q, %v)", tt.spec, got, ok, tt.source, tt.source != "")
			}
		})
	}
}

func TestIsWindowsHostPath(t *testing.T) {
	for source, want := range map[string]bool{
		`C:\x`: true, `c:/x`: true, `\\server\share`: true, `\\?\C:\x`: true, `\\.\pipe\x`: true, `//./pipe/x`: true,
		`/var/run/docker.sock`: true, `~\x`: true, `~`: true, `.\x`: true, `.`: true, `..\x`: true,
		`myvol`: false, `data\x`: false, `x:y`: false, ``: false,
	} {
		if got := isWindowsHostPath(source); got != want {
			t.Errorf("isWindowsHostPath(%q) = %v, want %v", source, got, want)
		}
	}
}

// The whole path through the seams: SensitiveMounts reads -v entries and --mount values on Windows.
func TestWindowsSensitiveMounts(t *testing.T) {
	type want struct {
		cat    MountCategory // "" = nothing is flagged
		source string
		path   string
		socket bool
	}
	volume := func(spec string, w want) [3]any {
		return [3]any{"-v " + spec, ContainerLaunchOptions{Image: "img", Volumes: []string{spec}}, w}
	}
	mount := func(spec string, w want) [3]any {
		return [3]any{"--mount " + spec, ContainerLaunchOptions{Image: "img", Mounts: []string{spec}}, w}
	}
	cases := [][3]any{
		volume(`C:\Users\x\.ssh:/root/.ssh:ro`, want{MountSSH, `C:\Users\x\.ssh`, `C:\Users\x\.ssh`, false}),
		volume(`c:/users/x:/h`, want{MountHome, `c:/users/x`, `C:\users\x`, false}),
		volume(`C:\:/host`, want{MountRoot, `C:\`, `C:\`, false}), // the root of a drive holds no pipe: no named choice
		volume(`C:\Windows\System32:/w`, want{MountSystemConfig, `C:\Windows\System32`, `C:\Windows\System32`, false}),
		volume(`\\.\pipe\docker_engine:\\.\pipe\docker_engine`, want{MountEngineSocket, `\\.\pipe\docker_engine`, `\\.\pipe\docker_engine`, true}),
		volume(`/var/run/docker.sock:/var/run/docker.sock`, want{MountEngineSocket, `/var/run/docker.sock`, `/var/run/docker.sock`, true}),
		volume(`\\server\share\dir:/x`, want{MountUnverified, `\\server\share\dir`, `\\server\share\dir`, false}),
		volume(`~\.ssh:/k:ro`, want{MountSSH, `~\.ssh`, `C:\Users\x\.ssh`, false}), // "~" is the profile
		volume(`~/.ssh:/k`, want{MountSSH, `~/.ssh`, `C:\Users\x\.ssh`, false}),
		volume(`D:\link:/x`, want{MountHome, `D:\link`, `C:\Users\x`, false}), // a junction to the profile
		volume(`D:\work:/work`, want{}),
		volume(`myvol:/data`, want{}),
		volume(`.\data:/d`, want{}), // under the working directory, D:\proj
		mount(`type=bind,source=C:\Users\x\.ssh,target=/k`, want{MountSSH, `C:\Users\x\.ssh`, `C:\Users\x\.ssh`, false}),
		mount(`TYPE=BIND,SRC=c:\windows\system32,DST=/w`, want{MountSystemConfig, `c:\windows\system32`, `C:\windows\system32`, false}),
		mount(`type=npipe,source=\\.\pipe\docker_engine,target=\\.\pipe\docker_engine`, want{MountEngineSocket, `\\.\pipe\docker_engine`, `\\.\pipe\docker_engine`, true}),
		mount(`type=volume,volume-opt=device=C:\Users\x\.ssh,volume-opt=type=none,target=/d`, want{MountSSH, `C:\Users\x\.ssh`, `C:\Users\x\.ssh`, false}),
		mount(`type=bind,source=D:\work,target=/w`, want{}),
		mount(`type=volume,source=myvol,target=/d`, want{}),
	}
	resolve := func(w string) windowsMountPath {
		if w == `D:\link` {
			return windowsMountPath{Written: w, Resolved: `\\?\C:\Users\x`}
		}
		return windowsMountPath{Written: w, Resolved: w}
	}
	for _, c := range cases {
		name, opts, w := c[0].(string), c[1].(ContainerLaunchOptions), c[2].(want)
		t.Run(name, func(t *testing.T) {
			useWindowsHost(t, winFacts, resolve)
			got := SensitiveMounts(opts)
			if w.cat == "" {
				if len(got) != 0 {
					t.Fatalf("SensitiveMounts = %+v, want none", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("SensitiveMounts = %+v, want exactly one", got)
			}
			m := got[0]
			wantSpec := ""
			if len(opts.Volumes) > 0 {
				wantSpec = opts.Volumes[0]
			} else {
				wantSpec = opts.Mounts[0]
			}
			if m.Category != w.cat || m.Source != w.source || m.Path != w.path || m.EngineSocket != w.socket || m.Spec != wantSpec {
				t.Errorf("got %+v\nwant category %q source %q path %q socket %v spec %q", m, w.cat, w.source, w.path, w.socket, wantSpec)
			}
			if m.Reason != mountReasons[w.cat] {
				t.Errorf("Reason = %q, want the fixed sentence of %q: %q (the same as on Linux)", m.Reason, w.cat, mountReasons[w.cat])
			}
		})
	}
}

// -v entries first, then --mount values, each in the order given, as on Linux.
func TestWindowsSensitiveMountsKeepTheOrder(t *testing.T) {
	useWindowsHost(t, winFacts, nil)
	got := SensitiveMounts(ContainerLaunchOptions{
		Image:   "img",
		Volumes: []string{`C:\Windows:/w`, `D:\work:/ok`, `C:\Users\x\.ssh:/k`},
		Mounts:  []string{`type=bind,source=C:\Users\x,target=/h`},
	})
	var cats []MountCategory
	for _, m := range got {
		cats = append(cats, m.Category)
	}
	if fmt.Sprint(cats) != fmt.Sprint([]MountCategory{MountSystemConfig, MountSSH, MountHome}) {
		t.Errorf("categories = %v, want [system-config ssh home]", cats)
	}
}

// The reading is asked for a drive path once, with the normalized absolute path ("~" and a relative
// source expanded), and never for a form it cannot read: a pipe, a UNC, a verbatim or a POSIX path.
func TestWindowsMountsAskForTheReadingOfDrivePathsOnly(t *testing.T) {
	var asked []string
	useWindowsHost(t, winFacts, func(w string) windowsMountPath {
		asked = append(asked, w)
		return windowsMountPath{Written: w, Resolved: w}
	})
	SensitiveMounts(ContainerLaunchOptions{Image: "img", Volumes: []string{
		`c:/users/x/.ssh/:/a`, `~\projects:/b`, `.\data:/c`,
		`\\.\pipe\docker_engine:\\.\pipe\docker_engine`, `\\server\share:/d`, `\\?\C:\x:/e`, `/var/run/docker.sock:/f`, `myvol:/g`,
	}})
	// The sensitive places are read first (the profile, .ssh, .devdesk, the system directory), then
	// the sources, in order; never a pipe, a UNC, a verbatim or a POSIX path, nor a volume name.
	want := []string{`C:\Users\x`, `C:\Users\x\.ssh`, `C:\Users\x\.devdesk`, `C:\Windows`, `C:\users\x\.ssh`, `C:\Users\x\projects`, `D:\proj\data`}
	if strings.Join(asked, "|") != strings.Join(want, "|") {
		t.Errorf("the reading was asked for %q, want %q", asked, want)
	}
}

// A relative source is taken from the working directory of DevDesk, as on Linux.
func TestWindowsRelativeSourceIsTakenFromTheWorkingDirectory(t *testing.T) {
	facts := winFacts
	facts.Cwd = `C:\Users\x`
	useWindowsHost(t, facts, nil)
	got := SensitiveMounts(ContainerLaunchOptions{Image: "img", Volumes: []string{`.:/w`}})
	if len(got) != 1 || got[0].Category != MountHome {
		t.Errorf("'.' from the profile directory = %+v, want the home", got)
	}
	facts.Cwd = `C:\Users\x\proj\sub`
	useWindowsHost(t, facts, nil)
	got = SensitiveMounts(ContainerLaunchOptions{Image: "img", Volumes: []string{`..\..:/w`}})
	if len(got) != 1 || got[0].Category != MountHome {
		t.Errorf("'..\\..' = %+v, want the home", got)
	}
}

// The same answer from HostPathSensitivity for one path (cluster profiles), with the fixed sentences.
func TestHostPathSensitivityOnWindowsClassifiesThePath(t *testing.T) {
	tests := []struct {
		path string
		want MountCategory
	}{
		{`C:\`, MountRoot},
		{`C:\Users\x`, MountHome},
		{`C:\Users`, MountHome},
		{`C:/Users/x/.ssh`, MountSSH},
		{`C:\Users\x\.devdesk\cache`, MountDevDesk},
		{`C:\Windows\System32`, MountSystemConfig},
		{`\\.\pipe\docker_engine`, MountEngineSocket},
		{`\\server\share\dir`, MountUnverified},
		{`\\?\C:\x`, MountUnverified},
		{`/c/Users`, MountUnverified},
		{`D:\work`, ""},
		{`C:\data`, ""},
		{`data`, ""}, // not a host path: a volume name
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			useWindowsHost(t, winFacts, nil)
			reason, sensitive := HostPathSensitivity(tt.path)
			if sensitive != (tt.want != "") {
				t.Fatalf("HostPathSensitivity(%q) = (%q, %v), want sensitive %v", tt.path, reason, sensitive, tt.want != "")
			}
			if tt.want == "" && reason != "" {
				t.Errorf("reason %q for a path that is not sensitive", reason)
			}
			if tt.want != "" && reason != mountReasons[tt.want] {
				t.Errorf("reason = %q, want the fixed sentence of %q: %q", reason, tt.want, mountReasons[tt.want])
			}
		})
	}
}

// OC-60a review (S4), kept in the spirit of OC-87g: on Windows a path DevDesk could not read is
// unverified, never silent. With no reading (the seam's default: nothing resolved) a drive path
// that is not sensitive by what is written says so with the fixed sentence of MountUnverified,
// and no sentence names the cluster tool. This replaces the old test that expected one platform
// sentence for every path, which is what OC-87g removes.
func TestHostPathSensitivityOnWindowsIsNeverSilentWhenNotResolved(t *testing.T) {
	useWindowsHost(t, winFacts, func(w string) windowsMountPath { return windowsMountPath{Written: w} })
	for _, p := range []string{`D:\data\project`, `C:\Users\someone`, `\\server\share\dir`, `\\?\C:\data`, "/mnt/c/Users", "/"} {
		reason, sensitive := HostPathSensitivity(p)
		if !sensitive {
			t.Errorf("HostPathSensitivity(%q) on windows with no reading = not sensitive; unread is unverified, not harmless", p)
			continue
		}
		if reason != mountReasons[MountUnverified] {
			t.Errorf("reason for %q = %q, want %q", p, reason, mountReasons[MountUnverified])
		}
		if strings.Contains(strings.ToLower(reason), "kind") {
			t.Errorf("reason %q names the cluster tool", reason)
		}
	}
}

// Off Windows the Windows rules are never read: the seams panic if they are, the POSIX
// classification is the one of today, and a Windows spelling is not a host path (so "C:\data" is
// a volume name followed by a container path, as the Docker CLI reads it on Linux).
func TestPosixMountClassificationIgnoresTheWindowsRules(t *testing.T) {
	e := newMountEnv(t)
	for _, goos := range []string{"linux", "darwin"} {
		t.Run(goos, func(t *testing.T) {
			oldGOOS, oldFacts, oldResolve := hostGOOS, readWindowsFacts, resolveWindowsPath
			hostGOOS = goos
			readWindowsFacts = func() windowsMountFacts {
				t.Fatal("the Windows facts were read off Windows")
				return windowsMountFacts{}
			}
			resolveWindowsPath = func(string) windowsMountPath {
				t.Fatal("a Windows path was resolved off Windows")
				return windowsMountPath{}
			}
			t.Cleanup(func() { hostGOOS, readWindowsFacts, resolveWindowsPath = oldGOOS, oldFacts, oldResolve })

			cases := map[string]MountCategory{
				"/":                      MountRoot,
				e.home:                   MountHome,
				e.home + "/.ssh":         MountSSH,
				"/etc":                   MountSystemConfig,
				"/var/run/docker.sock":   MountEngineSocket,
				e.home + "/projects":     "",
				`C:\Users`:               "",
				`\\.\pipe\docker_engine`: "",
				`C:\`:                    "",
			}
			for p, want := range cases {
				got := SensitiveMounts(ContainerLaunchOptions{Image: "img", Volumes: []string{p + ":/x"}})
				switch {
				case want == "" && len(got) != 0:
					t.Errorf("%q: %+v, want none", p, got)
				case want != "" && (len(got) != 1 || got[0].Category != want):
					t.Errorf("%q: %+v, want %q", p, got, want)
				}
				if _, sensitive := HostPathSensitivity(p); sensitive != (want != "") {
					t.Errorf("HostPathSensitivity(%q) = %v, want %v", p, sensitive, want != "")
				}
			}
		})
	}
}
