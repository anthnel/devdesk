package docker

import (
	"errors"
	"os"
	"path"
	"strings"
)

// OC-87g (DEVDESK-986, S4): the classification of a bind source on Windows. The rules are pure
// (no file system, no environment), so they run and are tested on every platform; the reading
// they need (the final path of a source, whether it is on a network drive) is a seam, and the
// production reading is the thin layer of a Windows build. SensitiveMounts and HostPathSensitivity
// select these rules when hostGOOS is "windows".

// windowsMountFacts is what a classification reads from the host, once per call.
type windowsMountFacts struct {
	UserProfile string // %USERPROFILE%, "C:\Users\dd"; "" when unset
	SystemRoot  string // %SystemRoot%, "C:\Windows"; "" when unset
	Cwd         string // working directory of DevDesk, a drive path; "" when unreadable
}

// windowsMountPath is what the reading found for one source.
type windowsMountPath struct {
	Written    string // the source as typed, "~" not expanded
	Resolved   string // final path (links, junctions, 8.3 names and case resolved), possibly with the \\?\ prefix of the Win32 call; "" when none could be got
	Missing    bool   // the path does not exist: it is compared as written
	Remote     bool   // it is on a network drive (DRIVE_REMOTE)
	Unreadable bool   // a component could not be read (access denied)
}

// readWindowsFacts and resolveWindowsPath are the seams a test replaces (no t.Parallel). The
// defaults are the ones of a platform with no reading: facts from the environment, and a path that
// was not resolved. The Windows layer installs the real resolver and the two directory readers.
var (
	readWindowsFacts = func() windowsMountFacts {
		f := windowsMountFacts{
			UserProfile: driveFact(profileDirectory, "USERPROFILE"),
			SystemRoot:  driveFact(windowsDirectory, "SystemRoot"),
		}
		if cwd, err := os.Getwd(); err == nil {
			f.Cwd = cwd
		}
		return f
	}
	resolveWindowsPath = func(written string) windowsMountPath { return windowsMountPath{Written: written} }

	// profileDirectory and windowsDirectory read the profile of the user and the system directory
	// from the system (the token of the process, the system call), which an environment variable
	// cannot spoof; the Windows layer sets them, and elsewhere they answer nothing.
	profileDirectory = func() (string, error) { return "", errors.ErrUnsupported }
	windowsDirectory = func() (string, error) { return "", errors.ErrUnsupported }
)

// driveFact is one fact of the host: the system's answer when it is a drive path, else the
// environment variable when it is one, else "" (a fact that is not a drive path is not used: the
// classification then treats every path it cannot otherwise place as unverified).
func driveFact(system func() (string, error), env string) string {
	if v, err := system(); err == nil {
		if _, ok := normalizeWindowsPath(v); ok {
			return v
		}
	}
	if v := os.Getenv(env); v != "" {
		if _, ok := normalizeWindowsPath(v); ok {
			return v
		}
	}
	return ""
}

