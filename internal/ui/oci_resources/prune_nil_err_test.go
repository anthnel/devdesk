package ociresources

import (
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
)

// A refused result with no error (a report built by something other than the removal
// functions) must not panic the view: the bilan still says the item was not removed.
func TestPruneBilanOfARefusalWithoutAnErrorDoesNotPanic(t *testing.T) {
	report := docker.RemovalReport{{Target: imgDangle1, Status: docker.RemovalRefused, Reason: docker.ReasonOther}}

	m := feed(t, imagesModel(t, sizedImages()...), PruneCompleteMsg{Report: report})
	footerIsExactly(t, m, sharedcomponents.LevelError, "1 image could not be removed (see logs)")

	m = feed(t, volumesModel(t, ociVolumes()...), VolumePruneCompleteMsg{Report: docker.RemovalReport{
		{Target: "scratch", Status: docker.RemovalRefused, Reason: docker.ReasonOther},
	}})
	footerIsExactly(t, m, sharedcomponents.LevelError, "1 volume could not be removed (see logs)")
}
