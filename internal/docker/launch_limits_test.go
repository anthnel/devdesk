package docker

import (
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-47 (DEVDESK-858, requirement I9, S4): a launch can carry a restart policy,
// resource limits, a working directory and three hardening switches.
//
// Expected production behavior, pinned below (the names are proposals, see the
// report of the red phase; the stubs sit in launch.go):
//
//	ContainerLaunchOptions.Restart             string  "" | "no" | "on-failure" | "unless-stopped" | "always"
//	ContainerLaunchOptions.Memory              string  <digits>[b|k|m|g]                         -> --memory <v>
//	ContainerLaunchOptions.CPUs                string  a decimal number > 0                      -> --cpus <v>
//	ContainerLaunchOptions.WorkDir             string  an absolute path, no control character    -> --workdir <v>
//	ContainerLaunchOptions.ReadOnly            bool                                              -> --read-only
//	ContainerLaunchOptions.DropAllCapabilities bool                                              -> --cap-drop ALL
//	ContainerLaunchOptions.NoNewPrivileges     bool                                              -> --security-opt no-new-privileges
//	var ErrInvalidLaunchValue error
//	    returned (errors.Is) by LaunchContainer and BuildLaunchCmd when one of Restart, Memory,
//	    CPUs, WorkDir is not in its grammar and does not start with a dash. Its text never holds
//	    the value. A value that starts with a dash is ErrInvalidLaunchOption (OC-21), whichever
//	    field it is in, and is checked first.
//
// Each option is its own argv element(s), never one `--memory=512m` word and never a
// `sh -c` line; the image stays the last element; no field produces --privileged, --pid,
// --cap-add or any other flag than the closed list. A launch that touches none of the new
// fields has exactly the argv of before (criterion 4).
//
// Grammar of Memory (the one the story fixes, `<number>[b|k|m|g]`), from the engines' own
// documentation: Docker, "docker container run" reference, option --memory: "a positive
// integer followed by a suffix of b, k, m, g, to indicate bytes, kilobytes, megabytes, or
// gigabytes" (docs.docker.com/engine/containers/resource_constraints); Podman,
// podman-run(1), option --memory: "number[unit]... unit can be b (bytes), k (kibibytes),
// m (mebibytes), or g (gibibytes)". The engines accept more (decimals, upper case, kb/mb,
// "0" for unlimited): what the story leaves out is NOT pinned here, see the open questions.

// limitsLegacyOptions and limitsLegacyArgv: what a launch that never heard of OC-47 builds today.
var limitsLegacyOptions = ContainerLaunchOptions{
	Image: "img", Name: "web", Entrypoint: "/bin/app", Remove: true, Detach: true,
	Ports: []string{"8080:80"}, Env: []string{"TOKEN=canary"}, Volumes: []string{"data:/d"},
	Mounts: []string{"type=tmpfs,target=/t"}, Network: "bridge", User: "1000:1000",
}

var limitsLegacyArgv = []string{
	"run", "--pull=never", "--rm", "-d", "--name", "web", "--entrypoint", "/bin/app",
	"-p", "127.0.0.1:8080:80", "-e", "TOKEN", "-v", "data:/d", "--mount", "type=tmpfs,target=/t",
	"--network", "bridge", "--user", "1000:1000", "img",
}

// launchBoth builds the launch with both entry points and returns the argv each one
// gave the engine (without the tool name), failing when they disagree.
func launchBoth(t *testing.T, opts ContainerLaunchOptions) (built, run []string, err error) {
	t.Helper()
	s := stub(t, &stubRunner{})
	before := len(s.calls)
	cmd, buildErr := BuildLaunchCmd(opts)
	_, runErr := LaunchContainer(opts)
	if (buildErr == nil) != (runErr == nil) || (buildErr != nil && !errors.Is(runErr, buildErr) && buildErr.Error() != runErr.Error()) {
		t.Fatalf("BuildLaunchCmd err = %v but LaunchContainer err = %v: the two entry points disagree", buildErr, runErr)
	}
	if buildErr != nil {
		if len(s.calls) != before {
			t.Fatalf("a refused launch started or built a command: %v", s.calls[before:])
		}
		return nil, nil, buildErr
	}
	return cmd.Args[1:], s.lastArgs(), nil
}

// ── Criterion 4: nothing touched, nothing changed ────────────────────────────

// Characterization, green today, and what the change must keep: with the new
// fields at their zero value the argv is the one of before, on both engines and
// through both entry points.
func TestALaunchThatTouchesNoNewFieldKeepsItsExactArgv(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := fakecli.Install(t, fakecli.Scenario{
			{Tool: shape.Binary, Args: limitsLegacyArgv, Reply: fakecli.Reply{Stdout: "9f2e1c8b7a6d\n"}},
		}, shape.Binary)
		useRealRunner(t)

		if _, err := LaunchContainer(limitsLegacyOptions); err != nil {
			t.Fatalf("LaunchContainer() error = %v", err)
		}
		cmd, err := BuildLaunchCmd(limitsLegacyOptions)
		if err != nil {
			t.Fatalf("BuildLaunchCmd() error = %v", err)
		}

		if got := cmd.Args[1:]; !slices.Equal(got, limitsLegacyArgv) {
			t.Errorf("BuildLaunchCmd argv = %q, want exactly %q", got, limitsLegacyArgv)
		}
		calls := fake.Invocations()
		if len(calls) != 1 || !calls[0].Matched || !slices.Equal(calls[0].Args, limitsLegacyArgv) {
			t.Errorf("journal = %v, want one run of exactly %q", calls, limitsLegacyArgv)
		}
	})
}

