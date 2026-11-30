package cluster_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/cluster/clustertest"
	"github.com/anthnel/devdesk/internal/engine"
)

// OC-59b1, step 1.2 (DEVDESK-970, plan decisions D7, D10): cluster.Env gains Configured and the
// package gains ClassEngineNotSupported, ErrEngineNotSupported and MsgEngineNotSupported.
//
// These tests name the new class by its VALUE (ClassTimeout + 1, plan section 4.1: "the class
// constants are added after ClassTimeout, stable values") and Env.Configured by reflection, so the
// package compiles before the production change and they fail by assertion. Once the symbols exist
// the coder may, if he wants, replace the two helpers below by the symbols; the assertions stay.
const classEngineNotSupported = cluster.ClassTimeout + 1

// msgEngineNotSupported is the sentence of plan section 4.1, written out so a change of the
// constant is a visible change of this test (Q4: the techwriter validates the wording).
const msgEngineNotSupported = "The configured container engine cannot be used for clusters — set app.container_engine to docker or podman"

func TestTheExistingClassesKeepTheirValues(t *testing.T) {
	for want, c := range []cluster.Class{
		cluster.ClassUnknown, cluster.ClassToolNotFound, cluster.ClassEngineUnavailable, cluster.ClassRootlessDelegation,
		cluster.ClassNameTaken, cluster.ClassPortTaken, cluster.ClassImagePull, cluster.ClassTimeout,
	} {
		if int(c) != want {
			t.Errorf("class %q has the value %d, want %d: values are stable, new classes go after ClassTimeout", c, int(c), want)
		}
	}
	if int(classEngineNotSupported) != 8 {
		t.Errorf("the first new class has the value %d, want 8", int(classEngineNotSupported))
	}
}

func TestEngineNotSupportedHasItsLogWords(t *testing.T) {
	if got := classEngineNotSupported.String(); got != "engine not supported" {
		t.Errorf("String() = %q, want %q", got, "engine not supported")
	}
	e := cluster.NewError(classEngineNotSupported, cluster.OpList, cluster.Name{}, "", nil)
	if got, want := e.Error(), "cluster list failed: engine not supported"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

func TestEngineNotSupportedHasItsSentence(t *testing.T) {
	dev := mustName(t, "dev")
	for _, name := range []cluster.Name{{}, dev} {
		e := cluster.NewError(classEngineNotSupported, cluster.OpCreate, name, "the tool said something", nil)
		if got := e.UserMessage(); got != msgEngineNotSupported {
			t.Errorf("UserMessage() with name %q = %q, want %q", name, got, msgEngineNotSupported)
		}
		if got := cluster.UserMessage(errors.Join(errors.New("opening"), e)); got != msgEngineNotSupported {
			t.Errorf("UserMessage(wrapped) = %q, want %q", got, msgEngineNotSupported)
		}
		if got := cluster.ClassOf(e); got != classEngineNotSupported {
			t.Errorf("ClassOf = %d, want %d", int(got), int(classEngineNotSupported))
		}
	}
}

// The sentence is a fixed one of the package guarded by G10: it names an engine on purpose (it
// tells the user what to write) and never the cluster tool.
func TestEngineNotSupportedNamesNoToolAndTheCauseStaysInTheLog(t *testing.T) {
	e := cluster.NewError(classEngineNotSupported, cluster.OpList, cluster.Name{}, "/opt/bin/podman-wrapper: not a supported engine", nil)
	for name, text := range map[string]string{"Error()": e.Error(), "UserMessage()": e.UserMessage(), "String()": classEngineNotSupported.String()} {
		if text == "" || toolWord.MatchString(text) {
			t.Errorf("%s = %q is empty or names the tool", name, text)
		}
	}
	if e.UserMessage() != msgEngineNotSupported {
		t.Errorf("UserMessage() = %q, want the fixed sentence", e.UserMessage())
	}
	if got := e.LogText(); got != e.Error()+": /opt/bin/podman-wrapper: not a supported engine" {
		t.Errorf("LogText() = %q, want Error() plus the cause", got)
	}
}

// Env carries the value of app.container_engine as written (plan D7): the router passes it,
// Open hands it intact to the opener.
func TestEnvCarriesTheConfiguredEngineAsWritten(t *testing.T) {
	field, ok := reflect.TypeOf(cluster.Env{}).FieldByName("Configured")
	if !ok || field.Type.Kind() != reflect.String {
		t.Fatalf("cluster.Env has no string field Configured (found %v): D7 adds it", ok)
	}
	if reflect.TypeOf(cluster.Env{}).Field(0).Name != "Engine" {
		t.Errorf("the first field of Env is %q, want Engine (existing callers build Env{Engine: ...})", reflect.TypeOf(cluster.Env{}).Field(0).Name)
	}
}

func TestOpenHandsTheConfiguredEngineIntactToTheOpener(t *testing.T) {
	for _, written := range []string{"", "auto", "docker", "podman", "/opt/podman/bin/podman", "/usr/local/bin/docker.exe", " Podman "} {
		t.Run(written, func(t *testing.T) {
			fake := clustertest.New()
			var seen cluster.Env
			isolateOpeners(t, map[string]cluster.Opener{cluster.DefaultBackend: openerOf(fake, &seen)})

			env := cluster.Env{Engine: engine.Podman}
			f := reflect.ValueOf(&env).Elem().FieldByName("Configured")
			if !f.IsValid() {
				t.Fatal("cluster.Env has no field Configured")
			}
			f.SetString(written)

			if _, err := cluster.Open("", env); err != nil {
				t.Fatal(err)
			}
			got := reflect.ValueOf(seen).FieldByName("Configured")
			if !got.IsValid() || got.String() != written {
				t.Errorf("the opener received Configured %q, want %q", got, written)
			}
			if seen.Engine != engine.Podman {
				t.Errorf("the opener received Engine %q, want %q", seen.Engine, engine.Podman)
			}
		})
	}
}

// Configured is data the backend reads; Open still judges Engine alone (ErrInvalidEngine), and a
// valid Engine with any Configured is the opener's business (internal/kind decides, no I/O).
func TestOpenStillRefusesAnInvalidEngineWhateverIsConfigured(t *testing.T) {
	isolateOpeners(t, map[string]cluster.Opener{cluster.DefaultBackend: openerOf(clustertest.New(), nil)})
	env := cluster.Env{Engine: ""}
	f := reflect.ValueOf(&env).Elem().FieldByName("Configured")
	if !f.IsValid() {
		t.Fatal("cluster.Env has no field Configured")
	}
	f.SetString("podman")
	if _, err := cluster.Open("", env); !errors.Is(err, cluster.ErrInvalidEngine) {
		t.Errorf("Open with no engine = %v, want ErrInvalidEngine", err)
	}
}
