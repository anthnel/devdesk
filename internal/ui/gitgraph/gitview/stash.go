package gitview

import (
	"context"
	"encoding/hex"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
	"github.com/anthnel/devdesk/internal/stashmem"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
	"github.com/anthnel/devdesk/internal/ui/shortcut"
)

// The stash of the view (GG-35, DEVDESK-924, D246): `N` at the Stash level stashes what the Changes level lists, the
// untracked files included and the ignored ones never, as an entry the view recognizes by its SHA.
//
// The write is three git commands in the one Cmd, all through stashRun: the head of refs/stash BEFORE the push (a read),
// `stash push --include-untracked --message=devdesk <date> <branch>`, and the newest entry of the reflog of refs/stash
// AFTER it (a read). The entry is recorded in internal/stashmem only when it is proven to be the one the push made: its
// SHA differs from the head read before, and its subject ends with the exact message (git prefixes `On <branch>: `). A
// stash another process pushed in between, a message that is not ours, or a read or a memory that fails leaves an entry
// that exists and is not recorded: it is foreign to the view, which never drops or applies it, and nothing is lost.
//
// The key reaches this write only through the confirmation that lists the files (stash_confirm.go): its Yes reads the
// status again, compares it with the list that was shown and then calls startWrite(m.stashWrite()).

// stashRun is the one start of git by a stash (the read of refs/stash before the push, the push, the read of the reflog
// after it): a test counts it, keeps its Specs, or wraps it to make git answer something no repository produces on demand.
var stashRun = gitexec.Run

// stashClock is the clock the message of the entry reads; the view writes its date in UTC.
var stashClock = time.Now

// stashStampLayout is the date of the message of an entry: the minute, in UTC.
const stashStampLayout = "2006-01-02 15:04"

// stashNothingSentence is the footer when git exited 0 and made no entry: the tree had become clean. The registry's
// `nothing-to-stash` is the Warn of the key greyed or refused before git; this is what a write that ran says.
const stashNothingSentence = "Nothing was stashed — the work tree has no changes"

// stashPlan is what the write needs of the model, copied when it is built (Rule 110: the Cmd reads no field of the model).
type stashPlan struct {
	message  string
	files    int
	branch   string // the branch of HEAD as git spells it, "" for a detached HEAD
	worktree string // the work tree root of the view
	common   string // the common git directory the memory is keyed by
	digest   StatusDigest
	reads    reader
}

// stashOutcome is what a stash that ran says, read by Say and Level after Run, in the closure of one Write.
type stashOutcome struct {
	sentence string
	level    components.Level
}

// stashFiles is how many files the Changes level lists that a stash takes: staged, unstaged and untracked, never a
// conflict (git refuses those) and never an ignored file (the level does not list them). A file both staged and changed
// again is two rows of the level and one file.
func (m Model) stashFiles() int { return len(stashEntriesOf(m.changes.Items())) }

// stashRefusal is why N does nothing at the Stash level, and false when it acts: the platform first (a write is greyed
// outside Linux and WSL2, D211), a bare repository (no work tree), a repository with no commit, then a tree with nothing to
// stash. It is the ONE reading of the header, the key and the check startWrite makes (Rule 130). Not having read the status
// yet, or having read a part of it, is not knowing there is nothing.
func (m Model) stashRefusal() (gitgraph.Refusal, bool) {
	if a, ok := m.writesRefusal(); ok {
		return gitgraph.Refusal{Level: components.LevelWarning, Text: a.Reason}, true
	}
	switch {
	case m.bare():
		return gitgraph.ReasonBareRepository, true
	case m.unborn():
		return gitgraph.ReasonNoCommit, true
	case m.statusInfo.Read && !m.statusUnchecked() && m.stashFiles() == 0:
		return gitgraph.ReasonNothingToStash, true
	}
	return gitgraph.Refusal{}, false
}

// stashAvailability is N at the Stash level.
func (m Model) stashAvailability() shortcut.Availability {
	if r, refused := m.stashRefusal(); refused {
		return r.Availability()
	}
	return shortcut.Availability{}
}

