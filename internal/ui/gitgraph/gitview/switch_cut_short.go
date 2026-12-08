package gitview

import (
	"context"
	"log"
	"path/filepath"
	"strings"
	"time"

	"github.com/anthnel/devdesk/internal/fileinuse"
	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/logredact"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// What a switch says when git began it and could not finish it (GG-26c, DEVDESK-928). Two of the measured cases exit 0
// with an `error:` line and HEAD moved, so the exit code alone says "success" for a checkout that left files of the
// other branch behind (docs/measurements/2026-12-08-switch-cut-short.md). Nothing here reads a cause out of git's
// words but the closed table below: "in use by another process" is a sentence only a proof can earn, and git says the
// same for a lock and for other failures of the call it makes (a lock on Windows was measured as `Invalid argument`).

// failureClass is what the reason git gave for a file it could not write allows the view to say.
type failureClass int

const (
	// failureGeneric is any reason: the file is confirmed, nothing is claimed about why.
	failureGeneric failureClass = iota
	// failureTooLong is a name or a path no file system of the machine can hold.
	failureTooLong
)

// tooLongReasons are the texts of ENAMETOOLONG measured: git on Linux (`File name too long`) and git for Windows
// (`Filename too long`).
var tooLongReasons = []string{"File name too long", "Filename too long"}

// failedPath is a path git said it could not write and that the switch asked it to.
type failedPath struct {
	path  string
	class failureClass
	// wantsPresent says the switch expects the file to exist once it is done: true only for a file or a folder git
	// could not CREATE. A file git could not remove (`unable to unlink old`) is one the branch deletes, and a file
	// that is gone is then what the branch wanted, not a file left behind.
	wantsPresent bool
}

// The lines git says a path on, each whole and from its start: a file that is there and could not be removed, a file
// that could not be created, a path git could not look at (measured on Linux, git 2.47.3), and, measured on Windows
// (git 2.56.1.windows.1) and the only one that is `fatal:`, a FOLDER git could not create on the way to a file.
const (
	unlinkOldPrefix  = "error: unable to unlink old '"
	createFilePrefix = "error: unable to create file "
	cannotStatPrefix = "error: cannot stat '"
	createDirPrefix  = "fatal: cannot create directory at '"
	quoteThenReason  = "': "
	reasonSeparator  = ": "
	errorLinePrefix  = "error: "
	fatalLinePrefix  = "fatal: "
	maxSaidLines     = 3
)

// failedPaths reads the files git said it could not write, in the order it said them, each once. A path is accepted
// only when it is EXACTLY one the switch was to change (the value the switch asked for is the one confirmed, as
// isElsewhere does for a branch): a path git names that is not in the set, a prefix or an extension of one, another
// case, a dot segment, is never returned, so never shown or counted. The line must be one of the measured shapes,
// whole and from its start; a path that holds the separator of the shape, or a line break, is never read (the first
// separator ends the path, and the path it leaves is not in the set). An unmeasured reason on a measured shape is
// the generic class.
//
// The line of a folder names a folder, never a file: it is accepted only when it is exactly `<d>` for a path of the
// set that starts with `<d>/`, and it is the folder that is returned, so that what is shown is what git named and
// what was verified, and never anything but a folder of a file the switch writes.
func failedPaths(text string, set gitread.ChangedSet) []failedPath {
	var paths, folders map[string]bool
	var out []failedPath
	seen := map[string]bool{}
	for _, line := range textLines(text) {
		path, reason, folder, creates, ok := failureLine(line)
		if !ok || seen[path] {
			continue
		}
		if paths == nil {
			paths = make(map[string]bool, len(set.Paths))
			for _, p := range set.Paths {
				paths[p] = true
			}
		}
		if folder && folders == nil {
			folders = foldersOf(set.Paths)
		}
		if (folder && !folders[path]) || (!folder && !paths[path]) {
			continue
		}
		seen[path] = true
		out = append(out, failedPath{path: path, class: classOf(reason), wantsPresent: creates})
	}
	return out
}

// failureLine reads the path and the reason of one line of git's, when it has one of the measured shapes, and says
// whether the path is the one of a folder and whether the line is about something git could not create.
func failureLine(line string) (path, reason string, folder, creates, ok bool) {
	var rest, sep string
	switch {
	case strings.HasPrefix(line, unlinkOldPrefix):
		rest, sep = line[len(unlinkOldPrefix):], quoteThenReason
	case strings.HasPrefix(line, cannotStatPrefix):
		rest, sep = line[len(cannotStatPrefix):], quoteThenReason
	case strings.HasPrefix(line, createFilePrefix):
		rest, sep, creates = line[len(createFilePrefix):], reasonSeparator, true
	case strings.HasPrefix(line, createDirPrefix):
		rest, sep, folder, creates = line[len(createDirPrefix):], quoteThenReason, true, true
	default:
		return "", "", false, false, false
	}
	path, reason, ok = cutAt(rest, sep)
	return path, reason, folder, creates, ok
}

// foldersOf lists every folder a path of the set is in: `a/b/c` is in `a` and `a/b`.
func foldersOf(paths []string) map[string]bool {
	folders := map[string]bool{}
	for _, p := range paths {
		for i := 1; i < len(p); i++ {
			if p[i] == '/' {
				folders[p[:i]] = true
			}
		}
	}
	return folders
}

// cutAt splits at the first separator: a path, then a reason that is not empty.
func cutAt(rest, sep string) (path, reason string, ok bool) {
	path, reason, found := strings.Cut(rest, sep)
	if !found || path == "" || reason == "" {
		return "", "", false
	}
	return path, reason, true
}

func classOf(reason string) failureClass {
	for _, r := range tooLongReasons {
		if reason == r {
			return failureTooLong
		}
	}
	return failureGeneric
}

// hasErrorLine reports whether git said an `error:` line: what makes a switch that exited 0 a failure. A switch that
// said nothing of the sort starts no command after git.
func hasErrorLine(stderr string) bool {
	for _, line := range textLines(stderr) {
		if strings.HasPrefix(line, errorLinePrefix) {
			return true
		}
	}
	return false
}

// boundedText cuts a text that is read to maxSwitchText bytes, at the end of a line so that no line is read in part.
func boundedText(text string) string {
	if len(text) <= maxSwitchText {
		return text
	}
	text = text[:maxSwitchText]
	if i := strings.LastIndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	return text
}

// saidLines are the lines git said an error or a failure on (`error:` and `fatal:`), drawable and masked, the first
// few: the log's only holder of the words of a switch that is said in the view's own.
func saidLines(text string) []string {
	var lines []string
	// the whole text is looked at, each line cut to the bound before it is made drawable: an `error:` line that
	// comes after the bound is still in the log, since a switch that said one is a failure whatever it names
	for _, line := range textLines(text) {
		if (strings.HasPrefix(line, errorLinePrefix) || strings.HasPrefix(line, fatalLinePrefix)) && len(lines) < maxSaidLines {
			lines = append(lines, logLine(line[:min(len(line), maxSwitchText)]))
		}
	}
	return lines
}

// maxLogLineRunes bounds a line of git's in the log. A line that is longer keeps its start and its end: the end of a
// line git says a path on is the reason (`: Filename too long`), which a cut at the end of the line would lose.
const (
	maxLogLineRunes = 160
	logLineHead     = 60
)

// logLine makes a line of git's fit for the log: drawable, the credentials of a URL masked (before the cut, so that
// a cut never leaves half a secret), and cut in the middle when it is long.
func logLine(line string) string {
	r := []rune(logredact.URLs(components.Printable(line)))
	if len(r) > maxLogLineRunes {
		r = append(append(r[:logLineHead:logLineHead], '…'), r[len(r)-(maxLogLineRunes-logLineHead):]...)
	}
	return logredact.Line(string(r))
}

// switchSaidError is what git said when it exited 0 and still said it could not do something.
type switchSaidError struct{ lines []string }

func (e *switchSaidError) Error() string {
	if len(e.lines) == 0 {
		return "switch exited 0 but said an error line past what is read"
	}
	return "switch exited 0 but said: " + strings.Join(e.lines, "; ")
}

// afterSwitch is what is read once git is done: where HEAD is and the status, with every untracked file listed
// (a folder is one entry otherwise, and a file under it would not be told from the others). It runs under
// WithoutCancel, like git did: a result is never partly read because the user left.
type afterSwitch struct {
	head   gitread.HeadInfo
	herr   error
	status gitread.Status
	serr   error
}

func readStatusAfter(ctx context.Context, repo string, reads reader) (gitread.Status, error) {
	st, err := reads.status(context.WithoutCancel(ctx), repo, gitread.StatusRequest{Untracked: gitread.UntrackedAll})
	if err != nil {
		log.Printf("ERROR [ui/gitgraph] switch: the status could not be read after git: %s", gitgraph.Drawable(logText(err)))
	}
	return st, err
}

func readHeadAfter(ctx context.Context, repo string, reads reader) (gitread.HeadInfo, error) {
	head, err := reads.head(context.WithoutCancel(ctx), repo)
	if err != nil {
		log.Printf("ERROR [ui/gitgraph] switch: HEAD could not be read after a failure: %s", gitgraph.Drawable(logText(err)))
	}
	return head, err
}

// whereIs is the place of HEAD a sentence says.
func (a afterSwitch) whereIs() string {
	switch {
	case a.herr != nil:
		return gitgraph.HeadUnknown
	case a.head.Detached:
		return gitgraph.HeadDetachedCommit
	case a.head.Branch != "":
		return a.head.Branch
	}
	return gitgraph.HeadUnknown
}

// stateOf says what the switch left, from what was read after git, in one of four sentences and never a guessed
// count: HEAD on the branch the switch was for, at the commit it was on, with files of the set still not in the work
// tree is `n files not updated`; HEAD still where it started, at the same commit, with none of them changed is `no
// file was changed`; anything else (HEAD unreadable, detached or somewhere else, a status that cannot be read or is
// not whole) is the plain sentence of an incomplete switch with no count. named are the files git said it could not
// write: a file git could not create is no entry of the status, so it is counted when HEAD moved; and when HEAD did
// not move, nothing was written, so they are not counted.
func (a afterSwitch) stateOf(t switchTarget, set gitread.ChangedSet, named []failedPath) gitgraph.Refusal {
	incomplete := gitgraph.SwitchIncomplete(a.whereIs())
	if a.herr != nil || a.serr != nil || a.head.Detached || a.head.Branch == "" {
		return incomplete
	}
	left, known := gitgraph.NotUpdated(a.status, set)
	if !known {
		return incomplete
	}
	switch {
	case a.head.Branch == t.branch && t.tip != "" && a.head.Commit == t.tip:
		n := countWith(left, named, set)
		if n == 0 {
			return incomplete
		}
		return gitgraph.SwitchPartial(a.head.Branch, n)
	case t.head.Branch != "" && a.head.Branch == t.head.Branch && t.head.Head != "" && a.head.Commit == t.head.Head && len(left) == 0:
		return gitgraph.SwitchUnchanged(a.head.Branch)
	}
	return incomplete
}

// countWith counts the files left in the status and the files of the set git said it could not create, each once. A
// file git could not remove or look at is not added: when it is behind, the status already says so, and when it is
// gone, it is what the branch wanted.
func countWith(left []string, named []failedPath, set gitread.ChangedSet) int {
	all := make(map[string]bool, len(left)+len(named))
	for _, p := range left {
		all[p] = true
	}
	inSet := make(map[string]bool, len(named))
	for _, p := range set.Paths {
		inSet[p] = true
	}
	for _, f := range named {
		if inSet[f.path] && f.wantsPresent {
			all[f.path] = true
		}
	}
	return len(all)
}

// fileInUse is the proof of "in use by another process": a probe of the file itself, never git's words (a seam for
// the tests; the probe is Windows-only and says false everywhere else).
var fileInUse = fileinuse.InUse

// inWorkTree reports whether a path git named is a plain relative path of the work tree, in git's own form: no
// empty, `.` or `..` component, no root, no drive, no backslash and no colon (a volume, or a data stream on Windows),
// no NUL, no component Windows reads as something else: a device name (`CON`, `NUL`, `COM1`... in any case, with or
// without an extension) or a name that ends with a dot or a space (Windows drops them, so it names another file).
// The probe opens a file by the path it is given, and the view looks at it with Lstat, so a path that could leave the
// work tree, or name something other than a file of it, is never given to either (a legitimate name of these forms
// only gets the generic sentence).
func inWorkTree(path string) bool {
	if path == "" || strings.ContainsAny(path, "\\:\x00") {
		return false
	}
	for _, part := range strings.Split(path, "/") {
		if part == "" || part == "." || part == ".." || windowsReads(part) {
			return false
		}
	}
	return true
}

// windowsDevices are the names Windows reserves, upper case: a component whose stem (up to its first dot, trailing
// spaces dropped) is one of them is a device whatever its extension.
var windowsDevices = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true, "CONIN$": true, "CONOUT$": true,
	"COM¹": true, "COM²": true, "COM³": true, "LPT¹": true, "LPT²": true, "LPT³": true,
}

