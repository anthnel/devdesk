package kind

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/netproxy"
	"github.com/anthnel/devdesk/internal/testutil/canary"
)

// OC-59b1 (DEVDESK-970), step 1.4: env.go (plan D6, D9, D12). What the code is expected to offer:
//
//	const providerVariable = "KIND_EXPERIMENTAL_PROVIDER"
//	func childEnviron(base []string, engineName string, fwd netproxy.Forward) []string
//	func checkConfigured(env cluster.Env) error // no I/O; Open calls it
//	func checkSameEngine(env cluster.Env, lookPath func(string) (string, error),
//		sameFile func(a, b string) (bool, error)) error // in the Cmd, before every run
//
// Decision Q3 (taken by the orchestrator, plan 1.4): an engine configured by a path that is not
// the file the tool would find on PATH is refused with ClassEngineNotSupported.

func lookupIn(env []string) func(string) (string, bool) {
	return func(name string) (string, bool) { return envValue(env, name) }
}

func TestTheProviderVariableIsNamedAsTheToolReadsIt(t *testing.T) {
	if providerVariable != "KIND_EXPERIMENTAL_PROVIDER" {
		t.Errorf("providerVariable = %q, want KIND_EXPERIMENTAL_PROVIDER (OC-58 section 4)", providerVariable)
	}
}

// D6: the provider is ALWAYS set to the configured engine, Docker included, and what the user's
// environment held is dropped (the tool's own autodetection with both engines present is not
// measured); D12: KUBECONFIG is dropped so no file but --kubeconfig can be read or written.
func TestChildEnviron(t *testing.T) {
	useEnvGOOS(t, "linux") // names are exact here; the Windows rule is in env_case_test.go
	const proxy = "http://user:" + canary.Value + "@proxy:3128"
	base := []string{
		"KIND_EXPERIMENTAL_PROVIDER=nerdctl",
		"KUBECONFIG=/x",
		"PATH=/p",
		"HOME=/h",
		"HTTPS_PROXY=" + proxy,
		"NO_PROXY=localhost,.corp",
		"KUBECONFIG_BACKUP=/y",           // another name that starts the same
		"XKIND_EXPERIMENTAL_PROVIDER=zz", // another name that ends the same
	}
	fwd := netproxy.ForwardFromLookup(lookupIn(base))
	for _, eng := range engine.Names() {
		t.Run(eng, func(t *testing.T) {
			in := slices.Clone(base)
			env := childEnviron(in, eng, fwd)

			if !slices.Equal(in, base) {
				t.Error("childEnviron modified its base")
			}
			if n := envCount(env, providerVariable); n != 1 {
				t.Errorf("%d entries named %s, want exactly one", n, providerVariable)
			}
			if v, _ := envValue(env, providerVariable); v != eng {
				t.Errorf("%s = %q, want %q", providerVariable, v, eng)
			}
			if envCount(env, "KUBECONFIG") != 0 {
				t.Error("KUBECONFIG is in the environment of the tool: it must not read or write any file but --kubeconfig")
			}
			for _, kept := range []string{"PATH=/p", "HOME=/h", "KUBECONFIG_BACKUP=/y", "XKIND_EXPERIMENTAL_PROVIDER=zz"} {
				if !slices.Contains(env, kept) {
					t.Errorf("%q was dropped; only the two exact names are", kept)
				}
			}
			// The proxy goes through the one entry point of netproxy: both casings of the three
			// variables, the value as written (D12: NO_PROXY is passed as is).
			for _, name := range []string{"HTTPS_PROXY", "https_proxy"} {
				if v, ok := envValue(env, name); !ok || v != proxy {
					t.Errorf("%s = %q (present %v), want the proxy of the user", name, v, ok)
				}
			}
			for _, name := range []string{"NO_PROXY", "no_proxy"} {
				if v, ok := envValue(env, name); !ok || v != "localhost,.corp" {
					t.Errorf("%s = %q (present %v), want it unchanged", name, v, ok)
				}
			}
			for _, name := range []string{"HTTP_PROXY", "http_proxy"} {
				if envCount(env, name) != 0 {
					t.Errorf("%s was added though the user has none", name)
				}
			}
			for _, name := range netproxy.ForwardedVariables {
				if n := envCount(env, name); n > 1 {
					t.Errorf("%d entries named %s, want at most one", n, name)
				}
			}
		})
	}
}

