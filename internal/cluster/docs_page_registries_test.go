package cluster

import (
	"os"
	"strings"
	"testing"
)

const registriesDocsPage = "../../docs-site/docs/reference/clusters.md"

// OC-90 (DEVDESK-993): the user page names the fields, says that the proxy is not changed (criterion 5)
// and quotes the sentences the form says.
func TestTheDocsPageDescribesRegistries(t *testing.T) {
	raw, err := os.ReadFile(registriesDocsPage)
	if err != nil {
		t.Fatal(err)
	}
	page := string(raw)
	want := []string{
		"registries:", "config_dir", "read-only",
		"**add your mirror or registry to `NO_PROXY` yourself**",
		"does not exclude the hosts of `registries`",
		ReasonProfileConfigDirColon, ReasonRegistryDirMissing, ReasonRegistryDirNotDir, ReasonRegistryNodePathTaken,
		warnRegistryImageUnchecked,
	}
	for s := RegistryDirMissing; s <= RegistryDirUnchecked; s++ {
		want = append(want, RegistryDirWarning("<host>", s))
	}
	for _, w := range want {
		if !strings.Contains(page, w) {
			t.Errorf("%s does not say %q", registriesDocsPage, w)
		}
	}
}
