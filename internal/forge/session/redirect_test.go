package session

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/forge"
)

// The token of a context must not leave the origin it was configured for
// (DEVDESK-1075).

const redirectToken = "s3cr3t-token"

const userJSON = `{"id":9,"username":"ada","login":"ada","name":"Ada","sha":"abc"}`

type hit struct {
	method, path, token, body string
}

type recorder struct {
	mu   sync.Mutex
	hits []hit
}

func (rec *recorder) record(r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	token := r.Header.Get("PRIVATE-TOKEN")
	if token == "" {
		token = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	rec.hits = append(rec.hits, hit{r.Method, r.URL.Path, token, string(body)})
}

func (rec *recorder) all() []hit {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return slices.Clone(rec.hits)
}

// recordingForge is a fake API that records what it receives before answering.
func recordingForge(t *testing.T, handler http.HandlerFunc) (*fakeForge, *recorder) {
	t.Helper()
	rec := &recorder{}
	return newFakeForge(t, func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		handler(w, r)
	}), rec
}

func answerUser(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(userJSON)) }

func redirectTo(target string, status int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target+r.URL.Path, status) }
}

func backendFor(t *testing.T, forgeType, url string) forge.Forge {
	t.Helper()
	backend, err := Backend(forgeType, url, redirectToken)
	if err != nil {
		t.Fatalf("Backend(%q): %v", forgeType, err)
	}
	return backend
}

func assertRefused(t *testing.T, err, want error, foreign string) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Errorf("err = %v, want %v", err, want)
	}
	if err == nil {
		return
	}
	for _, secret := range []string{redirectToken, foreign, strings.SplitN(foreign, "://", 2)[1]} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("the error text holds %q: %v", secret, err)
		}
	}
}

func TestARedirectToAnotherOriginIsNotFollowed(t *testing.T) {
	targets := []struct {
		name string
		new  func(http.Handler) *httptest.Server
	}{
		{"another port", httptest.NewServer},
		{"another scheme", httptest.NewTLSServer},
	}
	for _, forgeType := range config.ForgeTypes() {
		for _, target := range targets {
			t.Run(forgeType+"/"+target.name, func(t *testing.T) {
				rec := &recorder{}
				b := target.new(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					rec.record(r)
					w.Header().Set("Content-Type", "application/json")
					answerUser(w, r)
				}))
				t.Cleanup(b.Close)
				a, aRec := recordingForge(t, redirectTo(b.URL, http.StatusFound))

				_, err := backendFor(t, forgeType, a.server.URL).CurrentUser(context.Background())

				for _, h := range rec.all() {
					t.Errorf("the other origin received %s %s, token sent: %v", h.method, h.path, h.token == redirectToken)
				}
				assertRefused(t, err, forge.ErrRedirected, b.URL)
				if n := len(aRec.all()); n != 1 {
					t.Errorf("the forge was asked %d times, want 1", n)
				}
			})
		}
	}
}

func TestASecondHopToAnotherOriginIsNotFollowed(t *testing.T) {
	for _, forgeType := range config.ForgeTypes() {
		t.Run(forgeType, func(t *testing.T) {
			b, bRec := recordingForge(t, answerUser)
			a, aRec := recordingForge(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/hop" {
					http.Redirect(w, r, b.server.URL+"/user", http.StatusFound)
					return
				}
				http.Redirect(w, r, "/hop", http.StatusFound)
			})

			_, err := backendFor(t, forgeType, a.server.URL).CurrentUser(context.Background())

			for _, h := range bRec.all() {
				t.Errorf("the other origin received %s %s, token sent: %v", h.method, h.path, h.token == redirectToken)
			}
			assertRefused(t, err, forge.ErrRedirected, b.server.URL)
			if n := len(aRec.all()); n != 2 {
				t.Errorf("the forge was asked %d times, want 2", n)
			}
		})
	}
}

func TestARedirectOnTheSameOriginKeepsTheToken(t *testing.T) {
	for _, forgeType := range config.ForgeTypes() {
		t.Run(forgeType, func(t *testing.T) {
			a, rec := recordingForge(t, func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasPrefix(r.URL.Path, "/moved/") {
					http.Redirect(w, r, "/moved"+r.URL.Path, http.StatusMovedPermanently)
					return
				}
				answerUser(w, r)
			})

			user, err := backendFor(t, forgeType, a.server.URL).CurrentUser(context.Background())
			if err != nil || user.Username != "ada" {
				t.Fatalf("CurrentUser = (%+v, %v)", user, err)
			}
			hits := rec.all()
			if len(hits) != 2 || hits[1].token != redirectToken {
				t.Errorf("requests = %d, want 2 with the token on the second", len(hits))
			}
		})
	}
}

func TestARedirectedDeletionIsNotReportedAsDone(t *testing.T) {
	ids := map[string]string{config.ForgeGitHub: "ada/repo", config.ForgeGitLab: "7"}
	for _, forgeType := range config.ForgeTypes() {
		t.Run(forgeType, func(t *testing.T) {
			a, rec := recordingForge(t, func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasPrefix(r.URL.Path, "/moved/") {
					http.Redirect(w, r, "/moved"+r.URL.Path, http.StatusMovedPermanently)
					return
				}
				answerUser(w, r)
			})

			err := backendFor(t, forgeType, a.server.URL).DeleteRepository(context.Background(),
				forge.Repository{ID: ids[forgeType], Path: "ada/repo"}, false)

			assertRefused(t, err, forge.ErrRedirectedChange, a.server.URL)
			if hits := rec.all(); len(hits) != 1 || hits[0].method != http.MethodDelete {
				for _, h := range hits {
					t.Logf("received %s %s", h.method, h.path)
				}
				t.Errorf("requests = %d, want the DELETE only", len(hits))
			}
		})
	}
}

func TestAWriteRedirectedWith307KeepsItsBody(t *testing.T) {
	ids := map[string]string{config.ForgeGitHub: "ada/repo", config.ForgeGitLab: "7"}
	for _, forgeType := range config.ForgeTypes() {
		t.Run(forgeType, func(t *testing.T) {
			a, rec := recordingForge(t, func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasPrefix(r.URL.Path, "/moved/") {
					http.Redirect(w, r, "/moved"+r.URL.Path, http.StatusTemporaryRedirect)
					return
				}
				// A commit's id is a string where a user's is a number.
				_, _ = w.Write([]byte(`{"id":"abc","sha":"abc"}`))
			})

			err := backendFor(t, forgeType, a.server.URL).InitialCommit(context.Background(), ids[forgeType],
				[]forge.FileChange{{Action: forge.FileCreate, Path: "README.md", Content: []byte("hello")}})
			if err != nil {
				t.Fatalf("InitialCommit: %v", err)
			}
			hits := rec.all()
			if len(hits) < 2 {
				t.Fatalf("requests = %d, want the write and its repeat", len(hits))
			}
			sent, followed := hits[0], hits[1]
			if followed.method != http.MethodPost || followed.path != "/moved"+sent.path ||
				sent.body == "" || followed.body != sent.body || followed.token != redirectToken {
				t.Errorf("followed %s %s (same body: %v, token: %v)", followed.method, followed.path,
					followed.body == sent.body, followed.token == redirectToken)
			}
		})
	}
}
