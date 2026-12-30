package mcp

import (
	"reflect"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/jobs"
)

// OC-63a1 (DEVDESK-880), step 7 (plan B5): the MCP server reports a cluster creation as a job of kind
// "provision" (jobs_list, jobs_get read the registry). It creates nothing: no tool of the server calls
// Backend.Create (guard G11a). What changes here is the description of the field `kind`, which an
// agent reads to know the values it will meet: every kind of the registry is in it.
//
// The tag reads "scan, sync, clone, pull, create, delete, index, lifecycle, provision, stop, start or git-write":
// OC-70 adds the stop and the start of a local cluster and GG-11 the writes of the git view, and the values are
// read here for good.

func TestTheKindFieldOfAJobListsEveryKindOfTheRegistry(t *testing.T) {
	field, ok := reflect.TypeFor[jobOut]().FieldByName("Kind")
	if !ok {
		t.Fatal("jobOut has no Kind field")
	}
	desc := field.Tag.Get("jsonschema")
	for _, kind := range jobs.Kinds() {
		if !strings.Contains(desc, string(kind)) {
			t.Errorf("the description of the field kind is %q: it does not list %q", desc, kind)
		}
	}
	const want = "scan, sync, clone, pull, create, delete, index, lifecycle, provision, stop, start or git-write"
	if desc != want {
		t.Errorf("the description of the field kind = %q, want %q", desc, want)
	}
}

// OC-70 (DEVDESK-888): no tool of the server stops or starts a cluster, and none creates or deletes one. The
// server reports the runs (jobs_list, jobs_get) and cancels one that still waits (jobs_cancel); the effect on
// a cluster is the user's, taken in :clusters. The static half is guard G14a (internal/engineguard); this is
// the registration itself, which is what an agent sees. clusters_list is the one tool that may name a cluster:
// it only reads (DEVDESK-1096).
func TestNoToolOfTheServerActsOnAClusterOrItsNodes(t *testing.T) {
	names := listToolNames(t, connect(t, testEnv(nil)))
	for _, def := range tools() {
		names = append(names, def.Name)
	}
	for _, name := range names {
		if name == "clusters_list" {
			continue
		}
		for _, word := range []string{"cluster", "kube", "node", "stop", "start_cluster"} {
			if strings.Contains(name, word) {
				t.Errorf("the tool %q names %q: the server stops, starts, creates and deletes no cluster", name, word)
			}
		}
	}
}
