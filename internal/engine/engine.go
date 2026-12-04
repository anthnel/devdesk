// Package engine names the container engine DevDesk drives — docker or podman —
// and carries everything about it that is not the same between the two.
//
// It exists as its own package rather than as a field of internal/docker
// because internal/scan needs the same answer and does not import
// internal/docker. That is the internal/forge arrangement read one level down:
// the thing every caller shares does not live inside one of its callers.
//
// What a Shape carries is what measurement, not taste, put there (§3.67):
//
//   - the binary, which is the cheap part — internal/docker already funnels
//     every invocation through one runner;
//   - the credential helper prefix and the auth file, because that file is read
//     *and written* directly rather than through the CLI;
//   - the host socket, which is the one path that breaks rather than moves:
//     rootless podman has no /var/run/docker.sock, and its own socket exists
//     only while `podman system service` runs;
//   - the output templates, which are the silent risk. See Templates.
//
// Nothing here sniffs. A shape is declared, the way a forge's is and the way a
// registry's `provider` is (§3.8): a thing is treated as what it says it is.
package engine

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// Shape is one container engine: what to run, where it keeps its credentials,
// and how to ask it for machine-readable output.
type Shape struct {
	// Name identifies the engine for a config discriminator, a log line, and
	// the word the views show — "docker", "podman".
	Name string

	// Binary is what gets executed. It is the engine's own name for the two
	// declared shapes, and an explicit path when the configuration names one.
	Binary string

	// Templates are the --format strings for every output this application
	// parses.
	Templates Templates
}

// A Shape carries no resolved filesystem path, and that is deliberate: the
// credential file and the socket are looked up through AuthPaths(), AuthPath()
// and HostSocket() at the moment they are needed.
//
// Storing them on the struct was tried and reverted. The shape is built once,
// at package initialisation, so a $HOME or $XDG_RUNTIME_DIR read there is
// frozen before anything else runs — and the socket is worse, since whether it
// exists is the entire question and it can appear (`podman system service`) or
// vanish while the application is up. A cached answer to "where is the file"
// is a cached answer to "does it exist", which is not a thing a shape can know
// once and for all.

// Templates holds one Go template per parsed output.
//
// They are a field of the shape rather than constants at the call sites for a
// reason a real podman went on to confirm: podman implements --format, but
// equality of the *fields* is guaranteed nowhere. A divergence does not
// always raise an error and produce a wrong row (the defect class this
// repository keeps cataloguing, D24, D25, D57) — three of the twelve outputs
// (Info, NetworkLS, SystemDF) name a field podman's template engine does not
// have at all, which fails the command outright instead. `podman info`
// exiting 125 on every poll is what host capacity looked like before this was
// measured.
//
// The other nine match dockerTemplates exactly against that same podman, so
// they stay unified rather than being forked speculatively. What this
// indirection buys is that a future divergence is one line here rather than a
// refactor. Do not collapse it back into constants (§3.67).
//
// The twelfth parsed output has no template and is not here: `system df -v` is
// a fixed-width table scraped by column offsets (internal/docker/images.go),
// because no --format exposes per-image unique size. See ParsesSystemDFVerbose.
type Templates struct {
	// PS lists containers: id, name, image, state, status, created, ports and, last, the
	// Compose project label written through json (OC-51). PSWithoutProject drops that field.
	PS string
	// PSState asks for nothing but the state column, to count containers.
	PSState string
	// Stats is the live resource sample, taken with --no-stream.
	Stats string
	// Info is the host's capacity: CPU count and total memory.
	Info string
	// ClusterHost is what the cluster controls read of the host (OC-61b3): the shape of Info, kept as
	// its own field so a change to the dashboard's template cannot move the one the controls read. Podman's
	// carries three more fields (OC-61b1); Docker's stays the two of Info, its rule is not the rootless one.
	ClusterHost string
	// ImageLS lists images: id, repository, tag, size, created.
	ImageLS string
	// ImageInspect reads the size and the registry digests of several images
	// in one call.
	ImageInspect string
	// ImageRepoDigests reads one image's registry digests as JSON.
	ImageRepoDigests string
	// ImageExposedPorts reads an image's EXPOSE declarations as JSON.
	ImageExposedPorts string
	// ImageHistory reads the layers of one image, one line each, newest first:
	// ID, CreatedAt, Size (bytes, with --human=false) and CreatedBy, tab-separated
	// (OC-41). Read with --no-trunc --human=false. Not recorded yet (DEVDESK-962):
	// the placeholders come from the documentation of both engines.
	ImageHistory string
	// NetworkLS lists networks: id, name, driver, scope, created.
	NetworkLS string
	// VolumeLS lists volumes: name, driver, mountpoint and, on podman only, the creation
	// date (OC-44). Docker's `volume ls --format` has no such placeholder, so its template
	// stops at the mountpoint and the date is absent, not measured (DEVDESK-962).
	VolumeLS string
	// SystemDF is the disk report, one row per resource family.
	SystemDF string
	// Version is the client version, for the dashboard's tools table.
	Version string
}