func init() {
	for i := '1'; i <= '9'; i++ {
		windowsDevices["COM"+string(i)] = true
		windowsDevices["LPT"+string(i)] = true
	}
}

// windowsReads reports whether Windows reads one component of a path as something other than the file it names.
func windowsReads(part string) bool {
	if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
		return true
	}
	stem, _, _ := strings.Cut(part, ".")
	return windowsDevices[strings.ToUpper(strings.TrimRight(stem, " "))]
}

// inUseProbeTimeout bounds the probe: it opens a file of the work tree, which may be on a share that does not answer,
// and the switch has ended and waits only for the sentence. A probe that is not back in time proves nothing (a seam
// for the tests).
var inUseProbeTimeout = 2 * time.Second

// provenInUse asks the probe about the file the sentence names, once, and says whether it proved the file held within
// inUseProbeTimeout. The path is the root of the repository joined to the path git named, in the separators of the
// system. The probe runs on a goroutine of its own and the answer of one that comes late is dropped.
func provenInUse(repo, path string) bool {
	if !inWorkTree(path) {
		return false
	}
	full := filepath.Join(repo, filepath.FromSlash(path))
	// The seams are read here, before the goroutine starts: a probe that answers after the bound must not read a
	// package variable a test (or anything else) has restored since.
	probe, bound := fileInUse, inUseProbeTimeout
	answer := make(chan bool, 1)
	go func() { answer <- probe(full) }()
	timer := time.NewTimer(bound)
	defer timer.Stop()
	select {
	case proven := <-answer:
		return proven
	case <-timer.C:
		log.Printf("WARN [ui/gitgraph] switch: the file probe did not answer in %v", bound)
		return false
	}
}

