package cluster_test

import (
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/wslenv"
)

func TestCurrentPlatform(t *testing.T) {
	tests := []struct {
		goos string
		wsl  wslenv.Kind
		want cluster.Platform
	}{
		{"linux", wslenv.KindNone, cluster.PlatformLinux},
		{"linux", wslenv.KindWSL2, cluster.PlatformWSL2},
		{"linux", wslenv.KindWSL1, cluster.PlatformWSL1},
		{"darwin", wslenv.KindNone, cluster.PlatformDarwin},
		{"windows", wslenv.KindNone, cluster.PlatformWindows},
		{"freebsd", wslenv.KindNone, cluster.PlatformOther},
		{"", wslenv.KindNone, cluster.PlatformOther},
	}
	for _, tt := range tests {
		t.Run(tt.goos+"/"+string(tt.want), func(t *testing.T) {
			if got := cluster.CurrentPlatform(tt.goos, tt.wsl); got != tt.want {
				t.Errorf("CurrentPlatform(%q, %v) = %q, want %q", tt.goos, tt.wsl, got, tt.want)
			}
		})
	}
}

func TestCapabilities(t *testing.T) {
	full := cluster.Capabilities{
		Platforms:  []cluster.Platform{cluster.PlatformLinux, cluster.PlatformWSL2},
		Operations: []cluster.Operation{cluster.OpDetect, cluster.OpList, cluster.OpCreate, cluster.OpDelete},
	}
	tests := []struct {
		name     string
		caps     cluster.Capabilities
		platform cluster.Platform
		op       cluster.Operation
		runs     bool
		supports bool
	}{
		{"a supported platform and operation", full, cluster.PlatformLinux, cluster.OpCreate, true, true},
		{"wsl2", full, cluster.PlatformWSL2, cluster.OpDelete, true, true},
		{"an unsupported platform", full, cluster.PlatformDarwin, cluster.OpList, false, true},
		{"wsl1 is not wsl2", full, cluster.PlatformWSL1, cluster.OpDetect, false, true},
		{"an unsupported operation", full, cluster.PlatformLinux, cluster.OpStop, true, false},
		{"start is not stop", full, cluster.PlatformLinux, cluster.OpStart, true, false},
		{"empty lists support nothing", cluster.Capabilities{}, cluster.PlatformLinux, cluster.OpCreate, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.caps.RunsOn(tt.platform); got != tt.runs {
				t.Errorf("RunsOn(%q) = %v, want %v", tt.platform, got, tt.runs)
			}
			if got := tt.caps.Supports(tt.op); got != tt.supports {
				t.Errorf("Supports(%q) = %v, want %v", tt.op, got, tt.supports)
			}
		})
	}
}

func TestTheOperationWordsAreTheDocumentedOnes(t *testing.T) {
	for op, want := range map[cluster.Operation]string{
		cluster.OpDetect: "detect", cluster.OpList: "list", cluster.OpCreate: "create",
		cluster.OpDelete: "delete", cluster.OpStop: "stop", cluster.OpStart: "start",
	} {
		if string(op) != want {
			t.Errorf("operation %q, want %q", op, want)
		}
	}
}
