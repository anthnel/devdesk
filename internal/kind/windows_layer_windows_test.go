//go:build windows

package kind

import "testing"

// The native half of OC-87h: in a Windows build the file layer of OC-87c and the private creation of OC-87d
// are installed by the init functions of their files, which is what the declaration of Windows in the
// platforms of the backend rests on. Not run on a Windows machine yet: the job `Test (Windows)` is the first.
func TestWindowsIsDeclaredOnlyWithTheNativeLayerInstalled(t *testing.T) {
	if !capabilities.RunsOn("windows") {
		t.Fatal("the backend does not declare Windows in a Windows build")
	}
	if missing := declaredWithoutItsLayer(capabilities.Platforms, nativeFiles != nil, windowsPrivateCreation); len(missing) != 0 {
		t.Errorf("declared with no file layer: %v", missing)
	}
	if nativeFiles == nil {
		t.Error("nativeFiles is nil in a Windows build: the unix rules would judge a Windows path")
	}
	if !windowsPrivateCreation {
		t.Error("windowsPrivateCreation is false in a Windows build: a creation would refuse before the tool")
	}
	if !privateCreationDelivered() {
		t.Error("privateCreationDelivered() = false in a Windows build")
	}
}
