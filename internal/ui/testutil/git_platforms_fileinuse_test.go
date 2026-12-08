package testutil

import (
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// GG-26c (DEVDESK-928): the probe of a file another program holds (internal/fileinuse) can only be proven on
// Windows, and its tests (a real handle, a real sharing violation) run nowhere else. So the job that runs the git
// packages on a Windows runner must run it, and must run when it changes: `test-git` lists the package, and the
// workflow's two path filters name it (the filter `internal/git*/**` does not match `internal/fileinuse`).

func TestTheGitPlatformsRunTheFileInUseProbe(t *testing.T) {
	body, all := miseSection(t, "test-git")
	if !all["test-git"] || body == "" {
		t.Fatal("mise.toml has no [tasks.test-git]")
	}
	m := regexp.MustCompile(`(?m)^run\s*=\s*"([^"]+)"`).FindStringSubmatch(body)
	if m == nil {
		t.Fatal("[tasks.test-git] has no one-line run")
	}
	if !strings.Contains(m[1], "./internal/fileinuse/...") {
		t.Errorf("[tasks.test-git] does not run ./internal/fileinuse/...: the Windows job never proves the probe\nrun = %s", m[1])
	}
}

func TestTheGitPlatformsWorkflowRunsWhenTheFileInUseProbeChanges(t *testing.T) {
	_, raw := readGitPlatforms(t)
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var on *yaml.Node
	root := doc.Content[0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		if k := root.Content[i].Value; k == "on" || k == "true" {
			on = root.Content[i+1]
		}
	}
	if on == nil {
		t.Fatal("no `on:`")
	}
	got := triggerSet(on)
	for _, name := range []string{"push", "pull_request"} {
		n := got[name]
		var paths []string
		for i := 0; n != nil && i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == "paths" {
				for _, p := range n.Content[i+1].Content {
					paths = append(paths, p.Value)
				}
			}
		}
		found := false
		for _, p := range paths {
			if p == "internal/fileinuse/**" {
				found = true
			}
		}
		if !found {
			t.Errorf("%s paths %v do not name internal/fileinuse/**", name, paths)
		}
	}
}