// stashPrecheck is what startWrite asks before it numbers the operation: the reading the header and the key make, read again.
func stashPrecheck(m Model) (gitgraph.Refusal, bool) { return m.stashRefusal() }

// stashMessage is the message of the entry: the minute in UTC and the branch made drawable, or the seven digits of the
// commit on a detached HEAD.
func (m Model) stashMessage(at time.Time) string {
	name := abbrev7(m.facts.Head.Commit)
	if m.facts.Head.Branch != "" {
		name = components.Printable(m.facts.Head.Branch)
	}
	return "devdesk " + at.UTC().Format(stashStampLayout) + " " + name
}

// stashWrite is the Write of `N` at the Stash level, from copies of what the view displays (Rule 110).
func (m Model) stashWrite() Write {
	p := stashPlan{
		message:  m.stashMessage(stashClock()),
		files:    m.stashFiles(),
		branch:   m.facts.Head.Branch,
		worktree: m.repo,
		common:   m.facts.State.CommonDir,
		digest:   m.statusInfo.Digest,
		reads:    m.reads,
	}
	out := &stashOutcome{}
	return Write{
		Op:       keymap.ActStash,
		Refs:     []string{"refs/stash"},
		Touched:  RereadEverything,
		Running:  "Stashing...",
		Precheck: stashPrecheck,
		// git makes the entry and then cleans the work tree: ended half way it leaves both, so esc stops nothing once it started
		Uninterruptible:     true,
		UninterruptibleNote: "Stashing can't be interrupted once started",
		// esc asks for something the write cannot do: said as a refusal
		UninterruptibleWarns: true,
		Run: func(ctx context.Context, repo string) (gitexec.Result, error) {
			return p.run(ctx, repo, out)
		},
		Say:   func() string { return out.sentence },
		Level: func() components.Level { return out.level },
	}
}

// run is the Run of a stash: the head of the stack, the push, the read of the entry, the record. It touches nothing of the
// model (it runs in a Cmd, Rule 110).
func (p stashPlan) run(ctx context.Context, repo string, out *stashOutcome) (gitexec.Result, error) {
	before, err := stashHead(ctx, repo)
	if err != nil {
		// nothing was started that changes anything: the push is not made when the head of the stack cannot be told, since
		// the entry could not be told from another afterwards
		return gitexec.Result{}, &refusalError{refusal: gitgraph.ReasonStashFailedUnchanged, reread: RereadEverything, failed: true, cause: err}
	}
	res, err := stashRun(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.WriteLocal, Sub: "stash push",
		Opts: []string{"--include-untracked", "--message=" + p.message},
	})
	if err != nil {
		return res, p.failure(ctx, repo, before, err)
	}
	p.settle(ctx, repo, before, res, out)
	return res, nil
}

// settle says what a push that git ended with success did, and records the entry when it is proven to be ours.
func (p stashPlan) settle(ctx context.Context, repo, before string, res gitexec.Result, out *stashOutcome) {
	if stashSavedNothing(res) {
		out.sentence, out.level = stashNothingSentence, components.LevelInfo
		return
	}
	sha, subject, err := stashTop(ctx, repo)
	switch {
	case err != nil:
		log.Printf("WARN [ui/gitgraph] stash: the new entry could not be read: %s", gitgraph.Drawable(logText(err)))
		p.notRecorded(out)
	case sha == before:
		// git exited 0 and the head of the stack did not move: no entry was made
		out.sentence, out.level = stashNothingSentence, components.LevelInfo
	case !strings.HasSuffix(subject, p.message):
		log.Printf("WARN [ui/gitgraph] stash: the newest entry %s is not the one this write made", abbrev7(sha))
		p.notRecorded(out)
	default:
		entry := stashmem.Entry{SHA: sha, Branch: p.branch, Worktree: p.worktree}
		if err := stashmem.AddOwned(p.common, entry); err != nil {
			log.Printf("WARN [ui/gitgraph] stash: the entry %s could not be recorded: %v", abbrev7(sha), err)
			p.notRecorded(out)
			return
		}
		out.sentence, out.level = gitgraph.StashedSentence(p.files, abbrev7(sha)), components.LevelInfo
	}
}