func TestChildEnvironWithNoProxyAddsNoProxyVariable(t *testing.T) {
	base := []string{"PATH=/p", "HOME=/h"}
	env := childEnviron(base, engine.Podman, netproxy.Forward{})
	for _, name := range netproxy.ForwardedVariables {
		if envCount(env, name) != 0 {
			t.Errorf("%s is in the environment with no proxy to forward", name)
		}
	}
	if v, _ := envValue(env, providerVariable); v != engine.Podman {
		t.Errorf("%s = %q, want podman", providerVariable, v)
	}
	if !slices.Contains(env, "PATH=/p") || !slices.Contains(env, "HOME=/h") {
		t.Errorf("environment = %q, want PATH and HOME kept", env)
	}
}

// The proxy of the user is also forwarded when only the lower-case name is set (Forward gives
// both casings), and never when the engine name is unknown to be wrong: the function does not
// judge the engine, Open does.
func TestChildEnvironForwardsALowerCaseProxyInBothCasings(t *testing.T) {
	useEnvGOOS(t, "linux") // names are exact here; the Windows rule is in env_case_test.go
	base := []string{"https_proxy=http://proxy:3128", "PATH=/p"}
	env := childEnviron(base, engine.Docker, netproxy.ForwardFromLookup(lookupIn(base)))
	for _, name := range []string{"HTTPS_PROXY", "https_proxy"} {
		if v, ok := envValue(env, name); !ok || v != "http://proxy:3128" {
			t.Errorf("%s = %q (present %v), want http://proxy:3128", name, v, ok)
		}
	}
}

// ── checkConfigured: no I/O, used by Open (D8) ───────────────────────────────

func supported(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Errorf("error = %v, want the configuration accepted", err)
	}
}

func refused(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("the configuration was accepted, want ClassEngineNotSupported")
	}
	if !errors.Is(err, cluster.ErrEngineNotSupported) {
		t.Errorf("error %v does not match ErrEngineNotSupported", err)
	}
	if got := cluster.UserMessage(err); got != cluster.MsgEngineNotSupported {
		t.Errorf("UserMessage = %q, want %q", got, cluster.MsgEngineNotSupported)
	}
	assertNeutral(t, err)
}

// engineConfigurations is what app.container_engine can be when the engine resolved is Engine
// (plan 1.4, TestOpen): a name, the word auto, nothing, or a path.
var engineConfigurations = []struct {
	name       string
	engine     string
	configured string
	ok         bool
}{
	{"nothing configured, docker", engine.Docker, "", true},
	{"auto, docker", engine.Docker, "auto", true},
	{"docker by name", engine.Docker, "docker", true},
	{"podman by name", engine.Podman, "podman", true},
	{"a podman path", engine.Podman, "/usr/bin/podman", true},
	{"a docker.exe path", engine.Docker, "/usr/local/bin/docker.exe", true},
	{"a docker path in capitals", engine.Docker, "/opt/Docker/DOCKER.EXE", true},
	{"nerdctl", engine.Docker, "/opt/bin/nerdctl", false},
	{"a podman path while docker is resolved", engine.Docker, "/opt/bin/podman", false},
	{"a docker path while podman is resolved", engine.Podman, "/opt/bin/docker", false},
	{"a wrapper whose name only starts like docker", engine.Docker, "/opt/bin/docker-wrapper", false},
	{"a wrapper whose name ends like podman", engine.Podman, "/opt/bin/not-podman", false},
	{"a name that is not the engine resolved", engine.Podman, "docker", false},
}

