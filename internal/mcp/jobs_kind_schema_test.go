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
// Needs: jobOut.Kind's jsonschema tag to read
// "scan, sync, clone, pull, create, delete, index, lifecycle or provision".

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
	const want = "scan, sync, clone, pull, create, delete, index, lifecycle or provision"
	if desc != want {
		t.Errorf("the description of the field kind = %q, want %q", desc, want)
	}
}
