package kind

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/netproxy"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-87f (DEVDESK-985): variable names are case insensitive on Windows, and the seam envGOOS
// (runtime.GOOS by default) selects the rule childEnviron applies. On "windows" it drops
// KUBECONFIG and every name whose upper-case form starts with KIND_, writes the provider once,
// and merges the entries of one name that differ only by case (the last one wins, the order of
// the kept entries is stable). An entry whose name is empty (`=C:=C:\x`, the per-drive
// directories) is not a variable of the user and is kept as it is. On any other value the exact
// rule applies.

// useEnvGOOS makes childEnviron follow the naming rules of goos until the test ends.
func useEnvGOOS(t *testing.T, goos string) {
	t.Helper()
	previous := envGOOS
	envGOOS = goos
	t.Cleanup(func() { envGOOS = previous })
}

// foldedCount counts the entries whose name is name in any case.
func foldedCount(env []string, name string) int {
	n := 0
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); strings.EqualFold(k, name) {
			n++
		}
	}
	return n
}

// foldedValues lists the values of the entries whose name is name in any case, in order.
func foldedValues(env []string, name string) []string {
	var out []string
	for _, kv := range env {
		if k, v, _ := strings.Cut(kv, "="); strings.EqualFold(k, name) {
			out = append(out, v)
		}
	}
	return out
}

func TestChildEnvironDropsKindVariablesInAnyCaseOnWindows(t *testing.T) {
	base := []string{
		"kind_experimental_provider=podman",
		"Kind_Cluster_Name=x",
		"KIND_EXPERIMENTAL_DOCKER_NETWORK=net",
		"kind_=empty-suffix",
		`kubeconfig=C:\x`,
		`KubeConfig=C:\y`,
		`KUBECONFIG=C:\z`,
		`=C:=C:\x`,
		`=D:=D:\y`,
		`Path=C:\p`,
		"KIND=1",
		"KINDLE=2",
		"XKIND_=3",
		"kindle_x=4",
		"KUBECONFIG_BACKUP=5",
	}
	for _, eng := range engine.Names() {
		t.Run(eng, func(t *testing.T) {
			useEnvGOOS(t, "windows")
			in := slices.Clone(base)

			env := childEnviron(in, eng, netproxy.Forward{})

			if !slices.Equal(in, base) {
				t.Error("childEnviron modified its base")
			}
			for _, gone := range []string{"Kind_Cluster_Name", "KIND_EXPERIMENTAL_DOCKER_NETWORK", "kind_", "kubeconfig"} {
				if n := foldedCount(env, gone); n != 0 {
					t.Errorf("%d entries named %s in any case, want none: %q", n, gone, env)
				}
			}
			if n := foldedCount(env, providerVariable); n != 1 {
				t.Errorf("%d entries named %s in any case, want exactly one: %q", n, providerVariable, env)
			}
			if v, ok := envValue(env, providerVariable); !ok || v != eng {
				t.Errorf("%s = %q (present %v), want %q, in the exact case the tool reads", providerVariable, v, ok, eng)
			}
			for _, kept := range []string{`=C:=C:\x`, `=D:=D:\y`, `Path=C:\p`, "KIND=1", "KINDLE=2", "XKIND_=3", "kindle_x=4", "KUBECONFIG_BACKUP=5"} {
				if !slices.Contains(env, kept) {
					t.Errorf("%q was dropped: only KUBECONFIG and the names that start with KIND_ are, in any case", kept)
				}
			}
		})
	}
}

// The exact rule of Linux and macOS did not change: case matters, `kind_x` is another name.
func TestChildEnvironKeepsTheExactRuleOnLinux(t *testing.T) {
	base := []string{
		"KIND_CLUSTER_NAME=x",
		"KIND_EXPERIMENTAL_PROVIDER=nerdctl",
		"KUBECONFIG=/x",
		"kind_x=1",
		"kind_experimental_provider=zz",
		"Kind_Cluster_Name=2",
		"kubeconfig=/z",
		"KIND=3",
		"KINDLE=4",
		"XKIND_=5",
		"Path=/a",
		"PATH=/b",
	}
	for _, goos := range []string{"linux", "darwin"} {
		for _, eng := range engine.Names() {
			t.Run(goos+"/"+eng, func(t *testing.T) {
				useEnvGOOS(t, goos)

				env := childEnviron(slices.Clone(base), eng, netproxy.Forward{})

				for _, gone := range []string{"KIND_CLUSTER_NAME", "KUBECONFIG"} {
					if envCount(env, gone) != 0 {
						t.Errorf("%s is in the environment of the tool", gone)
					}
				}
				for _, kept := range []string{
					"kind_x=1", "kind_experimental_provider=zz", "Kind_Cluster_Name=2", "kubeconfig=/z",
					"KIND=3", "KINDLE=4", "XKIND_=5",
					"Path=/a", "PATH=/b", // two names on these platforms: nothing is merged
				} {
					if !slices.Contains(env, kept) {
						t.Errorf("%q was dropped; names are exact on %s", kept, goos)
					}
				}
				if v, _ := envValue(env, providerVariable); v != eng || envCount(env, providerVariable) != 1 {
					t.Errorf("%s = %q (%d entries), want %q once", providerVariable, v, envCount(env, providerVariable), eng)
				}
			})
		}
	}
}

