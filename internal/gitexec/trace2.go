package gitexec

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"path/filepath"
	"slices"
)

// The hooks of a commit, from the trace2 event stream of git (GG-33a). git exits 1 whatever the code of a failed hook
// and 0 when `post-commit` fails (measured on git 2.47.3), so the name and the code of a hook are read from the
// events `child_start` and `child_exit` that git writes to GIT_TRACE2_EVENT. It is indicative: a hook sees the
// variable and can write to the file, so what is read here is said in words and never decides whether a commit
// exists (HEAD does).

const (
	// traceVariable is the one trace2 variable the executor sets, for the Commit profile only; every inherited
	// GIT_* variable is dropped by environment.
	traceVariable = "GIT_TRACE2_EVENT"
	// traceFile is the name of the file in the private directory of the message.
	traceFile = "trace2.json"
	// traceConfigParams and traceEnvVars are the two variables that decide which configuration keys and environment
	// variables trace2 copies into the file. An empty value does NOT switch them off (git falls back to the trace2.configParams
	// and trace2.envVars keys of the user's configuration: measured on git 2.47.3), so each names one that matches nothing:
	// a secret of the user's configuration or environment never reaches a file a hook can read.
	traceConfigParams   = "GIT_TRACE2_CONFIG_PARAMS"
	traceNoConfigParams = "devdesk.trace2.nothing"
	traceEnvVars        = "GIT_TRACE2_ENV_VARS"
	traceNoEnvVars      = "DEVDESK_TRACE2_NOTHING"
	// maxHookRuns bounds the runs kept.
	maxHookRuns = 32
	// maxTraceLine bounds one line; a longer one is skipped.
	maxTraceLine = 64 << 10
)

// maxTraceBytes bounds what is read of the trace file. Every git a hook starts writes its events to the same file (400
// `git rev-parse` are about 1 MB) and the end of the hook is the last of them, so the cap is far above what a hook
// plausibly writes; a variable so a test can lower it.
var maxTraceBytes = 64 << 20

// HookRun is one run of a hook that git reported through trace2 during a commit.
type HookRun struct {
	// Name is one of CommitHookNames, or HookConfigured for a hook of the configuration whose name is not in that list.
	Name string
	// Code is the exit code git saw; 0 when !Ended.
	Code int
	// Ended is false when git never reported the end of the hook (it was stopped with the group).
	Ended bool
}

// HookConfigured is the Name of a hook that is not one of CommitHookNames.
const HookConfigured = "configured"

// CommitHookNames are the six hooks a commit can run, in no order.
var CommitHookNames = [...]string{"pre-commit", "prepare-commit-msg", "commit-msg", "post-commit", "reference-transaction", "post-index-change"}

// traceEvent is the part of a trace2 event the parser reads.
type traceEvent struct {
	Event      string   `json:"event"`
	SID        string   `json:"sid"`
	ChildID    *int     `json:"child_id"`
	ChildClass string   `json:"child_class"`
	HookName   string   `json:"hook_name"`
	Argv       []string `json:"argv"`
	Code       *int     `json:"code"`
}

// readHookTrace reads the trace file of a commit and returns the hooks it reports and whether the reading may have missed
// some: the file could not be opened as the regular file git made (a hook swapped it for a FIFO or a link, or removed it), or
// it is longer than maxTraceBytes. A file that cannot be read gives no hook.
func readHookTrace(path string) (runs []HookRun, incomplete bool) {
	f, ok := openTrace(path)
	if !ok {
		return nil, true
	}
	defer func() { _ = f.Close() }()
	return scanHookTrace(f, maxTraceBytes)
}

// parseHookTrace is scanHookTrace without the flag.
func parseHookTrace(r io.Reader, max int) []HookRun {
	runs, _ := scanHookTrace(r, max)
	return runs
}

// scanHookTrace reads the trace2 event stream of a commit and returns the hooks of the command's own session, in the
// order they started, at most 32, and whether the stream goes on past max bytes (what follows is not read: the answer may
// miss the end of a hook). The session is the sid of the first event (git writes `version` first); an event of another
// sid, a nested `parent/child` one included, is not ours. It is read line by line and nothing but the hook runs is kept,
// so what it holds does not grow with the file; it skips a line that is not a JSON object and never fails.
func scanHookTrace(r io.Reader, max int) ([]HookRun, bool) {
	lr := &io.LimitedReader{R: r, N: int64(max)}
	br := bufio.NewReaderSize(lr, 16<<10)
	var (
		sid  string
		runs []HookRun
		open = map[int]int{} // child_id -> index in runs
	)
	for {
		line, ok := nextLine(br)
		// once the session is known, only a line that mentions a child can matter: the others (the events of every git
		// a hook starts are most of the file) are not parsed
		if line != nil && (sid == "" || bytes.Contains(line, childMarker)) {
			var ev traceEvent
			if json.Unmarshal(line, &ev) == nil && ev.Event != "" {
				if sid == "" {
					sid = ev.SID
				}
				if ev.SID == sid {
					runs = apply(runs, open, ev)
				}
			}
		}
		if !ok {
			break
		}
	}
	incomplete := false
	if lr.N <= 0 {
		var b [1]byte
		_, err := io.ReadFull(r, b[:])
		incomplete = err == nil
	}
	return runs, incomplete
}

// childMarker is in the line of every child_start and child_exit event.
var childMarker = []byte(`"child_`)

// apply folds one event of the session into the runs.
func apply(runs []HookRun, open map[int]int, ev traceEvent) []HookRun {
	if ev.ChildID == nil {
		return runs
	}
	switch ev.Event {
	case "child_start":
		if ev.ChildClass != "hook" || len(runs) >= maxHookRuns {
			return runs
		}
		open[*ev.ChildID] = len(runs)
		return append(runs, HookRun{Name: hookName(ev)})
	case "child_exit":
		if i, ok := open[*ev.ChildID]; ok && ev.Code != nil {
			runs[i].Code, runs[i].Ended = *ev.Code, true
			delete(open, *ev.ChildID)
		}
	}
	return runs
}

// hookName is the name git gave the hook, or the base name of its program for a git that gives none, and
// HookConfigured for anything that is not one of the six.
func hookName(ev traceEvent) string {
	name := ev.HookName
	if name == "" && len(ev.Argv) > 0 {
		name = filepath.Base(ev.Argv[0])
	}
	if slices.Contains(CommitHookNames[:], name) {
		return name
	}
	return HookConfigured
}

// nextLine returns the next line (without its end), nil for a blank line or one longer than maxTraceLine, and ok
// false at the end of the input. A last line with no newline is returned too: a cut one fails to parse.
func nextLine(br *bufio.Reader) (line []byte, ok bool) {
	var buf []byte
	tooLong := false
	for {
		chunk, err := br.ReadSlice('\n')
		if !tooLong {
			if len(buf)+len(chunk) > maxTraceLine {
				tooLong, buf = true, nil
			} else {
				buf = append(buf, chunk...)
			}
		}
		switch err {
		case nil:
			return trimLine(buf, tooLong), true
		case bufio.ErrBufferFull:
			continue
		default:
			return trimLine(buf, tooLong), false
		}
	}
}

func trimLine(b []byte, tooLong bool) []byte {
	b = bytes.TrimSpace(b)
	if tooLong || len(b) == 0 {
		return nil
	}
	return b
}
