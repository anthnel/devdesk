package clusters

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/indicator"
	"github.com/anthnel/devdesk/internal/ui/testutil"
	"github.com/anthnel/devdesk/internal/ui/theme"
)

// OC-62 (DEVDESK-879), step 62a.2: the table, the header and the footer of the clusters level. The rows
// are built by hand here; the read that fills them is in read_test.go.

// ── Criterion 2: the columns and the cells ───────────────────────────────────

func TestTheColumnsAreTheOnesOfTheStory(t *testing.T) {
	m := newModel(t)
	var titles []string
	for _, shape := range m.table.Shapes() {
		titles = append(titles, shape.Title)
	}
	if want := []string{"", "Name", "Origin", "Nodes", "State"}; !slices.Equal(titles, want) {
		t.Errorf("columns = %q, want %q: no API, engine or version column (V3)", titles, want)
	}
	if !m.table.Shapes()[0].Indicator {
		t.Error("column 0 is not the activity column (datatable.IndicatorColumn)")
	}
}

func TestRowsShowNameOriginNodesAndState(t *testing.T) {
	m := loaded(t,
		rowOf(clusterOf("dev", 3, 0), cluster.OriginDevDesk),
		rowOf(clusterOf("ci", 0, 2), cluster.OriginOther),
		rowOf(clusterOf("empty", 0, 0), cluster.OriginOther),
		rowOf(clusterOf("mystery", 2, 0), cluster.OriginUnknown),
	)

	byName := map[string][]string{}
	for _, cells := range cellsOf(m) {
		byName[cells[1]] = cells[1:]
	}
	for name, want := range map[string][]string{
		"dev":     {"dev", "DevDesk", "3/3 running", "running"},
		"ci":      {"ci", "other", "0/2 running", "stopped"},
		"empty":   {"empty", "other", "-", "partial"}, // a cluster the tool lists with no node is not "stopped"
		"mystery": {"mystery", "-", "2/2 running", "running"},
	} {
		if got := byName[name]; !slices.Equal(got, want) {
			t.Errorf("row %s = %q, want %q", name, got, want)
		}
	}
	if got := namesOf(m); !slices.Equal(got, []string{"ci", "dev", "empty", "mystery"}) {
		t.Errorf("the rows open sorted by name: %q", got)
	}
	for _, title := range []string{"Name", "Origin", "Nodes", "State"} {
		if !strings.Contains(plainRender(m), title) {
			t.Errorf("the table does not show its %q column:\n%s", title, plainRender(m))
		}
	}
}

// A partial cluster: some nodes run, some do not.
func TestAPartialClusterCountsItsRunningNodes(t *testing.T) {
	m := loaded(t, rowOf(clusterOf("part", 1, 2), cluster.OriginDevDesk))
	if got := cellsOf(m)[0][1:]; !slices.Equal(got, []string{"part", "DevDesk", "1/3 running", "partial"}) {
		t.Errorf("row = %q", got)
	}
}

// Criterion 3, the view's side: the counts of a row are those of its own nodes (the grouping by label is
// held by internal/kind/list_test.go).
func TestTwoClustersDoNotMixTheirNodes(t *testing.T) {
	a := clusterOf("alpha", 2, 2)
	b := clusterOf("beta", 1, 0)
	m := loaded(t, rowOf(a, cluster.OriginDevDesk), rowOf(b, cluster.OriginOther))

	got := map[string][]string{}
	for _, cells := range cellsOf(m) {
		got[cells[1]] = []string{cells[3], cells[4]}
	}
	if want := []string{"2/4 running", "partial"}; !slices.Equal(got["alpha"], want) {
		t.Errorf("alpha = %q, want %q", got["alpha"], want)
	}
	if want := []string{"1/1 running", "running"}; !slices.Equal(got["beta"], want) {
		t.Errorf("beta = %q, want %q", got["beta"], want)
	}
}