// ── Criterion 2: each option is its own argv element(s) ──────────────────────

// everyNewOption is the launch of criterion 2 plus the working directory.
func everyNewOption() ContainerLaunchOptions {
	return ContainerLaunchOptions{
		Image: "img", Memory: "512m", CPUs: "1.5", WorkDir: "/app", Restart: "unless-stopped",
		ReadOnly: true, DropAllCapabilities: true, NoNewPrivileges: true,
	}
}

// wordsOf is the argv words the new options add, as unordered units.
var newOptionWords = [][]string{
	{"--memory", "512m"}, {"--cpus", "1.5"}, {"--workdir", "/app"}, {"--restart", "unless-stopped"},
	{"--read-only"}, {"--cap-drop", "ALL"}, {"--security-opt", "no-new-privileges"},
}

// hasWords reports whether argv holds words as consecutive elements, before the image.
func hasWords(argv []string, words ...string) bool {
	body := argv[:len(argv)-1]
	for i := 0; i+len(words) <= len(body); i++ {
		if slices.Equal(body[i:i+len(words)], words) {
			return true
		}
	}
	return false
}

func TestEveryNewOptionIsItsOwnArgvElementsOnBothEntryPoints(t *testing.T) {
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		built, run, err := launchBoth(t, everyNewOption())
		if err != nil {
			t.Fatalf("a launch with every new option was refused: %v", err)
		}
		wantLen := 2 + 1 // run, --pull=never, image
		for _, w := range newOptionWords {
			wantLen += len(w)
		}
		for name, argv := range map[string][]string{"BuildLaunchCmd": built, "LaunchContainer": run} {
			if argv[0] != "run" || argv[len(argv)-1] != "img" {
				t.Errorf("%s argv = %q, want `run ... img` with the image last", name, argv)
			}
			for _, w := range newOptionWords {
				if !hasWords(argv, w...) {
					t.Errorf("%s argv = %q, want the consecutive elements %q before the image", name, argv, w)
				}
			}
			if len(argv) != wantLen {
				t.Errorf("%s argv = %q holds %d elements, want %d (no other flag, no glued word)", name, argv, len(argv), wantLen)
			}
			for _, e := range argv {
				if strings.ContainsAny(e, "=") && strings.HasPrefix(e, "--") && e != "--pull=never" {
					t.Errorf("%s argv holds the glued word %q, want the flag and its value as two elements", name, e)
				}
				if e == "sh" || e == "-c" || e == "bash" || strings.Contains(e, "sh -c") {
					t.Errorf("%s argv holds %q: an option must never go through a shell line", name, e)
				}
			}
		}
	})
}

