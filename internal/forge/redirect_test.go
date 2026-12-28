package forge_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/forge"
	"github.com/anthnel/devdesk/internal/sameorigin"
)

// errForge answers every method that can fail with one error.
type errForge struct{ err error }

func (s errForge) Shape() forge.Shape { return forge.Shape{Name: "stub"} }
func (s errForge) CurrentUser(context.Context) (forge.User, error) {
	return forge.User{Username: "ada"}, s.err
}
func (s errForge) RootNamespaces(context.Context, forge.BrowseOptions) ([]forge.Namespace, error) {
	return nil, s.err
}
func (s errForge) Children(context.Context, string, forge.BrowseOptions) (forge.Children, error) {
	return forge.Children{}, s.err
}
func (s errForge) CreateNamespace(context.Context, forge.NewNamespace) (forge.Namespace, error) {
	return forge.Namespace{}, s.err
}
func (s errForge) CreateRepository(context.Context, forge.NewRepository) (forge.Repository, error) {
	return forge.Repository{}, s.err
}
func (s errForge) InitialCommit(context.Context, string, []forge.FileChange) error { return s.err }
func (s errForge) DeleteNamespace(context.Context, forge.Namespace, bool) error    { return s.err }
func (s errForge) DeleteRepository(context.Context, forge.Repository, bool) error  { return s.err }
func (s errForge) DashboardStats(context.Context, forge.User) (forge.DashboardStats, error) {
	return forge.DashboardStats{}, s.err
}
func (s errForge) CloneURL(forge.Repository, forge.CloneMethod) string { return "clone" }
func (s errForge) MergedCIConfig(context.Context, string, string) (string, error) {
	return "", s.err
}
func (s errForge) ChangeRequestsURL() string           { return "changes" }
func (s errForge) AssignedIssuesURL(forge.User) string { return "issues" }

// errorsOfEveryMethod calls, on the guarded forge, every method of forge.Forge
// that returns an error, so a method added to the interface is covered without
// this test being edited.
func errorsOfEveryMethod(t *testing.T, inner error) map[string]error {
	t.Helper()
	guarded := reflect.ValueOf(forge.GuardRedirects(errForge{err: inner}))
	iface := reflect.TypeOf((*forge.Forge)(nil)).Elem()
	errorType := reflect.TypeOf((*error)(nil)).Elem()

	got := map[string]error{}
	for i := range iface.NumMethod() {
		method := iface.Method(i)
		last := method.Type.NumOut() - 1
		if last < 0 || method.Type.Out(last) != errorType {
			continue
		}
		args := make([]reflect.Value, method.Type.NumIn())
		for j := range args {
			if j == 0 && method.Type.In(j) == reflect.TypeOf((*context.Context)(nil)).Elem() {
				args[j] = reflect.ValueOf(context.Background())
				continue
			}
			args[j] = reflect.Zero(method.Type.In(j))
		}
		out := guarded.MethodByName(method.Name).Call(args)
		err, _ := out[last].Interface().(error)
		got[method.Name] = err
	}
	if len(got) == 0 {
		t.Fatal("no method was called")
	}
	return got
}

func TestGuardRedirectsReplacesARefusalInEveryMethod(t *testing.T) {
	const address = "http://elsewhere.test/api"
	tests := []struct {
		name   string
		change bool
		want   error
		cause  string
	}{
		{"redirect", false, forge.ErrRedirected, forge.RedirectedCause},
		{"redirected change", true, forge.ErrRedirectedChange, forge.RedirectedChangeCause},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// As the SDKs hand it back: a *url.Error that names the address,
			// wrapped by the backend.
			inner := fmt.Errorf("listing %s: %w", address, &url.Error{
				Op: "Get", URL: address, Err: &sameorigin.RefusedError{Change: tt.change},
			})
			for method, err := range errorsOfEveryMethod(t, inner) {
				if err != tt.want { //nolint:errorlint // the bare sentinel is the contract
					t.Errorf("%s: err = %v, want the bare sentinel %v", method, err, tt.want)
					continue
				}
				if msg := err.Error(); !strings.Contains(msg, tt.cause) || strings.Contains(msg, "elsewhere") {
					t.Errorf("%s: message = %q", method, msg)
				}
			}
		})
	}
}

func TestGuardRedirectsLeavesEverythingElse(t *testing.T) {
	other := errors.New("boom")
	for _, inner := range []error{other, nil} {
		for method, err := range errorsOfEveryMethod(t, inner) {
			if err != inner { //nolint:errorlint // unchanged means identical
				t.Errorf("%s: err = %v, want %v untouched", method, err, inner)
			}
		}
	}

	guarded := forge.GuardRedirects(errForge{})
	user, err := guarded.CurrentUser(context.Background())
	if err != nil || user.Username != "ada" {
		t.Errorf("CurrentUser = (%+v, %v)", user, err)
	}
	if guarded.Shape().Name != "stub" ||
		guarded.CloneURL(forge.Repository{}, forge.CloneHTTPS) != "clone" ||
		guarded.ChangeRequestsURL() != "changes" ||
		guarded.AssignedIssuesURL(forge.User{}) != "issues" {
		t.Error("a method without an error was not delegated")
	}
}

func TestRedirectCauses(t *testing.T) {
	const want = "the forge redirected this request to another address: set the context's forge URL to its final address"
	const wantChange = "the forge redirected this change and DevDesk did not repeat it: refresh and try again"
	if forge.RedirectedCause != want {
		t.Errorf("RedirectedCause = %q", forge.RedirectedCause)
	}
	if forge.RedirectedChangeCause != wantChange {
		t.Errorf("RedirectedChangeCause = %q", forge.RedirectedChangeCause)
	}
}
