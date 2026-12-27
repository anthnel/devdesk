package cluster_test

import (
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-90 (DEVDESK-993), step 1: cluster.Profile.Registries and its validation.
//
// Expected production API (internal/cluster/registry.go):
//
//	type Registry struct{ Host, ConfigDir string }
//	Profile.Registries []Registry
//	const MaxRegistries = 16
//	const ReasonProfileRegistryHost, ReasonProfileConfigDir, ReasonProfileConfigDirColon,
//	      ReasonProfileRegistryDuplicate, ReasonProfileTooManyRegistries
//	func ValidRegistryHost(s string) bool

func registry(host string) cluster.Registry {
	return cluster.Registry{Host: host, ConfigDir: absPath("certs", "corp")}
}

func wantRefusal(t *testing.T, err error, field, reason string) {
	t.Helper()
	var refused *cluster.ProfileError
	if !errors.As(err, &refused) {
		t.Fatalf("error = %v, want a *ProfileError on %s", err, field)
	}
	if refused.Field != field || refused.Reason != reason {
		t.Errorf("refusal = (%q, %q), want (%q, %q)", refused.Field, refused.Reason, field, reason)
	}
}

func longHost(total int) string {
	labels := strings.Repeat(strings.Repeat("a", 49)+".", 5) // 250 bytes
	return labels + strings.Repeat("a", total-len(labels))
}

func TestRegistryHostAccepted(t *testing.T) {
	for _, host := range []string{"registry.corp:5000", "docker.io", "10.0.0.5:5000", "localhost:5000", "reg", "a-b.c-d:65535", "reg:1", longHost(253)} {
		t.Run(host, func(t *testing.T) {
			if !cluster.ValidRegistryHost(host) {
				t.Errorf("ValidRegistryHost(%q) = false", host)
			}
			p := cluster.Profile{Registries: []cluster.Registry{registry(host)}}
			if err := p.ValidateContent(); err != nil {
				t.Errorf("ValidateContent = %v", err)
			}
		})
	}
}

func TestRegistryHostRefused(t *testing.T) {
	for _, host := range []string{
		"", "Registry.Corp", "reg_1", "reg:0", "reg:65536", "reg:05000", "reg:", "reg:x", "-reg", "reg-", "a..b", ".a", "a.",
		"reg/x", "..", "[::1]:5000", "::1", "*.corp", "_default", longHost(254), "reg\n", "a b", "reg:5000:1",
	} {
		t.Run(host, func(t *testing.T) {
			if cluster.ValidRegistryHost(host) {
				t.Errorf("ValidRegistryHost(%q) = true", host)
			}
			p := cluster.Profile{Registries: []cluster.Registry{registry(host)}}
			err := p.ValidateContent()
			wantRefusal(t, err, "registries[0].host", cluster.ReasonProfileRegistryHost)
			if host != "" && err != nil && len(host) > 3 && strings.Contains(err.Error(), host) {
				t.Errorf("the error echoes the refused value: %q", err)
			}
		})
	}
}

func TestRegistryConfigDirRefused(t *testing.T) {
	skipOnWindows(t)
	tests := []struct{ name, dir, reason string }{
		{"empty", "", cluster.ReasonProfileConfigDir},
		{"relative", "certs/corp", cluster.ReasonProfileConfigDir},
		{"tilde left unexpanded", "~/certs", cluster.ReasonProfileConfigDir},
		{"bidi override", "/certs/\u202e", cluster.ReasonProfileConfigDir},
		{"NUL", "/certs/\x00", cluster.ReasonProfileConfigDir},
		{"newline", "/certs/a\nb", cluster.ReasonProfileConfigDir},
		// Both engines refuse a ':' in the host path (measurement, section D).
		{"colon", "/x/a: b", cluster.ReasonProfileConfigDirColon},
		{"colon at the end", "/certs:", cluster.ReasonProfileConfigDirColon},
		{"a mount option written in the path", "/certs:rw", cluster.ReasonProfileConfigDirColon},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := cluster.Profile{Registries: []cluster.Registry{{Host: "reg", ConfigDir: tt.dir}}}
			wantRefusal(t, p.ValidateContent(), "registries[0].config_dir", tt.reason)
		})
	}
}

