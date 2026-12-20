package gitgraph

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/ui/components"
)

// What the view says when a commit runs the hooks of the repository (GG-33a, DEVDESK-935, D243). All of it is pure: the
// view copies facts and shows what these functions return. The contract is the header of commit_hooks_test.go, which the
// measurement note docs/measurements/2026-12-12-commit-hooks.md corrects where the plan differed.
//
// A commit is "made" only when HEAD advanced and its first parent is the HEAD from before. Never by the trace of the hooks
// and never by the exit code of git: a trace is a datum a hook can forge, and git exits 0 when post-commit fails.

// Bounds of the lines the field and the footer show.
const (
	maxHooksLine     = 72 // a line of the field that names hooks
	maxConfiguredLen = 24 // the name of a hook of the configuration, cut with an ellipsis
	shortHashLen     = 7  // the hash of `Committed 1a2b3c4 on main`
)

// hookOrder is the order git starts the file hooks of a commit in (the order of gitread.CommitHooks).
var hookOrder = [6]string{"post-index-change", "pre-commit", "prepare-commit-msg", "commit-msg", "reference-transaction", "post-commit"}

// HooksLine is the lines of the field that name what a commit will run, none when there is nothing to say: the hooks of
// the repository (one line, at most maxHooksLine cells, a prefix of the list in git's order and ` and N more` for the rest),
// the hooks of the configuration, then one line for each hook git will skip because it is not executable.
func HooksLine(h gitread.CommitHooks) []string {
	var lines []string
	has := [6]bool{h.PostIndexChange, h.PreCommit, h.PrepareCommitMsg, h.CommitMsg, h.ReferenceTransaction, h.PostCommit}
	var names []string
	for i, n := range hookOrder {
		if has[i] {
			names = append(names, n)
		}
	}
	if len(names) > 0 {
		lines = append(lines, repositoryHooksLine(names))
	}
	if h.Configured > 0 {
		lines = append(lines, configuredHooksLine(h))
	}
	for _, n := range h.NotExecutableNames() {
		lines = append(lines, n+" is not executable: git will skip it")
	}
	return lines
}

const (
	repositoryHooksPrefix = "This repository's hooks will run: "
	configuredHooksPrefix = "Your configured hooks will run: "
)

// repositoryHooksLine names as many hooks as fit: the whole list when it fits, else the longest prefix (at least one
// name) that leaves room for ` and N more`.
func repositoryHooksLine(names []string) string {
	whole := repositoryHooksPrefix + strings.Join(names, ", ")
	if ansi.StringWidth(whole) <= maxHooksLine {
		return whole
	}
	for k := len(names) - 1; k >= 1; k-- {
		line := repositoryHooksPrefix + strings.Join(names[:k], ", ") + " and " + strconv.Itoa(len(names)-k) + " more"
		if ansi.StringWidth(line) <= maxHooksLine {
			return line
		}
	}
	return repositoryHooksPrefix + names[0] + " and " + strconv.Itoa(len(names)-1) + " more"
}

// configuredHooksLine names the first hook of the configuration, drawable and cut, then how many others.
func configuredHooksLine(h gitread.CommitHooks) string {
	name := ansi.Truncate(components.Printable(h.FirstConfigured), maxConfiguredLen, "…")
	if name == "" {
		name = "a hook"
	}
	line := configuredHooksPrefix + name
	if h.Configured > 1 {
		line += " and " + strconv.Itoa(h.Configured-1) + " more"
	}
	return line
}

// CommitEnd is how the one command of a commit ended, as the executor said it.
type CommitEnd int

// The ways the command ended.
const (
	EndedClean CommitEnd = iota
	EndedExit
	EndedSignal
	// EndedCancel is a command that esc stopped (GG-33b): a commit has no time limit, so a stop is the only way the view ends
	// one before git does.
	EndedCancel
)

