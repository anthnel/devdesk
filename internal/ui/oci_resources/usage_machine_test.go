package ociresources

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// The machine of the OC-25 (DEVDESK-823) tests of `:oci`: who uses which image, volume and
// network, the way the fake engine answers the two reads that say it (ONE
// `ps -a -q --no-trunc`, ONE grouped `inspect --format {{json .}}`, see
// docker.ListContainerUsage). It adds the `Image` and `NetworkSettings` an inspect
// carries to what usersOf (prune_previewed_test.go) already writes for the volumes.
//
// NOT A VERSIONED FIXTURE: written by hand from the shapes measured on 2026-11-28
// (docs/measurements/2026-11-28-container-usage-shapes.md): docker prints `Image` as
// `sha256:<64 hex>`, a `Name` that starts with "/" and the containers in the REVERSE order
// of creation; podman prints `Image` without the prefix, no "/" and in order. The join is
// by ID and by name, never by position.

const (
	imgNginx    = "e1e1e1e1e1e1" // nginx:1.27, used by api and web
	imgRedis    = "e2e2e2e2e2e2" // redis:7, used by r1..r5
	imgPostgres = "e3e3e3e3e3e3" // postgres:16, used by db
	imgNoTag    = "e4e4e4e4e4e4" // <none>:<none>, used by tmp
	imgFree     = "e5e5e5e5e5e5" // cache:v2, used by nobody

	netApp     = "f1f1f1f1f1f1" // appnet: api and web are connected
	netBackend = "f2f2f2f2f2f2" // backend: db
	netLonely  = "f3f3f3f3f3f3" // lonely: nobody
)

// usageCtr is a container as the inspect reports it: the short ID of the image it was
// created from (the engine writes the full ID, see fullImageID), the networks it is
// connected to and its mounts.
type usageCtr struct {
	id, name string
	image    string
	networks []string
	mounts   []map[string]any
}

// fullImageID is the 64-digit ID `inspect` reports for an image the list shows by its
// 12-digit short ID.
func fullImageID(short string) string { return short + strings.Repeat("0", 64-len(short)) }

// usageMachine is who uses what: api and web run nginx on appnet, db (stopped) runs
// postgres on backend with the named volume pgdata, r1..r5 run redis, tmp runs an image
// that has no tag. Nothing uses imgFree, spare, lonely.
func usageMachine() []usageCtr {
	ctrs := []usageCtr{
		{id: ociID(11), name: "web", image: imgNginx, networks: []string{"appnet"}},
		{id: ociID(12), name: "api", image: imgNginx, networks: []string{"appnet"}},
		{id: ociID(13), name: "db", image: imgPostgres, networks: []string{"backend"}, mounts: []map[string]any{volMount("pgdata")}},
		{id: ociID(15), name: "tmp", image: imgNoTag, networks: []string{"bridge"}},
	}
	for i, name := range []string{"r1", "r2", "r3", "r4", "r5"} {
		ctrs = append(ctrs, usageCtr{id: ociID(20 + i), name: name, image: imgRedis, networks: []string{"bridge"}})
	}
	return ctrs
}

// usageReplies is what the fake engine answers to the two usage reads for ctrs.
func usageReplies(shape engine.Shape, ctrs []usageCtr) fakeUsers {
	var ps, in strings.Builder
	for i := len(ctrs) - 1; i >= 0; i-- {
		ps.WriteString(ctrs[i].id + "\n")
	}
	emit := func(c usageCtr) {
		name, image := c.name, fullImageID(c.image)
		if shape.Name == engine.Docker {
			name, image = "/"+name, "sha256:"+image
		}
		networks := map[string]any{}
		for i, n := range c.networks {
			networks[n] = map[string]any{"NetworkID": ociID(100 + i)}
		}
		mode := "default"
		if len(c.networks) > 0 {
			mode = c.networks[0]
		}
		line, err := json.Marshal(map[string]any{
			"Id": c.id, "Name": name, "Image": image, "Mounts": c.mounts,
			"NetworkSettings": map[string]any{"Networks": networks},
			"HostConfig":      map[string]any{"NetworkMode": mode},
		})
		if err != nil {
			panic(err)
		}
		in.Write(line)
		in.WriteString("\n")
	}
	if shape.Name == engine.Docker {
		for i := len(ctrs) - 1; i >= 0; i-- {
			emit(ctrs[i])
		}
	} else {
		for _, c := range ctrs {
			emit(c)
		}
	}
	return fakeUsers{ps: fakecli.Reply{Stdout: ps.String()}, inspect: fakecli.Reply{Stdout: in.String()}}
}

