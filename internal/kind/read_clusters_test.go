package kind

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// OC-59b3b (DEVDESK-970), step B3 (plan E14): the read of the clusters leaves List, so Create reuses it
// (the name must be free before anything is written) with the errors of ITS operation:
//
//	func (b *Backend) readClusters(ctx context.Context, op cluster.Operation) ([]cluster.Cluster, error)
//
// It is the engine read (ONE `ps`, at most ONE grouped `inspect`), then `get clusters`, the cut stdout
// refused, and the union of the two (groupNodes). preflight and findTool stay with the caller: List and
// Create both call them first. The only change visible from outside is the operation an error carries
// (create for a creation); every test of List stays as it is.

func TestReadClustersIsTheListOfAnotherOperation(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		nodes := []nodeCtr{
			{nodeID(1), "p-control-plane", "running", "p", "control-plane", api("127.0.0.1", "36331")},
			{nodeID(4), "r-control-plane", "running", "r", "control-plane", nil}, // not in `get clusters`
		}
		fake := install(t, shape, append(engineReads(shape, nodes), getClusters(shape, "p\ns\n")))

		got, err := openBackend(t, shape).readClusters(context.Background(), cluster.OpCreate)
		if err != nil {
			t.Fatal(err)
		}

		var names []string
		for _, c := range got {
			names = append(names, c.Name)
		}
		if want := []string{"p", "r", "s"}; !slices.Equal(names, want) {
			t.Errorf("clusters = %q, want %q (the union, sorted)", names, want)
		}
		if want := []string{shape.Name, shape.Name, toolBinary}; !slices.Equal(toolsRun(fake), want) {
			t.Errorf("processes started = %q, want %q: the engine first (ps, inspect), then `get clusters`", toolsRun(fake), want)
		}
	})
}

func TestReadClustersCarriesTheOperation(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		for _, op := range []cluster.Operation{cluster.OpCreate, cluster.OpList} {
			t.Run("an engine that cannot be asked, "+string(op), func(t *testing.T) {
				for _, probe := range engineDown {
					if probe.Engine != shape.Name {
						continue
					}
					psArgv := []string{"ps", "-a", "-q", "--no-trunc", "--filter", "label=" + labelCluster}
					fake := install(t, shape, []fakecli.Exchange{engineExchange(shape, psArgv, "", probe.Stderr, 1), getClusters(shape, "p\n")})

					got, err := openBackend(t, shape).readClusters(context.Background(), op)

					classified := wantClass(t, err, cluster.ClassEngineUnavailable, op)
					var down *docker.UnavailableError
					if !errors.As(err, &down) || classified.UserMessage() != down.UserMessage() {
						t.Errorf("error = %v, want the sentence of the engine layer relayed", err)
					}
					if got != nil {
						t.Errorf("clusters = %v with an error", got)
					}
					if n := len(invocationsOf(fake, toolBinary)); n != 0 {
						t.Errorf("the tool was started %d time(s) though the engine could not be asked", n)
					}
					assertNeutral(t, err)
				}
			})
			t.Run("the tool fails, "+string(op), func(t *testing.T) {
				install(t, shape, append(engineReads(shape, nil), kindExchange(getClustersArgv(), "", podmanPreamble(shape)+"ERROR: it broke\n", 1)))

				_, err := openBackend(t, shape).readClusters(context.Background(), op)

				classified := wantClass(t, err, cluster.ClassUnknown, op)
				if !strings.Contains(classified.LogText(), "ERROR: it broke") {
					t.Errorf("LogText = %q", classified.LogText())
				}
				assertNeutral(t, err)
			})
			t.Run("a list too long to be read, "+string(op), func(t *testing.T) {
				// FILLER, not measured: one name per line, over the 1 MiB the runner keeps.
				long := strings.Repeat("cluster-name-that-is-long\n", (stdoutCap/26)+100)
				install(t, shape, append(engineReads(shape, nil), kindExchange(getClustersArgv(), long, "", 0)))

				got, err := openBackend(t, shape).readClusters(context.Background(), op)

				classified := wantClass(t, err, cluster.ClassUnknown, op)
				if !strings.Contains(classified.LogText(), "too long") || got != nil {
					t.Errorf("clusters = %v, log %q, want no list and the reason", got, classified.LogText())
				}
			})
		}
	})
}

// The operation of the error of an ended context is the one asked for, too.
func TestReadClustersAnswersAnEndedContextWithItsOperation(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		install(t, shape, nil)
		expired, stop := context.WithTimeout(context.Background(), 0)
		defer stop()

		_, err := openBackend(t, shape).readClusters(expired, cluster.OpCreate)

		_ = wantClass(t, err, cluster.ClassTimeout, cluster.OpCreate)
	})
}