// normalizeWindowsPath returns the normalized form of an absolute drive path: forward slashes
// read as backslashes, the drive letter in capitals, empty and "." components dropped, ".." applied
// (never above the root), and the trailing dots and spaces of each component removed (the Win32
// rule: "C:\Users\dd.\x " is "C:\Users\dd\x"). The case of the components is kept: they are
// compared without it (strings.EqualFold), never lower-cased. ok is false for anything that is not
// "<letter>:" followed by a separator: "C:", "C:x", "\x", UNC, \\?\, \\.\ and "/c/x" forms, and for
// a component made of dots and spaces only (other than "." and ".."), which Win32 reads in ways
// this code does not model, and for a component that holds a colon (an alternate data stream such
// as "::$INDEX_ALLOCATION"), a control character or one of < > " | * ?: it is left to the caller
// as "not read".
func normalizeWindowsPath(s string) (string, bool) {
	if len(s) < 3 || s[1] != ':' || !isWindowsDriveLetter(s[0]) || !isWindowsSeparator(s[2]) {
		return "", false
	}
	var parts []string
	for _, c := range strings.FieldsFunc(s[2:], func(r rune) bool { return r == '\\' || r == '/' }) {
		switch c {
		case ".":
			continue
		case "..":
			if len(parts) > 0 {
				parts = parts[:len(parts)-1]
			}
			continue
		}
		if strings.ContainsFunc(c, invalidWindowsNameRune) {
			return "", false
		}
		c = strings.TrimRight(c, ". ")
		if c == "" {
			return "", false
		}
		parts = append(parts, c)
	}
	drive := strings.ToUpper(s[:1]) + ":"
	if len(parts) == 0 {
		return drive + `\`, true
	}
	return drive + `\` + strings.Join(parts, `\`), true
}

// invalidWindowsNameRune is what a Win32 name cannot hold, or holds with a meaning this code does
// not model (":" opens a stream of the object).
func invalidWindowsNameRune(r rune) bool {
	return r < ' ' || strings.ContainsRune(`:<>"|*?`, r)
}

func isWindowsDriveLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

func isWindowsSeparator(c byte) bool { return c == '\\' || c == '/' }

// windowsComponents splits a normalized drive path into its drive ("C:") and its components.
func windowsComponents(p string) (string, []string) {
	return p[:2], strings.FieldsFunc(p[2:], func(r rune) bool { return r == '\\' })
}

// windowsUnder reports whether p is equal to or under base, both normalized: the drive and each
// component compared without regard to case, whole components only ("C:\Windowsfoo" is not under
// "C:\Windows").
func windowsUnder(p, base string) bool {
	pd, pc := windowsComponents(p)
	bd, bc := windowsComponents(base)
	if !strings.EqualFold(pd, bd) || len(pc) < len(bc) {
		return false
	}
	for i, c := range bc {
		if !strings.EqualFold(pc[i], c) {
			return false
		}
	}
	return true
}

// windowsHost is the sensitive places of the host: each as normalized from the facts and, when it
// resolves to another path (a junction, an 8.3 name, a link), as resolved, like withResolved on
// POSIX. complete is false when the profile or the system directory is not known: nothing is then
// proven harmless.
type windowsHost struct {
	profile, system, ssh, devdesk []string
	complete                      bool
}

// windowsForms returns a path as normalized and as the system resolves it (when that differs). It
// asks the seam resolveWindowsPath; a reading that gave nothing leaves the written form alone.
func windowsForms(p string) []string {
	n, ok := normalizeWindowsPath(p)
	if !ok {
		return nil
	}
	forms := []string{n}
	if r := resolveWindowsPath(n); r.Resolved != "" {
		if rn, ok := normalizeWindowsPath(stripVerbatim(r.Resolved)); ok && !strings.EqualFold(rn, n) {
			forms = append(forms, rn)
		}
	}
	return forms
}

func appendForms(dst []string, add ...string) []string {
	for _, a := range add {
		if !slicesContainsFold(dst, a) {
			dst = append(dst, a)
		}
	}
	return dst
}

func slicesContainsFold(list []string, s string) bool {
	for _, e := range list {
		if strings.EqualFold(e, s) {
			return true
		}
	}
	return false
}

func newWindowsHost(f windowsMountFacts) windowsHost {
	var h windowsHost
	h.profile = windowsForms(f.UserProfile)
	for _, d := range h.profile {
		h.ssh = appendForms(h.ssh, windowsForms(d+`\.ssh`)...)
		h.devdesk = appendForms(h.devdesk, windowsForms(d+`\.devdesk`)...)
	}
	h.system = windowsForms(f.SystemRoot)
	h.complete = len(h.profile) > 0 && len(h.system) > 0
	return h
}

func underAnyWindows(p string, bases []string) bool {
	for _, b := range bases {
		if windowsUnder(p, b) {
			return true
		}
	}
	return false
}

// holdsAnyWindows reports whether p is an ancestor of (or equal to) one of the bases.
func holdsAnyWindows(p string, bases []string) bool {
	for _, b := range bases {
		if windowsUnder(b, p) {
			return true
		}
	}
	return false
}

// classify returns the category of a normalized drive path that is equal to or under a sensitive
// one, or an ancestor of one (mounting C:\Users hands over the profile), in the order of the
// POSIX rule: root, system, .ssh, .devdesk, home.
func (h windowsHost) classify(p string) (MountCategory, bool) {
	switch _, parts := windowsComponents(p); {
	case len(parts) == 0:
		return MountRoot, true
	case underAnyWindows(p, h.system):
		return MountSystemConfig, true
	case underAnyWindows(p, h.ssh):
		return MountSSH, true
	case underAnyWindows(p, h.devdesk):
		return MountDevDesk, true
	case holdsAnyWindows(p, h.profile):
		return MountHome, true
	case holdsAnyWindows(p, h.system):
		return MountSystemConfig, true
	}
	return "", false
}

// windowsEngineSockets are the POSIX paths of the engines, which Docker Desktop relates to the
// engine of its virtual machine: read as engine sockets as on Linux.
var windowsEngineSockets = []string{
	"/var/run/docker.sock", "/run/docker.sock",
	"/var/run/podman/podman.sock", "/run/podman/podman.sock",
	"/run/containerd/containerd.sock",
}

// isWindowsPipe reports whether s is a named pipe, "\\.\pipe\..." or "//./pipe/...", in any case.
// Any named pipe is read as an engine endpoint, whatever its name, as any socket file is on Linux.
func isWindowsPipe(s string) bool {
	l := strings.ToLower(strings.ReplaceAll(s, "/", `\`))
	return strings.HasPrefix(l, `\\.\pipe\`) || strings.HasPrefix(l, `\\?\pipe\`)
}

// stripVerbatim removes the "\\?\" prefix of the form GetFinalPathNameByHandle returns.
func stripVerbatim(s string) string {
	if len(s) >= 4 && strings.EqualFold(s[:4], `\\?\`) {
		return s[4:]
	}
	return s
}

// classifyWindows is classifyWindowsMount with the path it settled on: the path the category
// was read from (normalized), or the source as written for a form it could not read.
func classifyWindows(h windowsHost, p windowsMountPath) (cat MountCategory, found string, flagged bool) {
	written := p.Written
	if isWindowsPipe(written) {
		return MountEngineSocket, written, true
	}
	if slashed := path.Clean(strings.ReplaceAll(written, `\`, "/")); strings.HasPrefix(slashed, "/") {
		for _, sock := range windowsEngineSockets {
			if strings.EqualFold(slashed, sock) {
				return MountEngineSocket, written, true
			}
		}
	}
	w, ok := normalizeWindowsPath(written)
	if !ok {
		return MountUnverified, written, true // UNC, \\?\, a device path, "/c/..." or anything else not read
	}
	unverified := p.Remote || p.Unreadable
	candidates := []string{w}
	switch {
	case p.Resolved != "":
		if r, ok := normalizeWindowsPath(stripVerbatim(p.Resolved)); !ok {
			unverified = true // a UNC target, a volume GUID: nothing to compare
		} else if r != w {
			candidates = append(candidates, r)
		}
	case !p.Missing:
		unverified = true // nothing was resolved and the path is not known to be absent
	}
	for _, c := range candidates {
		if cat, ok := h.classify(c); ok {
			return cat, c, true
		}
	}
	// Without the profile or the system directory nothing can be proven harmless.
	if unverified || !h.complete {
		return MountUnverified, w, true
	}
	return "", "", false
}

// classifyWindowsMount classifies one source from the facts and the reading. It is pure. A
// category wins over MountUnverified when one of the readings (written, resolved) is sensitive;
// a source it cannot place is MountUnverified, never "nothing".
func classifyWindowsMount(f windowsMountFacts, p windowsMountPath) (MountCategory, bool) {
	cat, _, flagged := classifyWindows(newWindowsHost(f), p)
	return cat, flagged
}

// windowsHostSource returns the host side of a -v entry and whether it is a host path:
// "C:\data:/data:ro" is "C:\data" (the colon of the drive letter is not the separator),
// "\\.\pipe\docker_engine:\\.\pipe\docker_engine" is the pipe, "myvol:/data" is a volume.
func windowsHostSource(spec string) (string, bool) {
	spec = strings.TrimSpace(spec)
	start := 0
	if len(spec) >= 4 && isWindowsSeparator(spec[0]) && isWindowsSeparator(spec[1]) && (spec[2] == '?' || spec[2] == '.') && isWindowsSeparator(spec[3]) {
		start = 4
	}
	if len(spec) >= start+3 && isWindowsDriveLetter(spec[start]) && spec[start+1] == ':' && isWindowsSeparator(spec[start+2]) {
		start += 2
	}
	i := strings.IndexByte(spec[start:], ':')
	if i < 0 {
		return "", false
	}
	source := strings.TrimSpace(spec[:start+i])
	if !isWindowsHostPath(source) {
		return "", false
	}
	return source, true
}

// isWindowsHostPath reports whether a --mount source or a bare path names a host path on Windows:
// a drive path, a UNC, \\?\ or \\.\ path, a path with a leading "/", "\", "." or "~" (the forms the
// POSIX rule reads, read here too, and classified as such).
func isWindowsHostPath(source string) bool {
	if source == "" {
		return false
	}
	if len(source) >= 3 && isWindowsDriveLetter(source[0]) && source[1] == ':' && isWindowsSeparator(source[2]) {
		return true
	}
	switch source[0] {
	case '/', '\\', '.', '~':
		return true
	}
	return false
}

// absoluteWindows returns the source a classification reads: "~" under the profile, a relative
// source under the working directory. ok is false when the facts to place it are missing, or for
// a "~name" form, which nothing expands: the caller then reads the source as written, which is
// not a drive path and so is unverified.
func absoluteWindows(f windowsMountFacts, source string) (string, bool) {
	switch {
	case source == "~" || strings.HasPrefix(source, "~/") || strings.HasPrefix(source, `~\`):
		if f.UserProfile == "" {
			return source, false
		}
		return f.UserProfile + source[1:], true
	case strings.HasPrefix(source, "~"):
		return source, false
	case source[0] == '.':
		if f.Cwd == "" {
			return source, false
		}
		return f.Cwd + `\` + source, true
	}
	return source, true
}

// checkWindowsSource classifies one bind source on Windows: it places the source, asks the
// reading of a drive path (and only of a drive path), and applies the rules. glob is Podman's
// type=glob.
func checkWindowsSource(f windowsMountFacts, h windowsHost, spec, source string, glob bool) (SensitiveMount, bool) {
	flag := func(cat MountCategory, p string) (SensitiveMount, bool) {
		return SensitiveMount{
			Spec: spec, Source: source, Path: p, Category: cat, Reason: mountReasons[cat],
			EngineSocket: cat == MountEngineSocket, // a drive root holds no named pipe: no named choice
		}, true
	}
	abs, ok := absoluteWindows(f, source)
	if !ok {
		return flag(MountUnverified, source)
	}
	if glob && strings.ContainsAny(abs, "*?[") {
		return checkWindowsGlob(h, abs, flag)
	}
	p := windowsMountPath{Written: abs}
	if n, ok := normalizeWindowsPath(abs); ok {
		p = resolveWindowsPath(n)
		p.Written = n
	}
	cat, found, flagged := classifyWindows(h, p)
	if !flagged {
		return SensitiveMount{}, false
	}
	return flag(cat, found)
}

// checkWindowsGlob reads a pattern by the directory its literal part names (not a drive root: a
// wildcard in the first component names no directory); a pattern that says nothing sensitive is
// unverified, since its matches are not listed here.
func checkWindowsGlob(h windowsHost, abs string, flag func(MountCategory, string) (SensitiveMount, bool)) (SensitiveMount, bool) {
	literal := abs[:strings.IndexAny(abs, "*?[")]
	if i := strings.LastIndexAny(literal, `\/`); i > 0 {
		if dir, ok := normalizeWindowsPath(literal[:i+1]); ok {
			if _, parts := windowsComponents(dir); len(parts) > 0 {
				p := resolveWindowsPath(dir)
				p.Written = dir
				if cat, found, flagged := classifyWindows(h, p); flagged && cat != MountUnverified {
					return flag(cat, found)
				}
			}
		}
	}
	return flag(MountUnverified, abs)
}
