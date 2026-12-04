package kind

import (
	"runtime"
	"slices"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-87h: Windows is declared in the platforms of the backend only together with the file layer that
// judges the dedicated kubeconfig by its access list (nativeFiles, OC-87c) and makes what a creation writes
// private (windowsPrivateCreation, OC-87d). Without them the unix rules would run on a Windows path, or a
// creation would refuse before the tool. declaredWithoutItsLayer is the pure rule, run here on every
// platform with the states the layer can be in; the native test (windows_layer_windows_test.go) holds the
// real one in a Windows build.

// windowsBuild is true when the tests run on a Windows machine, the one build that has the file layer.
const windowsBuild = runtime.GOOS == "windows"

// declaredWithoutItsLayer lists the declared platforms whose file layer is not there: Windows when the
// native layer is not installed or cannot make a creation private. Linux and WSL2 use the unix rules, which
// every build has.
func declaredWithoutItsLayer(platforms []cluster.Platform, native, private bool) []cluster.Platform {
	var missing []cluster.Platform
	for _, p := range platforms {
		if p == cluster.PlatformWindows && (!native || !private) {
			missing = append(missing, p)
		}
	}
	return missing
}

func TestAPlatformIsDeclaredWithItsFileLayerOnly(t *testing.T) {
	windows := []cluster.Platform{cluster.PlatformLinux, cluster.PlatformWSL2, cluster.PlatformWindows}
	posix := []cluster.Platform{cluster.PlatformLinux, cluster.PlatformWSL2}
	tests := []struct {
		name      string
		platforms []cluster.Platform
		native    bool
		private   bool
		want      []cluster.Platform
	}{
		{"windows with the whole layer", windows, true, true, nil},
		{"windows with no layer", windows, false, false, []cluster.Platform{cluster.PlatformWindows}},
		{"windows judged but not private", windows, true, false, []cluster.Platform{cluster.PlatformWindows}},
		{"windows private but not judged", windows, false, true, []cluster.Platform{cluster.PlatformWindows}},
		{"no windows declared needs no layer", posix, false, false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := declaredWithoutItsLayer(tt.platforms, tt.native, tt.private)
			if !slices.Equal(got, tt.want) {
				t.Errorf("declaredWithoutItsLayer = %v, want %v", got, tt.want)
			}
		})
	}
}

// The declaration of the backend passes the rule where the layer is what the build has: in a Windows build
// the native test asserts it for real, elsewhere nothing declared as Windows can be reached.
func TestTheDeclaredPlatformsHaveTheirLayerInThisBuild(t *testing.T) {
	missing := declaredWithoutItsLayer(capabilities.Platforms, nativeFiles != nil, windowsPrivateCreation)
	if windowsBuild && len(missing) != 0 {
		t.Errorf("Windows is declared with no file layer in this build: %v", missing)
	}
	if !windowsBuild && !slices.Equal(missing, []cluster.Platform{cluster.PlatformWindows}) {
		t.Errorf("declaredWithoutItsLayer = %v in a build with no Windows layer, want [windows]: nothing here judges a Windows path", missing)
	}
}
