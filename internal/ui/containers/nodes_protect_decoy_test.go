package containers

import (
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/testutil"
)

// OC-86 (DEVDESK-973), the extension of the OC-50 canary (guard G9): a decoy directory (a .env with
// SECRET=canary, Compose files naming the value) is the current directory while a selection that
// holds nodes is deleted, `P` runs with stopped nodes in the list and `D` is refused on a node.
// The value is on none of the surfaces, the decoy is left as it was made, no argv holds `compose`,
// and the engine receives `stop`/`rm` for the containers that are not nodes and for no node.
func TestComposeDecoyReachesNothingWhenNodesAreProtected(t *testing.T) {
	forEachEngine(t, func(t *testing.T, shape engine.Shape) {
		home, homeFiles := canary.Home(t)
		canary.AssertWired(t, home, homeFiles)
		logs := canary.CaptureLog(t, "DevDesk log")
		decoy := composeDecoyDir(t)
		canary.AssertPresent(t, decoy.Surface())

		rows := protRows()
		others := protNamed("alpha", "golf")
		exchanges := selDeleteExchanges(others...)
		fake := installScopeWith(t, shape, psFull(rows...), exchanges...)

		var seen canary.Recorder
		show := func(m Model) {
			seen.Record(ansi.Strip(m.Render()))
			seen.Record(footerText(m, 160))
			seen.Record(m.footer.Text())
		}
		var surfaces canary.Surfaces
		surfaces.Add(
			homeFiles, logs, canary.Environ("DevDesk process environment"),
			seen.Surface("every screen, modal and footer shown"),
			canary.Lines("engine argv", engineArgv(fake)),
			canary.Lines("engine child environment", engineEnviron(fake)),
		)

		m := protModel(t, rows...)
		show(m)

		// D on a node: refused.
		refused := selectNamed(t, m, "bravo")
		refused, _ = step(t, refused, testutil.Key(keymap.Delete))
		show(refused)

		// D on a selection with two nodes: confirmed, the nodes stay out.
		o := &scopeOutcome{}
		sel := marked(t, m, "alpha", "bravo", "charlie", "golf")
		sel = o.pressDelete(t, sel)
		show(sel)
		sel = o.affirm(t, sel)
		sel = o.finish(t, sel)
		show(sel)

		var want []string
		for _, argv := range selDeleteJournal(others...) {
			want = append(want, strings.Join(argv, " "))
		}
		sort.Strings(want)
		if got := journalLines(fake); !slices.Equal(got, want) {
			t.Errorf("engine calls = %q, want exactly %q", got, want)
		}
		for _, call := range fake.Invocations() {
			if word := composeArgvWord(call.Args); word != "" {
				t.Errorf("the engine was asked %q: the word %q holds compose (S7)", call.Args, word)
			}
		}
		surfaces.AssertAbsent(t)
		decoy.AssertUntouched(t)
	})
}
