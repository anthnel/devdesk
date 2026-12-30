package app

// DEVDESK-1045, criteria 5 and 6: enter on the Remediation tab opens the diff in the
// viewer the router keeps, nothing can be written from there, and esc comes back to
// the tab as it was, its keys answering as before.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cache"
	"github.com/anthnel/devdesk/internal/command"
	"github.com/anthnel/devdesk/internal/dockerfile"
	"github.com/anthnel/devdesk/internal/remediation"
	"github.com/anthnel/devdesk/internal/scan"
	"github.com/anthnel/devdesk/internal/testutil/fakecli"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/security"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	uiviewer "github.com/anthnel/devdesk/internal/ui/viewer"
)

func TestTheRemediationDiffOpensInTheViewerAndEscComesBackUnchanged(t *testing.T) {
	testutil.FastTimers(t, &components.FooterMsgDuration)
	testutil.FastTimers(t, &animationBlinkInterval)

	var lines []string
	for range 10 {
		lines = append(lines, "# before")
	}
	lines = append(lines, "FROM golang:1.21 AS build")
	for range 20 {
		lines = append(lines, "# between")
	}
	lines = append(lines, "FROM alpine:3.18 AS final", "# after")
	content := strings.Join(lines, "\n") + "\n"
	dir := gitrepo.NotARepository(t)
	dockerfilePath := filepath.Join(dir, "Dockerfile")
	if err := os.WriteFile(dockerfilePath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	// Coming back to :sec reloads its inventory, which lists the images: an engine
	// that holds none. The write confirmation asks git, which is not faked, so the
	// real one stays on PATH behind the fake docker.
	path := os.Getenv("PATH")
	fakecli.Install(t, fakecli.Scenario{
		{Tool: "docker", Args: []string{"image", "ls"}, Prefix: true},
		{Tool: "docker", Args: []string{"system", "df"}, Prefix: true},
	}, "docker")
	t.Setenv("PATH", os.Getenv("PATH")+string(os.PathListSeparator)+path)

	a := routerAt(t, &bareView{}, 180, 24)
	a.views[command.ViewSecurity] = security.NewWithPreloadedResult(a.config, nil,
		&scan.Result{Target: dir, TargetType: scan.TargetDirectory})
	pump(t, a, a.switchView(command.ViewSecurity))
	// The commands of the tab are dropped: they would list tags and digests from
	// real registries. The answer is fed below instead.
	for range security.TabRemediation {
		feedKey(t, a, testutil.Key("tab"))
	}

	candidates := map[string]string{"golang:1.21": "golang:1.23", "alpine:3.18": "alpine:3.21"}
	var entries []remediation.Entry
	results := map[string]cache.RemediationEntry{}
	for _, st := range dockerfile.Parse([]byte(content)).Stages {
		entries = append(entries, remediation.Entry{
			File: "Dockerfile", Stage: st, StageLabel: st.Name, Image: st.Image,
			Candidates: []string{candidates[st.Image]},
		})
		results[candidates[st.Image]] = cache.RemediationEntry{High: 1}
	}
	a.Update(security.RemediationDiscoveredMsg{Target: dir, Entries: entries, Results: results})

	// rows: golang, its candidate, alpine, its candidate
	for _, key := range []string{"down", "space", "down", "down", "space"} {
		pump(t, a, feedKey(t, a, testutil.Key(key)))
	}
	before := ansi.Strip(a.Render())

	open := func() string {
		t.Helper()
		pump(t, a, feedKey(t, a, testutil.Key("enter")))
		if a.currentView != command.ViewViewer {
			t.Fatalf("current view = %q, want the viewer:\n%s", a.currentView, ansi.Strip(a.Render()))
		}
		return ansi.Strip(a.views[command.ViewViewer].(uiviewer.Model).Render())
	}
	diff := open()
	if origin := a.views[command.ViewViewer].(uiviewer.Model).OriginView; origin != command.ViewSecurity {
		t.Errorf("origin = %q", origin)
	}
	// 180 cells: two columns, and the unchanged lines around each change
	for _, want := range []string{"│", "FROM golang:1.23", "# before"} {
		if !strings.Contains(diff, want) {
			t.Errorf("the viewer lacks %q:\n%s", want, diff)
		}
	}
	if headers := a.views[command.ViewViewer].(uiviewer.Model).GetHeaderInfo("ctx"); !strings.HasPrefix(headers[1].Value, "diff") {
		t.Errorf("the header says %q", headers[1].Value)
	}

	// ctrl+r keeps the line on top
	for range 4 {
		pump(t, a, feedKey(t, a, testutil.Key("down")))
	}
	scrolled := ansi.Strip(a.views[command.ViewViewer].(uiviewer.Model).Render())
	if scrolled == diff {
		t.Fatalf("setup: the diff does not scroll at this height:\n%s", diff)
	}
	// a context line changes on disk, so that a ctrl+r that does nothing shows
	edited := strings.Replace(content, "# after", "# later", 1)
	if err := os.WriteFile(dockerfilePath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	pump(t, a, feedKey(t, a, testutil.Key("ctrl+r")))
	if a.currentView != command.ViewViewer {
		t.Fatalf("ctrl+r left the viewer for %q", a.currentView)
	}
	if got := ansi.Strip(a.views[command.ViewViewer].(uiviewer.Model).Render()); got != strings.ReplaceAll(scrolled, "# after", "# later") || got == scrolled {
		t.Errorf("after ctrl+r:\n%s\nwant the same lines, with # later for # after:\n%s", got, scrolled)
	}
	if err := os.WriteFile(dockerfilePath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	// nothing is written from the viewer
	pump(t, a, feedKey(t, a, testutil.Key("ctrl+o")))
	if a.currentView != command.ViewViewer || strings.Contains(ansi.Strip(a.Render()), "Write Dockerfile") {
		t.Errorf("ctrl+o did something in the viewer:\n%s", ansi.Strip(a.Render()))
	}

	pump(t, a, feedKey(t, a, testutil.Key("esc")))
	if a.currentView != command.ViewSecurity {
		t.Fatalf("current view = %q, want security", a.currentView)
	}
	if after := ansi.Strip(a.Render()); after != before {
		t.Errorf("the tab changed:\n%s\nwant:\n%s", after, before)
	}

	// the keys of the tab still answer: release and choose again, the same diff, the write confirmation
	pump(t, a, feedKey(t, a, testutil.Key("space")))
	pump(t, a, feedKey(t, a, testutil.Key("space")))
	if after := ansi.Strip(a.Render()); after != before {
		t.Errorf("releasing and choosing again changed the tab:\n%s", after)
	}
	if again := open(); again != diff {
		t.Errorf("a second enter shows:\n%s\nwant:\n%s", again, diff)
	}
	pump(t, a, feedKey(t, a, testutil.Key("esc")))
	pump(t, a, feedKey(t, a, testutil.Key("ctrl+o")))
	modal := ansi.Strip(a.Render())
	for _, want := range []string{"Write Dockerfile", "Dockerfile:11  golang:1.21 -> golang:1.23", "Dockerfile:32  alpine:3.18 -> alpine:3.21"} {
		if !strings.Contains(modal, want) {
			t.Errorf("the confirmation lacks %q:\n%s", want, modal)
		}
	}
	if got, err := os.ReadFile(dockerfilePath); err != nil || string(got) != content {
		t.Errorf("the Dockerfile changed: %v\n%s", err, got)
	}

	// S still scans; its commands are dropped, they would pull from real registries
	pump(t, a, feedKey(t, a, testutil.Key("esc")))
	idle := ansi.Strip(a.Render())
	feedKey(t, a, testutil.Key("S"))
	if ansi.Strip(a.Render()) == idle {
		t.Errorf("S did nothing on the tab:\n%s", idle)
	}
}
