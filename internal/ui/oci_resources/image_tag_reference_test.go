package ociresources

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
)

// OC-49 (DEVDESK-860), what image_tag_test.go leaves to the implementation: the digest a tag
// cannot hold, and the one canonical form the overwrite check compares references by.

const tagDigest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// ValidateReference accepts `repo@sha256:...` (a pull may name a digest), a tag cannot: the
// prompt refuses it with a fixed sentence of its own, and asks the engine nothing.
func TestAPromptReferenceWithADigestIsRefusedAndReachesNoEngine(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		r := tagOK(t, shape)
		r.selectID(tagAPI)
		r.openPrompt()

		r.tag("web@" + tagDigest)

		if got := footerAt(t, r.m, sharedcomponents.LevelError); got != tagDigestRefusal {
			t.Errorf("footer = %q, want %q", got, tagDigestRefusal)
		}
		if !strings.Contains(r.m.Render(), curlyUnderline) {
			t.Error("the field is not underlined (Rule 140)")
		}
		if !r.m.InEditMode() {
			t.Error("the prompt did not stay open for the user to correct")
		}
		r.wantNoEngineCall()
	})
}

func TestCanonicalReference(t *testing.T) {
	cases := []struct{ ref, want string }{
		{"nginx", "nginx:latest"},
		{"nginx:1.27", "nginx:1.27"},
		{"docker.io/library/nginx", "nginx:latest"},
		{"docker.io/library/nginx:1.27", "nginx:1.27"},
		{"docker.io/team/web:dev", "team/web:dev"},
		{"library/nginx", "nginx:latest"},
		{"Docker.IO/library/nginx", "nginx:latest"},
		{"localhost:5000/web", "localhost:5000/web:latest"},
		{"localhost:5000/web:dev", "localhost:5000/web:dev"},
		{"Registry.Example.com:5000/team/web", "registry.example.com:5000/team/web:latest"},
		{"localhost:5000/library/web", "localhost:5000/library/web:latest"},
		// Not folded, and documented: another alias of Docker Hub.
		{"index.docker.io/library/nginx", "index.docker.io/library/nginx:latest"},
	}
	for _, tt := range cases {
		if got := canonicalReference(tt.ref); got != tt.want {
			t.Errorf("canonicalReference(%q) = %q, want %q", tt.ref, got, tt.want)
		}
	}
}

// Podman lists `docker.io/library/nginx`: `nginx` is that image's tag on both engines.
func TestTheOverwriteCheckFoldsDockerHubSpellingsOnBothEngines(t *testing.T) {
	cases := []struct {
		name, repository, ref string
		wantConfirm           bool
	}{
		{"the short name against podman's listing", "docker.io/library/nginx", "nginx", true},
		{"podman's name against the short one", "nginx", "docker.io/library/nginx", true},
		{"the host in another case", "docker.io/library/nginx", "Docker.io/library/nginx:latest", true},
		{"another tag of the same repository", "docker.io/library/nginx", "nginx:1.28", false},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				images := append(tagImages()[:1:1], docker.Image{ID: tagNginx, Repository: tt.repository, Tag: "latest"})
				r := newTagRig(t, shape, fakecli.Reply{}, images)
				r.m = feed(t, r.m, ImagesListMsg{Images: images})
				r.selectID(tagAPI)
				r.openPrompt()

				r.tag(tt.ref)

				screen := r.screen()
				if got := strings.Contains(screen, "Replace tag"); got != tt.wantConfirm {
					t.Errorf("confirmation shown = %v, want %v:\n%s", got, tt.wantConfirm, screen)
				}
				if tt.wantConfirm {
					r.wantNoEngineCall()
				} else {
					r.wantTagged(tagAPI, tt.ref)
				}
			})
		})
	}
}