// CommitRunFacts are the facts JudgeCommitRun reads, all copied by the view.
type CommitRunFacts struct {
	End                                  CommitEnd
	ExitCode                             int
	HeadBefore, HeadAfter, ParentOfAfter string // full hashes; HeadBefore "" is a branch with no commit
	HeadRead                             bool   // HeadAfter and ParentOfAfter were read
	Place                                CommitPlace
	// Stderr is git's standard error, the output of the hooks included, raw.
	Stderr string
	// GitRefusal is a refusal the view read from git's own lines (nothing staged, identity, unmerged), zero when none.
	GitRefusal Refusal
	HookRuns   []gitexec.HookRun
	// Announced says the field named at least one hook, so the extra reads were made.
	Announced               bool
	IndexBefore, IndexAfter gitread.IndexDigest
	Touched                 int
	TouchedKnown            bool
	AddedToCommit           int
	AddedKnown              bool
	Skipped                 []string
	// HooksIncomplete says the trace of the hooks could not be read in full (gitexec.Result.HooksIncomplete): HookRuns may
	// miss a hook.
	HooksIncomplete bool
	// LockLeft is the lock the probe found after a stop, relative to the git directory (`index.lock`,
	// `refs/heads/main.lock`), "" when there was no probe or it found none (GG-33b). It is a fact of the probe, not of the
	// trace, so it is said whether or not a hook was announced.
	LockLeft string
	// Signs says the configuration read at the press says the commit signs (CommitConfig.Signs: an unreadable commit.gpgSign
	// counts as true). The standard error is read for a failed signature only then: without a signature to make, a line that
	// looks like a signer's (a hook that cannot be executed prints `fatal: cannot exec`) is not one (GG-34).
	Signs bool
}

// CommitVerdict is what the view says of a commit whose hooks may have run.
type CommitVerdict struct {
	Made bool
	// Sentence is the line of the footer: `Committed ...` or the text of the refusal.
	Sentence string
	// Refusal is the registry entry of the main sentence, zero for a plain success.
	Refusal Refusal
	// Notices are Info: a hook git skipped, then the files the hooks added to the commit.
	Notices []Refusal
	// Effects are Warn: the staged files changed (a commit that was not made only), then the work tree files modified.
	Effects []Refusal
	Level   components.Level
}

// JudgeCommitRun decides what happened. The main sentence follows a fixed order: a commit that was made (HEAD advanced and
// the first parent is HeadBefore), HEAD that moved some other way or could not be read, a refusal git printed, a stop with
// esc, a hook that asked for a terminal, the hook that failed, an exit of git that only a hook explains, else the generic
// failure. Whether the commit exists is HEAD's word alone: neither a stop nor a line a hook printed changes it.
func JudgeCommitRun(f CommitRunFacts) CommitVerdict {
	made := commitMade(f)
	var main Refusal
	switch {
	case made:
		main = committedRefusal(f)
	case !f.HeadRead:
		main = ReasonCommitNotMade
	case f.HeadAfter != f.HeadBefore:
		main = fixed(CodeCommitHeadUnexpected)
	default:
		main = notMadeRefusal(f)
	}
	v := CommitVerdict{Made: made, Refusal: main, Level: components.LevelInfo}
	if main.Code != "" {
		v.Sentence, v.Level = main.Text, main.Level
	} else {
		v.Sentence = Committed(shortHash(f.HeadAfter), f.Place)
	}
	if f.Announced {
		v.Notices, v.Effects = hookNoticesAndEffects(f, made)
	}
	if f.LockLeft != "" {
		v.Effects = append(v.Effects, lockLeftRefusal(f.LockLeft))
	}
	return v
}

// commitMade is the one definition of "made": HEAD was read, it advanced, and its first parent is the HEAD from before (none
// when the branch had no commit).
func commitMade(f CommitRunFacts) bool {
	return f.HeadRead && f.HeadAfter != "" && f.HeadAfter != f.HeadBefore && f.ParentOfAfter == f.HeadBefore
}

func shortHash(h string) string {
	r := []rune(h)
	if len(r) > shortHashLen {
		r = r[:shortHashLen]
	}
	return string(r)
}

// hookName is a name from a trace when it is one of the six hooks, else "": a name from the trace is shown only then.
func hookName(name string) string {
	if slices.Contains(gitexec.CommitHookNames[:], name) {
		return name
	}
	return ""
}

// hookNamed says a subject read back from a sentence is one of the six hooks.
func hookNamed(s string) bool { return hookName(s) != "" }

