package gitaudit

import (
	"strings"
	"testing"
)

// Whatever git prints (and a hostile repository decides much of it), the listing parses
// without a panic, and no key leaves the package in a form that holds anything but a
// name's own characters and the placeholder.
func FuzzListing(f *testing.F) {
	f.Add("local\x00file:.git/config\x00core.bare\nfalse\x00")
	f.Add("local\x00file:.git/config\x00core.fsmonitor\x00")
	f.Add("local\x00file:.git/../x\x00merge.a.b.driver\nx\ny\x00")
	f.Add("")
	f.Add("\x00\x00\x00")
	f.Fuzz(func(t *testing.T, out string) {
		items, err := parseListing(out)
		if err != nil {
			return
		}
		v := judge("/nonexistent-repo", items)
		for _, fd := range v.Findings {
			for _, r := range fd.Key {
				ok := r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune(".-<>", r)
				if !ok {
					t.Fatalf("key %q holds %q", fd.Key, r)
				}
			}
			if strings.ContainsAny(fd.Message(), "\x00\x1b\n") {
				t.Fatalf("message %q holds a control character", fd.Message())
			}
		}
		if v.Entries != v.Safe+v.Neutralized+v.Refused+v.Unknown {
			t.Fatalf("counts do not add up: %+v", v)
		}
	})
}
