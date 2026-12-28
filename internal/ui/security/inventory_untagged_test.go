package security

import (
	"context"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/config"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
)

// DEVDESK-1083. A key with no tag (`kindest/node`, `<none>`) is the name every untagged image of a
// repository is listed under: rescanning it by that name would make the scanner pull
// `kindest/node:latest`, another image. The rescan goes through the ID the entry records, and is
// refused when the entry records none.

func rescanImageMsg(t *testing.T, name string) InventoryScanFinishedMsg {
	t.Helper()
	return rescanJobMsg(t, inventoryScanJob{Kind: kindImage, Name: name})
}

func rescanJobMsg(t *testing.T, job inventoryScanJob) InventoryScanFinishedMsg {
	t.Helper()
	opts := scan.ScanOptions{Categories: config.ScanCategories{Vuln: config.CategoryConfig{Enabled: true, Tools: []string{config.ToolTrivy}}}}
	ctx, cancel := context.WithCancel(context.Background())
	sem := make(chan struct{}, 1)
	sem <- struct{}{}
	msg, _ := rescanOneBodyCmd(ctx, cancel, job, opts, config.CurrentContextName(), sem)().(InventoryScanFinishedMsg)
	return msg
}

func trivyImageTargets(fakeArgs [][]string) []string {
	var out []string
	for _, args := range fakeArgs {
		if len(args) > 0 && args[0] == "image" {
			out = append(out, args[len(args)-1])
		}
	}
	return out
}

func TestARescanOfAnUntaggedKeyScansTheImageItsEntryRecords(t *testing.T) {
	isolateHome(t)
	fake := installFakeTrivy(t)
	asked := resolvingImageIDs(t, func(string) (string, error) { return rescanImageB, nil })
	storeImageScan(t, "kindest/node", cache.ImageScanEntry{ImageID: rescanImageA, Critical: 9})

	finished := rescanImageMsg(t, "kindest/node")

	if finished.Err != nil {
		t.Fatalf("the rescan failed: %v", finished.Err)
	}
	if len(*asked) != 0 {
		t.Errorf("the engine was asked what %v names: an untagged name names no one image", *asked)
	}
	var args [][]string
	for _, inv := range fake.Invocations() {
		if inv.Tool == "trivy" {
			args = append(args, inv.Args)
		}
	}
	targets := trivyImageTargets(args)
	if len(targets) != 1 || !strings.Contains(targets[0], "aaaaaaaaaaaa") {
		t.Errorf("trivy scanned %v, want the image the entry records (%s)", targets, rescanImageA)
	}
	if e := diskImageEntry(t, "kindest/node"); e == nil || !docker.SameImageID(e.ImageID, rescanImageA) || e.Critical != 1 {
		t.Errorf("the entry is %+v, want the new counts, still recording %s", e, rescanImageA)
	}
}

func TestARescanOfAnUntaggedKeyThatRecordsNoIDIsRefused(t *testing.T) {
	for _, name := range []string{"kindest/node", "<none>"} {
		t.Run(name, func(t *testing.T) {
			isolateHome(t)
			fake := installFakeTrivy(t)
			resolvingImageIDs(t, func(string) (string, error) { return rescanImageA, nil })
			storeImageScan(t, name, cache.ImageScanEntry{Critical: 9})

			finished := rescanImageMsg(t, name)

			if finished.Err == nil {
				t.Error("the rescan of an untagged key with no recorded ID succeeded")
			}
			for _, inv := range fake.Invocations() {
				if inv.Tool == "trivy" && len(inv.Args) > 0 && inv.Args[0] == "image" {
					t.Errorf("trivy was run on %v", inv.Args)
				}
			}
		})
	}
}