// The view derives the state of a row from its nodes through cluster.DeriveState, and never keeps one.
func TestTheStateOfARowIsDerivedFromItsNodes(t *testing.T) {
	c := clusterOf("dev", 3, 0)
	m := loaded(t, rowOf(c, cluster.OriginDevDesk))

	c.Nodes[1].Running = false
	m = feed(t, m, ClustersListedMsg{Seq: m.listSeq, Rows: []ClusterRow{rowOf(c, cluster.OriginDevDesk)}})

	if got := cellsOf(m)[0]; got[3] != "2/3 running" || got[4] != string(cluster.StatePartial) {
		t.Errorf("after a node stopped, the row = %q, want 2/3 running and partial", got)
	}
}

// ── Activity column (Rule 125) ───────────────────────────────────────────────

func TestActivityGlyphPerState(t *testing.T) {
	for _, tc := range []struct {
		name string
		c    cluster.Cluster
		want indicator.State
	}{
		{"running", clusterOf("a", 3, 0), indicator.Idle},
		{"stopped", clusterOf("b", 0, 2), indicator.Skipped},
		{"partial", clusterOf("c", 1, 2), indicator.Failed},
		{"no node found", clusterOf("d", 0, 0), indicator.Unknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := observedCluster(ClusterRow{Cluster: tc.c}); got != tc.want {
				t.Errorf("observedCluster = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestEachStateShowsItsGlyphInTheTable(t *testing.T) {
	m := loaded(t,
		rowOf(clusterOf("a", 3, 0), cluster.OriginDevDesk),
		rowOf(clusterOf("b", 0, 2), cluster.OriginDevDesk),
		rowOf(clusterOf("c", 1, 2), cluster.OriginDevDesk),
		rowOf(clusterOf("d", 0, 0), cluster.OriginDevDesk),
	)
	view := m.Render()
	for _, state := range []indicator.State{indicator.Skipped, indicator.Failed, indicator.Unknown} {
		if glyph := indicator.Glyph(state, true); !strings.Contains(view, glyph) {
			t.Errorf("the table does not show the glyph %q of %v:\n%s", glyph, state, ansi.Strip(view))
		}
	}
	// A running cluster is at rest: its own icon, not a dot.
	if !strings.Contains(view, theme.IconKubernetes) {
		t.Errorf("a running cluster does not show the Kubernetes icon at rest:\n%s", ansi.Strip(view))
	}
	if strings.ContainsAny(ansi.Strip(view), indicator.Glyph(indicator.Running, true)+indicator.Glyph(indicator.Running, false)) {
		t.Error("a running dot in the table: nothing is running in a cluster list, a read is not a row's activity")
	}
}

// The State word takes the colour of the glyph (Rule 125): the row has one colour source.
func TestTheStateWordTakesTheColourOfTheGlyph(t *testing.T) {
	m := loaded(t,
		rowOf(clusterOf("aa", 3, 0), cluster.OriginDevDesk), // the cursor is here
		rowOf(clusterOf("bb", 1, 2), cluster.OriginDevDesk), // partial, not selected
		rowOf(clusterOf("cc", 3, 0), cluster.OriginDevDesk), // running
	)
	fg := func(row, word string) string {
		t.Helper()
		for _, cells := range testutil.Cells(m.Render()) {
			var line strings.Builder
			for _, c := range cells {
				line.WriteString(c.Glyph)
			}
			text := line.String()
			if !strings.Contains(text, row) {
				continue
			}
			at := strings.LastIndex(text, word) // the State column is the last one
			if at < 0 {
				t.Fatalf("row %s has no %q: %q", row, word, text)
			}
			return cells[ansi.StringWidth(text[:at])].FG
		}
		t.Fatalf("no row %s in\n%s", row, ansi.Strip(m.Render()))
		return ""
	}
	if got, want := fg("bb", "partial"), theme.Hex(indicator.Color(indicator.Failed)); got != want {
		t.Errorf("the word partial is %s, want the colour of the failed glyph %s", got, want)
	}
	if got, want := fg("cc", "running"), theme.Hex(indicator.Color(indicator.Idle)); got != want {
		t.Errorf("the word running (of the State column) is %s, want %s", got, want)
	}
}

// ── V17: untrusted names are drawn printable ─────────────────────────────────

const hostileName = "ev\x1b[2Jil\u202ename"

func TestUntrustedNamesAreDrawnPrintable(t *testing.T) {
	hostile := clusterOf("zz", 1, 0)
	hostile.Name = hostileName
	m := loaded(t,
		ClusterRow{Cluster: hostile, Origin: cluster.OriginOther},
		rowOf(clusterOf("zz", 1, 0), cluster.OriginOther), // sorts after: the cursor stays on the hostile one
	)

	t.Run("the table", func(t *testing.T) {
		view := m.Render()
		for _, bad := range []string{"\x1b[2J", "\u202e"} {
			if strings.Contains(view, bad) {
				t.Errorf("the table holds %q", bad)
			}
		}
		if !strings.Contains(ansi.Strip(view), "evil?name") {
			t.Errorf("the table does not show the printable name:\n%s", ansi.Strip(view))
		}
		if got := cellsOf(m)[0][1]; got != "evil?name" {
			t.Errorf("the name cell = %q, want %q: Rule 122, the cell is measured", got, "evil?name")
		}
	})

	t.Run("the footer line of the selected row", func(t *testing.T) {
		if got, want := m.rowLine(), "evil?name — 1 of 1 node running"; got != want {
			t.Errorf("rowLine() = %q, want %q", got, want)
		}
		footer := m.RenderFooter(160)
		for _, bad := range []string{"\x1b[2J", "\u202e"} {
			if strings.Contains(footer, bad) {
				t.Errorf("the footer holds %q", bad)
			}
		}
	})

	t.Run("the filter matches what is drawn", func(t *testing.T) {
		f := typeText(t, feed(t, m, testutil.Key("/")), "evil?name")
		if got := len(f.table.Visible()); got != 1 {
			t.Errorf("%d rows match the drawn name, want 1: Search must read the printable text", got)
		}
	})
}

func TestTheToolVersionOfTheHeaderIsDrawnPrintable(t *testing.T) {
	p := cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, Caps: testCaps(), Detected: true,
		Tool: cluster.Tool{Path: toolPath, Version: "0.9\x1b]0;pwned\x07\u202e"}})
	m := loadedWith(t, newModel(t), p)

	got := headerValue(t, m, cluster.ToolHeaderKey)

	if want := "0.9? (untested)"; got != want {
		t.Errorf("the tool entry = %q, want %q", got, want)
	}
}

// ── V9: the header ───────────────────────────────────────────────────────────

func headerValue(t *testing.T, m Model, key string) string {
	t.Helper()
	for _, info := range m.GetHeaderInfo("work") {
		if info.Key == key {
			return info.Value
		}
	}
	t.Fatalf("the header has no %q entry: %+v", key, m.GetHeaderInfo("work"))
	return ""
}

func TestHeaderCountsVisibleClusters(t *testing.T) {
	m := loaded(t,
		rowOf(clusterOf("dev", 3, 0), cluster.OriginDevDesk),
		rowOf(clusterOf("prod", 2, 0), cluster.OriginOther),
		rowOf(clusterOf("ci", 0, 2), cluster.OriginOther),
	)
	if got, want := headerValue(t, m, "Clusters"), "3 (2 running)"; got != want {
		t.Errorf("Clusters = %q, want %q", got, want)
	}

	filtered := feed(t, m, testutil.Key("/"))
	filtered = typeText(t, filtered, "ci")
	filtered = feed(t, filtered, testutil.Key("enter"))
	if got, want := headerValue(t, filtered, "Clusters"), "1 (0 running)"; got != want {
		t.Errorf("Clusters with the filter /ci = %q, want %q: the header counts the rows on screen", got, want)
	}
}

// A partial cluster is not running: "running" counts the clusters whose every node runs.
func TestHeaderRunningCountsOnlyWholeClusters(t *testing.T) {
	m := loaded(t,
		rowOf(clusterOf("a", 3, 0), cluster.OriginDevDesk),
		rowOf(clusterOf("b", 1, 2), cluster.OriginDevDesk),
		rowOf(clusterOf("c", 0, 0), cluster.OriginDevDesk),
	)
	if got, want := headerValue(t, m, "Clusters"), "3 (1 running)"; got != want {
		t.Errorf("Clusters = %q, want %q", got, want)
	}
}

// The entry holds the version alone: a long path (a WinGet install) truncated the version away.
func TestHeaderShowsTheToolVersion(t *testing.T) {
	longPath := `C:\Users\someone\AppData\Local\Microsoft\WinGet\Packages\Vendor.Tool_Microsoft.Winget.Source_8wekyb3d8bbwe\tool.exe`
	for name, tt := range map[string]struct{ path, version, want string }{
		"a tested version":                {toolPath, toolVersion, toolVersion},
		"a long path":                     {longPath, toolVersion, toolVersion},
		"a version that was not tested":   {longPath, "9.9.9", "9.9.9 (untested)"},
		"a version the tool did not give": {toolPath, "", "version unknown"},
	} {
		t.Run(name, func(t *testing.T) {
			p := cluster.Assess(cluster.Facts{Platform: cluster.PlatformLinux, Caps: testCaps(), Detected: true,
				Tool: cluster.Tool{Path: tt.path, Version: tt.version}})
			m := loadedWith(t, newModel(t), p)
			if got := headerValue(t, m, cluster.ToolHeaderKey); got != tt.want {
				t.Errorf("%s = %q, want %q", cluster.ToolHeaderKey, got, tt.want)
			}
		})
	}
}

// A column too narrow for the version itself says nothing rather than a part of it.
func TestAVersionThatCannotFitIsNotCut(t *testing.T) {
	m := feed(t, loaded(t), testutil.Resize(50, 20))
	if got := headerValue(t, m, cluster.ToolHeaderKey); got != "…" {
		t.Errorf("%s = %q, want the ellipsis: a cut version reads as another one", cluster.ToolHeaderKey, got)
	}
}

// Both entries are always there, with a dash for the tool until there is a line (V9): a header that
// moves is unreadable.
func TestTheHeaderHasTheSameTwoEntriesInEveryState(t *testing.T) {
	states := map[string]Model{
		"before any answer": newModel(t),
		"blocked":           loadedWith(t, newModel(t), prereqOn(cluster.PlatformDarwin)),
		"with rows":         loaded(t, threeClusters()...),
	}
	for name, m := range states {
		var keys []string
		for _, info := range m.GetHeaderInfo("work") {
			keys = append(keys, info.Key)
		}
		if want := []string{"Clusters", cluster.ToolHeaderKey}; !slices.Equal(keys, want) {
			t.Errorf("%s: header keys = %q, want %q", name, keys, want)
		}
	}

	for name, m := range map[string]Model{
		"before any answer": states["before any answer"],
		"blocked":           states["blocked"],
	} {
		if got := headerValue(t, m, cluster.ToolHeaderKey); got != "-" {
			t.Errorf("%s: %s = %q, want a dash", name, cluster.ToolHeaderKey, got)
		}
	}
}

// The dash is dimmed: it says there is nothing, a value would not be.
func TestTheDashOfTheToolEntryIsDimmed(t *testing.T) {
	style := func(m Model) string {
		for _, info := range m.GetHeaderInfo("work") {
			if info.Key == cluster.ToolHeaderKey {
				return info.Style.Render("x")
			}
		}
		return ""
	}
	dash, value := style(newModel(t)), style(loaded(t))
	if dash == "" || value == "" || dash == value {
		t.Errorf("the dash and a tool line are drawn alike (%q and %q): the dash is dimmed", dash, value)
	}
}

// ── V10 and criterion 4: the footer of the selected row ──────────────────────

func selectName(t *testing.T, m Model, name string) Model {
	t.Helper()
	m, _ = press(t, m, "home")
	for range 20 {
		if row, ok := m.table.Selected(); ok && row.Cluster.Name == name {
			return m
		}
		m, _ = press(t, m, "down")
	}
	t.Fatalf("no row named %q: %q", name, namesOf(m))
	return m
}

func TestFooterSaysTheSelectedClusterNodes(t *testing.T) {
	long := strings.Repeat("n", 60)
	m := loaded(t,
		rowOf(clusterOf("dev", 3, 0), cluster.OriginDevDesk),
		rowOf(clusterOf("solo", 1, 0), cluster.OriginDevDesk),
		rowOf(clusterOf("empty", 0, 0), cluster.OriginOther),
		rowOf(clusterOf("ci", 0, 2), cluster.OriginOther),
		rowOf(clusterOf("part", 1, 2), cluster.OriginOther),
		rowOf(clusterOf(long, 1, 0), cluster.OriginOther),
	)
	for name, want := range map[string]string{
		"dev":   "dev — 3 of 3 nodes running",
		"solo":  "solo — 1 of 1 node running",
		"empty": "empty — no node found",
		"ci":    "ci — 0 of 2 nodes running",
		"part":  "part — 1 of 3 nodes running",
		long:    theme.TruncateWidth(long, 40) + " — 1 of 1 node running",
	} {
		sel := selectName(t, m, name)
		if got := sel.rowLine(); got != want {
			t.Errorf("rowLine() on %.12s = %q, want %q", name, got, want)
		}
		if got := footerLine(sel); !strings.Contains(got, want) {
			t.Errorf("the footer on %.12s = %q, want it to say %q", name, got, want)
		}
	}
}

// The line is derived, never a message: moving the cursor arms no timer (Rule 128).
func TestTheRowLineArmsNoTimer(t *testing.T) {
	m := loaded(t, threeClusters()...)
	next, cmd := press(t, m, "down")
	if cmd != nil {
		t.Errorf("moving the cursor returned a Cmd (%d messages): the line of a row is derived, with no timer", len(testutil.Msgs(cmd)))
	}
	if next.footer.IsSet() {
		t.Errorf("moving the cursor set the footer message %q", next.footer.Text())
	}
	if footerLine(next) == "" {
		t.Error("the footer is empty on a selected row")
	}
}

// The glyph of the row's state is in the footer once (the activity guard, criterion 5), and a running
// cluster, at rest, has none.
func TestTheFooterOfARowCarriesItsGlyphOnce(t *testing.T) {
	m := loaded(t, threeClusters()...)
	for name, state := range map[string]indicator.State{
		"ci":   indicator.Skipped,
		"part": indicator.Failed,
	} {
		footer := footerLine(selectName(t, m, name))
		glyph := indicator.Glyph(state, true)
		if n := strings.Count(footer, glyph); n != 1 {
			t.Errorf("the footer of %s holds the glyph %q %d times, want once: %q", name, glyph, n, footer)
		}
	}
	if footer := footerLine(selectName(t, m, "dev")); strings.ContainsAny(footer, "●○⊗⊖◌") {
		t.Errorf("the footer of a running cluster carries a glyph: %q", footer)
	}
}

// ── V10: the order of the status line ────────────────────────────────────────

func TestStatusOrder(t *testing.T) {
	const down = "Cannot reach the Docker daemon — is it running?"
	engineOff := func(t *testing.T, m Model) Model {
		t.Helper()
		return feed(t, m, ClustersListedMsg{Seq: m.listSeq, Err: engineDownError(dockerUnreachable())})
	}
	unanswered := prereqWithDetectError(fmt.Errorf("the tool did not answer"))

	for _, tc := range []struct {
		name         string
		build        func(t *testing.T) Model
		want         string
		wantLevel    components.Level
		wantActivity bool
	}{
		{
			name: "the load of an empty table beats the state of the engine",
			build: func(t *testing.T) Model {
				m := engineOff(t, loadedWith(t, newModel(t), unanswered))
				m, _ = step(t, m, answerOf(fakeBackend(), unanswered)) // ctrl+r: a read is in flight again
				return m
			},
			want: "Loading clusters...", wantActivity: true,
		},
		{
			name:      "the engine beats a notice",
			build:     func(t *testing.T) Model { return engineOff(t, loadedWith(t, newModel(t), unanswered)) },
			want:      down,
			wantLevel: components.LevelError,
		},
		{
			name:      "an Error notice beats the selected row",
			build:     func(t *testing.T) Model { return loadedWith(t, newModel(t), unanswered, threeClusters()...) },
			want:      cluster.NoticeToolUnanswered,
			wantLevel: components.LevelError,
		},
		{
			name:      "a blocking verdict is an Error notice",
			build:     func(t *testing.T) Model { return loadedWith(t, newModel(t), prereqOn(cluster.PlatformDarwin)) },
			want:      cluster.ReasonPlatform,
			wantLevel: components.LevelError,
		},
		{
			name: "the selected row beats an Info notice",
			build: func(t *testing.T) Model {
				return clearMessage(t, loadedWith(t, newModel(t), prereqWithVersion(untestedVersion), rowOf(clusterOf("dev", 3, 0), cluster.OriginDevDesk)))
			},
			want: "dev — 3 of 3 nodes running",
		},
		{
			name: "an Info notice, with no row",
			build: func(t *testing.T) Model {
				return clearMessage(t, loadedWith(t, newModel(t), prereqWithVersion(untestedVersion)))
			},
			want: cluster.NoticeVersionUntested,
		},
		{
			name:  "nothing to say",
			build: func(t *testing.T) Model { return loadedWith(t, newModel(t), prereqOK()) },
			want:  "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := tc.build(t)
			st := m.status()

			if got := footerLine(m); !strings.Contains(got, tc.want) || (tc.want == "" && got != "") {
				t.Errorf("the footer says %q, want %q", got, tc.want)
			}
			if st.Level != tc.wantLevel {
				t.Errorf("status level = %v, want %v", st.Level, tc.wantLevel)
			}
			if st.Activity != tc.wantActivity {
				t.Errorf("status Activity = %v, want %v", st.Activity, tc.wantActivity)
			}
			if m.WantsBlink() != tc.wantActivity {
				t.Errorf("WantsBlink() = %v, want %v: the dot blinks while a load is shown, and only then", m.WantsBlink(), tc.wantActivity)
			}
		})
	}
}

// ── Rule 139: the body is always the table ───────────────────────────────────

func TestTheBodyIsAlwaysTheTable(t *testing.T) {
	engineOff := func(t *testing.T) Model {
		m := loadedWith(t, newModel(t), prereqOK())
		return feed(t, m, ClustersListedMsg{Seq: m.listSeq, Err: engineDownError(dockerUnreachable())})
	}
	filterNoMatch := func(t *testing.T) Model {
		m := loaded(t, threeClusters()...)
		m = typeText(t, feed(t, m, testutil.Key("/")), "zzzz")
		return feed(t, m, testutil.Key("enter"))
	}
	for name, m := range map[string]Model{
		"before any answer": newModel(t),
		"a read in flight": func() Model {
			m, _ := step(t, newModel(t), answerOf(fakeBackend(), prereqOK()))
			return m
		}(),
		"blocked":                loadedWith(t, newModel(t), prereqOn(cluster.PlatformDarwin)),
		"no tool":                loadedWith(t, newModel(t), prereqWithDetectError(cluster.NewError(cluster.ClassToolNotFound, cluster.OpDetect, cluster.Name{}, "", nil))),
		"an engine that is down": engineOff(t),
		"an empty list":          loadedWith(t, newModel(t), prereqOK()),
		"a filter with no match": filterNoMatch(t),
	} {
		view := plainRender(m)
		for _, title := range []string{"Name", "Origin", "Nodes", "State"} {
			if !strings.Contains(view, title) {
				t.Errorf("%s: the body lost its header %q:\n%s", name, title, view)
			}
		}
		for _, text := range []string{"Loading", cluster.ReasonPlatform, cluster.MsgToolNotFound, "Cannot reach", "No cluster"} {
			if strings.Contains(view, text) {
				t.Errorf("%s: the body shows the message %q: it belongs in the footer (Rule 139)\n%s", name, text, view)
			}
		}
	}
}

// ── Rule 116 and 115: the table fills the viewport, the footer is a footer ──

var frameSizes = [][2]int{{80, 24}, {100, 30}, {120, 35}, {175, 38}}

func TestTheTableFillsTheViewportAtEverySize(t *testing.T) {
	for _, size := range frameSizes {
		width, height := size[0], size[1]
		t.Run(fmt.Sprintf("%dx%d", width, height), func(t *testing.T) {
			for name, rows := range map[string][]ClusterRow{"with rows": threeClusters(), "empty": nil} {
				m := loadedWith(t, newModelAt(t, width, height), prereqOK(), rows...)

				if got, want := m.table.RenderedWidth(), width-2; got != want {
					t.Errorf("%s: RenderedWidth() = %d, want %d (Rule 116)", name, got, want)
				}
				for i, line := range strings.Split(m.Render(), "\n") {
					if w := ansi.StringWidth(line); w != width-2 {
						t.Errorf("%s: line %d of the table is %d cells wide, want %d: %q", name, i, w, width-2, ansi.Strip(line))
						break
					}
				}
				if bare := testutil.BareCells(m.Render()); len(bare) > 0 {
					t.Errorf("%s: %d cells of the table are on the terminal's default background (Rule 115), first %+v", name, len(bare), bare[0])
				}
			}
		})
	}
}

func TestTheFooterIsAsHighAsItSaysAndNoWiderThanTheTerminal(t *testing.T) {
	for _, size := range frameSizes {
		width, height := size[0], size[1]
		t.Run(fmt.Sprintf("%dx%d", width, height), func(t *testing.T) {
			m := loaded(t, threeClusters()...)
			m = feed(t, m, testutil.Resize(width, height))
			opened := feed(t, m, testutil.Key("/"))

			for name, state := range map[string]Model{"list": m, "filter open": opened, "before any answer": newModelAt(t, width, height)} {
				footer := state.RenderFooter(width)
				if got, want := lipgloss.Height(footer), state.GetFooterHeight(); got != want {
					t.Errorf("%s: the footer renders %d lines, GetFooterHeight() says %d (Rule 124)", name, got, want)
				}
				for i, line := range strings.Split(footer, "\n") {
					if w := ansi.StringWidth(line); w > width {
						t.Errorf("%s: footer line %d is %d cells wide in %d", name, i, w, width)
					}
				}
				if bare := testutil.BareCells(footer); len(bare) > 0 {
					t.Errorf("%s: %d footer cells are on the terminal's default background (Rule 115)", name, len(bare))
				}
			}
			if opened.GetFooterHeight() <= m.GetFooterHeight() {
				t.Errorf("the filter bar costs no line: %d with it, %d without (Rule 136 budgets it)", opened.GetFooterHeight(), m.GetFooterHeight())
			}
		})
	}
}

// ── The title and the legend ─────────────────────────────────────────────────

func TestTheTitleCarriesTheKubernetesIcon(t *testing.T) {
	m := newModel(t)
	if got, want := m.GetTitle(), theme.IconKubernetes+" Clusters"; got != want {
		t.Errorf("GetTitle() = %q, want %q", got, want)
	}
	if got := m.GetIcon(); got != "" {
		t.Errorf("GetIcon() = %q, want none: the title carries it", got)
	}
}

// ── The activity tables the router's guard reads ─────────────────────────────

func TestTheViewReportsItsTablesToTheActivityGuard(t *testing.T) {
	tables := newModel(t).ActivityTables()
	if len(tables) != 2 {
		t.Fatalf("ActivityTables() has %d tables, want the two (clusters and clusters/nodes): %v", len(tables), tables)
	}
	for _, name := range []string{"clusters", "clusters/nodes"} {
		table, ok := tables[name]
		if !ok {
			t.Fatalf("ActivityTables() has no %q table", name)
		}
		if shapes := table.Shapes(); len(shapes) == 0 || !shapes[0].Indicator {
			t.Errorf("the %q table does not start with the activity column", name)
		}
	}
}
