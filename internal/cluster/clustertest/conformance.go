package clustertest

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
)

// CheckBackend is the conformance suite every backend runs in its own tests (the
// fake here, internal/kind on recorded fixtures). open builds a fresh backend for
// each check. It takes a testing.TB so that a test can prove the suite fails on a
// backend that breaks the contract, with a recording TB. The suite checks that:
//   - a backend is a cluster.Stopper exactly when it supports OpStop and OpStart;
//   - a Stopper called with a context that already ended answers as the other methods do (a bare
//     cancellation, a ClassTimeout that wraps the deadline) and refuses the zero Name with an error
//     that Is cluster.ErrInvalidName;
//   - OwnsContainer answers false for nil and empty labels;
//   - Detect, List, Create and Delete called with a context that already ended
//     answer a cancellation with an error that Is context.Canceled and is not a
//     *cluster.Error, and an expired deadline with a *cluster.Error of ClassTimeout
//     that matches ErrTimeout and wraps context.DeadlineExceeded;
//   - Create refuses an invalid Request;
//   - a backend that declares a routing mode (DEVDESK-1076) refuses a request whose Routing is
//     invalid with an error that Is cluster.ErrInvalidRouting;
//   - every backend refuses in the same way a routing mode it does not declare, before anything
//     else is judged;
//   - Delete refuses the zero Name and a kubeconfig that is not the dedicated one
//     (an error that matches ErrKubeconfigPath);
//   - every error that is a *cluster.Error has a fixed Error() that holds no byte
//     of its cause;
//   - the first of NodeLabelKeys (OC-86) is the label whose value names the cluster: the Containers
//     view asks the engine for that one label and recognizes a node by OwnsContainer on its value
//     alone; an empty value is no node and no other key names one;
//   - NodeImages (OC-60b) holds an entry for each tested version, or the tool pins its own
//     default image, and nothing else; each entry is a valid image pinned by digest, in the
//     repository of DefaultImage; the default profile of a tested version warns of nothing;
//   - KubernetesImages (OC-97) has a list for each tested version (or the tool pins its own
//     default image) and for no other; a list starts with the image of NodeImages, its versions
//     are three numbers in strictly descending order, and each image is tagged v<Version>, pinned
//     by digest in the repository of DefaultImage.
func CheckBackend(t testing.TB, open func(t testing.TB) cluster.Backend) {
	t.Helper()
	checkStopper(t, open(t))
	checkOwnsNothingWithoutLabels(t, open(t))
	checkNodeLabelKey(t, open(t))
	checkEndedContexts(t, open(t))
	checkInvalidRequest(t, open(t))
	checkZeroNameDelete(t, open(t))
	checkNotDedicatedKubeconfig(t, open(t))
	checkNodeImages(t, open(t))
	checkKubernetesImages(t, open(t))
}

func checkStopper(t testing.TB, b cluster.Backend) {
	t.Helper()
	caps := b.Capabilities()
	stop, start := caps.Supports(cluster.OpStop), caps.Supports(cluster.OpStart)
	if stop != start {
		t.Errorf("Capabilities support OpStop = %v and OpStart = %v: they go together", stop, start)
	}
	if _, isStopper := b.(cluster.Stopper); isStopper != (stop && start) {
		t.Errorf("backend is a Stopper = %v, but Capabilities support OpStop and OpStart = %v", isStopper, stop && start)
	}
	if stopper, ok := b.(cluster.Stopper); ok {
		checkStopperContract(t, stopper)
	}
}