// ParsesSystemDFVerbose reports whether `<engine> system df -v` prints the
// fixed-width "Images space usage:" table internal/docker scrapes for per-image
// unique size and container count.
//
// Only docker is known to. Under podman the columns are left empty rather than
// filled from offsets taken on a header that may not be the same one: a blank
// column reads as an absence, a value sliced out of the wrong column does not.
func (s Shape) ParsesSystemDFVerbose() bool { return s.Name == Docker }

// Engine names, shared with the configuration. They are duplicated in
// internal/config rather than imported from it so that config does not depend
// on this package; TestEveryConfiguredEngineHasAShape holds the two in step,
// the same arrangement the forge names have (§3.6).
const (
	// Docker is what `auto` resolves to when both engines are installed, and
	// what an unrecognised name falls back to.
	Docker = "docker"
	Podman = "podman"
)

// Auto asks for whichever engine is installed. It is the default, so that
// nobody who installed exactly one of the two is asked which one they meant —
// app.secret_backend's precedent (§3.9).
const Auto = "auto"

// dockerTemplates is the set every call in this application was written
// against. podmanTemplates is a copy, and stays a copy until the measurement
// described on Templates has been made.
var dockerTemplates = Templates{
	PS:                "{{.ID}}\t{{.Names}}\t{{.Image}}\t{{.State}}\t{{.Status}}\t{{.CreatedAt}}\t{{.Ports}}" + psProjectField,
	PSState:           "{{.State}}",
	Stats:             "{{.ID}}\t{{.CPUPerc}}\t{{.MemUsage}}\t{{.MemPerc}}\t{{.NetIO}}\t{{.BlockIO}}",
	Info:              "{{.NCPU}}\t{{.MemTotal}}",
	ClusterHost:       "{{.NCPU}}\t{{.MemTotal}}",
	ImageLS:           "{{.ID}}\t{{.Repository}}\t{{.Tag}}\t{{.Size}}\t{{.CreatedAt}}",
	ImageInspect:      "{{.ID}}\t{{.Size}}\t{{json .RepoDigests}}",
	ImageRepoDigests:  "{{json .RepoDigests}}",
	ImageExposedPorts: "{{json .Config.ExposedPorts}}",
	ImageHistory:      "{{.ID}}\t{{.CreatedAt}}\t{{.Size}}\t{{.CreatedBy}}",
	NetworkLS:         "{{.ID}}\t{{.Name}}\t{{.Driver}}\t{{.Scope}}\t{{.CreatedAt}}",
	VolumeLS:          "{{.Name}}\t{{.Driver}}\t{{.Mountpoint}}",
	SystemDF:          "{{.Type}}\t{{.TotalCount}}\t{{.Size}}\t{{.Reclaimable}}",
	Version:           "{{.Client.Version}}",
}

// psProjectLabel is the label OC-51 reads, the only one: it is present with both Compose
// providers under Podman, whereas io.podman.compose.project is absent with docker-compose
// (docs/measurements/2026-11-27-compose-providers.md).
const psProjectLabel = "com.docker.compose.project"

// psProjectField is the eighth and last field of the `ps` template: the Compose project label
// through `json`, so a value holding a tab or a newline cannot add a field or a row. Docker reads a
// label with .Label; podman's `ps` template documents no such function, so podman reads the
// .Labels map (an absent key gives an empty string). Neither was measured for podman (DEVDESK-962).
const psProjectField = "\t{{json (.Label \"" + psProjectLabel + "\")}}"

// podmanPSProjectField is psProjectField for podman: the key of the .Labels map.
const podmanPSProjectField = "\t{{json (index .Labels \"" + psProjectLabel + "\")}}"