// One option at a time adds exactly its own words, and the order of the old
// flags does not move.
func TestEachNewOptionAddsExactlyItsOwnWords(t *testing.T) {
	tests := []struct {
		name  string
		set   func(o *ContainerLaunchOptions)
		words []string
	}{
		{"memory", func(o *ContainerLaunchOptions) { o.Memory = "512m" }, []string{"--memory", "512m"}},
		{"memory in gigabytes", func(o *ContainerLaunchOptions) { o.Memory = "2g" }, []string{"--memory", "2g"}},
		{"cpus", func(o *ContainerLaunchOptions) { o.CPUs = "1.5" }, []string{"--cpus", "1.5"}},
		{"whole cpus", func(o *ContainerLaunchOptions) { o.CPUs = "2" }, []string{"--cpus", "2"}},
		{"working dir", func(o *ContainerLaunchOptions) { o.WorkDir = "/srv/app" }, []string{"--workdir", "/srv/app"}},
		{"working dir with a space", func(o *ContainerLaunchOptions) { o.WorkDir = "/opt/my app" }, []string{"--workdir", "/opt/my app"}},
		{"restart always", func(o *ContainerLaunchOptions) { o.Restart = "always" }, []string{"--restart", "always"}},
		{"restart on-failure", func(o *ContainerLaunchOptions) { o.Restart = "on-failure" }, []string{"--restart", "on-failure"}},
		{"restart unless-stopped", func(o *ContainerLaunchOptions) { o.Restart = "unless-stopped" }, []string{"--restart", "unless-stopped"}},
		{"read-only root", func(o *ContainerLaunchOptions) { o.ReadOnly = true }, []string{"--read-only"}},
		{"drop all capabilities", func(o *ContainerLaunchOptions) { o.DropAllCapabilities = true }, []string{"--cap-drop", "ALL"}},
		{"no new privileges", func(o *ContainerLaunchOptions) { o.NoNewPrivileges = true }, []string{"--security-opt", "no-new-privileges"}},
	}
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				opts := limitsLegacyOptions
				tt.set(&opts)

				built, run, err := launchBoth(t, opts)

				if err != nil {
					t.Fatalf("the launch was refused: %v", err)
				}
				for name, argv := range map[string][]string{"BuildLaunchCmd": built, "LaunchContainer": run} {
					if len(argv) != len(limitsLegacyArgv)+len(tt.words) {
						t.Errorf("%s argv = %q, want the legacy argv plus exactly %q", name, argv, tt.words)
					}
					if !hasWords(argv, tt.words...) {
						t.Errorf("%s argv = %q, want %q as consecutive elements before the image", name, argv, tt.words)
					}
					without := slices.Clone(argv)
					if i := slices.Index(without, tt.words[0]); i >= 0 {
						without = slices.Delete(without, i, i+len(tt.words))
					}
					if !slices.Equal(without, limitsLegacyArgv) {
						t.Errorf("%s argv minus the new words = %q, want the legacy argv %q unchanged", name, without, limitsLegacyArgv)
					}
				}
			})
		}
	})
}

// The same through the real runner and the journal of the fake engine, on both
// engines (OC-02): what the process list would show.
func TestTheNewOptionsReachTheEngineAsSeparateWordsInTheJournal(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		fake := fakecli.Install(t, fakecli.Scenario{
			{Tool: shape.Binary, Args: []string{"run"}, Prefix: true, Reply: fakecli.Reply{Stdout: "9f2e1c8b7a6d\n"}},
		}, shape.Binary)
		useRealRunner(t)

		if _, err := LaunchContainer(everyNewOption()); err != nil {
			t.Fatalf("LaunchContainer() error = %v", err)
		}

		calls := fake.Invocations()
		if len(calls) != 1 {
			t.Fatalf("the engine was started %d times, want one run: %v", len(calls), calls)
		}
		for _, w := range newOptionWords {
			if !hasWords(calls[0].Args, w...) {
				t.Errorf("journal argv = %q, want %q as consecutive elements before the image", calls[0].Args, w)
			}
		}
	})
}