// usageImages, usageVolumes and usageNetworks are the lists the views hold for that machine.
func usageImages() []docker.Image {
	return []docker.Image{
		{ID: imgNginx, Repository: "nginx", Tag: "1.27"},
		{ID: imgRedis, Repository: "redis", Tag: "7"},
		{ID: imgPostgres, Repository: "postgres", Tag: "16"},
		{ID: imgNoTag, Repository: "<none>", Tag: "<none>"},
		{ID: imgFree, Repository: "cache", Tag: "v2"},
	}
}

func usageVolumes() []docker.Volume {
	return []docker.Volume{{Name: "pgdata", Driver: "local"}, {Name: "spare", Driver: "local"}}
}

func usageNetworks() []docker.Network {
	return []docker.Network{
		{ID: netApp, Name: "appnet", Driver: "bridge", Scope: "local"},
		{ID: netBackend, Name: "backend", Driver: "bridge", Scope: "local"},
		{ID: netLonely, Name: "lonely", Driver: "bridge", Scope: "local"},
	}
}

// The three views, on their tab, loaded with the lists above and no usage yet.
func usageImagesModel(t *testing.T) Model {
	t.Helper()
	return imagesModel(t, usageImages()...)
}

func usageNetworksModel(t *testing.T) Model {
	t.Helper()
	m := feed(t, newTestModel(t), NetworksListMsg{Networks: usageNetworks()}, testutil.Key("tab"))
	if m.activeTab != tabNetworks {
		t.Fatalf("active tab = %d, want the Networks tab", m.activeTab)
	}
	return m
}

func usageVolumesModel(t *testing.T) Model {
	t.Helper()
	return volumesModel(t, usageVolumes()...)
}

// withUsage reads the usage from the fake engine installed NOW, with the real
// docker.ListContainerUsage, and hands it to the view the way the refresh does.
func withUsage(t *testing.T, m Model) Model {
	t.Helper()
	usage, err := docker.ListContainerUsage()
	if err != nil {
		t.Fatalf("setup: reading the usage from the fake engine: %v", err)
	}
	return feed(t, m, ContainerUsageMsg{Usage: usage})
}

// selectImageID, selectNetworkName and selectVolumeName put the cursor on a row.
func selectImageID(t *testing.T, m Model, id string) Model {
	t.Helper()
	m = feed(t, m, testutil.Key("home"))
	for range len(m.imageTable.Items()) + 1 {
		if img := m.getSelectedImage(); img != nil && img.ID == id {
			return m
		}
		m = feed(t, m, testutil.Key("down"))
	}
	t.Fatalf("could not select the image %q", id)
	return m
}

func selectNetworkName(t *testing.T, m Model, name string) Model {
	t.Helper()
	m = feed(t, m, testutil.Key("home"))
	for range len(m.networkTable.Items()) + 1 {
		if n := m.getSelectedNetwork(); n != nil && n.Name == name {
			return m
		}
		m = feed(t, m, testutil.Key("down"))
	}
	t.Fatalf("could not select the network %q", name)
	return m
}

func selectVolumeName(t *testing.T, m Model, name string) Model {
	t.Helper()
	m = feed(t, m, testutil.Key("home"))
	for range len(m.volumeTable.Items()) + 1 {
		if v := m.getSelectedVolume(); v != nil && v.Name == name {
			return m
		}
		m = feed(t, m, testutil.Key("down"))
	}
	t.Fatalf("could not select the volume %q", name)
	return m
}

// usageReads counts, in the journal of the fake, the invocations of the two usage reads.
func usageReads(fake *fakecli.Fake) (ps, inspect int) {
	for _, inv := range fake.Invocations() {
		switch {
		case equalArgs(inv.Args, "ps", "-a", "-q", "--no-trunc"):
			ps++
		case len(inv.Args) >= 4 && equalArgs(inv.Args[:3], "inspect", "--format", "{{json .}}"):
			inspect++
		}
	}
	return ps, inspect
}

func equalArgs(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
