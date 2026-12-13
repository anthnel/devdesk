package gitexec

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// measuredTrace2 is what trace2 (GIT_TRACE2_EVENT) wrote for the top-level `git commit` when a hook of the repository ran
// (GG-33a, DEVDESK-935), as git wrote it. The lines are raw JSON, kept as they came but for the fields that belong to the
// machine and the run, which are placeholders: `sid` (`<sid>` for the command, `<sid>/<child sid>` for a git a hook started,
// `<other sid>` for any other), `time`, `pid`, `t_rel` and `t_abs`, and `file` and `line` (the place in git's own source,
// which moves with a patch release). Only four events are kept: version, child_start, child_exit and exit.
//
// The table holds NO production type on purpose: it says what git wrote, whatever reads it. The note is
// docs/measurements/2026-12-12-commit-hooks.md; each row has a `### <ID>` section there, with the lines of its git version
// in a code block under "trace2 (git <version>)". Rules, the ones of the other measured tables:
//
//   - a row is added only after it was observed, on the git it names; a git other than the one a row names skips it (the
//     weekly job `Git 2.32 (minimum)` replays the 2.32.7 rows, the machine of a developer the rows of its own git);
//   - TestMeasuredTrace2LinesAreInTheMeasurement fails on a row the note does not hold line for line,
//     TestMeasuredTrace2LinesLeakNothing on a path or a name of the machine, and TestMeasuredTrace2LinesReplayOnThisGit runs
//     the rows of the git of the machine and fails when git writes otherwise;
//   - the commands are raw (no executor): the Commit profile neutralizes the hooks until this story, and a table of what git
//     writes is not a table of what the executor allows. Maintenance is off on the command line, as the executor sets it.
type measuredTrace2 struct {
	ID       string
	Git      string
	Scenario string
	Hooks    []measuredT2Hook
	Exit     int
	Lines    []string
	Anchors  []string
}

// measuredT2Hook is a hook as the replay writes it: `#!/bin/sh` and the body, unless Raw gives the whole file.
type measuredT2Hook struct {
	Name    string
	Body    string
	Raw     string
	NotExec bool
}

