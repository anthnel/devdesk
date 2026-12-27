package cluster

import (
	"errors"
	"testing"
)

// OC-90: the config_dir of a registry follows the host path rule of OC-87g on Windows; the ':' of the
// drive letter is the only colon allowed.
func TestRegistryConfigDirOnWindows(t *testing.T) {
	useProfileGOOS(t, "windows")
	tests := []struct{ dir, reason string }{ // reason "" is accepted
		{`C:\certs\corp`, ""},
		{`C:/certs/corp`, ""},
		{`d:\Users\me\with space`, ""},
		{`\\srv\share\x`, ReasonHostPathNotLocal},
		{`\\?\C:\x`, ReasonHostPathNotLocal},
		{`\\.\pipe\x`, ReasonHostPathNotLocal},
		{`/c/x`, ReasonProfileConfigDir},
		{`C:certs`, ReasonProfileConfigDir},
		{`certs`, ReasonProfileConfigDir},
		{`C:\certs\a:b`, ReasonProfileConfigDirColon},
		{`C:/certs:ro`, ReasonProfileConfigDirColon},
		{`C:\C:\certs`, ReasonProfileConfigDirColon},
	}
	for _, tt := range tests {
		t.Run(tt.dir, func(t *testing.T) {
			err := Profile{Registries: []Registry{{Host: "reg", ConfigDir: tt.dir}}}.ValidateContent()
			if tt.reason == "" {
				if err != nil {
					t.Errorf("ValidateContent = %v, want accepted", err)
				}
				return
			}
			var refused *ProfileError
			if !errors.As(err, &refused) || refused.Field != "registries[0].config_dir" || refused.Reason != tt.reason {
				t.Errorf("error = %v, want registries[0].config_dir: %s", err, tt.reason)
			}
		})
	}
}