// checkStopperContract gives Stop and Start a context that was cancelled, one whose deadline has passed and the
// zero Name (OC-70): the contract of the other methods, and the refusal of a name before any call.
func checkStopperContract(t testing.TB, s cluster.Stopper) {
	t.Helper()
	calls := []struct {
		method string
		call   func(ctx context.Context, name cluster.Name) error
	}{
		{"Stop", s.Stop},
		{"Start", s.Start},
	}
	dev, err := cluster.ParseName("dev")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range calls {
		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		err := c.call(cancelled, dev)
		var classified *cluster.Error
		if !errors.Is(err, context.Canceled) || errors.As(err, &classified) {
			t.Errorf("%s with a cancelled context = %v, want an error that Is context.Canceled and is not a *cluster.Error", c.method, err)
		}
		checkErrorIsFixed(t, err)

		expired, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		err = c.call(expired, dev)
		stop()
		if !errors.As(err, &classified) || classified.Class != cluster.ClassTimeout ||
			!errors.Is(err, cluster.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s with an expired deadline = %v, want a *cluster.Error of ClassTimeout that matches ErrTimeout and wraps context.DeadlineExceeded", c.method, err)
		}
		checkErrorIsFixed(t, err)

		err = c.call(context.Background(), cluster.Name{})
		if !errors.Is(err, cluster.ErrInvalidName) {
			t.Errorf("%s of the zero Name = %v, want an error that Is cluster.ErrInvalidName", c.method, err)
		}
		checkErrorIsFixed(t, err)
	}
}

func checkOwnsNothingWithoutLabels(t testing.TB, b cluster.Backend) {
	t.Helper()
	for name, labels := range map[string]map[string]string{"nil": nil, "empty": {}} {
		if got, ok := b.OwnsContainer(labels); ok || got != "" {
			t.Errorf("OwnsContainer(%s labels) = (%q, %v), want (\"\", false)", name, got, ok)
		}
	}
}

// checkNodeLabelKey holds the contract of NodeLabelKeys()[0] (OC-86): the value of the first key names
// the cluster, an empty value names none, and no other key names one. An empty list is reported, not
// indexed.
func checkNodeLabelKey(t testing.TB, b cluster.Backend) {
	t.Helper()
	keys := b.NodeLabelKeys()
	if len(keys) == 0 || keys[0] == "" {
		t.Errorf("NodeLabelKeys() = %q: the first key must be the label whose value names the cluster", keys)
		return
	}
	const named = "c1"
	if got, ok := b.OwnsContainer(map[string]string{keys[0]: named}); !ok || got != named {
		t.Errorf("OwnsContainer({%q: %q}) = (%q, %v), want (%q, true): the first key names the cluster", keys[0], named, got, ok, named)
	}
	if got, ok := b.OwnsContainer(map[string]string{keys[0]: ""}); ok {
		t.Errorf("OwnsContainer({%q: \"\"}) = (%q, true), want false: an empty value is no node", keys[0], got)
	}
	for _, key := range keys[1:] {
		if got, ok := b.OwnsContainer(map[string]string{key: "x"}); ok {
			t.Errorf("OwnsContainer({%q: \"x\"}) = (%q, true), want false: only the first key names a cluster", key, got)
		}
	}
}

// validRequest builds a request that passes Request.Validate.
func validRequest(t testing.TB) cluster.Request {
	t.Helper()
	name, err := cluster.ParseNewName(cluster.DefaultNameBase)
	if err != nil {
		t.Fatal(err)
	}
	kubeconfig, err := cluster.KubeconfigPath(t.TempDir(), name)
	if err != nil {
		t.Fatal(err)
	}
	return cluster.Request{Name: name, Kubeconfig: kubeconfig}
}

// checkEndedContexts calls every method with a context that was cancelled, then
// with one whose deadline has passed.
func checkEndedContexts(t testing.TB, b cluster.Backend) {
	t.Helper()
	req := validRequest(t)
	dedicated := req.Kubeconfig
	calls := map[string]func(ctx context.Context) error{
		"Detect": func(ctx context.Context) error { _, err := b.Detect(ctx); return err },
		"List":   func(ctx context.Context) error { _, err := b.List(ctx); return err },
		"Create": func(ctx context.Context) error { return b.Create(ctx, req, nil) },
		"Delete": func(ctx context.Context) error { return b.Delete(ctx, req.Name, dedicated) },
	}
	for _, method := range []string{"Detect", "List", "Create", "Delete"} {
		call := calls[method]

		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		err := call(cancelled)
		var classified *cluster.Error
		if !errors.Is(err, context.Canceled) || errors.As(err, &classified) {
			t.Errorf("%s with a cancelled context = %v, want an error that Is context.Canceled and is not a *cluster.Error", method, err)
		}
		checkErrorIsFixed(t, err)

		expired, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		err = call(expired)
		stop()
		if !errors.As(err, &classified) || classified.Class != cluster.ClassTimeout ||
			!errors.Is(err, cluster.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s with an expired deadline = %v, want a *cluster.Error of ClassTimeout that matches ErrTimeout and wraps context.DeadlineExceeded", method, err)
		}
		checkErrorIsFixed(t, err)
	}
}

