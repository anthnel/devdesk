package fakecli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// How a tool is made to start the test binary is a choice by platform and a
// fallback: both are pure, so they run on every platform and the Windows job only
// has to prove that the real file system agrees.

func TestTheInstallOrderFollowsThePlatform(t *testing.T) {
	tests := []struct {
		goos string
		want []installMethod
	}{
		{"windows", []installMethod{methodHardLink, methodCopy}},
		{"linux", []installMethod{methodSymlink, methodCopy}},
		{"darwin", []installMethod{methodSymlink, methodCopy}},
	}
	for _, tt := range tests {
		t.Run(tt.goos, func(t *testing.T) {
			got := installOrder(tt.goos)
			if !slices.Equal(got, tt.want) {
				t.Errorf("installOrder(%q) = %v, want %v", tt.goos, got, tt.want)
			}
			if got[len(got)-1] != methodCopy {
				t.Errorf("installOrder(%q) = %v: the last method must be the copy, which always applies", tt.goos, got)
			}
		})
	}
}

func TestTheFirstMethodThatWorksIsTheOneUsed(t *testing.T) {
	var tried []installMethod
	try := func(m installMethod, _, _ string) error {
		tried = append(tried, m)
		return nil
	}
	got, err := installWith([]installMethod{methodHardLink, methodCopy}, "self", "path", try)
	if err != nil || got != methodHardLink {
		t.Fatalf("installWith = %v, %v, want the hard link and no error", got, err)
	}
	if !slices.Equal(tried, []installMethod{methodHardLink}) {
		t.Errorf("tried %v, want the hard link only: the copy must not run when the link worked", tried)
	}
}

func TestACopyCoversAFailedLink(t *testing.T) {
	refused := errors.New("cross-device link")
	var tried []installMethod
	try := func(m installMethod, _, _ string) error {
		tried = append(tried, m)
		if m == methodHardLink {
			return refused
		}
		return nil
	}
	got, err := installWith([]installMethod{methodHardLink, methodCopy}, "self", "path", try)
	if err != nil || got != methodCopy {
		t.Fatalf("installWith = %v, %v, want the copy and no error", got, err)
	}
	if !slices.Equal(tried, []installMethod{methodHardLink, methodCopy}) {
		t.Errorf("tried %v, want the hard link then the copy", tried)
	}
}

func TestTheErrorIsTheLastMethodsWhenEveryOneFails(t *testing.T) {
	linkErr, copyErr := errors.New("link refused"), errors.New("disk full")
	try := func(m installMethod, _, _ string) error {
		if m == methodCopy {
			return copyErr
		}
		return linkErr
	}
	if _, err := installWith([]installMethod{methodSymlink, methodCopy}, "self", "path", try); !errors.Is(err, copyErr) {
		t.Errorf("err = %v, want the copy's error: it is the one a person can act on", err)
	}
}

func TestAToolFileHasTheExtensionTheLoaderNeeds(t *testing.T) {
	tests := []struct{ goos, name, want string }{
		{"windows", "docker", "docker.exe"},
		{"linux", "docker", "docker"},
		{"darwin", "kind", "kind"},
	}
	for _, tt := range tests {
		if got := toolFileFor(tt.goos, tt.name); got != tt.want {
			t.Errorf("toolFileFor(%q, %q) = %q, want %q", tt.goos, tt.name, got, tt.want)
		}
	}
}

func TestAToolNameIsReadFromTheProcessName(t *testing.T) {
	tests := []struct{ arg0, want string }{
		{filepath.Join("some", "dir", "docker"), "docker"},
		{filepath.Join("some", "dir", "docker.exe"), "docker"},
		{filepath.Join("some", "dir", "docker.EXE"), "docker"},
		{"kind.Exe", "kind"},
		{"fakecli.test", "fakecli.test"},
		{".exe", ".exe"},
	}
	for _, tt := range tests {
		if got := toolName(tt.arg0); got != tt.want {
			t.Errorf("toolName(%q) = %q, want %q", tt.arg0, got, tt.want)
		}
	}
}

// The real file system, on whatever platform runs the suite: the file link makes
// holds the bytes of the test binary and an existing path is never overwritten.
func TestLinkMakesAFileHoldingTheTestBinary(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), toolFile("docker"))
	if err := link(self, path); err != nil {
		t.Fatalf("link: %v", err)
	}
	want, err := os.Stat(self)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.Stat(path)
	if err != nil {
		t.Fatalf("the installed tool is missing: %v", err)
	}
	if got.Size() != want.Size() {
		t.Errorf("the installed tool is %d bytes, the test binary %d: it must be the same file or a whole copy", got.Size(), want.Size())
	}
	if err := link(self, path); !errors.Is(err, fs.ErrExist) {
		t.Errorf("a second link at the same path = %v, want fs.ErrExist: an installed tool is never overwritten", err)
	}
}