// PSWithoutProject returns the template of the container list without the Compose project field,
// and whether there is a field to drop. It is the template docker.ListContainers falls back to
// when an engine refuses the project field, which was never measured on podman (OC-51).
func (t Templates) PSWithoutProject() (string, bool) {
	for _, field := range []string{psProjectField, podmanPSProjectField} {
		if base, found := strings.CutSuffix(t.PS, field); found {
			return base, true
		}
	}
	return t.PS, false
}

// PSBase is the template of the container list with neither the Compose project nor a node
// label (seven fields): the one an engine that refuses a label field is asked again with.
func (t Templates) PSBase() string {
	base, _ := t.PSWithoutProject()
	return base
}

// maxLabelKeyBytes bounds a label key (the DNS name part of a Kubernetes-style key).
const maxLabelKeyBytes = 253

// labelKeyPattern is a DNS-like label key with an optional "/name" part: it holds neither "="
// nor a space, quote, brace or backslash, so a key cannot turn a filter into another one or
// close a template, and it never starts with "-", so it cannot be read as an option.
var labelKeyPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(/[a-zA-Z0-9._-]+)?$`)

// ValidLabelKey reports a label key DevDesk may put in an engine filter or in a template. It is
// the one rule of the labeled read (internal/docker) and of PSWithNodeLabel.
func ValidLabelKey(key string) bool {
	return len(key) <= maxLabelKeyBytes && labelKeyPattern.MatchString(key)
}

// PSWithNodeLabel is PS (eight fields) plus a ninth: the value of the label key through json, in
// the form of the engine, read from the project field PS ends with (docker .Label, podman the
// .Labels map). It returns ("", false) for a key ValidLabelKey refuses and for a PS that ends
// with neither form: a template is never extended by guesswork.
func (t Templates) PSWithNodeLabel(key string) (string, bool) {
	if !ValidLabelKey(key) {
		return "", false
	}
	switch {
	case strings.HasSuffix(t.PS, psProjectField):
		return t.PS + "\t{{json (.Label \"" + key + "\")}}", true
	case strings.HasSuffix(t.PS, podmanPSProjectField):
		return t.PS + "\t{{json (index .Labels \"" + key + "\")}}", true
	}
	return "", false
}

// volumeLSDateField is the fourth column podman's VolumeLS adds.
const volumeLSDateField = "\t{{.CreatedAt}}"

// VolumeLSWithoutDate returns the template of the volume list without the creation date, and
// whether there is a date column to drop: docker's template has none, so it reports false. It
// is the template ListVolumes falls back to when an engine refuses the date placeholder, which
// was never measured on podman (DEVDESK-963).
func (t Templates) VolumeLSWithoutDate() (string, bool) {
	base, found := strings.CutSuffix(t.VolumeLS, volumeLSDateField)
	return base, found
}

// podmanTemplates diverges from dockerTemplates on the three outputs measured
// against a real `podman system service` (§3.67): Info, NetworkLS and
// SystemDF each name a docker-only struct field, and podman's template
// engine — unlike its JSON output, which does carry the docker-shaped field
// under a different name or nested — fails the whole command rather than
// leaving the field blank. `podman info` exits 125 outright, which is what
// broke host capacity reporting for every podman user; the other two return
// no rows.
//
//   - Info: podman nests CPU count and memory under .Host, not at the root.
//     This is also the field `dk setup`'s container-engine question caught,
//     via `docker.FetchCapacity` erroring outright on a genuinely running
//     podman instead of reporting it unreachable for some other reason.
//   - NetworkLS: podman networks carry no scope (docker's Scope column is a
//     swarm concept), and podman's field is called Created, not CreatedAt.
//     The Scope segment is left empty rather than guessed at "local" — the
//     same call HostSocket makes about reporting an absence as a fact.
//   - SystemDF: podman's template-formatted row exposes Total, not the
//     TotalCount its own `--format json` uses for the same count.
//
// PS reads the Compose project through the .Labels map instead of docker's .Label function
// (OC-51); not measured, docker.ListContainers asks again without it (PSWithoutProject) when
// podman refuses it.
//
// VolumeLS adds the creation date podman documents as .CreatedAt; it was not measured
// (DEVDESK-962, DEVDESK-963). Docker's template stays as it was: it has no such placeholder.
// docker.ListVolumes asks again without the field (VolumeLSWithoutDate) when podman refuses it.
//
// The other outputs, ImageHistory apart, were checked against the same podman and
// matched dockerTemplates exactly, so they are not copied here. ImageHistory reads
// the placeholders podman documents (.ID, .CreatedAt, .Size, .CreatedBy) and was
// not measured (DEVDESK-962).
var podmanTemplates = func() Templates {
	t := dockerTemplates
	t.Info = "{{.Host.CPUs}}\t{{.Host.MemTotal}}"
	// CPUs and memory first (the Info shape, §3.67), then the three fields a rootless Podman is judged on
	// (OC-61b1, measured on 6.2.1 and 5.8.11): the template field is CgroupsVersion, with an s, and the list
	// prints as `[a b c]`.
	t.ClusterHost = "{{.Host.CPUs}}\t{{.Host.MemTotal}}\t{{.Host.Security.Rootless}}\t{{.Host.CgroupsVersion}}\t{{.Host.CgroupControllers}}"
	t.NetworkLS = "{{.ID}}\t{{.Name}}\t{{.Driver}}\t\t{{.Created}}"
	t.SystemDF = "{{.Type}}\t{{.Total}}\t{{.Size}}\t{{.Reclaimable}}"
	t.VolumeLS = dockerTemplates.VolumeLS + volumeLSDateField
	t.PS = strings.TrimSuffix(dockerTemplates.PS, psProjectField) + podmanPSProjectField
	return t
}()

// current is the resolved engine. It starts as docker so that every caller has
// a usable answer before the router has read a configuration — which is what
// the application did before this package existed, and what a test that never
// resolves anything should keep seeing.
var (
	currentMu sync.RWMutex
	current   = shapeFor(Docker, Docker)
)

// Current returns the engine in use.
func Current() Shape {
	currentMu.RLock()
	defer currentMu.RUnlock()
	return current
}

// SetCurrent installs the resolved engine. The router calls it once at startup
// and once per context switch, from Update — never from a Cmd (Rule 110).
func SetCurrent(s Shape) {
	currentMu.Lock()
	defer currentMu.Unlock()
	current = s
}

// Names lists the engines a shape is declared for, in the order the
// configuration view cycles them.
func Names() []string { return []string{Docker, Podman} }

// Resolve turns an app.container_engine value into the engine to drive.
//
// The four cases:
//
//	""/"auto"  docker if it is on PATH, else podman, else an error naming both
//	"docker"   pinned; absent is an error
//	"podman"   pinned; absent is an error
//	anything   taken as a path to a binary
//
// A pinned engine that is not installed is an error rather than a fall back to
// the other one. That is credentials.Select's rule (§3.9), and for the same
// reason: someone who asked for podman should not silently get docker, because
// the two do not hold the same containers.
func Resolve(preference string) (Shape, error) {
	switch preference {
	case "", Auto:
		for _, name := range Names() {
			if _, err := exec.LookPath(name); err == nil {
				return shapeFor(name, name), nil
			}
		}
		return Shape{}, fmt.Errorf("no container engine found: neither %s nor %s is on PATH", Docker, Podman)

	case Docker, Podman:
		if _, err := exec.LookPath(preference); err != nil {
			return Shape{}, fmt.Errorf("%s not found: %w", preference, err)
		}
		return shapeFor(preference, preference), nil
	}

	// Anything else is a path. The engine it belongs to is read from the file
	// name — the one place this package guesses, and it guesses about a value
	// the user typed rather than about the world. Getting it wrong costs the
	// auth file location, not the invocation.
	path := preference
	if _, err := exec.LookPath(path); err != nil {
		return Shape{}, fmt.Errorf("container engine %q not found: %w", path, err)
	}
	return shapeFor(engineOfPath(path), path), nil
}

// engineOfPath reads an engine name out of a configured path. Everything that
// is not recognisably podman is treated as docker, which is what an unknown
// docker-compatible CLI (nerdctl, a wrapper script) behaves like.
func engineOfPath(path string) string {
	base := strings.ToLower(filepath.Base(path))
	base = strings.TrimSuffix(base, ".exe")
	if strings.HasPrefix(base, Podman) {
		return Podman
	}
	return Docker
}

// shapeFor builds the shape for one engine, running the given binary.
func shapeFor(name, binary string) Shape {
	if name == Podman {
		return Shape{
			Name:      Podman,
			Binary:    binary,
			Templates: podmanTemplates,
		}
	}
	return Shape{
		Name:      Docker,
		Binary:    binary,
		Templates: dockerTemplates,
	}
}

// ShapeFor returns the declared shape for an engine name, running that name as
// its binary. It answers the configuration view, which needs the shapes before
// anything has been resolved — internal/forge's reason for holding its shapes
// in a table rather than on its backends.
func ShapeFor(name string) Shape { return shapeFor(name, name) }
