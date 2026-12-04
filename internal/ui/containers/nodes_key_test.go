package containers

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-86a, defense in depth: the key goes into a `ps` template. The router already refuses a key
// engine.ValidLabelKey refuses, but the view does not trust its caller: a recognizer handed to
// WithClusterNodes with such a key is dropped, so no list fails with ErrInvalidLabelKey and the
// view stays usable (it asks today's eight fields and recognizes nothing).

// badKeyBackend names a node label key a test sets, whatever the engine rule says of it.
type badKeyBackend struct {
	cluster.Backend
	key string
}

func (b badKeyBackend) NodeLabelKeys() []string { return []string{b.key} }

func TestAnInvalidKeyHandedToTheViewIsDropped(t *testing.T) {
	for _, key := range []string{`a"b`, `a}}{{`, `a\b`, "-a", "a b", strings.Repeat("a", 254)} {
		r := cluster.RecognizerOf(badKeyBackend{Backend: clustertest.New(), key: key})
		m := New(config.Default()).WithClusterNodes(r)
		if got := m.nodes.Key(); got != "" {
			t.Errorf("key %.20q: the view kept the key %q, want the zero recognizer", key, got)
		}
	}
}

func TestAViewGivenAnInvalidKeyStillListsWithTodaysArgv(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		testutil.FastTimers(t, &refreshInterval)
		argv := psAll(shape.Templates.PS)
		psOnly(t, shape, argv, fakecli.Reply{Stdout: "aaa111\tweb\timg\trunning\tUp\t2026-08-01 10:00:00 +0200 CEST\t\t\"\"\n"})
		r := cluster.RecognizerOf(badKeyBackend{Backend: clustertest.New(), key: `a"b`})
		m := feed(t, New(config.Default()).WithClusterNodes(r), tea.WindowSizeMsg{Width: 200, Height: 40})

		_, cmd := step(t, m, testutil.Key("ctrl+r"))
		var list ContainersListMsg
		for _, msg := range testutil.Msgs(cmd) {
			if l, ok := msg.(ContainersListMsg); ok {
				list = l
			}
		}

		if errors.Is(list.Err, docker.ErrInvalidLabelKey) {
			t.Fatalf("the list failed with %v: an invalid key must not reach the list", list.Err)
		}
		if list.Err != nil || len(list.Containers) != 1 {
			t.Errorf("list = %+v, want the one container and no error", list)
		}
	})
}
