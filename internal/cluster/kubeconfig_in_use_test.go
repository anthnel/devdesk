package cluster_test

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-87c (DEVDESK-983): the class of a dedicated kubeconfig that another program holds open
// (Windows, ERROR_SHARING_VIOLATION, measured in OC-87a section 7). The class is the LAST one (the
// values of the others do not move), ErrKubeconfigInUse is matched by errors.Is for it, and there are
// three sentences: MsgKubeconfigInUseDelete, MsgKubeconfigInUseCreate and MsgKubeconfigInUse.
//
// The sentence depends on the operation: a deletion runs the tool first, so the cluster is
// already gone when the file is met; a creation removes a residue before the tool starts and
// refuses there, so nothing was created. Any other operation gets a neutral sentence. No sentence
// names the tool, an engine or a path, and the cluster name is never needed to read it.

func TestKubeconfigInUseIsTheLastClass(t *testing.T) {
	if cluster.ClassKubeconfigInUse != cluster.ClassUnsupportedCluster+1 {
		t.Errorf("ClassKubeconfigInUse = %d, want %d: new classes go last, the values of the others do not move",
			cluster.ClassKubeconfigInUse, cluster.ClassUnsupportedCluster+1)
	}
	if got := cluster.ClassKubeconfigInUse.String(); got != "kubeconfig in use" {
		t.Errorf("String() = %q, want %q", got, "kubeconfig in use")
	}
	// The words are not another class's.
	for _, c := range slices.Concat(allClasses, []cluster.Class{cluster.ClassKubeconfigUnsafe, cluster.ClassKubeconfigLeft, cluster.ClassEngineNotSupported}) {
		if c != cluster.ClassKubeconfigInUse && c.String() == cluster.ClassKubeconfigInUse.String() {
			t.Errorf("class %d has the log words of ClassKubeconfigInUse", c)
		}
	}
}

func TestKubeconfigInUseSentencePerOperation(t *testing.T) {
	dev := mustName(t, "dev")
	cases := []struct {
		name string
		op   cluster.Operation
		ref  cluster.Name
		want string
	}{
		{"a deletion", cluster.OpDelete, dev, cluster.MsgKubeconfigInUseDelete},
		{"a creation", cluster.OpCreate, dev, cluster.MsgKubeconfigInUseCreate},
		{"a deletion with no name", cluster.OpDelete, cluster.Name{}, cluster.MsgKubeconfigInUseDelete},
		{"a creation with no name", cluster.OpCreate, cluster.Name{}, cluster.MsgKubeconfigInUseCreate},
		{"an operation that is neither", cluster.OpList, cluster.Name{}, cluster.MsgKubeconfigInUse},
		{"no operation", "", cluster.Name{}, cluster.MsgKubeconfigInUse},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := cluster.NewError(cluster.ClassKubeconfigInUse, tc.op, tc.ref, "windows error 32", nil)
			if got := e.UserMessage(); got != tc.want {
				t.Errorf("UserMessage() = %q, want %q", got, tc.want)
			}
			if got := cluster.UserMessage(e); got != tc.want {
				t.Errorf("cluster.UserMessage = %q, want %q", got, tc.want)
			}
			if !errors.Is(e, cluster.ErrKubeconfigInUse) {
				t.Error("errors.Is(ErrKubeconfigInUse) = false")
			}
			for _, other := range []error{cluster.ErrKubeconfigUnsafe, cluster.ErrKubeconfigLeft, cluster.ErrNameTaken, cluster.ErrTimeout, cluster.ErrToolNotFound} {
				if errors.Is(e, other) {
					t.Errorf("errors.Is(%v) = true: the class matches its own sentinel only", other)
				}
			}
			if cluster.ClassOf(e) != cluster.ClassKubeconfigInUse {
				t.Errorf("ClassOf = %v", cluster.ClassOf(e))
			}
			if want := "cluster " + string(tc.op) + " failed: kubeconfig in use"; tc.op != "" && e.Error() != want {
				t.Errorf("Error() = %q, want %q", e.Error(), want)
			}
			// The words of the Win32 call are in the log text only.
			if strings.Contains(e.Error(), "32") || strings.Contains(e.UserMessage(), "32") {
				t.Error("the code of the call is in Error() or UserMessage(): it belongs to LogText()")
			}
			if log := e.LogText(); !strings.Contains(log, "windows error 32") {
				t.Errorf("LogText() = %q, want the cause", log)
			}
		})
	}
}

func TestKubeconfigInUseSentencesAreDistinctAndClean(t *testing.T) {
	sentences := map[string]string{
		"MsgKubeconfigInUseDelete": cluster.MsgKubeconfigInUseDelete,
		"MsgKubeconfigInUseCreate": cluster.MsgKubeconfigInUseCreate,
		"MsgKubeconfigInUse":       cluster.MsgKubeconfigInUse,
	}
	seen := map[string]string{}
	path := regexp.MustCompile(`[\\/]|[A-Za-z]:|\.yaml|~`)
	engine := regexp.MustCompile(`(?i)(docker|podman)`)
	for name, text := range sentences {
		if text == "" {
			t.Errorf("%s is empty", name)
		}
		if toolWord.MatchString(text) {
			t.Errorf("%s = %q names the tool", name, text)
		}
		if engine.MatchString(text) {
			t.Errorf("%s = %q names an engine", name, text)
		}
		if path.MatchString(text) {
			t.Errorf("%s = %q holds a path", name, text)
		}
		if other, dup := seen[text]; dup {
			t.Errorf("%s and %s say the same sentence", name, other)
		}
		seen[text] = name
	}
	// The deletion sentence says the cluster is deleted and what to do; the creation one says that
	// nothing was created. A sentence that says the opposite of what happened is a bug.
	if !strings.Contains(cluster.MsgKubeconfigInUseDelete, "deleted") || strings.Contains(cluster.MsgKubeconfigInUseDelete, "nothing was created") {
		t.Errorf("MsgKubeconfigInUseDelete = %q: a deletion has deleted the cluster and created nothing", cluster.MsgKubeconfigInUseDelete)
	}
	if !strings.Contains(cluster.MsgKubeconfigInUseCreate, "nothing was created") || strings.Contains(cluster.MsgKubeconfigInUseCreate, "deleted") {
		t.Errorf("MsgKubeconfigInUseCreate = %q: a creation that is refused before the tool starts created nothing and deleted nothing", cluster.MsgKubeconfigInUseCreate)
	}
}
