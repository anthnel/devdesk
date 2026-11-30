package jobs

import (
	"os"
	"strings"
	"testing"
)

func readSource(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// containsLine reports whether a comment line of the source starts, after its marker, with word:
// the lines of the D7 table are "//\tprovision  no  ...".
func containsLine(src, word string) bool {
	for _, line := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "//"))
		if strings.HasPrefix(trimmed, word+" ") && strings.Contains(trimmed, "OC-64") {
			return true
		}
	}
	return false
}