// An entry cached under an untagged name and one under the short ID of the same image are one
// image: the inventory lists it once, under the short ID.
func TestTheInventoryListsAnImageOnceWhenItsShortIDSupersedesItsUntaggedName(t *testing.T) {
	isolateHome(t)
	storeImageScan(t, "kindest/node", cache.ImageScanEntry{ImageID: rescanImageA, Critical: 9})
	storeImageScan(t, "aaaaaaaaaaaa", cache.ImageScanEntry{ImageID: rescanImageA, Critical: 1})
	listedImages(t, docker.ImageIndex{"kindest/node": {rescanImageA}, "aaaaaaaaaaaa": {rescanImageA}}, true)

	targets := loadedTargets(t)
	if listed(targets, "kindest/node") || !listed(targets, "aaaaaaaaaaaa") {
		t.Errorf("listed %+v, want the image once, under its short ID", targets)
	}
}

// trivyTargets is what the fake trivy was asked to scan.
func trivyTargets(fake *fakecli.Fake) []string {
	var args [][]string
	for _, inv := range fake.Invocations() {
		if inv.Tool == "trivy" {
			args = append(args, inv.Args)
		}
	}
	return trivyImageTargets(args)
}

// A key that is itself an image ID (a scan a container asked for, an untagged image scanned from
// the Images tab) names one image: it is its own target, with or without its entry on disk, so the
// purge of `A` does not turn its rescan into a refusal.
func TestARescanOfAShortIDKeyScansThatID(t *testing.T) {
	for _, purge := range []bool{false, true} {
		t.Run(map[bool]string{false: "overwrite", true: "purge first"}[purge], func(t *testing.T) {
			isolateHome(t)
			fake := installFakeTrivy(t)
			resolvingImageIDs(t, func(string) (string, error) { return rescanImageA, nil })
			storeImageScan(t, "aaaaaaaaaaaa", cache.ImageScanEntry{ImageID: rescanImageA, Critical: 9})
			job := inventoryScanJob{Kind: kindImage, Name: "aaaaaaaaaaaa"}
			if purge {
				purgeInventoryCmd([]inventoryScanJob{job}, config.CurrentContextName())()
			}

			finished := rescanJobMsg(t, job)

			if finished.Err != nil {
				t.Fatalf("the rescan was refused: %v", finished.Err)
			}
			if got := trivyTargets(fake); len(got) != 1 || got[0] != "aaaaaaaaaaaa" {
				t.Errorf("trivy scanned %v, want the short ID", got)
			}
			if e := diskImageEntry(t, "aaaaaaaaaaaa"); e == nil || !docker.SameImageID(e.ImageID, rescanImageA) || e.Critical != 1 {
				t.Errorf("the entry is %+v, want the new counts recording %s", e, rescanImageA)
			}
		})
	}
}

// The ID an untagged key's entry records is taken when the row is queued: the purge of `A` deletes
// the entry before the rescan runs, and reading it then would find nothing.
func TestTheRecordedIDOfAnUntaggedKeySurvivesThePurge(t *testing.T) {
	isolateHome(t)
	fake := installFakeTrivy(t)
	resolvingImageIDs(t, func(string) (string, error) { return rescanImageB, nil })
	storeImageScan(t, "kindest/node", cache.ImageScanEntry{ImageID: rescanImageA, Critical: 9})
	listedImages(t, docker.ImageIndex{"kindest/node": {rescanImageA}}, true)

	var target scanTarget
	for _, tg := range loadedTargets(t) {
		if tg.Name == "kindest/node" {
			target = tg
		}
	}
	job := scanJobOfTarget(target)
	if !docker.SameImageID(job.ImageID, rescanImageA) {
		t.Fatalf("the queued job is %+v, want it to carry the recorded ID %s", job, rescanImageA)
	}
	purgeInventoryCmd([]inventoryScanJob{job}, config.CurrentContextName())()

	finished := rescanJobMsg(t, job)

	if finished.Err != nil {
		t.Fatalf("the rescan was refused after the purge: %v", finished.Err)
	}
	if got := trivyTargets(fake); len(got) != 1 || !strings.Contains(got[0], "aaaaaaaaaaaa") {
		t.Errorf("trivy scanned %v, want the recorded image", got)
	}
	if e := diskImageEntry(t, "kindest/node"); e == nil || !docker.SameImageID(e.ImageID, rescanImageA) {
		t.Errorf("the entry is %+v, want it to record %s", e, rescanImageA)
	}
}