// checkInvalidRequest gives Create the zero Request; then, for each routing mode the backend
// declares, ports that are no ports and ports that are the same; then valid ports with each mode
// it does not declare.
func checkInvalidRequest(t testing.TB, b cluster.Backend) {
	t.Helper()
	invalid := []cluster.Request{{}}
	for _, spec := range b.Capabilities().Routings {
		for _, port := range []uint16{0, cluster.DefaultRoutingHTTPPort} {
			req := validRequest(t)
			req.Routing = cluster.Routing{Mode: spec.Mode, HTTPPort: port, HTTPSPort: port}
			invalid = append(invalid, req)
		}
	}
	caps := b.Capabilities()
	for _, mode := range []cluster.RoutingMode{cluster.RoutingGatewayAPI, cluster.RoutingGatewayAPI + 1} {
		if _, declared := caps.RoutingSpecFor(mode); declared {
			continue
		}
		req := validRequest(t)
		req.Routing = cluster.DefaultRouting(mode)
		invalid = append(invalid, req)
	}
	for _, req := range invalid {
		err := b.Create(context.Background(), req, nil)
		switch {
		case err == nil:
			t.Errorf("Create accepted an invalid Request (routing %+v)", req.Routing)
		case req.Routing.Mode != cluster.RoutingNone && !errors.Is(err, cluster.ErrInvalidRouting):
			t.Errorf("Create with the routing %+v = %v, want an error that Is cluster.ErrInvalidRouting", req.Routing, err)
		}
		checkErrorIsFixed(t, err)
	}
}

func checkZeroNameDelete(t testing.TB, b cluster.Backend) {
	t.Helper()
	err := b.Delete(context.Background(), cluster.Name{}, "")
	if err == nil {
		t.Error("Delete accepted the zero Name")
	}
	checkErrorIsFixed(t, err)
}

// checkErrorIsFixed checks that a *cluster.Error in err says nothing of its cause in
// Error(): the sentence is the operation and the class words, and LogText is the
// only place the cause may go.
func checkErrorIsFixed(t testing.TB, err error) {
	t.Helper()
	var classified *cluster.Error
	if !errors.As(err, &classified) {
		return
	}
	if want := "cluster " + string(classified.Op) + " failed: " + classified.Class.String(); classified.Error() != want {
		t.Errorf("Error() = %q, want the fixed %q", classified.Error(), want)
	}
	if !strings.HasPrefix(classified.LogText(), classified.Error()) {
		t.Errorf("LogText() = %q, want it to start with Error()", classified.LogText())
	}
}

// checkNotDedicatedKubeconfig gives Delete a file of the home that is not the
// dedicated kubeconfig of the cluster: a backend never deletes it.
func checkNotDedicatedKubeconfig(t testing.TB, b cluster.Backend) {
	t.Helper()
	req := validRequest(t)
	home := filepath.Dir(filepath.Dir(req.Kubeconfig))
	notDedicated := filepath.Join(home, ".ssh", "config")
	err := b.Delete(context.Background(), req.Name, notDedicated)
	if !errors.Is(err, cluster.ErrKubeconfigPath) {
		t.Errorf("Delete with a kubeconfig that is not the dedicated one = %v, want an error that matches ErrKubeconfigPath", err)
	}
}

