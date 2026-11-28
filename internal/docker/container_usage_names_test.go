package docker

import (
	"encoding/json"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
)

// OC-26 (DEVDESK-824), PR 2, step 5: ContainerUsage.NameTaken says whether a launch
// asking for a name would meet a container that already has it. The launch form
// reads a FRESH usage when it validates (a container deleted two seconds before must
// not block the name), and compares exactly: no folding of case, no leading "/".
//
// What the code is expected to offer (container_usage.go, today a stub):
//
//	// NameTaken reports whether a container, stopped ones included, has exactly this
//	// name. known is false for a usage never read. An empty name is (false, true). The
//	// short-ID stand-in of a container without a name never matches.
//	func (u ContainerUsage) NameTaken(name string) (taken, known bool)
//
// Same shapes as the OC-25 tests (usageOf, strict in-process runner, both engines): the
// Name of docker's inspect starts with "/" and podman's does not, and the answer is the
// same on both. No test here reaches an engine and none calls t.Parallel.

func nameCtr(n int, name, state string) usageCtr {
	return usageCtr{id: usageID(n), name: name, state: state, image: usageImg, networks: json.RawMessage(`{}`)}
}

func TestNameTakenReadsEveryContainerStoppedOnesIncluded(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		u, _, err := usageOf(t, shape, []usageCtr{
			nameCtr(1, "web", "running"),
			nameCtr(2, "db", "exited"),
			nameCtr(3, "made", "created"),
			nameCtr(4, "stuck", "dead"),
			nameCtr(5, "a.b_c-1", "running"),
		})
		if err != nil {
			t.Fatalf("ListContainerUsage() error = %v", err)
		}
		for _, name := range []string{"web", "db", "made", "stuck", "a.b_c-1"} {
			if taken, known := u.NameTaken(name); !taken || !known {
				t.Errorf("NameTaken(%q) = (%v, %v), want (true, true)", name, taken, known)
			}
		}
		for _, name := range []string{"free", "we", "webb", "d"} {
			if taken, known := u.NameTaken(name); taken || !known {
				t.Errorf("NameTaken(%q) = (%v, %v), want (false, true): only an exact name is taken", name, taken, known)
			}
		}
	})
}

// H1: the comparison is exact. If an engine folds the case, the launch it then
// refuses is explained by the classification of its own refusal (criterion 3).
func TestNameTakenIsExact(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		u, _, err := usageOf(t, shape, []usageCtr{nameCtr(1, "web", "running")})
		if err != nil {
			t.Fatalf("ListContainerUsage() error = %v", err)
		}
		for _, name := range []string{"Web", "WEB", "/web", "web ", " web"} {
			if taken, known := u.NameTaken(name); taken || !known {
				t.Errorf("NameTaken(%q) = (%v, %v), want (false, true)", name, taken, known)
			}
		}
	})
}

// No name typed: the engine makes one up, so nothing is asked of it. Not "unknown":
// the usage was read.
func TestNameTakenOfAnEmptyNameIsFreeAndKnown(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		u, _, err := usageOf(t, shape, []usageCtr{nameCtr(1, "web", "running")})
		if err != nil {
			t.Fatalf("ListContainerUsage() error = %v", err)
		}
		if taken, known := u.NameTaken(""); taken || !known {
			t.Errorf("NameTaken(\"\") = (%v, %v), want (false, true)", taken, known)
		}
	})
}

// A container with no name is listed under its short ID by the usage (OC-25), which is
// not a name: a launch asking for that word is not refused by the engine for it.
func TestNameTakenNeverMatchesTheShortIDStandIn(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		u, _, err := usageOf(t, shape, []usageCtr{nameCtr(1, "", "running"), nameCtr(2, "web", "running")})
		if err != nil {
			t.Fatalf("ListContainerUsage() error = %v", err)
		}
		standIn := usageID(1)[:12]
		if names, known := u.VolumeUsers("anything"); !known || len(names) != 0 {
			t.Fatalf("setup: the usage is not read: %v, %v", names, known)
		}
		if taken, known := u.NameTaken(standIn); taken || !known {
			t.Errorf("NameTaken(%q) = (%v, %v), want (false, true): the short ID is the stand-in for a missing name", standIn, taken, known)
		}
		if taken, known := u.NameTaken("web"); !taken || !known {
			t.Errorf("NameTaken(\"web\") = (%v, %v), want (true, true)", taken, known)
		}
	})
}

// A usage nobody read, or one that failed, is "could not tell", never "free": the
// launch then lets the engine decide.
func TestNameTakenOfAUsageNeverReadIsUnknown(t *testing.T) {
	var zero ContainerUsage
	if taken, known := zero.NameTaken("web"); taken || known {
		t.Errorf("zero.NameTaken(\"web\") = (%v, %v), want (false, false)", taken, known)
	}
	if taken, known := zero.NameTaken(""); taken || known {
		t.Errorf("zero.NameTaken(\"\") = (%v, %v), want (false, false): a usage never read says nothing, not even for an empty name", taken, known)
	}
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		e := &usageEngine{t: t, psErr: errUnexpectedArgv}
		e.install(t, shape.Name)
		failed, err := ListContainerUsage()
		if err == nil {
			t.Fatal("ListContainerUsage() error = nil, want the ps failure")
		}
		if taken, known := failed.NameTaken("web"); taken || known {
			t.Errorf("NameTaken on the usage returned with an error = (%v, %v), want (false, false)", taken, known)
		}
	})
}

// The names are read whatever else of the inspect cannot be: an image or a network
// that could not be read makes ImageUsers or NetworkUsers unknown (OC-25), but the
// name of the container is still its name.
func TestNameTakenDoesNotDependOnTheImageOrTheNetworksOfAnyContainer(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		odd := usageCtr{id: usageID(1), name: "web", state: "running", image: nil} // Image null, Networks null
		u, _, err := usageOf(t, shape, []usageCtr{odd, nameCtr(2, "db", "running")})
		if err != nil {
			t.Fatalf("ListContainerUsage() error = %v", err)
		}
		if _, known := u.ImageUsers(usageImg); known {
			t.Fatal("setup: the image of a container is supposed to be unreadable here")
		}
		if taken, known := u.NameTaken("web"); !taken || !known {
			t.Errorf("NameTaken(\"web\") = (%v, %v), want (true, true)", taken, known)
		}
		if taken, known := u.NameTaken("free"); taken || !known {
			t.Errorf("NameTaken(\"free\") = (%v, %v), want (false, true)", taken, known)
		}
	})
}

// NameTaken answers from what was read: it asks the engine nothing.
func TestNameTakenCallsNoEngine(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		u, e, err := usageOf(t, shape, []usageCtr{nameCtr(1, "web", "running")})
		if err != nil {
			t.Fatalf("ListContainerUsage() error = %v", err)
		}
		before := len(e.calls)
		_, _ = u.NameTaken("web")
		_, _ = u.NameTaken("free")
		if len(e.calls) != before {
			t.Errorf("NameTaken started the engine: %d calls after the read, want %d", len(e.calls), before)
		}
	})
}
