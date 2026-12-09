package gitview

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// The follow-up of the review of GG-29: what the success line says is read back from git, not only from the frozen
// target, and a warning does not hide a notice.

// If the branch moved between the read of the Run and git, git deletes it at another commit than the one the
// confirmation named: the sentence must not claim the frozen commit (a `N` there would make the branch again at the
// wrong place), and nothing is kept.
func TestADeletionOfABranchThatMovedBeforeGitNeverClaimsTheFrozenCommit(t *testing.T) {
	r := deleteWorld(t)
	tip := mergedBranch(t, r, "feat")
	m := openedWritable(t, r.Root)
	other := strings.Repeat("0", 7)
	if strings.HasPrefix(tip, other) {
		t.Fatal("the control commit is the stub's")
	}
	stubDelete(t, gitexec.Result{Stdout: "Deleted branch feat (was " + other + ").\n"}, nil)

	d := pressDeleteOn(t, m, "feat").confirm(t)
	m, res := d.finish(t)
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v (%q)", res.Outcome, res.LogText())
	}
	want := "Deleted feat — its tip changed, check the reflog"
	if d.g.footer != want || d.g.level != components.LevelWarning {
		t.Errorf("footer %q at %v, want %q at Warn", d.g.footer, d.g.level, want)
	}
	if strings.Contains(d.g.footer, "creates it back") || strings.Contains(d.g.footer, tip[:8]) {
		t.Errorf("the footer claims the frozen commit: %q", d.g.footer)
	}
	if m.kept != "" {
		t.Errorf("the view keeps %q", m.kept)
	}
	if got := stripANSI(m.RenderFooter(testWidth)); strings.Contains(got, "creates it back") || strings.Contains(got, tip[:8]) {
		t.Errorf("the footer shows the frozen commit:\n%s", got)
	}
}

// A line git printed that is not the measured one confirms nothing: it is said the same way, and never as the frozen commit.
func TestADeletionWhoseAnswerCannotBeReadBackNeverClaimsTheFrozenCommit(t *testing.T) {
	r := deleteWorld(t)
	tip := mergedBranch(t, r, "feat")
	m := openedWritable(t, r.Root)
	stubDelete(t, gitexec.Result{Stdout: "something else\n"}, nil)
	d := pressDeleteOn(t, m, "feat").confirm(t)
	m, _ = d.finish(t)
	if strings.Contains(d.g.footer, tip[:8]) || m.kept != "" || d.g.level != components.LevelWarning {
		t.Errorf("footer %q at %v, kept %q", d.g.footer, d.g.level, m.kept)
	}
}

// A success git warned about is said at Warn, and a notice of the write still comes in front of it, as it does for a
// plain success.
func TestAWarnedSuccessStillSaysItsNotice(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	w := branchWrite("warned-a")
	w.Warned = func() bool { return true }
	w.Notes = func() []gitgraph.Refusal { return []gitgraph.Refusal{gitgraph.ReasonLFSMayDownload} }
	g := newRig(t)
	_, res := g.run(m, w)
	if res.Outcome != OutcomeDone {
		t.Fatalf("outcome %v", res.Outcome)
	}
	if want := gitgraph.ReasonLFSMayDownload.Text + " — Created the branch"; g.footer != want || g.level != components.LevelWarning {
		t.Errorf("footer %q at %v, want %q at Warn", g.footer, g.level, want)
	}
}

// The footer keeps the same height from the moment a write kept a sentence: the table does not lose a line when the
// message expires.
func TestTheFooterHeightIsStableWhileASentenceIsKept(t *testing.T) {
	r := newRepo(t)
	m := openedWritable(t, r.Root)
	g := newRig(t)
	m, _ = g.run(m, keptWrite("kept-h"))
	withLine := m.GetFooterHeight()
	m.footer.Info(keptSentence) // the message is the sentence again, as right after the write
	if got := m.GetFooterHeight(); got != withLine {
		t.Errorf("the height moved from %d to %d when the message became the line", withLine, got)
	}
	if n := len(footerLines(m)); n != withLine {
		t.Errorf("the footer renders %d lines and budgets %d", n, withLine)
	}
}
