package config

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// OC-90, step 3: kubernetes.profiles[i].registries.
//
// Expected production API: type ProfileRegistry struct{ Host string `yaml:"host"`; ConfigDir string
// `yaml:"config_dir"` }; ClusterProfile.Registries `yaml:"registries,omitempty"`, after Mounts.

const registriesYAML = `kubernetes:
  profiles:
    - name: dev
      registries:
        - host: registry.corp:5000
          config_dir: /srv/certs/corp
        - host: docker.io
          config_dir: ~/certs/hub
`

func TestKubernetes_RegistriesBecomeNeutralWithTildeExpanded(t *testing.T) {
	skipWindows(t)
	home := setupTmpHome(t)
	kubernetesContext(t, "default", registriesYAML)
	cfg, err := LoadContext("default")
	if err != nil {
		t.Fatal(err)
	}
	profiles, err := cfg.Kubernetes.Neutral()
	if err != nil || len(profiles) != 1 {
		t.Fatalf("Neutral = %+v, %v", profiles, err)
	}
	want := []cluster.Registry{
		{Host: "registry.corp:5000", ConfigDir: "/srv/certs/corp"},
		{Host: "docker.io", ConfigDir: filepath.Join(home, "certs", "hub")},
	}
	if !reflect.DeepEqual(profiles[0].Registries, want) {
		t.Errorf("Registries = %+v, want %+v", profiles[0].Registries, want)
	}
}

func TestKubernetes_RegistriesRoundTripInOrder(t *testing.T) {
	skipWindows(t)
	setupTmpHome(t)
	path := kubernetesContext(t, "default", registriesYAML)
	cfg, err := LoadContext("default")
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	text := readFile(t, path)
	first, second := strings.Index(text, "host: registry.corp:5000"), strings.Index(text, "host: docker.io")
	if first < 0 || second < first || !strings.Contains(text, "config_dir: /srv/certs/corp") {
		t.Errorf("the saved file lost or reordered the registries:\n%s", text)
	}
	again, err := LoadContext("default")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again.Kubernetes, cfg.Kubernetes) || len(again.Kubernetes.Profiles[0].Registries) != 2 {
		t.Errorf("after reload Kubernetes = %+v", again.Kubernetes)
	}
}

func TestKubernetes_ProfileWithoutRegistriesWritesNoKey(t *testing.T) {
	setupTmpHome(t)
	path := kubernetesContext(t, "default", "kubernetes:\n  profiles:\n    - name: dev\n")
	cfg, err := LoadContext("default")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(cfg.Kubernetes.Profiles[0].Registries); n != 0 {
		t.Fatalf("%d registries", n)
	}
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	// The example block of the file is commented out: only a real key counts.
	for _, line := range strings.Split(readFile(t, path), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "registries:") && strings.HasPrefix(line, "      ") {
			t.Errorf("a registries key was written in the profile: %q", line)
		}
	}
}

func TestKubernetes_BadRegistryLeavesTheContextLoadable(t *testing.T) {
	skipWindows(t)
	for _, tt := range []struct{ name, host, dir, field, reason string }{
		{"host", "Bad_Host", "/srv/certs", "kubernetes.profiles[0].registries[0].host", cluster.ReasonProfileRegistryHost},
		{"catch-all", "_default", "/srv/certs", "kubernetes.profiles[0].registries[0].host", cluster.ReasonProfileRegistryHost},
		{"colon", "reg", `"/srv/a:b"`, "kubernetes.profiles[0].registries[0].config_dir", cluster.ReasonProfileConfigDirColon},
	} {
		t.Run(tt.name, func(t *testing.T) {
			setupTmpHome(t)
			kubernetesContext(t, "default", "kubernetes:\n  profiles:\n    - name: dev\n      registries:\n        - host: "+tt.host+"\n          config_dir: "+tt.dir+"\n")
			cfg, err := LoadContext("default")
			if err != nil {
				t.Fatalf("the context does not load: %v", err)
			}
			profiles, err := cfg.Kubernetes.Neutral()
			var refused *cluster.ProfileError
			if len(profiles) != 0 || !errors.As(err, &refused) || refused.Field != tt.field || refused.Reason != tt.reason {
				t.Errorf("Neutral = %+v, %v, want the refusal of %s", profiles, err, tt.field)
			}
		})
	}
}
