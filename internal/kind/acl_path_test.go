package kind

import (
	"slices"
	"testing"
)

// OC-87c (DEVDESK-983): opening an object without following a link protects its LAST component
// only. A junction in the middle of the path would send the judgement to another directory, so
//
//   - the profile path (os.UserHomeDir, %USERPROFILE%) is refused BEFORE any input or output when it
//     is not a plain path on a local drive: a device prefix (`\\.\`), an extended-length prefix
//     (`\\?\`), a UNC path (`\\server\share`), a drive-relative or rooted path, forward slashes;
//   - every object that is opened (the profile, ~\.kube, the file, each parent) has its final path
//     read from the handle (GetFinalPathNameByHandle, VOLUME_NAME_DOS, which answers `\\?\C:\...`)
//     and compared with the path that was asked for: a difference of ASCII case only is tolerated,
//     an 8.3 name or a junction target is not, and a `\\?\UNC\` answer is a network share;
//   - the parents are walked from the profile's parent up to the root of the volume.
//
// All of it is string work, so it runs on every platform.

func TestCheckProfilePath(t *testing.T) {
	cases := []struct {
		name       string
		path       string
		wantReason string // "": accepted
	}{
		{name: "a profile on C:", path: `C:\Users\dev`},
		{name: "a lower-case drive", path: `c:\Users\dev`},
		{name: "another drive", path: `D:\profiles\dev`},
		{name: "a name with a space", path: `C:\Users\dev name`},
		{name: "a non-ASCII name", path: "C:\\Users\\d\u00e9v"},

		{name: "empty", path: ``, wantReason: reasonProfilePath},
		{name: "extended-length prefix", path: `\\?\C:\Users\dev`, wantReason: reasonProfilePath},
		{name: "extended-length UNC prefix", path: `\\?\UNC\server\share\dev`, wantReason: reasonProfilePath},
		{name: "device prefix", path: `\\.\C:\Users\dev`, wantReason: reasonProfilePath},
		{name: "device prefix, pipe", path: `\\.\pipe\dev`, wantReason: reasonProfilePath},
		{name: "UNC path", path: `\\server\share\dev`, wantReason: reasonProfilePath},
		{name: "UNC path with forward slashes", path: `//server/share/dev`, wantReason: reasonProfilePath},
		{name: "extended-length prefix with forward slashes", path: `//?/C:/Users/dev`, wantReason: reasonProfilePath},
		{name: "NT object path", path: `\??\C:\Users\dev`, wantReason: reasonProfilePath},
		{name: "rooted, no drive", path: `\Users\dev`, wantReason: reasonProfilePath},
		{name: "drive-relative", path: `C:Users\dev`, wantReason: reasonProfilePath},
		{name: "relative", path: `Users\dev`, wantReason: reasonProfilePath},
		{name: "a drive with forward slashes", path: `C:/Users/dev`, wantReason: reasonProfilePath},
		{name: "a path of another platform", path: `/home/dev`, wantReason: reasonProfilePath},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, reason := checkProfilePath(tc.path)
			if want := tc.wantReason == ""; ok != want {
				t.Fatalf("checkProfilePath(%q) ok = %v, want %v (reason %q)", tc.path, ok, want, reason)
			}
			if tc.wantReason == "" {
				if reason != "" {
					t.Errorf("an accepted path gives the reason %q, want none", reason)
				}
				return
			}
			if reason != tc.wantReason {
				t.Errorf("reason = %q, want %q", reason, tc.wantReason)
			}
			assertFixedReason(t, reason)
		})
	}
}

func TestFinalPathMatches(t *testing.T) {
	cases := []struct {
		name       string
		expected   string
		final      string
		wantReason string // "": accepted
	}{
		{name: "the same path", expected: `C:\Users\dev`, final: `\\?\C:\Users\dev`},
		{name: "a difference of case only", expected: `C:\Users\dev`, final: `\\?\C:\USERS\Dev`},
		{name: "a lower-case drive", expected: `c:\Users\dev`, final: `\\?\C:\Users\dev`},
		{name: "a non-ASCII name, identical", expected: "C:\\Users\\d\u00e9v", final: "\\\\?\\C:\\Users\\d\u00e9v"},
		{name: "the root of the volume", expected: `C:\`, final: `\\?\C:\`},

		{name: "an 8.3 name", expected: `C:\Users\developer`, final: `\\?\C:\Users\DEVELO~1`, wantReason: reasonFinalPath},
		{name: "a junction to another directory", expected: `C:\Users\dev`, final: `\\?\D:\profiles\dev`, wantReason: reasonFinalPath},
		{name: "a junction in the middle of the path", expected: `C:\Users\dev\.kube`, final: `\\?\D:\elsewhere\.kube`, wantReason: reasonFinalPath},
		{name: "a longer path", expected: `C:\Users\dev`, final: `\\?\C:\Users\dev\x`, wantReason: reasonFinalPath},
		{name: "a shorter path", expected: `C:\Users\dev`, final: `\\?\C:\Users`, wantReason: reasonFinalPath},
		{name: "a name that differs by a character that is not an ASCII letter", expected: `C:\Users\dev`, final: "\\\\?\\C:\\Users\\d\u00e9v", wantReason: reasonFinalPath},
		{name: "the Kelvin sign is not a K", expected: `C:\Users\k`, final: "\\\\?\\C:\\Users\\\u212a", wantReason: reasonFinalPath},
		{name: "a network share", expected: `C:\Users\dev`, final: `\\?\UNC\server\share\dev`, wantReason: reasonRemote},
		{name: "an answer without the extended-length prefix", expected: `C:\Users\dev`, final: `C:\Users\dev`, wantReason: reasonFinalPath},
		{name: "an empty answer", expected: `C:\Users\dev`, final: ``, wantReason: reasonFinalPath},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, reason := finalPathMatches(tc.expected, tc.final)
			if want := tc.wantReason == ""; ok != want {
				t.Fatalf("ok = %v, want %v (reason %q)", ok, want, reason)
			}
			if tc.wantReason == "" {
				if reason != "" {
					t.Errorf("an accepted path gives the reason %q, want none", reason)
				}
				return
			}
			if reason != tc.wantReason {
				t.Errorf("reason = %q, want %q", reason, tc.wantReason)
			}
			assertFixedReason(t, reason)
		})
	}
}

func TestAncestorPaths(t *testing.T) {
	cases := []struct {
		profile string
		want    []string
	}{
		{`C:\Users\dev`, []string{`C:\Users`, `C:\`}},
		{`D:\profiles\a\b`, []string{`D:\profiles\a`, `D:\profiles`, `D:\`}},
		{`C:\dev`, []string{`C:\`}},
		{`C:\`, nil},
	}
	for _, tc := range cases {
		t.Run(tc.profile, func(t *testing.T) {
			if got := ancestorPaths(tc.profile); !slices.Equal(got, tc.want) {
				t.Errorf("ancestorPaths(%q) = %q, want %q", tc.profile, got, tc.want)
			}
		})
	}
}
