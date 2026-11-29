package ociresources

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-41 (DEVDESK-852), review: an instruction may separate its words with a tab.
func TestMaskLayerCommandReadsATabAsASpace(t *testing.T) {
	tests := []struct {
		name, command, want string
		count               int
	}{
		{"tab after ENV", "ENV\tAPI_TOKEN=hunter2", "ENV\tAPI_TOKEN=********", 1},
		{"tab between pairs", "ENV LOG_LEVEL=info\tAPI_TOKEN=hunter2", "ENV LOG_LEVEL=info\tAPI_TOKEN=********", 1},
		{"tab ends an unquoted value", "ENV API_TOKEN=hunter2\tLOG_LEVEL=info", "ENV API_TOKEN=********\tLOG_LEVEL=info", 1},
		{"tab after the legacy prefix", "/bin/sh -c #(nop)\tARG\tDB_PASSWORD=hunter3", "/bin/sh -c #(nop)\tARG\tDB_PASSWORD=********", 1},
		{"tab in the build arguments", "|1\tAPI_TOKEN=hunter2\t/bin/sh -c make", "|1\tAPI_TOKEN=********\t/bin/sh -c make", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, count := maskLayerCommand(tt.command, nil)
			if got != tt.want || count != tt.count {
				t.Errorf("maskLayerCommand(%q) = %q, %d, want %q, %d", tt.command, got, count, tt.want, tt.count)
			}
		})
	}
}

// Leave (the router's LeavingView) ends the reveal: the router keeps this view, so what was
// revealed would be in the clear when the user came back. The level stays open on the same row.
func TestLeaveMasksAgainAndKeepsTheLevelAndTheCursor(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		m, _ := layersOf(t, shape, 200, fakecli.Reply{Stdout: nginxLayers()})
		m = feed(t, m, testutil.Key("down"), testutil.Key("down"), testutil.Key("m"))
		if !strings.Contains(m.Render(), "hunter2") {
			t.Fatal("setup: m did not reveal")
		}
		cursor := m.layers.table.Cursor()

		left, cmd, ok := m.Leave()

		if !ok || cmd != nil {
			t.Fatalf("Leave = ok %v, cmd %v: leaving must never be refused nor start anything", ok, cmd)
		}
		back := left.(Model)
		if strings.Contains(screenOf(back), "hunter2") || strings.Contains(screenOf(back), "hunter3") {
			t.Error("the values are still in the clear after Leave")
		}
		if !atLayers(back) || back.layers.table.Cursor() != cursor {
			t.Errorf("Leave moved the level: open %v, cursor %d, want open at %d", atLayers(back), back.layers.table.Cursor(), cursor)
		}
		if mask := back.layersMaskAvailability(); !mask.Enabled() {
			t.Errorf("m is greyed after Leave (%q): it must reveal again", mask.Reason)
		}
	})
}

// A view with no level open is left as it is.
func TestLeaveWithNoLevelChangesNothing(t *testing.T) {
	m := imagesAtWidth(t, 180)
	left, cmd, ok := m.Leave()
	if !ok || cmd != nil || screenOf(left.(Model)) != screenOf(m) {
		t.Errorf("Leave on the Images tab: ok %v, cmd %v, or the screen changed", ok, cmd)
	}
}