// What reaches the tool, read in the journal of the fake: one entry per name in any case, the last
// one wins, and the proxy credential is in the environment of the child and not in its argv (S9).
func TestNoDuplicateNameReachesTheToolOnWindows(t *testing.T) {
	const newProxy = "http://user:" + canary.Value + "@proxy:3128"
	tests := []struct {
		name string
		base []string
		fwd  map[string]string
		// each entry is a name in any case and the value that must be its only one.
		want map[string]string
	}{
		{
			name: "two spellings of PATH, the last one wins",
			base: []string{`Path=C:\a`, `PATH=C:\b`, `path=C:\c`, `HOME=C:\h`},
			want: map[string]string{"PATH": `C:\c`, "HOME": `C:\h`},
		},
		{
			name: "the order decides, not the spelling",
			base: []string{`PATH=C:\b`, `Path=C:\a`},
			want: map[string]string{"PATH": `C:\a`},
		},
		{
			name: "an inherited lower-case proxy and the pair DevDesk writes become one name",
			base: []string{"Https_Proxy=http://stale:9", "PATH=C:\\p"},
			fwd:  map[string]string{"HTTPS_PROXY": newProxy},
			want: map[string]string{"HTTPS_PROXY": newProxy, "PATH": `C:\p`},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			useEnvGOOS(t, "windows")
			shape := useEngine(t, engine.Docker)
			fake := install(t, shape, []fakecli.Exchange{kindExchange([]string{"version"}, measuredVersion033, "", 0)}, toolBinary)
			base := append([]string{
				"FAKECLI_STATE=" + os.Getenv("FAKECLI_STATE"), "FAKECLI_TOOLS=" + os.Getenv("FAKECLI_TOOLS"),
				`=C:=C:\keep`, `=D:=D:\keep`,
			}, tc.base...)
			fwd := netproxy.ForwardFromLookup(func(name string) (string, bool) { v, ok := tc.fwd[name]; return v, ok })

			env := childEnviron(base, engine.Docker, fwd)
			if _, err := runner.Run(context.Background(), env, invocation{Op: cluster.OpDetect, Args: []string{"version"}}); err != nil {
				t.Fatal(err)
			}

			journal := fake.Invocations()
			if len(journal) != 1 {
				t.Fatalf("%d invocations, want 1", len(journal))
			}
			inv := journal[0]
			seen := map[string]bool{}
			for _, kv := range inv.Env {
				name, _, _ := strings.Cut(kv, "=")
				folded := strings.ToUpper(name)
				if name != "" && seen[folded] {
					t.Errorf("the tool received %q a second time (in another case, perhaps): %q", name, inv.Env)
				}
				seen[folded] = true
			}
			for name, value := range tc.want {
				if got := foldedValues(inv.Env, name); len(got) != 1 || got[0] != value {
					t.Errorf("%s reaches the tool as %q, want exactly [%q]", name, got, value)
				}
			}
			for _, kept := range []string{`=C:=C:\keep`, `=D:=D:\keep`} {
				// Read on what DevDesk hands over: a Linux process (the fake) keeps one entry
				// with an empty name at most, which says nothing about the merge.
				if !slices.Contains(env, kept) {
					t.Errorf("%q, a per-drive entry with no name, was dropped by the merge", kept)
				}
			}
			if tc.fwd != nil {
				canary.AssertPresent(t, canary.Lines("child environment", func() []string { return inv.Env }))
			}
			canary.AssertAbsent(t, canary.Lines("argv of the tool", func() []string { return append([]string{inv.Tool}, inv.Args...) }))
		})
	}
}

// The kept entries keep their order, a merged name takes the place of its last entry, and a value
// holding "=" is left as written.
func TestChildEnvironKeepsTheOrderAndValuesOnWindows(t *testing.T) {
	useEnvGOOS(t, "windows")
	base := []string{
		"Zeta=1", "FOO=a=b", `=C:=C:\x`, "Alpha=2", "zeta=3", `=C:=C:\x`, "KIND_X=1", "Last==",
	}

	got := childEnviron(base, engine.Docker, netproxy.Forward{})

	want := []string{
		"FOO=a=b", `=C:=C:\x`, "Alpha=2", "zeta=3", `=C:=C:\x`, "Last==",
		providerVariable + "=" + engine.Docker,
	}
	if !slices.Equal(got, want) {
		t.Errorf("childEnviron =\n  %q\nwant\n  %q", got, want)
	}
}