// namedFailure is the failure of a switch whose file git named: the sentence of its class and not git's words, and
// the state the switch left, for the line that says it after the cause. A file of the generic class is said to be in
// use only when the probe proves it; a name that is too long, a folder and every other reason never ask it.
func namedFailure(repo string, a afterSwitch, t switchTarget, set gitread.ChangedSet, named []failedPath, cause error) *refusalError {
	first := named[0]
	refusal := gitgraph.SwitchFileFailed(first.path)
	switch {
	case first.class == failureTooLong:
		refusal = gitgraph.SwitchPathTooLong(first.path)
	case isFile(first.path, set) && provenInUse(repo, first.path):
		refusal = gitgraph.SwitchFileInUse(first.path)
	}
	state := a.stateOf(t, set, named)
	return &refusalError{refusal: refusal, reread: RereadEverything, failed: true, cause: cause, state: state,
		left: newSwitchLeft(state, t, set, named)}
}

// isFile reports whether path is a file of the set (and so not the folder of a line `cannot create directory`).
func isFile(path string, set gitread.ChangedSet) bool {
	for _, p := range set.Paths {
		if p == path {
			return true
		}
	}
	return false
}

// classifyExitZero decides about a switch git said it finished: it is one unless git said an `error:` line, and a
// switch that said one never is. The status cannot clear it: it is blind to a file git never created (measurement 3
// of docs/measurements/2026-12-08-switch-cut-short.md), and a line git printed whole that the view cannot read (a
// path past the bound, a form nobody measured) names nothing, so "the status is clean" proves nothing about it. The
// failure names the file when a line of a measured shape does and the file is one the switch writes, and says only
// where HEAD is, with no count, when nothing is named; it always reads everything again and keeps the lines git said
// in the log (the cause). A status that cannot be read or is cut changes nothing of that: no count is guessed.
func classifyExitZero(ctx context.Context, repo string, reads reader, t switchTarget, set gitread.ChangedSet, res gitexec.Result) error {
	if !hasErrorLine(res.Stderr) {
		return nil
	}
	cause := &switchSaidError{lines: saidLines(res.Stderr)}
	named := failedPaths(boundedText(res.Stderr), set)
	var a afterSwitch
	a.status, a.serr = readStatusAfter(ctx, repo, reads)
	a.head, a.herr = readHeadAfter(ctx, repo, reads)
	if len(named) > 0 {
		return namedFailure(repo, a, t, set, named, cause)
	}
	state := a.stateOf(t, set, nil)
	return &refusalError{refusal: state, reread: RereadEverything, failed: true, cause: cause, left: newSwitchLeft(state, t, set, nil)}
}