// The colon rule is the registries' only: mounts[].host_path is not changed by OC-90.
func TestMountHostPathWithAColonIsStillAccepted(t *testing.T) {
	skipOnWindows(t)
	p := cluster.Profile{Mounts: []cluster.Mount{{HostPath: "/x/a: b", NodePath: "/data"}}}
	if err := p.ValidateContent(); err != nil {
		t.Errorf("ValidateContent = %v", err)
	}
}

func TestRegistryDuplicatesAndCount(t *testing.T) {
	dup := cluster.Profile{Registries: []cluster.Registry{registry("reg"), registry("other"), registry("reg")}}
	wantRefusal(t, dup.ValidateContent(), "registries[2].host", cluster.ReasonProfileRegistryDuplicate)

	// "reg" and "reg:443" are two directories for the runtime.
	two := cluster.Profile{Registries: []cluster.Registry{registry("reg"), registry("reg:443")}}
	if err := two.ValidateContent(); err != nil {
		t.Errorf("reg and reg:443: %v", err)
	}

	var many []cluster.Registry
	for i := range 17 {
		many = append(many, registry("reg"+strings.Repeat("a", i)))
	}
	if cluster.MaxRegistries != 16 {
		t.Errorf("MaxRegistries = %d, want 16", cluster.MaxRegistries)
	}
	if err := (cluster.Profile{Registries: many[:16]}).ValidateContent(); err != nil {
		t.Errorf("16 registries: %v", err)
	}
	wantRefusal(t, cluster.Profile{Registries: many}.ValidateContent(), "registries", cluster.ReasonProfileTooManyRegistries)
}

func TestRegistryDocumentOrder(t *testing.T) {
	bad := []cluster.Registry{registry("BAD")}
	mount := cluster.Profile{Mounts: []cluster.Mount{{HostPath: "rel", NodePath: "/d"}}, Registries: bad}
	wantRefusal(t, mount.ValidateContent(), "mounts[0].host_path", cluster.ReasonProfileHostPath)

	api := cluster.Profile{Registries: bad, APIAddress: netip.MustParseAddr("8.8.8.8")}
	wantRefusal(t, api.ValidateContent(), "registries[0].host", cluster.ReasonProfileRegistryHost)

	prefixed := cluster.Profile{Name: "dev", Registries: bad}
	wantRefusal(t, prefixed.ValidateAt("kubernetes.profiles[2]"), "kubernetes.profiles[2].registries[0].host", cluster.ReasonProfileRegistryHost)
}

func TestRegistriesSurviveCloneWorkersAndNodeImage(t *testing.T) {
	p := cluster.Profile{Registries: []cluster.Registry{registry("reg")}}
	clone := p.Clone()
	clone.Registries[0].Host = "changed"
	if p.Registries[0].Host != "reg" {
		t.Error("Clone shares the Registries slice")
	}
	want := []cluster.Registry{registry("reg")}
	if got := p.WithWorkers(2).Registries; !slices.Equal(got, want) {
		t.Errorf("WithWorkers: %+v", got)
	}
	if got := p.WithNodeImage("example.com/node:1").Registries; !slices.Equal(got, want) {
		t.Errorf("WithNodeImage: %+v", got)
	}
}

func TestRegistrySentencesDoNotNameTheTool(t *testing.T) {
	for _, s := range []string{
		cluster.ReasonProfileRegistryHost, cluster.ReasonProfileConfigDir, cluster.ReasonProfileConfigDirColon,
		cluster.ReasonProfileRegistryDuplicate, cluster.ReasonProfileTooManyRegistries,
		cluster.ReasonRegistryDirMissing, cluster.ReasonRegistryDirNotDir, cluster.ReasonRegistryNodePathTaken,
	} {
		if s == "" || theToolWord.MatchString(s) {
			t.Errorf("sentence %q is empty or names the tool", s)
		}
	}
}
