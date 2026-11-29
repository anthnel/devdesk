package ociresources

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	sharedcomponents "github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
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
	cases := []struct{ ref, docker, podman string }{
		{"nginx", "nginx:latest", "localhost/nginx:latest"},
		{"nginx:1.27", "nginx:1.27", "localhost/nginx:1.27"},
		{"docker.io/library/nginx", "nginx:latest", "nginx:latest"},
		{"docker.io/library/nginx:1.27", "nginx:1.27", "nginx:1.27"},
		{"docker.io/team/web:dev", "team/web:dev", "team/web:dev"},
		{"library/nginx", "nginx:latest", "localhost/library/nginx:latest"},
		{"Docker.IO/library/nginx", "nginx:latest", "nginx:latest"},
		{"localhost:5000/web", "localhost:5000/web:latest", "localhost:5000/web:latest"},
		{"localhost/web:dev", "localhost/web:dev", "localhost/web:dev"},
		{"web:dev", "web:dev", "localhost/web:dev"},
		{"Registry.Example.com:5000/team/web", "registry.example.com:5000/team/web:latest", "registry.example.com:5000/team/web:latest"},
		{"localhost:5000/library/web", "localhost:5000/library/web:latest", "localhost:5000/library/web:latest"},
		// Not folded, and documented: another alias of Docker Hub.
		{"index.docker.io/library/nginx", "index.docker.io/library/nginx:latest", "index.docker.io/library/nginx:latest"},
	}
	for _, tt := range cases {
		if got := canonicalReference(tt.ref, engine.Docker); got != tt.docker {
			t.Errorf("docker: canonicalReference(%q) = %q, want %q", tt.ref, got, tt.docker)
		}
		if got := canonicalReference(tt.ref, engine.Podman); got != tt.podman {
			t.Errorf("podman: canonicalReference(%q) = %q, want %q", tt.ref, got, tt.podman)
		}
	}
}

// What each engine lists decides whether a typed name is another image's tag: Podman lists
// `docker.io/library/nginx` for a pulled image and `localhost/web` for one built here, so the
// short `nginx` is not the former there, and `web:dev` is the latter.
func TestTheOverwriteCheckReadsTheNamesAsEachEngineListsThem(t *testing.T) {
	cases := []struct {
		name, ref, tag string
		listed         map[string]string // engine -> repository of the other image
		confirm        map[string]bool   // engine -> a confirmation is expected
	}{
		{"the short Docker Hub name", "nginx", "latest",
			map[string]string{engine.Docker: "nginx", engine.Podman: "docker.io/library/nginx"},
			map[string]bool{engine.Docker: true, engine.Podman: false}},
		{"the full Docker Hub name", "docker.io/library/nginx", "latest",
			map[string]string{engine.Docker: "nginx", engine.Podman: "docker.io/library/nginx"},
			map[string]bool{engine.Docker: true, engine.Podman: true}},
		{"the host in another case", "Docker.io/library/nginx:latest", "latest",
			map[string]string{engine.Docker: "nginx", engine.Podman: "docker.io/library/nginx"},
			map[string]bool{engine.Docker: true, engine.Podman: true}},
		{"another tag of the same repository", "nginx:1.28", "latest",
			map[string]string{engine.Docker: "nginx", engine.Podman: "docker.io/library/nginx"},
			map[string]bool{engine.Docker: false, engine.Podman: false}},
		{"a name with no host, built here", "web:dev", "dev",
			map[string]string{engine.Docker: "web", engine.Podman: "localhost/web"},
			map[string]bool{engine.Docker: true, engine.Podman: true}},
		{"the same name with its localhost host", "localhost/web:dev", "dev",
			map[string]string{engine.Docker: "localhost/web", engine.Podman: "localhost/web"},
			map[string]bool{engine.Docker: true, engine.Podman: true}},
		{"a built name against a Docker Hub one", "web:dev", "dev",
			map[string]string{engine.Docker: "docker.io/library/web", engine.Podman: "docker.io/library/web"},
			map[string]bool{engine.Docker: true, engine.Podman: false}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				images := append(tagImages()[:1:1], docker.Image{ID: tagNginx, Repository: tt.listed[shape.Name], Tag: tt.tag})
				r := newTagRig(t, shape, fakecli.Reply{}, images)
				r.m = feed(t, r.m, ImagesListMsg{Images: images})
				r.selectID(tagAPI)
				r.openPrompt()

				r.tag(tt.ref)

				screen := r.screen()
				if got := strings.Contains(screen, "Replace tag"); got != tt.confirm[shape.Name] {
					t.Errorf("confirmation shown = %v, want %v:\n%s", got, tt.confirm[shape.Name], screen)
				}
				if tt.confirm[shape.Name] {
					r.wantNoEngineCall()
				} else {
					r.wantTagged(tagAPI, tt.ref)
				}
			})
		})
	}
}

// The engine refuses a repository name with a capital; the prompt says so before asking it.
// The host and the tag may hold capitals.
func TestAnUpperCaseRepositoryNameIsRefusedBeforeTheEngine(t *testing.T) {
	for _, ref := range []string{"Web:dev", "Team/web", "registry.example.com/Team/web:dev"} {
		t.Run(ref, func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				r := tagOK(t, shape)
				r.selectID(tagAPI)
				r.openPrompt()

				r.tag(ref)

				if got := footerAt(t, r.m, sharedcomponents.LevelError); got != tagLowercaseRefusal {
					t.Errorf("footer = %q, want %q", got, tagLowercaseRefusal)
				}
				if !strings.Contains(r.m.Render(), curlyUnderline) {
					t.Error("the field is not underlined (Rule 140)")
				}
				r.wantNoEngineCall()
			})
		})
	}
	for _, ref := range []string{"web:Dev", "Registry.Example.com:5000/team/web:V1", "web:v1_RC"} {
		t.Run(ref+" is valid", func(t *testing.T) {
			eachEngine(t, func(t *testing.T, shape engine.Shape) {
				r := tagOK(t, shape)
				r.selectID(tagAPI)
				r.openPrompt()

				r.tag(ref)

				r.wantTagged(tagAPI, ref)
			})
		})
	}
}

// Run container, then N again before the engine answered the exposed ports: the form does not
// open under the question the second N opened.
func TestALateExposedPortsAnswerOpensNoFormUnderTheQuestion(t *testing.T) {
	eachEngine(t, func(t *testing.T, shape engine.Shape) {
		r := tagOK(t, shape)
		r.selectID(tagAPI)
		r.press(keymap.New)
		var cmd tea.Cmd
		r.m, cmd = step(t, r.m, testutil.Key("enter")) // Run container; the engine's answer is still on its way
		for _, msg := range testutil.Msgs(cmd) {
			r.m, _ = step(t, r.m, msg)
		}
		r.m = feed(t, r.m, testutil.Key(keymap.New))
		if !asksWhichAction(r.screen()) {
			t.Fatalf("setup: the second N opened no question:\n%s", r.screen())
		}

		r.m = feed(t, r.m, ImageExposedPortsMsg{ImageName: "api:v1"})

		if r.m.launchForm != nil {
			t.Error("the launch form opened under the question")
		}
		if !asksWhichAction(r.screen()) {
			t.Errorf("the question is gone:\n%s", r.screen())
		}
	})
}