func TestCheckConfigured(t *testing.T) {
	for _, tt := range engineConfigurations {
		t.Run(tt.name, func(t *testing.T) {
			err := checkConfigured(cluster.Env{Engine: tt.engine, Configured: tt.configured})
			if tt.ok {
				supported(t, err)
			} else {
				refused(t, err)
			}
		})
	}
}

// ── checkSameEngine: in the Cmd, before every run (D9, decision Q3) ──────────

type seams struct {
	lookups, compares []string
}

func (s *seams) lookPath(result string, err error) func(string) (string, error) {
	return func(name string) (string, error) {
		s.lookups = append(s.lookups, name)
		return result, err
	}
}

func (s *seams) sameFile(same bool, err error) func(a, b string) (bool, error) {
	return func(a, b string) (bool, error) {
		s.compares = append(s.compares, a+"|"+b)
		return same, err
	}
}

func TestCheckSameEngine(t *testing.T) {
	const configured = "/opt/podman/bin/podman"
	env := cluster.Env{Engine: engine.Podman, Configured: configured}

	t.Run("a name, not a path, asks nothing", func(t *testing.T) {
		for _, c := range []string{"", "auto", "docker", "podman"} {
			s := &seams{}
			e := cluster.Env{Engine: engine.Podman, Configured: c}
			supported(t, checkSameEngine(e, s.lookPath("", errors.New("must not be called")), s.sameFile(false, errors.New("must not be called"))))
			if len(s.lookups)+len(s.compares) != 0 {
				t.Errorf("Configured %q: lookPath %v and sameFile %v were called", c, s.lookups, s.compares)
			}
		}
	})

	t.Run("the same file as the one on PATH", func(t *testing.T) {
		s := &seams{}
		supported(t, checkSameEngine(env, s.lookPath("/usr/bin/podman", nil), s.sameFile(true, nil)))
		if !slices.Equal(s.lookups, []string{engine.Podman}) {
			t.Errorf("lookPath asked for %q, want [podman]: the tool finds the engine by its name", s.lookups)
		}
		if want := []string{configured + "|/usr/bin/podman"}; !slices.Equal(s.compares, want) {
			t.Errorf("sameFile compared %q, want %q", s.compares, want)
		}
	})

	t.Run("another file than the one on PATH", func(t *testing.T) {
		s := &seams{}
		err := checkSameEngine(env, s.lookPath("/usr/bin/podman", nil), s.sameFile(false, nil))
		refused(t, err)
		if got := cluster.ClassOf(err); got != cluster.ClassEngineNotSupported {
			t.Errorf("class = %q, want %q", got, cluster.ClassEngineNotSupported)
		}
	})

	t.Run("no engine of that name on PATH", func(t *testing.T) {
		s := &seams{}
		// Not "tool not found" and not "engine unreachable": the tool would not find the engine
		// the user configured (hypothesis of the plan, 1.4).
		refused(t, checkSameEngine(env, s.lookPath("", errors.New("not found")), s.sameFile(true, nil)))
		if len(s.compares) != 0 {
			t.Errorf("sameFile was called with no file to compare: %q", s.compares)
		}
	})
}

// The reason is in the log, not in the sentence: which file the tool would have used.
func TestCheckSameEngineKeepsItsReasonInTheLog(t *testing.T) {
	env := cluster.Env{Engine: engine.Docker, Configured: "/opt/docker/bin/docker"}
	s := &seams{}
	err := checkSameEngine(env, s.lookPath("/usr/bin/docker", nil), s.sameFile(false, nil))
	var classified *cluster.Error
	if !errors.As(err, &classified) {
		t.Fatalf("error = %v (%T), want a *cluster.Error", err, err)
	}
	if classified.Class != cluster.ClassEngineNotSupported {
		t.Errorf("class = %q, want %q", classified.Class, cluster.ClassEngineNotSupported)
	}
	if classified.LogText() == classified.Error() {
		t.Errorf("LogText = %q, want the reason after Error()", classified.LogText())
	}
	if toolWord.MatchString(classified.Error()) || toolWord.MatchString(classified.UserMessage()) {
		t.Errorf("Error() %q or the sentence names the tool", classified.Error())
	}
}