var measuredTrace2Rows = []measuredTrace2{
	{ID: "pre-commit-exit-3", Git: "2.47.3", Scenario: "a pre-commit that says why and exits 3", Exit: 1,
		Hooks: []measuredT2Hook{
			{Name: "pre-commit", Body: `echo "pre says no" >&2; exit 3`},
		},
		Lines: []string{
			`{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":3,"t_rel":<t>}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}`,
		},
		Anchors: []string{"### pre-commit-exit-3"}},
	{ID: "pre-commit-killed-by-signal", Git: "2.47.3", Scenario: "a pre-commit that kills itself with SIGTERM", Exit: 1,
		Hooks: []measuredT2Hook{
			{Name: "pre-commit", Body: `kill -TERM $$`},
		},
		Lines: []string{
			`{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":143,"t_rel":<t>}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}`,
		},
		Anchors: []string{"### pre-commit-killed-by-signal"}},
	{ID: "pre-commit-exit-143", Git: "2.47.3", Scenario: "a pre-commit that exits 143 by itself", Exit: 1,
		Hooks: []measuredT2Hook{
			{Name: "pre-commit", Body: `exit 143`},
		},
		Lines: []string{
			`{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":143,"t_rel":<t>}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}`,
		},
		Anchors: []string{"### pre-commit-exit-143"}},
	{ID: "post-commit-exit-5", Git: "2.47.3", Scenario: "a post-commit that says why and exits 5", Exit: 0,
		Hooks: []measuredT2Hook{
			{Name: "post-commit", Body: `echo "post says no" >&2; exit 5`},
		},
		Lines: []string{
			`{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"post-commit","use_shell":false,"argv":[".git/hooks/post-commit"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":5,"t_rel":<t>}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}`,
		},
		Anchors: []string{"### post-commit-exit-5"}},
	{ID: "post-index-change-exit-1", Git: "2.47.3", Scenario: "a post-index-change that fails", Exit: 0,
		Hooks: []measuredT2Hook{
			{Name: "post-index-change", Body: `echo "pic fails" >&2; exit 1`},
		},
		Lines: []string{
			`{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"post-index-change","use_shell":false,"argv":[".git/hooks/post-index-change","0","0"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":1,"t_rel":<t>}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}`,
		},
		Anchors: []string{"### post-index-change-exit-1"}},
	{ID: "reference-transaction-refuses", Git: "2.47.3", Scenario: "a reference-transaction that refuses the prepared state", Exit: 128,
		Hooks: []measuredT2Hook{
			{Name: "reference-transaction", Body: `[ "$1" = prepared ] && { echo "rt refuses" >&2; exit 1; }; exit 0`},
		},
		Lines: []string{
			`{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"reference-transaction","use_shell":false,"argv":[".git/hooks/reference-transaction","prepared"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":1,"t_rel":<t>}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":1,"child_class":"hook","hook_name":"reference-transaction","use_shell":false,"argv":[".git/hooks/reference-transaction","aborted"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":1,"pid":<pid>,"code":0,"t_rel":<t>}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":128}`,
		},
		Anchors: []string{"### reference-transaction-refuses"}},
	{ID: "hook-not-executable", Git: "2.47.3", Scenario: "a pre-commit that is not executable", Exit: 0,
		Hooks: []measuredT2Hook{
			{Name: "pre-commit", Body: `echo ran >&2`, NotExec: true},
		},
		Lines: []string{
			`{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}`,
		},
		Anchors: []string{"### hook-not-executable"}},
	{ID: "hook-bad-interpreter", Git: "2.47.3", Scenario: "a pre-commit whose shebang names a program that is not there", Exit: 1,
		Hooks: []measuredT2Hook{
			{Name: "pre-commit", Raw: "#!/nonexistent/interp\n"},
		},
		Lines: []string{
			`{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":-1,"t_rel":<t>}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}`,
		},
		Anchors: []string{"### hook-bad-interpreter"}},
	{ID: "all-six-hooks", Git: "2.47.3", Scenario: "the six hooks a commit runs", Exit: 0,
		Hooks: []measuredT2Hook{
			{Name: "pre-commit", Body: `echo "OUT-pre-commit"; echo "ERR-pre-commit" >&2`},
			{Name: "prepare-commit-msg", Body: `echo "OUT-prepare-commit-msg"; echo "ERR-prepare-commit-msg" >&2`},
			{Name: "commit-msg", Body: `echo "OUT-commit-msg"; echo "ERR-commit-msg" >&2`},
			{Name: "post-commit", Body: `echo "OUT-post-commit"; echo "ERR-post-commit" >&2`},
			{Name: "reference-transaction", Body: `echo "OUT-reference-transaction"; echo "ERR-reference-transaction" >&2`},
			{Name: "post-index-change", Body: `echo "OUT-post-index-change"; echo "ERR-post-index-change" >&2`},
		},
		Lines: []string{
			`{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"post-index-change","use_shell":false,"argv":[".git/hooks/post-index-change","0","0"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":0,"t_rel":<t>}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":1,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":1,"pid":<pid>,"code":0,"t_rel":<t>}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":2,"child_class":"hook","hook_name":"prepare-commit-msg","use_shell":false,"argv":[".git/hooks/prepare-commit-msg",".git/COMMIT_EDITMSG","message"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":2,"pid":<pid>,"code":0,"t_rel":<t>}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":3,"child_class":"hook","hook_name":"commit-msg","use_shell":false,"argv":[".git/hooks/commit-msg",".git/COMMIT_EDITMSG"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":3,"pid":<pid>,"code":0,"t_rel":<t>}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":4,"child_class":"hook","hook_name":"reference-transaction","use_shell":false,"argv":[".git/hooks/reference-transaction","prepared"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":4,"pid":<pid>,"code":0,"t_rel":<t>}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":5,"child_class":"hook","hook_name":"reference-transaction","use_shell":false,"argv":[".git/hooks/reference-transaction","committed"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":5,"pid":<pid>,"code":0,"t_rel":<t>}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":6,"child_class":"hook","hook_name":"reference-transaction","use_shell":false,"argv":[".git/hooks/reference-transaction","aborted"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":6,"pid":<pid>,"code":0,"t_rel":<t>}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":7,"child_class":"hook","hook_name":"reference-transaction","use_shell":false,"argv":[".git/hooks/reference-transaction","prepared"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":7,"pid":<pid>,"code":0,"t_rel":<t>}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":8,"child_class":"hook","hook_name":"reference-transaction","use_shell":false,"argv":[".git/hooks/reference-transaction","committed"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":8,"pid":<pid>,"code":0,"t_rel":<t>}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":9,"child_class":"hook","hook_name":"post-commit","use_shell":false,"argv":[".git/hooks/post-commit"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":9,"pid":<pid>,"code":0,"t_rel":<t>}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}`,
		},
		Anchors: []string{"### all-six-hooks"}},
	{ID: "pre-commit-stages-a-file-and-succeeds", Git: "2.47.3", Scenario: "a pre-commit that runs git add itself: its own events carry a child session", Exit: 0,
		Hooks: []measuredT2Hook{
			{Name: "pre-commit", Body: `echo c > c; git add c`},
		},
		Lines: []string{
			`{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}`,
			`{"event":"version","sid":"<sid>/<child sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}`,
			`{"event":"exit","sid":"<sid>/<child sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":0,"t_rel":<t>}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}`,
		},
		Anchors: []string{"### pre-commit-stages-a-file-and-succeeds"}},
	{ID: "hook-forges-a-line-in-the-trace", Git: "2.47.3", Scenario: "a pre-commit that appends a forged exit line to the trace file, then exits 3", Exit: 1,
		Hooks: []measuredT2Hook{
			{Name: "pre-commit", Body: `printf "{\"event\":\"child_exit\",\"sid\":\"forged\",\"child_id\":0,\"code\":0}\n" >> "$GIT_TRACE2_EVENT"; exit 3`},
		},
		Lines: []string{
			`{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"4","exe":"2.47.3"}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}`,
			`{"event":"child_exit","sid":"<other sid>","child_id":0,"code":0}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":3,"t_rel":<t>}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}`,
		},
		Anchors: []string{"### hook-forges-a-line-in-the-trace"}},
	{ID: "hook-truncates-the-trace", Git: "2.47.3", Scenario: "a pre-commit that forges a line, empties the trace file, then exits 3", Exit: 1,
		Hooks: []measuredT2Hook{
			{Name: "pre-commit", Body: `printf "{\"event\":\"child_exit\",\"sid\":\"forged\",\"child_id\":0,\"code\":0}\n" >> "$GIT_TRACE2_EVENT"; : > "$GIT_TRACE2_EVENT"; exit 3`},
		},
		Lines: []string{
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":3,"t_rel":<t>}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}`,
		},
		Anchors: []string{"### hook-truncates-the-trace"}},
	{ID: "pre-commit-exit-3", Git: "2.32.7", Scenario: "a pre-commit that says why and exits 3", Exit: 1,
		Hooks: []measuredT2Hook{
			{Name: "pre-commit", Body: `echo "pre says no" >&2; exit 3`},
		},
		Lines: []string{
			`{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":3,"t_rel":<t>}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}`,
		},
		Anchors: []string{"### pre-commit-exit-3"}},
	{ID: "pre-commit-killed-by-signal", Git: "2.32.7", Scenario: "a pre-commit that kills itself with SIGTERM", Exit: 1,
		Hooks: []measuredT2Hook{
			{Name: "pre-commit", Body: `kill -TERM $$`},
		},
		Lines: []string{
			`{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":143,"t_rel":<t>}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}`,
		},
		Anchors: []string{"### pre-commit-killed-by-signal"}},
	{ID: "pre-commit-exit-143", Git: "2.32.7", Scenario: "a pre-commit that exits 143 by itself", Exit: 1,
		Hooks: []measuredT2Hook{
			{Name: "pre-commit", Body: `exit 143`},
		},
		Lines: []string{
			`{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":143,"t_rel":<t>}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}`,
		},
		Anchors: []string{"### pre-commit-exit-143"}},
	{ID: "post-commit-exit-5", Git: "2.32.7", Scenario: "a post-commit that says why and exits 5", Exit: 0,
		Hooks: []measuredT2Hook{
			{Name: "post-commit", Body: `echo "post says no" >&2; exit 5`},
		},
		Lines: []string{
			`{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"post-commit","use_shell":false,"argv":[".git/hooks/post-commit"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":5,"t_rel":<t>}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}`,
		},
		Anchors: []string{"### post-commit-exit-5"}},
	{ID: "post-index-change-exit-1", Git: "2.32.7", Scenario: "a post-index-change that fails", Exit: 0,
		Hooks: []measuredT2Hook{
			{Name: "post-index-change", Body: `echo "pic fails" >&2; exit 1`},
		},
		Lines: []string{
			`{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"post-index-change","use_shell":false,"argv":[".git/hooks/post-index-change","0","0"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":1,"t_rel":<t>}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}`,
		},
		Anchors: []string{"### post-index-change-exit-1"}},
	{ID: "reference-transaction-refuses", Git: "2.32.7", Scenario: "a reference-transaction that refuses the prepared state", Exit: 128,
		Hooks: []measuredT2Hook{
			{Name: "reference-transaction", Body: `[ "$1" = prepared ] && { echo "rt refuses" >&2; exit 1; }; exit 0`},
		},
		Lines: []string{
			`{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"reference-transaction","use_shell":false,"argv":[".git/hooks/reference-transaction","prepared"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":1,"t_rel":<t>}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":1,"child_class":"hook","hook_name":"reference-transaction","use_shell":false,"argv":[".git/hooks/reference-transaction","aborted"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":1,"pid":<pid>,"code":0,"t_rel":<t>}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":128}`,
		},
		Anchors: []string{"### reference-transaction-refuses"}},
	{ID: "hook-not-executable", Git: "2.32.7", Scenario: "a pre-commit that is not executable", Exit: 0,
		Hooks: []measuredT2Hook{
			{Name: "pre-commit", Body: `echo ran >&2`, NotExec: true},
		},
		Lines: []string{
			`{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}`,
		},
		Anchors: []string{"### hook-not-executable"}},
	{ID: "hook-bad-interpreter", Git: "2.32.7", Scenario: "a pre-commit whose shebang names a program that is not there", Exit: 1,
		Hooks: []measuredT2Hook{
			{Name: "pre-commit", Raw: "#!/nonexistent/interp\n"},
		},
		Lines: []string{
			`{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":-1,"t_rel":<t>}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}`,
		},
		Anchors: []string{"### hook-bad-interpreter"}},
	{ID: "all-six-hooks", Git: "2.32.7", Scenario: "the six hooks a commit runs", Exit: 0,
		Hooks: []measuredT2Hook{
			{Name: "pre-commit", Body: `echo "OUT-pre-commit"; echo "ERR-pre-commit" >&2`},
			{Name: "prepare-commit-msg", Body: `echo "OUT-prepare-commit-msg"; echo "ERR-prepare-commit-msg" >&2`},
			{Name: "commit-msg", Body: `echo "OUT-commit-msg"; echo "ERR-commit-msg" >&2`},
			{Name: "post-commit", Body: `echo "OUT-post-commit"; echo "ERR-post-commit" >&2`},
			{Name: "reference-transaction", Body: `echo "OUT-reference-transaction"; echo "ERR-reference-transaction" >&2`},
			{Name: "post-index-change", Body: `echo "OUT-post-index-change"; echo "ERR-post-index-change" >&2`},
		},
		Lines: []string{
			`{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"post-index-change","use_shell":false,"argv":[".git/hooks/post-index-change","0","0"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":0,"t_rel":<t>}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":1,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":1,"pid":<pid>,"code":0,"t_rel":<t>}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":2,"child_class":"hook","hook_name":"prepare-commit-msg","use_shell":false,"argv":[".git/hooks/prepare-commit-msg",".git/COMMIT_EDITMSG","message"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":2,"pid":<pid>,"code":0,"t_rel":<t>}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":3,"child_class":"hook","hook_name":"commit-msg","use_shell":false,"argv":[".git/hooks/commit-msg",".git/COMMIT_EDITMSG"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":3,"pid":<pid>,"code":0,"t_rel":<t>}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":4,"child_class":"hook","hook_name":"reference-transaction","use_shell":false,"argv":[".git/hooks/reference-transaction","prepared"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":4,"pid":<pid>,"code":0,"t_rel":<t>}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":5,"child_class":"hook","hook_name":"reference-transaction","use_shell":false,"argv":[".git/hooks/reference-transaction","committed"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":5,"pid":<pid>,"code":0,"t_rel":<t>}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":6,"child_class":"hook","hook_name":"post-commit","use_shell":false,"argv":[".git/hooks/post-commit"]}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":6,"pid":<pid>,"code":0,"t_rel":<t>}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}`,
		},
		Anchors: []string{"### all-six-hooks"}},
	{ID: "pre-commit-stages-a-file-and-succeeds", Git: "2.32.7", Scenario: "a pre-commit that runs git add itself: its own events carry a child session", Exit: 0,
		Hooks: []measuredT2Hook{
			{Name: "pre-commit", Body: `echo c > c; git add c`},
		},
		Lines: []string{
			`{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}`,
			`{"event":"version","sid":"<sid>/<child sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}`,
			`{"event":"exit","sid":"<sid>/<child sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":0,"t_rel":<t>}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":0}`,
		},
		Anchors: []string{"### pre-commit-stages-a-file-and-succeeds"}},
	{ID: "hook-forges-a-line-in-the-trace", Git: "2.32.7", Scenario: "a pre-commit that appends a forged exit line to the trace file, then exits 3", Exit: 1,
		Hooks: []measuredT2Hook{
			{Name: "pre-commit", Body: `printf "{\"event\":\"child_exit\",\"sid\":\"forged\",\"child_id\":0,\"code\":0}\n" >> "$GIT_TRACE2_EVENT"; exit 3`},
		},
		Lines: []string{
			`{"event":"version","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"evt":"2","exe":"2.32.7"}`,
			`{"event":"child_start","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"child_class":"hook","hook_name":"pre-commit","use_shell":false,"argv":[".git/hooks/pre-commit"]}`,
			`{"event":"child_exit","sid":"<other sid>","child_id":0,"code":0}`,
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":3,"t_rel":<t>}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}`,
		},
		Anchors: []string{"### hook-forges-a-line-in-the-trace"}},
	{ID: "hook-truncates-the-trace", Git: "2.32.7", Scenario: "a pre-commit that forges a line, empties the trace file, then exits 3", Exit: 1,
		Hooks: []measuredT2Hook{
			{Name: "pre-commit", Body: `printf "{\"event\":\"child_exit\",\"sid\":\"forged\",\"child_id\":0,\"code\":0}\n" >> "$GIT_TRACE2_EVENT"; : > "$GIT_TRACE2_EVENT"; exit 3`},
		},
		Lines: []string{
			`{"event":"child_exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"child_id":0,"pid":<pid>,"code":3,"t_rel":<t>}`,
			`{"event":"exit","sid":"<sid>","thread":"main","time":"<time>","file":"<file>","line":<line>,"t_abs":<t>,"code":1}`,
		},
		Anchors: []string{"### hook-truncates-the-trace"}},
}

