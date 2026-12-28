package template

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/git"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

func byPath(files []File) map[string]File {
	m := make(map[string]File, len(files))
	for _, f := range files {
		m[f.Path] = f
	}
	return m
}

// TestFetchLocalKeepsBinariesAndTheExecuteBit is the whole point of carrying
// bytes and a mode: a wrapper jar and mvnw must reach the new repository as
// they were committed.
func TestFetchLocalKeepsBinariesAndTheExecuteBit(t *testing.T) {
	r := gitrepo.Empty(t)
	dir := r.Root
	binary := []byte{0x00, 0xff, 0xfe, 0x80, 'P', 'K'}
	r.WriteFile("wrapper.jar", string(binary))
	r.WriteFile("mvnw", "#!/bin/sh\n")
	r.Git("add", "wrapper.jar")
	// --chmod rather than os.Chmod: the mode git records must not depend on the
	// filesystem the test happens to run on (Windows has no execute bit).
	r.Git("add", "--chmod=+x", "mvnw")
	r.Git("commit", "--quiet", "-m", "init")

	files, err := Fetch(context.Background(), Source{Kind: KindLocal, Path: dir}, Credentials{})
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	got := byPath(files)

	if !bytes.Equal(got["wrapper.jar"].Content, binary) || got["wrapper.jar"].Executable {
		t.Errorf("wrapper.jar = %+v, want the bytes intact and no execute bit", got["wrapper.jar"])
	}
	if !got["mvnw"].Executable {
		t.Errorf("mvnw = %+v, want the execute bit", got["mvnw"])
	}
}

func TestFetchRefusesAnInvalidSource(t *testing.T) {
	_, err := Fetch(context.Background(), Source{Kind: KindGit, URL: "ext::sh -c id"}, Credentials{})
	if err == nil {
		t.Fatal("Fetch() ran an ext:: transport")
	}
}

