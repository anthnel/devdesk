package ociresources

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/enginefixture"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-28 (DEVDESK-826), criterion 5: Docker N, Docker N-1, Podman N and Podman N-1 build the
// SAME list of volumes `P` removes. The list is DevDesk's own computation
// (docker.UnusedVolumes over `volume ls` and the usage read), never what `volume prune`
// of the engine would remove: DevDesk never runs that verb (guard F/P).
//
// What is replayed: the versioned fixtures of `volumes/ls` of the four recorded
// configurations (docker 29.10.1 and 28.5.2 rootful, podman 6.2.1 and 5.8.11 rootless), read
// through docker.ListVolumes with the engine's own argv. What is NOT recorded: the read of
// who uses what (`ps -a -q --no-trunc` and the grouped `inspect`); it is the PROBED shape
// of each engine (usersOf, as in OC-22 and OC-25), with the stopped container with no volume
// that the lab leaves behind (the sentinel). Replace it by a recorded scenario when
// DEVDESK-949 adds one.
//
// `volumes/prune-unused` is NOT used to compute anything. It is only read to say, in the
// log, that the engines themselves disagree on what `volume prune` removes (docker 28 and
// 29 prune anonymous volumes only and removed nothing, podman 6.2.1 removed nothing, podman
// 5.8.11 removed the named volume of the run): which is exactly why the list is not theirs.
//
// This test passes on the code of OC-27: the criterion holds by construction, and the test
// is what keeps it from drifting (a template that differs per engine, a prune argv, a
// join that depends on the order or on the engine's name format).

// configOf is one recorded engine configuration.
type configOf struct {
	tool    enginefixture.Tool
	version string
	mode    enginefixture.Mode
}

func (c configOf) String() string { return fmt.Sprintf("%s-%s-%s", c.tool, c.version, c.mode) }