const measuredTrace2Note = "../../docs/measurements/2026-12-12-commit-hooks.md"

// measuredT2Section returns the text of the "### <id>" section of the note, up to the next heading of level 2 or 3.
func measuredT2Section(t *testing.T, doc, id string) string {
	t.Helper()
	head := "### " + id + "\n"
	i := strings.Index(doc, head)
	if i < 0 {
		t.Fatalf("the note has no section %q", "### "+id)
	}
	rest := doc[i+len(head):]
	end := len(rest)
	for _, mark := range []string{"\n### ", "\n## "} {
		if j := strings.Index(rest, mark); j >= 0 && j < end {
			end = j
		}
	}
	return rest[:end]
}

// measuredT2Block returns the lines of the code block that follows "trace2 (git <version>)" in a section.
func measuredT2Block(sec, version string) ([]string, bool) {
	marker := "trace2 (git " + version + ")"
	i := strings.Index(sec, marker)
	if i < 0 {
		return nil, false
	}
	rest := sec[i+len(marker):]
	open := strings.Index(rest, "```")
	if open < 0 {
		return nil, false
	}
	rest = rest[open+3:]
	rest = rest[strings.Index(rest, "\n")+1:] // the rest of the opening fence line
	closing := strings.Index(rest, "```")
	if closing < 0 {
		return nil, false
	}
	return strings.Split(strings.TrimRight(rest[:closing], "\n"), "\n"), true
}

