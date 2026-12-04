package kind

import (
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-61a (DEVDESK-877), step 61a.7: the sentence a greyed `N` says on macOS and WSL1 is a
// constant of internal/cluster (61a-D16: the text is fixed by the story). It must not lie when the
// backend changes the platforms it declares: this test makes that change a red one.
func TestThePlatformSentenceNamesThePlatformsOfTheBackend(t *testing.T) {
	caps := openDocker(t).Capabilities()

	want := []cluster.Platform{cluster.PlatformLinux, cluster.PlatformWSL2, cluster.PlatformWindows}
	if got := slices.Sorted(slices.Values(caps.Platforms)); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
		t.Fatalf("Platforms = %q, want %q: the sentence %q has to be revised with them", caps.Platforms, want, cluster.ReasonPlatform)
	}
	for _, word := range []string{"Linux", "WSL2", "Windows"} {
		if !strings.Contains(cluster.ReasonPlatform, word) {
			t.Errorf("ReasonPlatform = %q, want it to name %s: the backend runs there", cluster.ReasonPlatform, word)
		}
	}
	for _, other := range []string{"macOS", "WSL1"} {
		if strings.Contains(cluster.ReasonPlatform, other) {
			t.Errorf("ReasonPlatform = %q names %s, where the backend does not run", cluster.ReasonPlatform, other)
		}
	}
}