// volumeConfigs lists the configurations that recorded `volumes/ls`, in file order.
func volumeConfigs(t *testing.T, all []enginefixture.Fixture) []configOf {
	t.Helper()
	var out []configOf
	for _, f := range all {
		if f.Campaign != "volumes" || f.Scenario != "ls" {
			continue
		}
		c := configOf{f.Meta.Tool, f.Meta.Version, f.Meta.Mode}
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}

// sentinel is the container the lab leaves on every VM: stopped, with no volume.
func sentinel(volumes ...string) []ociCtr {
	mounts := []map[string]any{}
	for _, v := range volumes {
		mounts = append(mounts, volMount(v))
	}
	return []ociCtr{{id: ociID(9), name: "sentinel", mounts: mounts}}
}

func TestThePruneListOfVolumesIsTheSameOnEveryRecordedConfiguration(t *testing.T) {
	all, err := enginefixture.All()
	if err != nil {
		t.Fatalf("loading the recorded fixtures: %v", err)
	}
	configs := volumeConfigs(t, all)
	if len(configs) != 4 {
		t.Fatalf("volumes/ls is recorded on %d configurations %v, want the four of OC-09 (docker N and N-1, podman N and N-1)", len(configs), configs)
	}
	perTool := map[enginefixture.Tool]int{}
	for _, c := range configs {
		perTool[c.tool]++
	}
	if perTool[enginefixture.Tool("docker")] != 2 || perTool[enginefixture.Tool("podman")] != 2 {
		t.Fatalf("configurations %v: want two of docker and two of podman", configs)
	}

	cases := []struct {
		name string
		held []string // volumes a stopped container holds
		want []string // the list `P` freezes
	}{
		{"nobody holds the volume of the run", nil, []string{"ddc-fixture-run-v1"}},
		{"a stopped container holds it", []string{"ddc-fixture-run-v1"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			type seen struct {
				listed, frozen []string
			}
			got := map[configOf]seen{}
			for _, c := range configs {
				t.Run(c.String(), func(t *testing.T) {
					shape := pinEngine(t, string(c.tool))
					fixtures := enginefixture.ForConfig(selectFixtures(all, "volumes", "ls"), c.tool, c.version, c.mode)
					if len(fixtures) != 1 {
						t.Fatalf("%d volumes/ls fixtures for %s, want exactly one", len(fixtures), c)
					}
					users := usersOf(shape, sentinel(tc.held...))
					scenario := append(fakecli.Scenario{}, fakecli.Fixtures(t, fixtures...).Exchanges()...)
					// OC-44: podman's template gained a fourth field, the creation date. The
					// recorded podman exchange was taken with the three-field template and its
					// stdout is still the first three fields of the new answer; it is replayed
					// under the current argv until it is recorded again (DEVDESK-963). Docker's
					// is replayed as recorded, and the rewrite only applies when the recorded
					// template plus the date field is exactly the production template.
					for i := range scenario {
						a := scenario[i].Args
						if c.tool != enginefixture.Tool("podman") || len(a) != 4 || a[0] != "volume" || a[1] != "ls" {
							continue
						}
						if a[3] == shape.Templates.VolumeLS {
							continue // recorded again with the four-field template
						}
						if a[3]+"\t{{.CreatedAt}}" != shape.Templates.VolumeLS {
							t.Fatalf("recorded template %q plus the date field is not the production template %q", a[3], shape.Templates.VolumeLS)
						}
						scenario[i].Args = []string{"volume", "ls", "--format", shape.Templates.VolumeLS}
					}
					scenario = append(scenario,
						fakecli.Exchange{Tool: string(c.tool), Args: []string{"ps"}, Prefix: true, Reply: users.ps},
						fakecli.Exchange{Tool: string(c.tool), Args: []string{"inspect"}, Prefix: true, Reply: users.inspect},
					)
					testutil.FastTimers(t, &sharedcomponents.FooterMsgDuration)
					fake := fakecli.Install(t, scenario, string(c.tool))

					volumes, err := docker.ListVolumes()
					if err != nil {
						t.Fatalf("ListVolumes on the recorded %s: %v", c, err)
					}
					var listed []string
					for _, v := range volumes {
						listed = append(listed, v.Name)
					}

					m := volumesModel(t, volumes...)
					m, cmd := step(t, m, testutil.Key(keymap.Prune))
					m = drive(t, m, cmd)

					if len(tc.want) == 0 {
						if m.confirmModal != nil {
							t.Errorf("P opened a confirmation, want none: nothing is eligible")
						}
						footerIsExactly(t, m, sharedcomponents.LevelInfo, sharedcomponents.NothingToPrune)
					} else if m.confirmModal == nil {
						t.Fatalf("P opened no confirmation; footer = %q", m.footer.Text())
					}
					if calls := destructive(fake); len(calls) != 0 {
						t.Errorf("the preview ran %q: DevDesk computes the list, the engine prunes nothing", calls)
					}
					for _, inv := range fake.Invocations() {
						if slices.Contains(inv.Args, "prune") {
							t.Errorf("a prune was run: %q", inv.Args)
						}
					}
					if !slices.Equal(m.pruneTargets, tc.want) {
						t.Errorf("frozen list on %s = %q, want %q", c, m.pruneTargets, tc.want)
					}
					got[c] = seen{listed: listed, frozen: slices.Clone(m.pruneTargets)}
				})
			}

			// The four are identical to one another, not only each equal to the expectation.
			var first *seen
			for _, c := range configs {
				s, ok := got[c]
				if !ok {
					continue // its subtest already failed
				}
				if first == nil {
					first = &s
					continue
				}
				if !slices.Equal(s.listed, first.listed) || !slices.Equal(s.frozen, first.frozen) {
					t.Errorf("%s read %q and froze %q, another configuration read %q and froze %q: the list must not depend on the engine",
						c, s.listed, s.frozen, first.listed, first.frozen)
				}
			}
		})
	}

	// The contrast, as information only (a new recording may make the engines agree):
	// what `volume prune` itself reported on the same configurations.
	for _, f := range all {
		if f.Campaign == "volumes" && f.Scenario == "prune-unused" && !strings.HasPrefix(f.Meta.Record, "skip") {
			t.Logf("engine's own volume prune on %s-%s-%s printed %q (not used by DevDesk)", f.Meta.Tool, f.Meta.Version, f.Meta.Mode, strings.TrimSpace(string(f.Exchange.Stdout)))
		}
	}
}

// selectFixtures keeps the fixtures of one campaign and scenario.
func selectFixtures(all []enginefixture.Fixture, campaign, scenario string) []enginefixture.Fixture {
	var out []enginefixture.Fixture
	for _, f := range all {
		if f.Campaign == campaign && f.Scenario == scenario {
			out = append(out, f)
		}
	}
	return out
}