func TestMeasuredTrace2LinesAreInTheMeasurement(t *testing.T) {
	raw, err := os.ReadFile(measuredTrace2Note)
	if err != nil {
		t.Fatalf("the measurement note: %v", err)
	}
	doc := string(raw)
	for _, version := range []string{"2.47.3", "2.32.7"} {
		if !strings.Contains(doc, version) {
			t.Errorf("the note does not say it measured git %s", version)
		}
	}
	for _, m := range measuredTrace2Rows {
		name := m.ID + "@" + m.Git
		if len(m.Anchors) == 0 || len(m.Lines) == 0 {
			t.Errorf("%s has no anchor or no line", name)
		}
		for _, a := range m.Anchors {
			if !strings.Contains(doc, a) {
				t.Errorf("%s: %q is not in the note", name, a)
			}
		}
		sec := measuredT2Section(t, doc, m.ID)
		block, ok := measuredT2Block(sec, m.Git)
		if !ok {
			t.Errorf("%s: its section of the note has no block under %q", name, "trace2 (git "+m.Git+")")
			continue
		}
		if !slices.Equal(block, m.Lines) {
			t.Errorf("%s: the block of the note and the table differ\nnote:  %q\ntable: %q", name, block, m.Lines)
		}
		if !strings.Contains(sec, "git exit code: "+strconv.Itoa(m.Exit)) {
			t.Errorf("%s: its section of the note has no line %q", name, "git exit code: "+strconv.Itoa(m.Exit))
		}
	}
}