// fakeRegistry serves one template: a manifest with one layer and the layer.
func fakeRegistry(t *testing.T, wantUser string) *httptest.Server {
	t.Helper()

	var layer bytes.Buffer
	gz := gzip.NewWriter(&layer)
	tw := tar.NewWriter(gz)
	for _, f := range []struct {
		name, body string
		mode       int64
	}{{"README.md", "hello\n", 0o644}, {"gradlew", "#!/bin/sh\n", 0o755}} {
		_ = tw.WriteHeader(&tar.Header{Name: f.name, Mode: f.mode, Size: int64(len(f.body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write([]byte(f.body))
	}
	_ = tw.Close()
	_ = gz.Close()
	// The registry names the digest of the layer it serves: the client checks
	// the blob against it.
	sum := sha256.Sum256(layer.Bytes())
	digest := "sha256:" + hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, _, _ := r.BasicAuth(); user != wantUser {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case strings.Contains(r.URL.Path, "/manifests/"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"layers": []map[string]string{{"mediaType": "application/vnd.oci.image.layer.v1.tar+gzip", "digest": digest}},
			})
		case strings.Contains(r.URL.Path, "/blobs/"):
			_, _ = w.Write(layer.Bytes())
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestFetchOCI(t *testing.T) {
	srv := fakeRegistry(t, "ada")

	files, err := Fetch(context.Background(),
		Source{Kind: KindOCI, URL: srv.URL, Path: "group/templates/lib", Ref: "v1"},
		Credentials{Username: "ada", Password: "secret"})
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	got := byPath(files)
	if string(got["README.md"].Content) != "hello\n" || got["README.md"].Executable {
		t.Errorf("README.md = %+v", got["README.md"])
	}
	if !got["gradlew"].Executable {
		t.Errorf("gradlew lost its execute bit: %+v", got["gradlew"])
	}
}

func TestFetchOCIReportsARefusedLogin(t *testing.T) {
	srv := fakeRegistry(t, "ada")

	_, err := Fetch(context.Background(),
		Source{Kind: KindOCI, URL: srv.URL, Path: "group/templates/lib", Ref: "v1"}, Credentials{})
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("Fetch() error = %v, want the registry's 401", err)
	}
}

func TestFetchStopsOnACancelledContext(t *testing.T) {
	srv := fakeRegistry(t, "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := Fetch(ctx, Source{Kind: KindOCI, URL: srv.URL, Path: "a/b", Ref: "v1"}, Credentials{})
	if err == nil {
		t.Fatal("Fetch() ignored a cancelled context")
	}
}

func TestALimitIsRefusedNamingWhatIsTooBig(t *testing.T) {
	many := make([]File, MaxFiles+1)
	if err := checkLimits(many); err == nil || !strings.Contains(err.Error(), "501 files") {
		t.Errorf("checkLimits(%d files) = %v, want the count named", len(many), err)
	}
	if err := checkLimits(many[:MaxFiles]); err != nil {
		t.Errorf("checkLimits(exactly %d files) = %v, want it accepted", MaxFiles, err)
	}

	big := []File{
		{Path: "small.txt", Content: make([]byte, 10)},
		{Path: "dist/bundle.js", Content: make([]byte, MaxBytes)},
	}
	err := checkLimits(big)
	if err == nil || !strings.Contains(err.Error(), "dist/bundle.js") {
		t.Errorf("checkLimits(over the size) = %v, want the largest file named", err)
	}
	if err := checkLimits([]File{{Path: "ok", Content: make([]byte, MaxBytes)}}); err != nil {
		t.Errorf("checkLimits(exactly %d bytes) = %v, want it accepted", MaxBytes, err)
	}
}

// A link is refused, and the message says what to do rather than only what was
// found.
func TestReadArchiveExplainsALink(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	_ = tw.WriteHeader(&tar.Header{Name: "docs", Linkname: "../x", Typeflag: tar.TypeSymlink})
	_ = tw.Close()

	_, err := readArchive(buf.Bytes())
	if err == nil || !strings.Contains(err.Error(), "docs") || !strings.Contains(err.Error(), "replace it with a regular file") {
		t.Fatalf("readArchive() error = %v, want the entry and what to do", err)
	}
}

// The limits hold while the archive is being read, not after it is in memory.
func TestReadArchiveStopsPastTheLimits(t *testing.T) {
	big := archiveOf(t, 1, MaxBytes+1)
	if _, err := readArchive(big); !errors.Is(err, errTooLarge) {
		t.Errorf("readArchive(too many bytes) error = %v, want errTooLarge", err)
	}
	many := archiveOf(t, MaxFiles+1, 1)
	if _, err := readArchive(many); !errors.Is(err, errTooLarge) {
		t.Errorf("readArchive(too many files) error = %v, want errTooLarge", err)
	}
	ok := archiveOf(t, MaxFiles, 1)
	if _, err := readArchive(ok); err != nil {
		t.Errorf("readArchive(at the limits) error = %v", err)
	}
}

func archiveOf(t *testing.T, files, size int) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	body := bytes.Repeat([]byte("x"), size)
	for i := 0; i < files; i++ {
		if err := tw.WriteHeader(&tar.Header{Name: fmt.Sprintf("f%d", i), Mode: 0o644, Size: int64(size), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	_ = tw.Close()
	return buf.Bytes()
}

// DEVDESK-412 final audit: the error of a git fetch names the source without the
// password of its URL.
func TestFetchGitErrorNamesTheSourceWithoutItsPassword(t *testing.T) {
	gitrepo.ScratchTemp(t) // the throwaway repository of a remote fetch is made in the temporary directory
	src := Source{Kind: KindGit, URL: "https://alice:S3CRETPW@127.0.0.1:1/x.git", Ref: "main"}

	_, err := fetch(context.Background(), src, Credentials{})

	if err == nil {
		t.Fatal("err = nil, want a failure")
	}
	if want := "fetching https://alice:xxxxx@127.0.0.1:1/x.git: "; !strings.HasPrefix(err.Error(), want) {
		t.Errorf("error %q does not start with %q", err, want)
	}
}

// A git URL in an error: a password is masked, and so is a user name alone on
// http(s), where it is a token (https://TOKEN@github.com/...). A public user
// name on ssh and the scp form are kept: they say which account, not a secret.
func TestRedactGitURL(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"https user and password", "https://user:pw@host/x.git", "https://user:xxxxx@host/x.git"},
		{"https token as user name", "https://TOKEN@host/x.git", "https://xxxxx@host/x.git"},
		{"http token as user name", "http://TOKEN@host:8080/x.git", "http://xxxxx@host:8080/x.git"},
		{"https without userinfo", "https://host/org/x.git", "https://host/org/x.git"},
		{"ssh user and password", "ssh://git:pw@host/x", "ssh://git:xxxxx@host/x"},
		{"ssh public user", "ssh://git@host/x", "ssh://git@host/x"},
		{"git protocol user", "git://git@host/x.git", "git://git@host/x.git"},
		{"scp form", "git@host:org/x.git", "git@host:org/x.git"},
		{"unreadable", "https://TOKEN@host/%zz", "<invalid URL>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := redactGitURL(tc.in); got != tc.want {
				t.Errorf("redactGitURL(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// DEVDESK-1031: a template whose forge redirects its URL while the token goes with it fails with the fixed cause
// alone: the URL is not repeated (nor a query it may hold), and the caller can tell it (git.ForgeRedirected). Without a
// token git follows the redirect (the control).
func TestFetchOfATemplateTheForgeRedirectsSaysWhatToDo(t *testing.T) {
	gitrepo.ScratchTemp(t)
	bare := gitrepo.Bare(t)
	backend := gitrepo.HTTPHandler(t, bare)
	name := filepath.Base(bare.Root)
	short := "/" + strings.TrimSuffix(name, ".git") + "/"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rest, ok := strings.CutPrefix(r.URL.Path, short); ok {
			http.Redirect(w, r, "/"+name+"/"+rest+"?"+r.URL.RawQuery, http.StatusMovedPermanently)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	src := Source{Kind: KindGit, URL: srv.URL + strings.TrimSuffix(short, "/")}

	if _, err := Fetch(context.Background(), src, Credentials{}); err != nil {
		t.Fatalf("the fetch without a token through the redirect failed (%v): the control is dead", err)
	}
	_, err := Fetch(context.Background(), src, Credentials{Token: "glpat-canary"})
	if !git.ForgeRedirected(err) {
		t.Fatalf("ForgeRedirected(%v) is false", err)
	}
	if err.Error() != git.RedirectedCause {
		t.Errorf("the error reads %q, want the fixed cause alone", err)
	}
}