// ── Safety: a value that reads as a flag is refused (OC-21) ──────────────────

func TestANewValueThatStartsWithADashIsRefusedAndStartsNothing(t *testing.T) {
	const canary = "--canary-flag"
	tests := []struct {
		name string
		set  func(o *ContainerLaunchOptions)
	}{
		{"memory", func(o *ContainerLaunchOptions) { o.Memory = canary }},
		{"memory, a negative number", func(o *ContainerLaunchOptions) { o.Memory = "-512m" }},
		{"memory, an engine flag", func(o *ContainerLaunchOptions) { o.Memory = "--privileged" }},
		{"cpus", func(o *ContainerLaunchOptions) { o.CPUs = canary }},
		{"cpus, a negative number", func(o *ContainerLaunchOptions) { o.CPUs = "-1" }},
		{"cpus, an engine flag", func(o *ContainerLaunchOptions) { o.CPUs = "--cap-add=SYS_ADMIN" }},
		{"working dir", func(o *ContainerLaunchOptions) { o.WorkDir = canary }},
		{"working dir, an engine flag", func(o *ContainerLaunchOptions) { o.WorkDir = "--pid=host" }},
		{"restart", func(o *ContainerLaunchOptions) { o.Restart = canary }},
		{"restart, an engine flag", func(o *ContainerLaunchOptions) { o.Restart = "--privileged" }},
	}
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				stubStrict(t) // any argv, built or run, fails the test
				opts := ContainerLaunchOptions{Image: "img"}
				tt.set(&opts)

				cmd, buildErr := BuildLaunchCmd(opts)
				id, runErr := LaunchContainer(opts)

				if cmd != nil || id != "" {
					t.Errorf("BuildLaunchCmd() = %v, LaunchContainer() = %q, want a refusal and nothing built", cmd, id)
				}
				for name, err := range map[string]error{"BuildLaunchCmd": buildErr, "LaunchContainer": runErr} {
					if !errors.Is(err, ErrInvalidLaunchOption) {
						t.Errorf("%s error = %v, want ErrInvalidLaunchOption (a value that starts with a dash)", name, err)
						continue
					}
					for _, text := range []string{err.Error(), LaunchLogText(err)} {
						if strings.Contains(text, canary) || strings.Contains(text, "privileged") || strings.Contains(text, "512") {
							t.Errorf("the error %q repeats what was typed", text)
						}
					}
				}
			})
		}
	})
}

// ── Safety: the grammars ─────────────────────────────────────────────────────