// A measured line holds nothing of the machine: placeholders for the session, the time and the place in git's source, and a
// hook argv that is relative to the work tree.
func TestMeasuredTrace2LinesLeakNothing(t *testing.T) {
	bad := []string{"/home/", "/tmp/", "/var/", "/Users/", `C:\`, os.TempDir()}
	if u := os.Getenv("USER"); len(u) >= 4 {
		bad = append(bad, u)
	}
	if h := os.Getenv("HOME"); len(h) >= 4 {
		bad = append(bad, h)
	}
	digits := regexp.MustCompile(`"(sid|time)":"[^<]|"pid":[0-9]|"t_(rel|abs)":[0-9]|"line":[0-9]`)
	for _, m := range measuredTrace2Rows {
		for _, line := range m.Lines {
			for _, b := range bad {
				if b != "" && b != "/" && strings.Contains(line, b) {
					t.Errorf("%s@%s holds %q: %s", m.ID, m.Git, b, line)
				}
			}
			if digits.MatchString(line) {
				t.Errorf("%s@%s: a field of the machine or of the run is not a placeholder: %s", m.ID, m.Git, line)
			}
			if !json.Valid([]byte(strings.NewReplacer("<sid>/<child sid>", "x", "<other sid>", "x", "<sid>", "x", "<time>", "x", "<file>", "x").Replace(placeholderNumbers(line)))) {
				t.Errorf("%s@%s: not JSON once its placeholders are filled: %s", m.ID, m.Git, line)
			}
		}
	}
}

// placeholderNumbers turns the numeric placeholders (`<pid>`, `<t>`, `<line>`) into a number so a line can be checked as JSON.
func placeholderNumbers(line string) string {
	return strings.NewReplacer("<pid>", "1", "<t>", "1", "<line>", "1").Replace(line)
}

var (
	measuredT2Sid  = regexp.MustCompile(`"sid":"[^"]*"`)
	measuredT2Time = regexp.MustCompile(`"time":"[^"]*"`)
	measuredT2Pid  = regexp.MustCompile(`"pid":-?[0-9]+`)
	measuredT2T    = regexp.MustCompile(`"t_(rel|abs)":[0-9.]+`)
	measuredT2File = regexp.MustCompile(`"file":"[^"]*","line":[0-9]+`)
)

// measuredT2Normalize reads a trace2 event file the way the table was made: the four kept events, the session of each line
// replaced by what it is to the first line's, the fields of the machine by placeholders.
func measuredT2Normalize(t *testing.T, file string) []string {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		t.Fatalf("no trace2 file: %v", err)
	}
	defer func() { _ = f.Close() }()
	var top string
	var out []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var e struct {
			Event string `json:"event"`
			SID   string `json:"sid"`
		}
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("a trace2 line that is not JSON: %q", line)
		}
		if top == "" {
			top = e.SID
		}
		if !slices.Contains([]string{"version", "child_start", "child_exit", "exit"}, e.Event) {
			continue
		}
		sid := "<other sid>"
		switch {
		case e.SID == top:
			sid = "<sid>"
		case strings.HasPrefix(e.SID, top+"/"):
			sid = "<sid>/<child sid>"
		}
		line = measuredT2Sid.ReplaceAllLiteralString(line, `"sid":"`+sid+`"`)
		line = measuredT2Time.ReplaceAllLiteralString(line, `"time":"<time>"`)
		line = measuredT2Pid.ReplaceAllLiteralString(line, `"pid":<pid>`)
		line = measuredT2T.ReplaceAllString(line, `"t_$1":<t>`)
		line = measuredT2File.ReplaceAllLiteralString(line, `"file":"<file>","line":<line>`)
		out = append(out, line)
	}
	return out
}