// checkNodeImages judges the table of node images a backend declares and the default profile
// built from it: no key that is empty or not tested, every tested version covered (or the tool
// pins its own image), and for each version the default profile is valid and warns of nothing
// (so each image is valid, pinned by digest and of the default repository).
func checkNodeImages(t testing.TB, b cluster.Backend) {
	t.Helper()
	caps := b.Capabilities()
	if len(caps.NodeImages) > 0 && caps.DefaultImage == "" {
		t.Errorf("NodeImages is declared with an empty DefaultImage: the default profile cannot check the repository of its images")
	}
	for version, image := range caps.NodeImages {
		switch {
		case version == "":
			t.Errorf("NodeImages has an entry with an empty version")
		case !slices.Contains(caps.TestedVersions, version):
			t.Errorf("NodeImages has an entry for version %q, which is not in TestedVersions", version)
		}
		if image == "" {
			t.Errorf("NodeImages[%q] is empty", version)
		}
	}
	for _, version := range caps.TestedVersions {
		if _, ok := caps.NodeImages[version]; !ok && !caps.DefaultImagePinned {
			t.Errorf("tested version %q has no entry in NodeImages and the tool does not pin its own default image", version)
		}
	}
	versions := slices.Clone(caps.TestedVersions)
	for version := range caps.NodeImages {
		if !slices.Contains(versions, version) {
			versions = append(versions, version)
		}
	}
	for _, version := range versions {
		if version == "" {
			continue
		}
		profile := cluster.DefaultProfile(caps, cluster.Tool{Version: version})
		if err := profile.Validate(); err != nil {
			t.Errorf("the default profile of version %q is invalid: %v", version, err)
		}
		for _, w := range profile.Warnings(caps.ProfileChecks(nil)) {
			t.Errorf("the default profile of version %q warns: %s: %s (NodeImages must pin the image by digest in the default repository)", version, w.Field, w.Text)
		}
	}
}

// checkKubernetesImages judges the Kubernetes versions a backend offers per tested version of its
// tool (OC-97).
func checkKubernetesImages(t testing.TB, b cluster.Backend) {
	t.Helper()
	caps := b.Capabilities()
	for _, version := range caps.TestedVersions {
		if len(caps.KubernetesImages[version]) == 0 && !caps.DefaultImagePinned {
			t.Errorf("KubernetesImages has no entry for tested version %q and the tool does not pin its own default image", version)
		}
	}
	for version, images := range caps.KubernetesImages {
		if !slices.Contains(caps.TestedVersions, version) {
			t.Errorf("KubernetesImages has an entry for version %q, which is not in TestedVersions", version)
		}
		if len(images) > 0 && images[0].Image != caps.NodeImages[version] {
			t.Errorf("KubernetesImages[%q] starts with %q, want the default node image of that version, %q", version, images[0].Image, caps.NodeImages[version])
		}
		checkKubernetesList(t, caps, version, images)
	}
}

// checkKubernetesList judges the entries of one list: their versions, their order and their images.
func checkKubernetesList(t testing.TB, caps cluster.Capabilities, tool string, images []cluster.KubernetesImage) {
	t.Helper()
	var previous []int
	for _, entry := range images {
		numbers, ok := versionNumbers(entry.Version)
		if !ok {
			t.Errorf("KubernetesImages[%q] has version %q, want three numbers", tool, entry.Version)
			continue
		}
		if previous != nil && slices.Compare(numbers, previous) >= 0 {
			t.Errorf("KubernetesImages[%q]: version %q is not older than the one before it", tool, entry.Version)
		}
		previous = numbers

		name, _, _ := strings.Cut(entry.Image, "@")
		if !strings.HasSuffix(name, ":v"+entry.Version) {
			t.Errorf("KubernetesImages[%q]: image %q is not tagged v%s", tool, entry.Image, entry.Version)
		}
		// The warnings of a profile judge the digest and the repository.
		profile := cluster.DefaultProfile(caps, cluster.Tool{Version: tool}).WithNodeImage(entry.Image)
		if err := profile.Validate(); err != nil {
			t.Errorf("KubernetesImages[%q]: the default profile with %q is invalid: %v", tool, entry.Image, err)
		}
		for _, w := range profile.Warnings(caps.ProfileChecks(nil)) {
			t.Errorf("KubernetesImages[%q]: the default profile with %q warns: %s: %s", tool, entry.Image, w.Field, w.Text)
		}
	}
}

// versionNumbers reads "1.37.0"; false for anything that is not three numbers.
func versionNumbers(version string) ([]int, bool) {
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return nil, false
	}
	numbers := make([]int, len(parts))
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 31)
		if err != nil {
			return nil, false
		}
		numbers[i] = int(n)
	}
	return numbers, true
}