// A value that is not in the grammar and does not start with a dash is refused
// with ErrInvalidLaunchValue, nothing started, on both entry points.
func TestANewValueOutsideItsGrammarIsRefusedAndStartsNothing(t *testing.T) {
	type field struct {
		name string
		set  func(o *ContainerLaunchOptions, v string)
	}
	memory := field{"memory", func(o *ContainerLaunchOptions, v string) { o.Memory = v }}
	cpus := field{"cpus", func(o *ContainerLaunchOptions, v string) { o.CPUs = v }}
	workdir := field{"working dir", func(o *ContainerLaunchOptions, v string) { o.WorkDir = v }}
	restart := field{"restart", func(o *ContainerLaunchOptions, v string) { o.Restart = v }}

	tests := []struct {
		field field
		value string
	}{
		{memory, "abc"}, {memory, "512mm"}, {memory, "m"}, {memory, "12 34"}, {memory, "512m "}, {memory, " 512m"},
		{memory, "1g --privileged"}, {memory, "512m\n"}, {memory, "5.5.5m"}, {memory, "0x10"}, {memory, "512mb"},
		{memory, "512m;id"}, {memory, "$(id)"}, {memory, "1_000m"}, {memory, "１２m"}, {memory, "512t"}, {memory, "512m,1g"},
		{cpus, "0"}, {cpus, "0.0"}, {cpus, "abc"}, {cpus, "1.5.2"}, {cpus, "1,5"}, {cpus, "NaN"}, {cpus, "Inf"},
		{cpus, "0x10"}, {cpus, "1 "}, {cpus, " 1"}, {cpus, "1\n"}, {cpus, "1;id"}, {cpus, "１"}, {cpus, "1 2"},
		{workdir, "app"}, {workdir, "./app"}, {workdir, "../app"}, {workdir, "~/app"}, {workdir, `C:\app`},
		{workdir, "/app\n"}, {workdir, "/app\x00"}, {workdir, "/a\tb"}, {workdir, "/app\x1b[0m"}, {workdir, "/a\x7fb"},
		{workdir, "/a\u009bb"}, {workdir, "/app\r"}, {workdir, " /app"},
		{workdir, "/a\u202eb"}, {workdir, "/a\u200bb"}, {workdir, "/a\u2066b"}, {workdir, "/a\u2069b"}, {workdir, "/a\u2028b"},
		{restart, "sometimes"}, {restart, "on-failure:5"}, {restart, "on-failure:0"}, {restart, "always "}, {restart, "always\n"},
		{restart, "always;id"}, {restart, "no "}, {restart, "unless_stopped"}, {restart, "$(id)"},
	}
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		for _, tt := range tests {
			t.Run(tt.field.name+"/"+strings.TrimSpace(tt.value), func(t *testing.T) {
				stubStrict(t)
				opts := ContainerLaunchOptions{Image: "img"}
				tt.field.set(&opts, tt.value)

				cmd, buildErr := BuildLaunchCmd(opts)
				id, runErr := LaunchContainer(opts)

				if cmd != nil || id != "" {
					t.Errorf("BuildLaunchCmd() = %v, LaunchContainer() = %q, want a refusal and nothing built", cmd, id)
				}
				for name, err := range map[string]error{"BuildLaunchCmd": buildErr, "LaunchContainer": runErr} {
					if !errors.Is(err, ErrInvalidLaunchValue) {
						t.Errorf("%s error = %v, want ErrInvalidLaunchValue for %q", name, err, tt.value)
						continue
					}
					for _, text := range []string{err.Error(), LaunchLogText(err)} {
						if len(strings.TrimSpace(tt.value)) >= 3 && strings.Contains(text, strings.TrimSpace(tt.value)) {
							t.Errorf("the error %q repeats the typed value %q", text, tt.value)
						}
					}
				}
			})
		}
	})
}

// What the grammar lets through, with the words it gives.
func TestANewValueInsideItsGrammarLaunches(t *testing.T) {
	tests := []struct {
		name  string
		set   func(o *ContainerLaunchOptions)
		words []string
	}{
		{"memory in bytes", func(o *ContainerLaunchOptions) { o.Memory = "1048576" }, []string{"--memory", "1048576"}},
		{"memory b", func(o *ContainerLaunchOptions) { o.Memory = "100b" }, []string{"--memory", "100b"}},
		{"memory k", func(o *ContainerLaunchOptions) { o.Memory = "64k" }, []string{"--memory", "64k"}},
		{"memory m", func(o *ContainerLaunchOptions) { o.Memory = "6m" }, []string{"--memory", "6m"}},
		{"memory g", func(o *ContainerLaunchOptions) { o.Memory = "1g" }, []string{"--memory", "1g"}},
		{"cpus below one", func(o *ContainerLaunchOptions) { o.CPUs = "0.25" }, []string{"--cpus", "0.25"}},
		{"cpus", func(o *ContainerLaunchOptions) { o.CPUs = "16" }, []string{"--cpus", "16"}},
		{"the root as working dir", func(o *ContainerLaunchOptions) { o.WorkDir = "/" }, []string{"--workdir", "/"}},
		{"a nested working dir", func(o *ContainerLaunchOptions) { o.WorkDir = "/opt/my-app/src" }, []string{"--workdir", "/opt/my-app/src"}},
	}
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				opts := ContainerLaunchOptions{Image: "img"}
				tt.set(&opts)

				built, run, err := launchBoth(t, opts)

				if err != nil {
					t.Fatalf("a value inside the grammar was refused: %v", err)
				}
				for name, argv := range map[string][]string{"BuildLaunchCmd": built, "LaunchContainer": run} {
					want := append(append([]string{"run", "--pull=never"}, tt.words...), "img")
					if !slices.Equal(argv, want) {
						t.Errorf("%s argv = %q, want %q", name, argv, want)
					}
				}
			})
		}
	})
}