// notRecorded is the outcome of a push that made an entry the checks cannot call the view's.
func (p stashPlan) notRecorded(out *stashOutcome) {
	out.sentence, out.level = gitgraph.ReasonStashNotRecorded.Text, gitgraph.ReasonStashNotRecorded.Level
}

// stashSavedNothing says git answered that the work tree had nothing to save: it exits 0 and makes no entry.
func stashSavedNothing(res gitexec.Result) bool {
	for _, line := range textLines(boundedText(res.Stdout + "\n" + res.Stderr)) {
		if strings.TrimSpace(line) == "No local changes to save" {
			return true
		}
	}
	return false
}

// failure says how a push that git ended with an error left the repository: as a refusal of the registry that says the
// files are unchanged when the work tree and the stack were read again as they were, and one that never says so otherwise
// (an entry may have been made, the files may have gone with it, or the state could not be read). A cancellation is returned
// as it came: the machinery words it. A lock git met goes through the same reading as any other failure, and stays in the log
// through the cause.
func (p stashPlan) failure(ctx context.Context, repo, before string, err error) error {
	if errors.Is(err, context.Canceled) && !errors.Is(err, gitexec.ErrTimeout) {
		return err
	}
	reason := gitgraph.ReasonStashFailedChanged
	if p.asItWas(context.WithoutCancel(ctx), repo, before) {
		reason = gitgraph.ReasonStashFailedUnchanged
	}
	return &refusalError{refusal: reason, reread: RereadEverything, failed: true, cause: err}
}

// asItWas reads the work tree and the stack again and says both are as they were when the write started. A read that fails
// says no.
func (p stashPlan) asItWas(ctx context.Context, repo, before string) bool {
	if p.reads.status == nil {
		return false
	}
	st, err := p.reads.status(ctx, repo, gitread.StatusRequest{})
	if err != nil || DigestOf(st) != p.digest {
		return false
	}
	head, err := stashHead(ctx, repo)
	return err == nil && head == before
}

// stashHead is the commit refs/stash names, "" when there is no stack yet: `rev-parse --verify --quiet` ends with 1 for a
// reference that is not there, which is a fact and not a failure.
func stashHead(ctx context.Context, repo string) (string, error) {
	res, err := stashRun(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "rev-parse",
		Opts: []string{"--verify", "--quiet"}, Revs: []string{"refs/stash"}, MaxOut: 4 << 10,
	})
	var exit *gitexec.ExitError
	if errors.As(err, &exit) && exit.Code == 1 && exit.Signal == "" {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	sha := strings.TrimRight(res.Stdout, "\n")
	if !stashHash(sha) {
		return "", errors.New("the head of refs/stash is not a commit hash")
	}
	return sha, nil
}

// stashTop is the SHA and the subject of the newest entry of the reflog of refs/stash: one line, `<hash> <subject>`. What it
// answers is read as data: anything that is not a hash and a subject is an error, never an entry.
func stashTop(ctx context.Context, repo string) (sha, subject string, err error) {
	res, err := stashRun(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "reflog",
		Opts: []string{"--format=%H %gs", "-1"}, Revs: []string{"refs/stash"}, MaxOut: 64 << 10,
	})
	if err != nil {
		return "", "", err
	}
	line := strings.TrimRight(res.Stdout, "\n")
	sha, subject, ok := strings.Cut(line, " ")
	if !ok || !stashHash(sha) || strings.Contains(subject, "\n") {
		return "", "", errors.New("the reflog of refs/stash answered something unreadable")
	}
	return sha, subject, nil
}

// stashHash says s is a full commit hash: 40 digits (SHA-1) or 64 (SHA-256) of hexadecimal.
func stashHash(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}
