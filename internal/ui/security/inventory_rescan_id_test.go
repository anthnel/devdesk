package security

import (
	"context"
	"errors"
	"testing"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// DEVDESK-975, the source that kept making entries with no ID: a rescan from :sec (`S`, `A`)
// wrote counts and no image ID, and even overwrote an entry that had one. An entry with no ID
// cannot be told apart from the scan of the image a tag names after `G`, so the rescan now records
// the ID of the image it scans. It reads it BEFORE the scan: if the tag moves while Trivy runs, the
// entry carries the older ID and is hidden, which shows "not scanned" where a wrong count would lie.

const (
	rescanImageA = "sha256:aaaaaaaaaaaa00000000000000000000000000000000000000000000000000aa"
	rescanImageB = "sha256:bbbbbbbbbbbb00000000000000000000000000000000000000000000000000bb"

	trivyReport = `{"Results":[{"Target":"nginx:1.27","Vulnerabilities":[
	{"VulnerabilityID":"CVE-1","Severity":"CRITICAL","PkgName":"openssl","InstalledVersion":"3.0.1"},
	{"VulnerabilityID":"CVE-2","Severity":"HIGH","PkgName":"zlib","InstalledVersion":"1.2.11"}
]}]}`
)

// resolvingImageIDs makes the engine answer, for the length of one test, what the rescan asks for
// the ID of a reference, and records the references it was asked about.
func resolvingImageIDs(t *testing.T, answer func(ref string) (string, error)) *[]string {
	t.Helper()
	asked := new([]string)
	previous := imageIDOf
	imageIDOf = func(ref string) (string, error) {
		*asked = append(*asked, ref)
		return answer(ref)
	}
	t.Cleanup(func() { imageIDOf = previous })
	return asked
}

// installFakeTrivy puts a trivy on an otherwise empty PATH: the one a rescan runs.
func installFakeTrivy(t *testing.T) *fakecli.Fake {
	t.Helper()
	return fakecli.Install(t, fakecli.Scenario{
		{Tool: "trivy", Args: []string{"--version"}, Prefix: true, Reply: fakecli.Reply{Stdout: "Version: 0.50.1"}},
		{Tool: "trivy", Args: []string{"image"}, Prefix: true, Reply: fakecli.Reply{Stdout: trivyReport}},
	}, "trivy")
}

// rescanImage runs the body of the rescan of one image from the inventory, against the fake trivy
// the test installed, and returns what it reported.
func rescanImage(t *testing.T, name string) InventoryScanFinishedMsg {
	t.Helper()
	opts := scan.ScanOptions{Categories: config.ScanCategories{Vuln: config.CategoryConfig{Enabled: true, Tools: []string{config.ToolTrivy}}}}
	ctx, cancel := context.WithCancel(context.Background())
	sem := make(chan struct{}, 1)
	sem <- struct{}{} // the body releases the slot the starting message took

	msg := rescanOneBodyCmd(ctx, cancel, inventoryScanJob{Kind: kindImage, Name: name}, opts, config.CurrentContextName(), sem)()

	finished, ok := msg.(InventoryScanFinishedMsg)
	if !ok || finished.Err != nil {
		t.Fatalf("the rescan produced %#v, want a finished scan", msg)
	}
	return finished
}

func TestARescanFromTheInventoryRecordsTheIDOfTheImage(t *testing.T) {
	isolateHome(t)
	installFakeTrivy(t)
	resolvingImageIDs(t, func(string) (string, error) { return rescanImageA, nil })

	finished := rescanImage(t, "nginx:1.27")

	if finished.Counts.Critical != 1 {
		t.Fatalf("setup: the rescan counted %+v", finished.Counts)
	}
	entry := diskImageEntry(t, "nginx:1.27")
	if entry == nil || !docker.SameImageID(entry.ImageID, rescanImageA) {
		t.Fatalf("the entry written by the rescan is %+v, want it to record the image ID %s", entry, rescanImageA)
	}
	if entry.Critical != 1 {
		t.Errorf("the entry holds %+v, want the counts of the rescan", entry)
	}

	// What it is for: the entry is hidden once the tag names another image, even though the rescan
	// is the source that used to write entries nobody could tell apart.
	listedImages(t, docker.ImageIndex{"nginx:1.27": {rescanImageB}}, true)
	if listed(loadedTargets(t), "nginx:1.27") {
		t.Error("the rescan's entry is listed for an image the tag no longer names")
	}
	listedImages(t, docker.ImageIndex{"nginx:1.27": {rescanImageA}}, true)
	if !listed(loadedTargets(t), "nginx:1.27") {
		t.Error("the rescan's entry is hidden although the tag still names the image it scanned")
	}
}

// The ID is read before Trivy starts, and once.
func TestARescanReadsTheIDOfTheImageBeforeItScansIt(t *testing.T) {
	isolateHome(t)
	fake := installFakeTrivy(t)
	scansAtTheTime := -1
	asked := resolvingImageIDs(t, func(string) (string, error) {
		scansAtTheTime = 0
		for _, inv := range fake.Invocations() {
			if len(inv.Args) > 0 && inv.Args[0] == "image" {
				scansAtTheTime++
			}
		}
		return rescanImageA, nil
	})

	rescanImage(t, "nginx:1.27")

	if len(*asked) != 1 || (*asked)[0] != "nginx:1.27" {
		t.Errorf("the engine was asked about %v, want the image reference once", *asked)
	}
	if scansAtTheTime != 0 {
		t.Errorf("the ID was read after %d scans had run, want before the scan", scansAtTheTime)
	}
}

// What it cannot resolve, it does not invent: the entry is what it always was.
func TestARescanWhoseImageCannotBeResolvedRecordsNoID(t *testing.T) {
	for name, answer := range map[string]func(string) (string, error){
		"the engine fails":          func(string) (string, error) { return "", errors.New("daemon not running") },
		"it answers a non-ID":       func(string) (string, error) { return "<no value>", nil },
		"it answers an option":      func(string) (string, error) { return "--format", nil },
		"it answers an empty line":  func(string) (string, error) { return "", nil },
		"it answers a short digest": func(string) (string, error) { return "sha256:abc", nil },
	} {
		t.Run(name, func(t *testing.T) {
			isolateHome(t)
			installFakeTrivy(t)
			resolvingImageIDs(t, answer)

			finished := rescanImage(t, "nginx:1.27")

			if finished.Counts.Critical != 1 {
				t.Errorf("the rescan counted %+v: an ID that cannot be read must not fail the scan", finished.Counts)
			}
			entry := diskImageEntry(t, "nginx:1.27")
			if entry == nil || entry.ImageID != "" {
				t.Errorf("the entry is %+v, want the counts with no ID", entry)
			}
		})
	}
}

// The old write replaced the whole entry, so a rescan erased the ID the scan of `S` in the Images
// tab had recorded.
func TestARescanNeverReplacesARecordedIDWithNone(t *testing.T) {
	isolateHome(t)
	installFakeTrivy(t)
	storeImageScan(t, "nginx:1.27", cache.ImageScanEntry{ImageID: rescanImageA, Critical: 9})
	resolvingImageIDs(t, func(string) (string, error) { return rescanImageA, nil })

	rescanImage(t, "nginx:1.27")

	entry := diskImageEntry(t, "nginx:1.27")
	if entry == nil || !docker.SameImageID(entry.ImageID, rescanImageA) {
		t.Errorf("the entry is %+v, want it to still record %s", entry, rescanImageA)
	}
	if entry != nil && entry.Critical != 1 {
		t.Errorf("Critical = %d, want the rescan's 1: the counts are the new ones", entry.Critical)
	}
}

func diskImageEntry(t *testing.T, name string) *cache.ImageScanEntry {
	t.Helper()
	c, err := cache.NewImageScanCache()
	if err != nil {
		t.Fatal(err)
	}
	return c.Get(name)
}