// ── OC-59b2: every inherited KIND_* variable is dropped (finding of the security review of 59b1) ──
//
// The tool reads more than the provider from its environment: KIND_CLUSTER_NAME names the cluster
// a command without --name acts on, KIND_EXPERIMENTAL_DOCKER_NETWORK and
// KIND_EXPERIMENTAL_PODMAN_NETWORK pick the network a node joins. A variable of the user's shell
// must not change what DevDesk's own argv means, so childEnviron drops EVERY name that starts
// with `KIND_` (exact case: variables are case-sensitive on Linux) except
// KIND_EXPERIMENTAL_PROVIDER, which it writes itself from the engine in use.

func TestChildEnvironDropsEveryInheritedKindVariable(t *testing.T) {
	useEnvGOOS(t, "linux") // names are exact here; the Windows rule is in env_case_test.go
	base := []string{
		"KIND_CLUSTER_NAME=other",
		"KIND_EXPERIMENTAL_DOCKER_NETWORK=somewhere",
		"KIND_EXPERIMENTAL_PODMAN_NETWORK=elsewhere",
		"KIND_EXPERIMENTAL_PROVIDER=nerdctl",
		"KIND_ANYTHING_ELSE=1",
		"KIND_=empty-suffix",
		"KIND_NO_VALUE", // an entry with no "=": still a KIND_ name
		"PATH=/p",
		"HOME=/h",
		"KIND=exact-word-is-not-a-prefix",
		"KINDLE=a-longer-word",
		"kind_lower=lower-case-is-another-name",
		"XKIND_THING=prefixed",
		"MY_KIND_VAR=inside",
	}
	for _, eng := range engine.Names() {
		t.Run(eng, func(t *testing.T) {
			env := childEnviron(slices.Clone(base), eng, netproxy.Forward{})

			for _, kv := range env {
				name, _, _ := strings.Cut(kv, "=")
				if strings.HasPrefix(name, "KIND_") && name != providerVariable {
					t.Errorf("%q is in the environment of the tool: an inherited KIND_ variable must be dropped", kv)
				}
			}
			if n := envCount(env, providerVariable); n != 1 {
				t.Errorf("%d entries named %s, want exactly one", n, providerVariable)
			}
			if v, _ := envValue(env, providerVariable); v != eng {
				t.Errorf("%s = %q, want %q (the engine in use, never the inherited value)", providerVariable, v, eng)
			}
			for _, kept := range []string{
				"PATH=/p", "HOME=/h", "KIND=exact-word-is-not-a-prefix", "KINDLE=a-longer-word",
				"kind_lower=lower-case-is-another-name", "XKIND_THING=prefixed", "MY_KIND_VAR=inside",
			} {
				if !slices.Contains(env, kept) {
					t.Errorf("%q was dropped: only names that start with the exact prefix KIND_ go", kept)
				}
			}
		})
	}
}

// The provider is still written once, last, when the base holds none or several.
func TestChildEnvironWritesTheProviderOnceWhateverTheBaseHolds(t *testing.T) {
	for name, base := range map[string][]string{
		"none":    {"PATH=/p"},
		"one":     {"KIND_EXPERIMENTAL_PROVIDER=podman", "PATH=/p"},
		"several": {"KIND_EXPERIMENTAL_PROVIDER=a", "PATH=/p", "KIND_EXPERIMENTAL_PROVIDER=b"},
	} {
		t.Run(name, func(t *testing.T) {
			env := childEnviron(base, engine.Docker, netproxy.Forward{})
			if n := envCount(env, providerVariable); n != 1 {
				t.Fatalf("%d entries named %s, want exactly one", n, providerVariable)
			}
			if v, _ := envValue(env, providerVariable); v != engine.Docker {
				t.Errorf("%s = %q, want docker", providerVariable, v)
			}
		})
	}
}
