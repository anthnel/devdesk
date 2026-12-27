//go:build linux

package clusters

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-90 (DEVDESK-993), criterion 3: DevDesk never opens a registry directory. A canary stands in the content
// of its hosts.toml and must reach no surface, and the file and the directory keep their access time, their
// modification time and their mode. The path is the user's own: it is shown in the summary, like a mount, and
// reaches the backend, but is said nowhere else. Linux only for the access times.
func TestARegistryDirectoryIsNeverReadAndItsPathStaysInTheSummary(t *testing.T) {
	const marker = "pathmark-7q"
	regDir := filepath.Join(t.TempDir(), marker)
	hosts := filepath.Join(regDir, "hosts.toml")
	if err := os.Mkdir(regDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hosts, []byte("Authorization = \""+canary.Value+"\"\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	canary.AssertPresent(t, canary.Files("the registry directory", regDir))

	// An access time older than the modification time moves on any read, under relatime too.
	mtime := time.Now().Add(-time.Hour).Truncate(time.Second)
	atime := mtime.Add(-time.Hour)
	for _, p := range []string{hosts, regDir} {
		if err := os.Chtimes(p, atime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	type stamp struct {
		atime, mtime syscall.Timespec
		mode         os.FileMode
	}
	stampOf := func(p string) stamp {
		info, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		st := info.Sys().(*syscall.Stat_t)
		return stamp{st.Atim, st.Mtim, info.Mode()}
	}
	before := map[string]stamp{hosts: stampOf(hosts), regDir: stampOf(regDir)}

	useLane(t)
	home, files := canary.Home(t)
	useHome(t, home, nil)
	logs := canary.CaptureLog(t, "DevDesk log")

	fake := formBackend()
	fake.Caps = kubeCaps()
	prereq := cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, Caps: fake.Caps, Detected: true, Tool: fake.ToolResult})
	m := modelWithConfig(t, configWith(registryProfile("mirror", corp(regDir))))
	m = feed(t, m, testutil.Resize(160, 100))

	var cur Model
	var recorded, runs []string
	content := canary.Surfaces{}
	// elsewhere are the surfaces that say nothing of the path either.
	elsewhere := []canary.Surface{
		logs, canary.Environ("DevDesk process environment"),
		canary.Text("footer", func() string { return stripped(cur.RenderFooter(160)) }),
		canary.Lines("footer status", func() []string { return []string{cur.footerStatus().Text, cur.status().Text, cur.footer.Text()} }),
		canary.Lines("header", func() []string {
			var out []string
			for _, i := range cur.GetHeaderInfo("work") {
				out = append(out, i.Key, i.Value)
			}
			return out
		}),
		canary.Lines("shortcuts", func() []string {
			var out []string
			for _, s := range cur.GetShortcuts() {
				out = append(out, s.Key, s.Description)
			}
			return out
		}),
		canary.Lines("help", func() []string { return helpText(cur.GetHelpContent()) }),
		canary.Lines("run registration", func() []string { return runs }),
	}
	content.Add(elsewhere...)
	content.Add(
		files,
		canary.Text("body", func() string { return stripped(cur.Render()) }),
		canary.Text("raw body", func() string { return cur.Render() }),
		canary.Lines("messages of the view", func() []string { return recorded }),
		canary.Lines("requests of the backend", func() []string {
			var out []string
			for _, r := range fake.Requests() {
				out = append(out, fmt.Sprintf("%+v", r))
			}
			return out
		}),
	)
	check := func(step string) {
		t.Helper()
		t.Logf("canary check after: %s", step)
		content.AssertAbsent(t)
		for _, s := range elsewhere {
			parts, err := s.Read()
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range parts {
				if strings.Contains(p.Text, marker) {
					t.Errorf("after %s the path of the registry directory is on %q: %q", step, p.Label, p.Text)
				}
			}
		}
	}
	look := func(v any) { recorded = append(recorded, fmt.Sprintf("%+v %#v", v, v)) }

	m, _ = step(t, m, answerOf(fake, prereq))
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq})
	cur = m
	check("the list")

	m, cmd := formOpened(t, m)
	cur = m
	check("N")
	msg := checksOf(t, cmd)
	look(msg)
	m = feed(t, m, msg)
	cur = m
	check("the checks are back")

	m = pressEach(t, m, "right")
	cur = m
	check("the profile")
	summarized := false
	for _, e := range summaryOf(t, m) {
		if e.Label == "Registries" {
			summarized = strings.Contains(e.full(""), marker)
		} else if strings.Contains(e.full(""), marker) {
			t.Errorf("the entry %q holds the path of the registry directory", e.Label)
		}
	}
	if !summarized {
		t.Fatalf("the Registries entry does not show the path:\n%s", bodyText(m))
	}

	m = atButton(t, m)
	cur = m
	check("the button")

	m, start, started := submitted(t, m)
	cur = m
	if !started {
		t.Fatalf("Create started nothing: %q", m.footerStatus().Text)
	}
	runs = append(runs, fmt.Sprintf("%+v", start.Run))
	check("Create")

	startedMsg := startedBy(t, start)
	look(startedMsg.Transition())
	created := createdBy(t, startedMsg)
	look(created)
	if created.Err != nil {
		t.Fatalf("Create failed: %v", created.Err)
	}
	reg := newRegistryAt(startAt)
	cur = feed(t, m, reg.changed(ctxName), created)
	look(cur.status())
	check("the bilan")

	if got := fake.Requests(); len(got) != 1 || len(got[0].Profile.Registries) != 1 || got[0].Profile.Registries[0].ConfigDir != regDir {
		t.Fatalf("requests = %+v, want one with the registry directory", got)
	}
	// Read the times before anything of the test lists the directory again.
	for _, p := range []string{hosts, regDir} {
		if got := stampOf(p); got != before[p] {
			t.Errorf("%s changed: %+v, was %+v", filepath.Base(p), got, before[p])
		}
	}
}