// The restart policy is a closed list: every member launches, nothing else does.
// An empty one asks for nothing.
func TestTheRestartPolicyIsAClosedList(t *testing.T) {
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		for _, policy := range []string{"on-failure", "unless-stopped", "always"} {
			t.Run(policy, func(t *testing.T) {
				built, run, err := launchBoth(t, ContainerLaunchOptions{Image: "img", Restart: policy})
				if err != nil {
					t.Fatalf("restart %q was refused: %v", policy, err)
				}
				want := []string{"run", "--pull=never", "--restart", policy, "img"}
				if !slices.Equal(built, want) || !slices.Equal(run, want) {
					t.Errorf("argv = %q / %q, want %q", built, run, want)
				}
			})
		}
		t.Run("empty", func(t *testing.T) {
			built, run, err := launchBoth(t, ContainerLaunchOptions{Image: "img"})
			if err != nil {
				t.Fatal(err)
			}
			want := []string{"run", "--pull=never", "img"}
			if !slices.Equal(built, want) || !slices.Equal(run, want) {
				t.Errorf("argv = %q / %q, want %q (no --restart for an empty policy)", built, run, want)
			}
		})
	})
}

// ── The closed list holds for any combination (OC-21, S4) ────────────────────

var (
	limitsHostile = []string{
		"--privileged", "-1", "--pid=host", "--cap-add=SYS_ADMIN", "--security-opt=seccomp=unconfined", "-",
		"abc", "512mm", "1,5", "0", "NaN", "app", "./x", "/a\nb", "/a\x00b", "on-failure:5", "sometimes", "always;--privileged",
		"512m --privileged", "/app --pid=host", "$(id)", "`id`", " ", "ALL", "no-new-privileges",
	}
	limitsMemory  = []string{"512m", "1g", "64k", "1048576", "100b"}
	limitsCPUs    = []string{"1", "1.5", "0.25", "16"}
	limitsWorkDir = []string{"/", "/app", "/opt/my app", "/srv/x-y"}
	limitsRestart = []string{"on-failure", "unless-stopped", "always"}
)

// limitsClosedFlags are the flags a launch may hold, and what each takes.
var limitsValueFlags = map[string][]string{ // flag -> the only values it may take; nil = any
	"--name": nil, "--entrypoint": nil, "-p": nil, "-e": nil, "-v": nil, "--mount": nil, "--network": nil, "--user": nil,
	"--memory": nil, "--cpus": nil, "--workdir": nil,
	"--restart":      {"no", "on-failure", "unless-stopped", "always"},
	"--cap-drop":     {"ALL"},
	"--security-opt": {"no-new-privileges"},
}
var limitsBoolFlags = []string{"--pull=never", "--rm", "-d", "-i", "-t", "--read-only"}

// closedProblem returns what is wrong with an argv: a flag outside the closed list, a value
// a flag may not take, an element that reads as a flag in a value position, or an image that
// is not last.
func closedProblem(argv []string, image string) string {
	if len(argv) < 2 || argv[0] != "run" || argv[len(argv)-1] != image {
		return "not `run ... " + image + "`: " + strings.Join(argv, " ")
	}
	for i := 1; i < len(argv)-1; {
		e := argv[i]
		if allowed, isValue := limitsValueFlags[e]; isValue {
			if i+1 > len(argv)-2 {
				return "flag " + e + " has no value before the image"
			}
			v := argv[i+1]
			if strings.HasPrefix(v, "-") {
				return "the value of " + e + " reads as a flag: " + v
			}
			if allowed != nil && !slices.Contains(allowed, v) {
				return "the value of " + e + " is " + v + ", want one of " + strings.Join(allowed, "|")
			}
			i += 2
			continue
		}
		if !slices.Contains(limitsBoolFlags, e) {
			return "an element that is neither a known flag nor the value of one: " + e
		}
		i++
	}
	return ""
}

