package cluster

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// OC-90, criterion 3: DevDesk never opens, lists or follows a registry directory.
func TestRegistryDirSourcesOnlyLstat(t *testing.T) {
	forbidden := regexp.MustCompile(`\bos\.(Open|OpenFile|OpenRoot|ReadFile|ReadDir|Stat|Readlink|DirFS)\b|\bfilepath\.(Walk|WalkDir|EvalSymlinks|Glob)\b`)
	files, err := filepath.Glob("registry_dir*.go")
	if err != nil {
		t.Fatal(err)
	}
	read := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		read++
		if m := forbidden.FindString(string(src)); m != "" {
			t.Errorf("%s uses %s", f, m)
		}
	}
	if read == 0 {
		t.Error("no registry_dir*.go source: the guard reads nothing")
	}
}