// The rows of the git of the machine, run raw with trace2 on: what git writes is what the table says it wrote.
func TestMeasuredTrace2LinesReplayOnThisGit(t *testing.T) {
	skip.OnWindows(t, "the hooks of the table are POSIX shell scripts and nothing of the Windows side was measured")
	have := gitrepo.GitVersion(t)
	ran := 0
	for _, m := range measuredTrace2Rows {
		t.Run(m.ID+"@"+m.Git, func(t *testing.T) {
			parts := strings.Split(m.Git, ".")
			major, _ := strconv.Atoi(parts[0])
			minor, _ := strconv.Atoi(parts[1])
			if have.Major != major || have.Minor != minor {
				t.Skipf("the lines were measured on git %s, this git is %s", m.Git, have)
			}
			ran++
			r := gitrepo.New(t)
			r.WriteFile("s", "s\n")
			if res := r.Try("--literal-pathspecs", "add", "--", "s"); res.Err != nil {
				t.Fatalf("git add: %v\n%s", res.Err, res.Stderr)
			}
			dir := filepath.Join(r.GitDir, "hooks")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			for _, h := range m.Hooks {
				text := h.Raw
				if text == "" {
					text = "#!/bin/sh\n" + h.Body + "\n"
				}
				mode := os.FileMode(0o755)
				if h.NotExec {
					mode = 0o644
				}
				if err := os.WriteFile(filepath.Join(dir, h.Name), []byte(text), mode); err != nil {
					t.Fatal(err)
				}
			}
			message := filepath.Join(t.TempDir(), "MESSAGE")
			if err := os.WriteFile(message, []byte("msg\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			trace := filepath.Join(t.TempDir(), "trace2.json")
			env := append(r.Env(),
				"GIT_AUTHOR_NAME="+gitrepo.AuthorName, "GIT_AUTHOR_EMAIL="+gitrepo.AuthorEmail,
				"GIT_COMMITTER_NAME="+gitrepo.AuthorName, "GIT_COMMITTER_EMAIL="+gitrepo.AuthorEmail,
				"GIT_TRACE2_EVENT="+trace)
			res := r.TryWith(env, "-c", "maintenance.auto=false", "-c", "gc.auto=0",
				"commit", "--quiet", "--cleanup=whitespace", "--file="+message)
			if res.ExitCode != m.Exit {
				t.Errorf("git exit code %d, measured %d\n%s", res.ExitCode, m.Exit, res.Stderr)
			}
			got := measuredT2Normalize(t, trace)
			if !slices.Equal(got, m.Lines) {
				t.Errorf("trace2 wrote\n%s\nmeasured\n%s", strings.Join(got, "\n"), strings.Join(m.Lines, "\n"))
			}
		})
	}
	if ran == 0 {
		t.Skipf("no row was measured on git %s", have)
	}
}