func TestLaunchArgvOfAnyCombinationOfTheNewFieldsIsClosed(t *testing.T) {
	const iterations = 600
	forEachEngine(t, func(t *testing.T, _ engine.Shape) {
		s := stub(t, &stubRunner{})
		r := rand.New(rand.NewPCG(47, 858))
		draw := func(hostileOften bool, valid []string) string {
			switch n := r.IntN(10); {
			case n < 3:
				return ""
			case n < 6 || !hostileOften:
				return valid[r.IntN(len(valid))]
			default:
				return limitsHostile[r.IntN(len(limitsHostile))]
			}
		}
		accepted, refused := 0, 0
		for i := range iterations {
			hostile := i%2 == 0
			opts := ContainerLaunchOptions{
				Image: "img", Detach: r.IntN(2) == 0,
				Memory: draw(hostile, limitsMemory), CPUs: draw(hostile, limitsCPUs),
				WorkDir: draw(hostile, limitsWorkDir), Restart: draw(hostile, limitsRestart),
				ReadOnly: r.IntN(2) == 0, DropAllCapabilities: r.IntN(2) == 0, NoNewPrivileges: r.IntN(2) == 0,
			}
			before := len(s.calls)

			cmd, buildErr := BuildLaunchCmd(opts)
			_, runErr := LaunchContainer(opts)

			if (buildErr == nil) != (runErr == nil) {
				t.Fatalf("BuildLaunchCmd err = %v but LaunchContainer err = %v for %#v: the entry points disagree", buildErr, runErr, opts)
			}
			if buildErr != nil {
				refused++
				if len(s.calls) != before {
					t.Fatalf("a refused launch started or built a command: %v for %#v", s.calls[before:], opts)
				}
				if !errors.Is(buildErr, ErrInvalidLaunchOption) && !errors.Is(buildErr, ErrInvalidLaunchValue) {
					t.Fatalf("a refusal that is neither ErrInvalidLaunchOption nor ErrInvalidLaunchValue: %v for %#v", buildErr, opts)
				}
				continue
			}
			accepted++
			for _, argv := range [][]string{cmd.Args[1:], s.lastArgs()} {
				if problem := closedProblem(argv, "img"); problem != "" {
					t.Fatalf("%s\nargv %q\nfrom %#v", problem, argv, opts)
				}
				for _, e := range argv {
					for _, bad := range []string{"--privileged", "--pid", "--cap-add", "--userns", "--ipc", "--device"} {
						if strings.HasPrefix(e, bad) {
							t.Fatalf("the argv %q holds %q, a privileged option nobody asked for\nfrom %#v", argv, e, opts)
						}
					}
				}
				if opts.Memory != "" && !hasWords(argv, "--memory", opts.Memory) ||
					opts.CPUs != "" && !hasWords(argv, "--cpus", opts.CPUs) ||
					opts.WorkDir != "" && !hasWords(argv, "--workdir", opts.WorkDir) ||
					opts.Restart != "" && !hasWords(argv, "--restart", opts.Restart) ||
					opts.ReadOnly && !hasWords(argv, "--read-only") ||
					opts.DropAllCapabilities && !hasWords(argv, "--cap-drop", "ALL") ||
					opts.NoNewPrivileges && !hasWords(argv, "--security-opt", "no-new-privileges") {
					t.Fatalf("an option typed is missing from %q\nfrom %#v", argv, opts)
				}
			}
		}
		if refused < 100 || accepted < 100 {
			t.Errorf("%d launches refused and %d accepted out of %d draws, want at least 100 of each", refused, accepted, iterations)
		}
	})
}
