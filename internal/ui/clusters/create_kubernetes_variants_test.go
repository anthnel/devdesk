package clusters

import (
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-97 (DEVDESK-1058), step 3: the values of the Kubernetes field and the checks of every
// (workers, version) pair.
//
//	type imageChoice struct{ label, image, kubernetes string }
//	func imageChoicesOf(own bool, table []cluster.KubernetesImage) []imageChoice
//	profileChoice.images []imageChoice
//	func variantsOf(c profileChoice) []cluster.Profile // workers outside, images inside
//	func (c profileChoice) variantIndex(workers, image int) int

func TestTheChoicesOfTheKubernetesField(t *testing.T) {
	versions := func() []imageChoice {
		var out []imageChoice
		for i, v := range kubeVersions {
			out = append(out, imageChoice{label: v, image: kubeImage(i), kubernetes: v})
		}
		return out
	}
	for _, tc := range []struct {
		name  string
		own   bool
		table []cluster.KubernetesImage
		want  []imageChoice
	}{
		{"no table", false, nil, []imageChoice{{label: toolDefault}}},
		{"no table, profile with an image", true, nil, []imageChoice{{label: fromProfile}}},
		{"table", false, kubeTable(), versions()},
		{"table, profile with an image", true, kubeTable(), append([]imageChoice{{label: fromProfile}}, versions()...)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := imageChoicesOf(tc.own, tc.table); !slices.Equal(got, tc.want) {
				t.Errorf("choices = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// imagedPlanes is a profile of three control planes whose nodes name image.
func imagedPlanes(name, image string) config.ClusterProfile {
	p := profileNamed(name, "control-plane", "control-plane", "control-plane")
	for i := range p.Nodes {
		p.Nodes[i].Image = image
	}
	return p
}

// kubeReady is readyOn with the prerequisites of kubeCaps: readyOn assesses formCaps, which has no table.
func kubeReady(t *testing.T, cfg *config.Config) Model {
	t.Helper()
	fake := formBackend()
	fake.Caps = kubeCaps()
	prereq := cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, Caps: fake.Caps, Detected: true, Tool: cluster.Tool{Path: toolPath, Version: toolVersion}})
	return readyWith(t, cfg, fake, prereq)
}

// Every choice of the form has one variant per (workers, value) pair, and variantIndex finds it.
func TestEveryPairOfWorkersAndVersionHasItsVariant(t *testing.T) {
	cfg := configWith(
		imaged("own", pinnedRef),
		imaged("bare", ""),
		imagedPlanes("ha", pinnedRef),
	)
	m := testedForm(t, cfg)

	wants := []struct{ workers, values int }{{4, 4}, {4, 5}, {4, 4}, {1, 5}}
	if len(m.form.choices) != len(wants) {
		t.Fatalf("%d choices, want %d", len(m.form.choices), len(wants))
	}
	for i, want := range wants {
		c := m.form.choices[i]
		variants := variantsOf(c)
		if len(variants) != want.workers*want.values || len(c.images) != want.values {
			t.Fatalf("choice %d: %d variants and %d values, want %d and %d", i, len(variants), len(c.images), want.workers*want.values, want.values)
		}
		for w := range want.workers {
			for k := range want.values {
				got := variants[c.variantIndex(w, k)]
				if _, workers := got.Topology(); want.workers > 1 && workers != w {
					t.Errorf("choice %d (%d, %d): %d workers", i, w, k, workers)
				}
				for _, n := range got.Nodes {
					wantImage := c.images[k].image
					if wantImage == "" {
						wantImage = c.profile.Nodes[0].Image
					}
					if n.Image != wantImage {
						t.Errorf("choice %d (%d, %d): image %q, want %q", i, w, k, n.Image, wantImage)
					}
				}
			}
		}
	}
	def := cluster.DefaultProfile(kubeCaps(), cluster.Tool{Path: toolPath, Version: toolVersion})
	if got := variantsOf(m.form.choices[0])[0]; !reflect.DeepEqual(got, def.Clone()) {
		t.Errorf("variant (0, 0) = %+v, want the default profile %+v (H6)", got, def)
	}
}

func TestAnUntestedToolHasOneValuePerWorkerCount(t *testing.T) {
	m, _ := kubeForm(t, config.Default(), kubeCaps(), untestedVersion)

	if got := len(variantsOf(m.form.choices[0])); got != cluster.MaxFormWorkers+1 {
		t.Errorf("%d variants, want %d", got, cluster.MaxFormWorkers+1)
	}
}

// The warnings shown are those of the pair on screen.
func TestTheFormShowsTheWarningsOfEveryPair(t *testing.T) {
	m := kubeReady(t, configWith(imaged("own", pinnedRef)))
	m = feed(t, m, testutil.Resize(120, 100))
	m, cmd := formOpened(t, m)
	msg := checksOf(t, cmd)
	mark := func(choice, w, k int) string {
		return "Variant " + strconv.Itoa(choice) + "." + strconv.Itoa(w) + "." + strconv.Itoa(k)
	}
	for i, c := range m.form.choices {
		for w := range 4 {
			for k := range c.images {
				msg.Warnings[i][c.variantIndex(w, k)] = []cluster.Warning{{Text: mark(i, w, k)}}
			}
		}
	}
	m = feed(t, m, msg)

	for i, values := range []int{4, 5} {
		m = onChoice(t, m, i) // the second turn moves from the default to "own"
		for w := range 4 {
			for k := range values {
				wantLine(t, m, mark(i, w, k))
				m, _ = press(t, atKubernetes(t, m), "right")
			}
			m, _ = press(t, atWorkers(t, m), "right")
		}
	}
}

// The image warnings follow the image of the pair, for every worker count.
func TestTheImageWarningsFollowTheChosenVersion(t *testing.T) {
	cfg := configWith(imaged("foreign", "registry.example.com/node:v1"), imaged("bare", ""))
	m := kubeReady(t, cfg)
	m = feed(t, m, testutil.Resize(120, 100))
	m, cmd := formOpened(t, m)
	msg := checksOf(t, cmd)

	foreign, bare := m.form.choices[1], m.form.choices[2]
	for w := range 4 {
		if got := texts(msg.Warnings[1][foreign.variantIndex(w, 0)]); len(got) == 0 {
			t.Errorf("%d workers, From profile: no warning, want those of the image", w)
		}
		for k := 1; k <= 4; k++ {
			if got := texts(msg.Warnings[1][foreign.variantIndex(w, k)]); len(got) != 0 {
				t.Errorf("%d workers, value %d: warnings = %q, want none", w, k, got)
			}
		}
		if got := texts(msg.Warnings[2][bare.variantIndex(w, 0)]); len(got) != 0 {
			t.Errorf("%d workers, no image, start value: warnings = %q, want none (H3)", w, got)
		}
	}
}

func TestAnAnswerThatMissesAVersionIsDropped(t *testing.T) {
	m := kubeReady(t, configWith(imaged("own", pinnedRef)))
	m, cmd := formOpened(t, m)
	real := checksOf(t, cmd)
	if len(real.Warnings) != 2 || len(real.Warnings[0]) != 16 || len(real.Warnings[1]) != 20 {
		t.Fatalf("setup: the answer is %+v, want 16 and 20 variants", real.Warnings)
	}

	got := feed(t, m, ProfileChecksMsg{Seq: real.Seq, Warnings: [][][]cluster.Warning{real.Warnings[0], real.Warnings[1][:16]}})

	if got.form.checked() {
		t.Error("an answer of 16 entries was taken for a profile of 20 variants")
	}
}

func TestTheSocketTableIsReadOnceForEveryPair(t *testing.T) {
	calls := useTable(t)
	usePortsLocal(t, true)
	var variants [][]cluster.Profile
	for _, name := range []string{"a", "b"} {
		p := rolesProfile(1, 0)
		p.Name, p.Ports = name, []cluster.PortMapping{{HostPort: 18080, NodePort: 80}}
		variants = append(variants, variantsOf(profileChoice{label: name, profile: p, images: imageChoicesOf(true, kubeTable())}))
	}

	msg := checksOf(t, profileChecksCmd(1, variants, kubeCaps(), formFacts{}))

	if got := calls.Load(); got != 1 {
		t.Errorf("the socket table was read %d times, want once", got)
	}
	if len(msg.Warnings) != 2 || len(msg.Warnings[1]) != 20 {
		t.Errorf("answer = %d choices, want 2 of 20 variants", len(msg.Warnings))
	}
}