// The closed shapes of the subjects of the sentences above, for Refusal.Checked.
var (
	integerText = regexp.MustCompile(`^-?[0-9]{1,10}$`)
	countText   = regexp.MustCompile(`^[0-9]{1,9} files?$`)
	hookAlt     = "(?:" + strings.Join(quotedHooks(), "|") + ") hook|a hook"
	// committedFailedText is the sentence of a commit that was made, whose lead is variable.
	committedFailedText = regexp.MustCompile(`^(Committed .+) — (` + hookAlt + `) failed \(exit (-?[0-9]{1,10})\)$`)
	// committedInteractionText and committedStoppedText are the sentences of a commit that was made all the same, after a
	// hook asked for a terminal or after esc: the end is one of a closed list.
	committedInteractionText = regexp.MustCompile(`^(Committed .+) — a hook needed a terminal$`)
	committedStoppedText     = regexp.MustCompile(`^(Committed .+) — (post-commit hook was stopped|a hook was stopped|the stop came after it was made)$`)
)

func quotedHooks() []string {
	out := make([]string, len(gitexec.CommitHookNames))
	for i, n := range gitexec.CommitHookNames {
		out[i] = regexp.QuoteMeta(n)
	}
	return out
}

// matchSubjects returns the subjects a text holds for one of the closed shapes above.
func matchSubjects(re *regexp.Regexp, text string) ([]string, bool) {
	m := re.FindStringSubmatch(text)
	if m == nil {
		return nil, false
	}
	return m[1:], true
}

// hookWords is `post-commit hook`, or `a hook` for a name that is not one of the six.
func hookWords(name string) string {
	if n := hookName(name); n != "" {
		return n + " hook"
	}
	return "a hook"
}

// committedRefusal is the Warn a commit that was made gets when a hook ended badly, was stopped or asked for a terminal, the
// zero Refusal when none did. The part with the branch is cut to leave the end of the line (the hook and its code, the stop)
// whole: the footer cuts from its end. A hook that asked for a terminal is said first: it is the reason a hook went on or
// failed, and the lines a hook printed are the only way to know. Then a hook that ended with a code, then a stop.
func committedRefusal(f CommitRunFacts) Refusal {
	short := shortHash(f.HeadAfter)
	if NeedsTerminal(f.Stderr) {
		lead := committedFitting(short, f.Place, interactionTail)
		return build(CodeCommittedHookInteraction, subject(lead))
	}
	for _, r := range f.HookRuns {
		if r.Ended && r.Code != 0 && !endedByTheStop(f, r) {
			code := strconv.Itoa(r.Code)
			what := hookWords(r.Name)
			lead := committedFitting(short, f.Place, " — "+what+" failed (exit "+code+")")
			return build(CodeCommittedHookFailed, subject(lead), what, code)
		}
	}
	if f.End == EndedCancel {
		tail := tailStoppedAfter
		for _, r := range f.HookRuns {
			if !r.Ended || endedByTheStop(f, r) {
				tail = tailStoppedHook
				if hookName(r.Name) == "post-commit" {
					tail = tailStoppedPostCommit
				}
				break
			}
		}
		lead := committedFitting(short, f.Place, " — "+tail)
		return build(CodeCommittedHooksStopped, subject(lead), tail)
	}
	return Refusal{}
}

// The three closed ends of the sentence of a commit that was made although esc stopped the command.
const (
	tailStoppedPostCommit = "post-commit hook was stopped"
	tailStoppedHook       = "a hook was stopped"
	tailStoppedAfter      = "the stop came after it was made"
)

// interactionTail is the end of the sentence of a commit that was made by a hook that went on without its terminal.
const interactionTail = " — a hook needed a terminal"

// endedByTheStop says a run ended with the code of the signal our own stop sends (SIGTERM, then SIGKILL after the grace)
// while the command was being stopped: that hook did not fail, it was stopped.
func endedByTheStop(f CommitRunFacts, r gitexec.HookRun) bool {
	return f.End == EndedCancel && r.Ended && (r.Code == 128+15 || r.Code == 128+9)
}

