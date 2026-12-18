package gitview

import (
	"fmt"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/viewer"
)

// GG-33a (DEVDESK-935, S8): what a hook prints can hold a secret (an environment dump, a token in a URL). It reaches the
// viewer and nothing else: not the journal, not the footer, not the sentence of the result, not the registry the jobs view and
// MCP read, not a file under HOME or the temporary directory. The test types nothing secret: the HOOK prints `token=canary`,
// the way a hook that echoes its environment would.

func TestWhatAHookPrintsIsOnlyInTheViewer(t *testing.T) {
	cases := map[string]struct {
		hook, body  string
		opensItself bool
	}{
		"a hook that fails (the panel opens by itself)": {"pre-commit", `echo "token=` + canary.Value + `" >&2; exit 3`, true},
		"a hook that succeeds (the key shows it)":       {"post-commit", `echo "token=` + canary.Value + `" >&2`, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := withHook(t, stagedOnly, tc.hook, shHook(tc.body))
			logs := canary.CaptureLog(t, "log")
			tmp := tmpDirOf(t)
			f := typed(t, r, "msg")
			// the view isolated HOME when it opened: the surface is built after, on the directory the code writes to
			home, files := canary.Home(t)
			canary.AssertWired(t, home, files)
			env := canary.Environ("environment")

			f.key("enter")
			res, seen := finishSeeing(t, f)

			// where it IS: the result, the document the router is asked to open, the viewer's screen
			src := presentedSource(t, f, seen, tc.opensItself)
			canary.AssertPresent(t, canary.Static("result output", res.Output))
			canary.AssertPresent(t, canary.Static("document", loadText(t, src)))
			canary.AssertPresent(t, canary.Static("viewer screen", shown(loaded(t, src))))

			// where it is NOT
			canary.AssertAbsent(t,
				logs,
				canary.Static("footer message", f.g.footer),
				canary.Static("footer", footerBlock(f.m)),
				canary.Static("screen", screen(f.m)),
				canary.Static("detail", res.Detail),
				canary.Static("refusal", res.Refusal.Text),
				canary.Static("log text", res.LogText()),
				canary.Static("registry detail", res.Transition().Detail),
				canary.Static("registry (what :jobs and MCP read)", fmt.Sprintf("%+v %+v", f.g.reg.Snapshot(), f.g.reg.Failures())),
				files,
				canary.Files("temporary directory", tmp),
				env,
			)
		})
	}
}

// presentedSource is the document the view gives for the output: by itself for a failed hook, by the key otherwise.
func presentedSource(t *testing.T, f *flow, seen []tea.Msg, opensItself bool) viewer.Source {
	t.Helper()
	if opensItself {
		return theOnlyRequest(t, seen)
	}
	if n := len(openRequests(seen)); n != 0 {
		t.Fatalf("the view asked to open %d document(s) for a hook that succeeded", n)
	}
	_, reqs, _ := pressedKey(t, f.m, hookOutputKey)
	if len(reqs) != 1 || reqs[0].Source == nil {
		t.Fatalf("the key opened %d document(s)", len(reqs))
	}
	return reqs[0].Source
}