// committedFitting is the `Committed ...` sentence cut so that it and tail fit the footer, and the subject limit of the
// registry: the branch is cut first, then the place is left out.
func committedFitting(short string, p CommitPlace, tail string) string {
	room := min(maxFooterCells-ansi.StringWidth(tail), maxSubjectCells)
	if text := Committed(short, p); ansi.StringWidth(text) <= room {
		return text
	}
	if !p.Detached {
		whole := components.Printable(p.Branch)
		for n := maxCommitBranchCells - 1; n >= 1; n-- {
			p.Branch = ansi.Truncate(whole, n, "…")
			if text := Committed(short, p); ansi.StringWidth(text) <= room {
				return text
			}
		}
	}
	return "Committed " + components.Printable(short)
}

// notMadeRefusal says why HEAD did not move: what git printed, a hook that really failed, a stop with esc, a hook that asked
// for a terminal, else the generic sentence. A hook ended by our own signal has the code 143 (or 137 after the grace) and is
// not a failing hook, and the user asked for it: that is a stop. A hook that ended with another code failed before the stop
// arrived (the executor returns context.Canceled even for a command that had finished), and says so.
func notMadeRefusal(f CommitRunFacts) Refusal {
	// post-index-change is the one hook whose failure git ignores: it is never the reason a commit was not made
	blamed := -1
	for i, r := range f.HookRuns {
		if r.Ended && r.Code != 0 && r.Name != "post-index-change" && !endedByTheStop(f, r) {
			blamed = i
			break
		}
	}
	// a signature that could not be made (GG-34) is read before git's own refusals and the generic sentence, and after a stop
	// and a hook that failed: the hooks run before git asks for the signature, so a failed hook's text is the hook's own
	if f.Signs && blamed < 0 && f.End != EndedCancel {
		if r, ok := SigningRefusal(f.Stderr); ok {
			return r
		}
	}
	if f.GitRefusal.Code != "" {
		return f.GitRefusal
	}
	if f.End == EndedCancel && blamed < 0 {
		return fixed(CodeCommitHooksStopped)
	}
	unnamed := f.End == EndedExit && f.ExitCode == 1 && f.Announced
	// the line a hook prints when it opens the terminal it does not have is the reason only where something explains the
	// failure: a hook that failed, an exit of git that only a hook explains, or a trace that cannot be trusted to be whole
	if NeedsTerminal(f.Stderr) && (blamed >= 0 || unnamed || f.HooksIncomplete) {
		return fixed(CodeCommitHookInteraction)
	}
	if blamed >= 0 {
		return failedHook(f.HookRuns[blamed], f.Stderr)
	}
	if unnamed {
		return fixed(CodeCommitHookFailedUnnamed)
	}
	return ReasonCommitNotMade
}

// failedHook names the run that failed. The code is trace2's: -1 is a hook git could not start, 128+N is a signal only when
// git's own `died of signal N` line says so (143 is also a plain exit 143).
func failedHook(r gitexec.HookRun, stderr string) Refusal {
	name := hookName(r.Name)
	if name == "" {
		return fixed(CodeCommitHookFailedUnnamed)
	}
	switch {
	case r.Code == -1:
		return build(CodeCommitHookNotStarted, name)
	case r.Code > 128 && signalConfirmed(stderr, name, r.Code-128):
		return build(CodeCommitHookSignal, name, strconv.Itoa(r.Code-128))
	}
	return build(CodeCommitHookFailed, name, strconv.Itoa(r.Code))
}

// signalLine is the line git prints when a hook dies of a signal, whole.
var signalLine = regexp.MustCompile(`^error: (.+) died of signal ([0-9]{1,3})$`)

// signalConfirmed says git printed `error: <path> died of signal N` for that hook: the base name of the path is the hook.
func signalConfirmed(stderr, name string, n int) bool {
	for line := range strings.SplitSeq(strings.ReplaceAll(stderr, "\r\n", "\n"), "\n") {
		if m := signalLine.FindStringSubmatch(line); m != nil && baseName(m[1]) == name && m[2] == strconv.Itoa(n) {
			return true
		}
	}
	return false
}

// baseName is the last element of a path written with / or \.
func baseName(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

// hookNoticesAndEffects are what the hooks did besides the outcome: a hook git skipped and the files the hooks added to a
// commit (Info), the staged files that changed under a commit that was not made and the files modified in the work tree
// (Warn). They need the reads made when a hook was announced.
func hookNoticesAndEffects(f CommitRunFacts, made bool) (notices, effects []Refusal) {
	seen := map[string]bool{}
	for _, n := range f.Skipped {
		if hookName(n) != "" && !seen[n] {
			seen[n] = true
			notices = append(notices, build(CodeCommitHookSkipped, n))
		}
	}
	if made && f.AddedKnown && f.AddedToCommit > 0 {
		notices = append(notices, build(CodeCommitHookAddedFiles, filesText(f.AddedToCommit)))
	}
	if f.HooksIncomplete {
		notices = append(notices, fixed(CodeCommitHooksIncomplete))
	}
	if !made && f.IndexBefore.Complete && f.IndexAfter.Complete && f.IndexBefore != f.IndexAfter {
		effects = append(effects, fixed(CodeCommitHookIndexChanged))
	}
	if f.TouchedKnown && f.Touched > 0 {
		effects = append(effects, build(CodeCommitHookModifiedFiles, filesText(f.Touched)))
	}
	return notices, effects
}

func filesText(n int) string {
	if n == 1 {
		return "1 file"
	}
	return strconv.Itoa(n) + " files"
}

// HookTouched counts the files of the work tree a hook touched, each once: a path that has a work tree side after (a change
// not staged, or untracked) that it had not before, or whose stamp changed between the two reads (a file deleted by the
// hook goes from a present stamp to Missing). A submodule and an ignored entry never count. known is complete: n means
// nothing when the statuses or the stamps were cut.
func HookTouched(before, after []gitread.StatusFile, stampsBefore, stampsAfter map[string]gitread.PathStamp, complete bool) (n int, known bool) {
	if !complete {
		return 0, false
	}
	excluded := map[string]bool{}
	had := map[string]bool{}
	for _, f := range before {
		if f.Submodule.Is || f.Kind == gitread.FileIgnored {
			excluded[f.Path] = true
		}
		if worktreeSide(f) {
			had[f.Path] = true
		}
	}
	touched := map[string]bool{}
	for _, f := range after {
		if f.Submodule.Is || f.Kind == gitread.FileIgnored {
			excluded[f.Path] = true
			continue
		}
		if worktreeSide(f) && !had[f.Path] {
			touched[f.Path] = true
		}
	}
	for p, was := range stampsBefore {
		if now, ok := stampsAfter[p]; ok && now != was {
			touched[p] = true
		}
	}
	for p := range touched {
		if !excluded[p] {
			n++
		}
	}
	return n, true
}

// worktreeSide says the entry has something in the work tree that is not the index: a change not staged, or a file git does
// not track.
func worktreeSide(f gitread.StatusFile) bool {
	return f.Unstaged() || f.Kind == gitread.FileUntracked
}

// skippedHint is the first of the two consecutive lines git prints for a hook that is not executable. The second is advice,
// and its wording changed with the command it names: git 2.47.3 says `git config advice.ignoredHook false`, git 2.56.1
// `git config set advice.ignoredHook false` (both measured, docs/measurements/2026-12-12-commit-hooks.md). The first line says
// which hook; the second is one of the two known wordings, whole (advice.ignoredHook=false prints neither).
var skippedHint = regexp.MustCompile(`^hint: The '(.+)' hook was ignored because it's not set as executable\.$`)

const (
	skippedAdvice    = "hint: You can disable this warning with `git config advice.ignoredHook false`."
	skippedAdviceSet = "hint: You can disable this warning with `git config set advice.ignoredHook false`."
)

// isSkippedAdvice says a line is the second line of the pair, in a wording measured on a git.
func isSkippedAdvice(line string) bool { return line == skippedAdvice || line == skippedAdviceSet }

// SkippedHooks reads the hooks git skipped from the two consecutive lines it prints for each (either wording of the second), CRLF read as LF. The path is
// never shown: its base name is, when it is one of the six. In the order of appearance, each once.
func SkippedHooks(stderr string) []string {
	lines := strings.Split(strings.ReplaceAll(stderr, "\r\n", "\n"), "\n")
	var out []string
	for i := 0; i+1 < len(lines); i++ {
		m := skippedHint.FindStringSubmatch(lines[i])
		if m == nil || !isSkippedAdvice(lines[i+1]) {
			continue
		}
		if name := hookName(baseName(m[1])); name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}
