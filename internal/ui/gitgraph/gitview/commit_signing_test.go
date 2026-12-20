package gitview

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitversion"
	"github.com/anthnel/devdesk/internal/testutil/canary"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
	"github.com/anthnel/devdesk/internal/ui/components"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
	"github.com/anthnel/devdesk/internal/ui/keymap"
)

// GG-34 (DEVDESK-936, D245), step 5: a commit of the view signs when the USER's configuration says so, with the user's own
// programs, and a signature that cannot be made is said and commits nothing. These tests drive the key the way the router does
// (the flow of branch_helpers_test.go) on real repositories of the harness, with the real git and, where the story is about
// what the programs do, the real gpg and ssh-keygen of the machine (skipped with their reason when absent or not the versions
// the texts were measured on: docs/measurements/2026-12-20-commit-signing.md).
//
// The contract of production they hold (package gitview unless said otherwise; red until the story's code exists):
//
//   - what the field says: when the configuration read at the press makes the commit sign (cfg.Signs), the field has one line
//     of its own, `Signed with your GPG key — your key agent must be unlocked`, or `... SSH key ...` for gpg.format=ssh
//     (Q9; derived from the press, 80 cells at most). A name for that sentence is the coder's: the tests read the screen;
//   - the decision of a commit that git did not make (HEAD decides: advanced AND its first parent is HeadBefore): gitgraph.
//     SigningFailure(stderr) is read on the standard error BEFORE commitGitRefusal, on both paths (no hook announced, hooks
//     announced), and gives the registry's sentences: commit-signing-passphrase / commit-signing-passphrase-ssh (Error) or
//     commit-signing-failed with a reason of the closed list (Error). The result is OutcomeFailed with the registry reason in
//     res.Refusal (git ran), the draft is kept, everything is read again (RereadEverything), git's words are in the log only.
//     A commit that was made is never a signing failure whatever the text says (a hook can print anything); a hook that
//     failed, a lock git met and a stop by esc keep their own sentences, which win over the signing text;
//   - the check before the write (recheck.go): for ActCommit an audit that refuses a gpg.*.program or gpg.ssh.defaultKeyCommand
//     of the repository is `commit-signing-program` (Warn, OutcomeRefused), whose shape comes from the audit (gitaudit keeps the
//     subsection openpgp|x509|ssh: gpg.ssh.program, never the repository's own text); another write keeps the audit's sentence;
//   - the press (gitread.CommitConfig.LocalProgram, step 3) greys N with the same sentence, before any process of the write.
//
// Global state (commitRun, the environment of the process, the signing agents), so no t.Parallel.

// literalSigningKey is a key the programs of these tests never read: git hands it to the signer as a file.
const literalSigningKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl devdesk-test"

// sshSigningFrom is the first release of git that signs with an ssh key.
var sshSigningFrom = gitversion.Version{Major: 2, Minor: 34}

// The sentences of the story, spelled out: the registry is held to these words, not to itself.
const (
	textPassphraseGPG = "Signing needs a passphrase: unlock your key agent, or commit from a terminal"
	textPassphraseSSH = "SSH signing needs a passphrase: unlock your key agent, or commit from a terminal"
	textSignedGPG     = "Signed with your GPG key — your key agent must be unlocked"
	textSignedSSH     = "Signed with your SSH key — your key agent must be unlocked"
)

func signedFailure(reason string) string {
	return "Signing failed: " + reason + " — nothing was committed"
}

// noDesktop takes away what could make a signer draw somewhere: a window of a graphical pinentry (DISPLAY, WAYLAND_DISPLAY), a
// terminal, an askpass program and the agent of the machine. A test that signs calls it first, and then sets what it needs.
func noDesktop(t *testing.T) {
	t.Helper()
	skip.OnWindows(t, "the signers are POSIX programs, and a write of the view is greyed there (D211)")
	unsetEnv(t, "TERM", "DISPLAY", "WAYLAND_DISPLAY", "SSH_AUTH_SOCK", "SSH_ASKPASS", "SSH_ASKPASS_REQUIRE", "GPG_TTY")
}

// requireMeasuredGPG skips unless the texts of the note can be had: GnuPG 2.4 and the pinentry the note names.
func requireMeasuredGPG(t *testing.T) {
	t.Helper()
	if v := programVersion("gpg", "--version"); !strings.Contains(v, " 2.4.") {
		t.Skipf("the texts were measured with GnuPG 2.4.7, this gpg is %q", v)
	}
	if _, err := exec.LookPath("pinentry-gnome3"); err != nil {
		t.Skip("the texts name pinentry-gnome3 (gnome3:curses), which is not installed")
	}
}

// requireMeasuredSSH skips unless ssh signing exists and ssh-keygen words its refusals as the note does.
func requireMeasuredSSH(t *testing.T) {
	t.Helper()
	requireSSHSigning(t)
	if v := programVersion("ssh", "-V"); !strings.HasPrefix(v, "OpenSSH_10.") {
		t.Skipf("the texts were measured with OpenSSH 10.0p2, this ssh is %q", v)
	}
}

// requireSSHSigning skips on a git that cannot sign with an ssh key.
func requireSSHSigning(t *testing.T) {
	t.Helper()
	if v := gitrepo.GitVersion(t); !v.IsZero() && v.Less(sshSigningFrom) {
		t.Skipf("ssh signing needs git %s: this git is %s", sshSigningFrom.MajorMinor(), v)
	}
}

// signingUserConfig is the user's global configuration of a person who signs every commit.
func signingUserConfig(key string, ssh bool) string {
	cfg := "[commit]\n\tgpgsign = true\n[user]\n\tsigningkey = " + key + "\n"
	if ssh {
		cfg += "[gpg]\n\tformat = ssh\n"
	}
	return cfg
}

// signingField opens the Changes level of r, writes the user's configuration the way `git config --global` would (after the
// view isolated HOME), presses N and types the message: the flow with the field open and the message in it.
func signingField(t *testing.T, r *gitrepo.Repo, userConfig string) *flow {
	t.Helper()
	f := opensOnChanges(t, r)
	withUserConfig(t, userConfig)
	f.key(keymap.New)
	if f.m.commitForm == nil {
		text, level := f.said()
		t.Fatalf("N did not open the field (footer %q at %v)", text, level)
	}
	f.typ("msg")
	return f
}

// signingRefused presses enter and requires the commit to have failed with the registry's sentence: git ran and said it could
// not sign, nothing was committed, nothing of the repository moved, and nothing of the machine is in the sentence.
func signingRefused(t *testing.T, f *flow, r *gitrepo.Repo, code gitgraph.Code, want string, leaks ...string) GitOpResultMsg {
	t.Helper()
	before, commits, head := snapshot(t, r), commitCount(r), r.Head()
	f.key("enter")
	if !f.started() {
		text, level := f.said()
		t.Fatalf("enter started no write (footer %q at %v)", text, level)
	}
	res := f.result()
	failedWith(t, f, res, r, commits, code, want)
	if w := ansi.StringWidth(want); w > 80 {
		t.Errorf("the sentence takes %d cells: the footer is cut from its end at 80", w)
	}
	if got := r.Head(); got != head {
		t.Errorf("HEAD moved from %s to %s", head, got)
	}
	if after := snapshot(t, r); after != before {
		t.Errorf("the repository changed:\n%s\n--- after ---\n%s", before, after)
	}
	if left := locksUnder(t, r); len(left) != 0 {
		t.Errorf("locks left behind: %v", left)
	}
	if got := reasonOf(f.m, keymap.New); got != "" {
		t.Errorf("N is greyed after a signature that failed (%q): the user unlocks the agent and tries again", got)
	}
	for _, leak := range append(leaks, "[GNUPG:]", "PINENTRY", "ssh-keygen", "Load key", "Enter passphrase", r.Root, r.GitDir) {
		if leak != "" && (strings.Contains(f.g.footer, leak) || strings.Contains(footerBlock(f.m), leak) || strings.Contains(f.screen(), leak)) {
			t.Errorf("%q, a word of a signing program or of this machine, is on screen or in the footer: %q", leak, f.g.footer)
		}
	}
	return res
}

// ── Criterion 1: an unlocked key signs ──────────────────────────────────────────────────────────────────────

// A key the agent holds unlocked signs, with no terminal and no program asked: the commit is made, carries the signature, and
// the view says what it says of any commit.
func TestASignedCommitIsMadeWhenTheAgentIsUnlocked(t *testing.T) {
	for _, tc := range []struct {
		name  string
		armor string
		setup func(t *testing.T) string // the user's configuration
	}{
		{"gpg", "gpgsig -----BEGIN PGP SIGNATURE-----", func(t *testing.T) string {
			home, fpr := gitrepo.GPGHome(t, gitrepo.GPGPassphrase)
			gitrepo.UnlockGPG(t, home, fpr, gitrepo.GPGPassphrase)
			return signingUserConfig(fpr, false)
		}},
		{"ssh", "gpgsig -----BEGIN SSH SIGNATURE-----", func(t *testing.T) string {
			requireSSHSigning(t)
			priv, pub := gitrepo.SSHKey(t, gitrepo.GPGPassphrase)
			gitrepo.LoadSSHKey(t, gitrepo.SSHAgent(t), priv, gitrepo.GPGPassphrase)
			return signingUserConfig(pub, true)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			noDesktop(t)
			cfg := tc.setup(t)
			r := stagedOnly(t)
			headBefore, commits := r.Head(), commitCount(r)
			f := signingField(t, r, cfg)
			f.key("enter")
			if !f.started() {
				text, level := f.said()
				t.Fatalf("enter started no write (footer %q at %v)", text, level)
			}
			res := f.result()

			if res.Outcome != OutcomeDone {
				t.Fatalf("outcome %v (refusal %+v, footer %q): an unlocked key signs", res.Outcome, res.Refusal, f.g.footer)
			}
			if want := "Committed " + short7(r.Head()) + " on main"; f.g.footer != want || f.g.level != components.LevelInfo {
				t.Errorf("footer %q at %v, want %q at Info", f.g.footer, f.g.level, want)
			}
			if r.Head() == headBefore || commitCount(r) != commits+1 {
				t.Errorf("HEAD %s -> %s, commits %d -> %d: the commit was not made", headBefore, r.Head(), commits, commitCount(r))
			}
			if object := r.Git("cat-file", "-p", "HEAD"); !strings.Contains(object, tc.armor) {
				t.Errorf("the commit carries no signature (want %q):\n%s", tc.armor, object)
			}
			if f.m.commitDraft != "" {
				t.Errorf("the draft %q is kept for a commit that was made", f.m.commitDraft)
			}
		})
	}
}

// ── Q9: the field says the commit is signed ─────────────────────────────────────────────────────────────────

// The field names what the commit will be signed with, as it names the hooks it will run, and says the agent must be
// unlocked: the one thing the user can do something about before enter. Derived from what the press read.
func TestTheFieldSaysWhatTheCommitIsSignedWith(t *testing.T) {
	skip.OnWindows(t, "a write of the view is greyed there (D211)")
	cases := []struct {
		name   string
		config string
		want   string // "" says the field has no such line
	}{
		{"commit.gpgsign in the user's file", "[commit]\n\tgpgsign = true\n", textSignedGPG},
		{"a value that is no boolean counts as true", "[commit]\n\tgpgsign = maybe\n", textSignedGPG},
		{"gpg.format openpgp", "[commit]\n\tgpgsign = true\n[gpg]\n\tformat = openpgp\n", textSignedGPG},
		{"a format git does not know is the default one", "[commit]\n\tgpgsign = true\n[gpg]\n\tformat = banana\n", textSignedGPG},
		{"gpg.format ssh", "[commit]\n\tgpgsign = true\n[gpg]\n\tformat = ssh\n", textSignedSSH},
		{"false", "[commit]\n\tgpgsign = false\n", ""},
		{"a key and no commit.gpgsign", "[user]\n\tsigningkey = 0123456789ABCDEF\n", ""},
		{"nothing", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := stagedOnly(t)
			spies := countCommits(t)
			f := opensOnChanges(t, r)
			withUserConfig(t, tc.config)
			f.key(keymap.New)
			if f.m.commitForm == nil {
				text, _ := f.said()
				t.Fatalf("N did not open the field (footer %q): a setting that signs is no refusal", text)
			}
			screen := f.screen()
			for _, line := range []string{textSignedGPG, textSignedSSH} {
				if has := strings.Contains(screen, line); has != (line == tc.want) {
					t.Errorf("the field shows %q: %v, want %v\n%s", line, has, line == tc.want, screen)
				}
			}
			if spies.count() != 0 {
				t.Error("git was started by the press")
			}
		})
	}

	t.Run("a repository that asks for the signature in its own file", func(t *testing.T) {
		r := stagedOnly(t)
		r.SetConfig("commit.gpgsign", "true") // a Safe key: the repository chooses to require a signature, never the program
		f := formOpen(t, r)
		if !strings.Contains(f.screen(), textSignedGPG) {
			t.Errorf("the line is missing:\n%s", f.screen())
		}
	})
	t.Run("the lines fit eighty cells", func(t *testing.T) {
		for _, line := range []string{textSignedGPG, textSignedSSH, textPassphraseGPG, textPassphraseSSH} {
			if w := ansi.StringWidth(line); w > 80 {
				t.Errorf("%q takes %d cells", line, w)
			}
		}
	})
}

// ── Criteria 2 and 3: a passphrase nobody can type ──────────────────────────────────────────────────────────

// A key that needs a passphrase the agent does not hold: git asks pinentry, which has no terminal, and gives up at once. The
// footer says what to do, in the words of the story shortened to 80 cells; nothing is committed, nothing moved, the message is
// kept; and no terminal was drawn on (the executor's own terminal tests, gitexec/signing_tty_linux_test.go, hold that half).
func TestASignatureThatNeedsAPassphraseIsRefusedAndNothingIsCommitted(t *testing.T) {
	noDesktop(t)
	requireMeasuredGPG(t)
	home, fpr := gitrepo.GPGHome(t, gitrepo.GPGPassphrase) // the key is NOT in the agent's cache
	r := stagedOnly(t)
	spies := countCommits(t)
	logged := captureLog(t)
	f := signingField(t, r, signingUserConfig(fpr, false))

	res := signingRefused(t, f, r, gitgraph.CodeCommitSigningPassphrase, textPassphraseGPG, fpr, home, gitrepo.GPGPassphrase)
	if want := gitgraph.ReasonSigningPassphrase; res.Refusal.Text != want.Text || res.Refusal.Level != want.Level {
		t.Errorf("refusal %+v, want the registry's %+v", res.Refusal, want)
	}
	if spies.count() != 1 {
		t.Errorf("git was started %d time(s), want once", spies.count())
	}
	if f.g.level != components.LevelError {
		t.Errorf("level %v, want Error", f.g.level)
	}
	// git's words are for the log, and the passphrase is nowhere
	if strings.Contains(logged(), gitrepo.GPGPassphrase) {
		t.Error("the passphrase of the key is in the journal")
	}
}

// The same with an ssh key: the sentence says SSH, so the user knows which agent to unlock.
func TestAnEncryptedSSHKeyWithoutAgentIsRefusedWithTheWordSSH(t *testing.T) {
	noDesktop(t)
	requireMeasuredSSH(t)
	priv, pub := gitrepo.SSHKey(t, gitrepo.GPGPassphrase)
	t.Setenv("SSH_AUTH_SOCK", "") // no agent: the key is on disk, encrypted
	r := stagedOnly(t)
	f := signingField(t, r, signingUserConfig(pub, true))
	if !strings.Contains(f.screen(), textSignedSSH) {
		t.Errorf("the field does not say the commit is signed with an SSH key:\n%s", f.screen())
	}

	res := signingRefused(t, f, r, gitgraph.CodeCommitSigningPassphraseSSH, textPassphraseSSH, priv, pub)
	if want := gitgraph.ReasonSigningPassphraseSSH; res.Refusal.Text != want.Text || res.Refusal.Level != want.Level {
		t.Errorf("refusal %+v, want the registry's %+v", res.Refusal, want)
	}
	if w := ansi.StringWidth(textPassphraseSSH); w != 80 {
		t.Errorf("the SSH sentence takes %d cells, the plan counted 80", w)
	}
}

// ── Criterion 6: a failure for another reason names it ──────────────────────────────────────────────────────

// A signature that fails for a reason that is not a passphrase: the sentence names the reason from a closed list, never a
// word of the program, a key identifier or a path. Each row is what the program printed when the note measured it.
func TestASigningFailureForAnotherReasonNamesIt(t *testing.T) {
	skip.OnWindows(t, "the signers are POSIX programs")
	falseProgram, falseErr := exec.LookPath("false")
	cases := []struct {
		name   string
		reason string
		need   func(t *testing.T)
		// config is the user's configuration, secret what must not appear anywhere on screen
		config func(t *testing.T) (config string, secret []string)
	}{
		{"gpg: the key is not in the keyring", gitreasonNoSecretKey, requireMeasuredGPG, func(t *testing.T) (string, []string) {
			home := t.TempDir()
			if err := os.Chmod(home, 0o700); err != nil { // gpg wants a private home
				t.Fatal(err)
			}
			t.Setenv("GNUPGHOME", home)
			t.Cleanup(func() { _ = exec.Command("gpgconf", "--homedir", home, "--kill", "gpg-agent").Run() }) //nolint:gosec // gpgconf, ending the agent a test started
			fpr := strings.Repeat("AB", 20)
			return signingUserConfig(fpr, false), []string{fpr, home}
		}},
		{"gpg: the program is not there (a path)", gitreasonNoProgram, nil, func(t *testing.T) (string, []string) {
			const program = "/nonexistent-devdesk-test/gpg-program"
			return signingUserConfig("x", false) + "[gpg]\n\tprogram = " + program + "\n", []string{program}
		}},
		{"gpg: the program is not there (a name)", gitreasonNoProgram, nil, func(t *testing.T) (string, []string) {
			return signingUserConfig("x", false) + "[gpg]\n\tprogram = devdesk-no-such-gpg\n", []string{"devdesk-no-such-gpg"}
		}},
		{"gpg: the program fails and says nothing", gitreasonGeneric, func(t *testing.T) {
			if falseErr != nil {
				t.Skip("no `false` program: the silent signer is it")
			}
		}, func(t *testing.T) (string, []string) {
			return signingUserConfig("x", false) + "[gpg]\n\tprogram = " + falseProgram + "\n", nil
		}},
		{"ssh: the key file cannot be read", gitreasonKeyUnreadable, requireMeasuredSSH, func(t *testing.T) (string, []string) {
			const key = "/nonexistent-devdesk-test/id.pub"
			return signingUserConfig(key, true), []string{key}
		}},
		{"ssh: no key is configured", gitreasonGeneric, requireMeasuredSSH, func(t *testing.T) (string, []string) {
			return "[commit]\n\tgpgsign = true\n[gpg]\n\tformat = ssh\n", nil
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			noDesktop(t)
			if tc.need != nil {
				tc.need(t)
			}
			gitrepo.GPGEmptyHome(t) // the keys of the machine are never reached, and the agent a gpg starts here ends with the test
			cfg, secret := tc.config(t)
			r := stagedOnly(t)
			f := signingField(t, r, cfg)
			res := signingRefused(t, f, r, gitgraph.CodeCommitSigningFailed, signedFailure(tc.reason), secret...)
			if want := gitgraph.SigningFailed(tc.reason); res.Refusal.Text != want.Text {
				t.Errorf("refusal %q, want the registry's %q", res.Refusal.Text, want.Text)
			}
		})
	}
}

// The closed list the sentence takes its reason from (gitgraph.SigningReason...), spelled out so that a change of a word of
// the story's sentences is a decision and not a side effect.
const (
	gitreasonNoSecretKey   = "no secret key"
	gitreasonKeyUnreadable = "key file cannot be read"
	gitreasonNoProgram     = "signing program not found"
	gitreasonGeneric       = "signing failed"
)

func TestTheSpelledOutReasonsAreTheRegistrysClosedList(t *testing.T) {
	for spelled, constant := range map[string]string{
		gitreasonNoSecretKey: gitgraph.SigningReasonNoSecretKey, gitreasonKeyUnreadable: gitgraph.SigningReasonKeyUnreadable,
		gitreasonNoProgram: gitgraph.SigningReasonNoProgram, gitreasonGeneric: gitgraph.SigningReasonGeneric,
	} {
		if spelled != constant {
			t.Errorf("the reason %q of the story is %q in the registry", spelled, constant)
		}
	}
}

// ── Criterion 4 (the user's own program) ────────────────────────────────────────────────────────────────────

// The program of the user's own files is the user's: it is started, once, for a commit that signs. The sentinel signs nothing,
// so git fails the commit after starting it, which is what is looked at. (gitexec holds the same with a raw control.)
func TestTheGlobalSigningProgramRuns(t *testing.T) {
	skip.OnWindows(t, "the signing program is a POSIX shell script")
	for _, tc := range []struct {
		name   string
		since  gitversion.Version
		config func(program string) string
		// sentence is what the failure says, empty when git's own words for a signer that left no signature are not a line the
		// note measured (ssh: `failed reading ssh signing data buffer`): the commit is then not made with the generic sentence
		sentence string
	}{
		{"gpg.program", gitversion.Version{}, func(program string) string {
			return signingUserConfig("0123456789ABCDEF", false) + "[gpg]\n\tprogram = " + program + "\n"
		}, signedFailure(gitreasonGeneric)},
		{"gpg.ssh.program", sshSigningFrom, func(program string) string {
			return signingUserConfig(literalSigningKey, true) + "[gpg \"ssh\"]\n\tprogram = " + program + "\n"
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			noDesktop(t)
			if !tc.since.IsZero() {
				requireSSHSigning(t)
			}
			gitrepo.GPGEmptyHome(t)
			signer := gitrepo.NewSentinel(t)
			r := stagedOnly(t)
			spies := countCommits(t)
			commits := commitCount(r)
			f := signingField(t, r, tc.config(signer.Script()))
			f.key("enter")
			res := f.result()

			signer.SentinelExists(t)
			if calls := signer.Calls(); len(calls) != 1 {
				t.Errorf("the user's signing program was started %d time(s), want once: %v", len(calls), calls)
			}
			if spies.count() != 1 {
				t.Errorf("git was started %d time(s)", spies.count())
			}
			if res.Outcome != OutcomeFailed || commitCount(r) != commits {
				t.Fatalf("outcome %v, commits %d -> %d: a signer that signs nothing makes no commit", res.Outcome, commits, commitCount(r))
			}
			if tc.sentence != "" && f.g.footer != tc.sentence {
				t.Errorf("footer %q, want %q", f.g.footer, tc.sentence)
			}
			if f.g.level != components.LevelError {
				t.Errorf("level %v, want Error", f.g.level)
			}
		})
	}
}

// ── A program the repository names ──────────────────────────────────────────────────────────────────────────

// localProgram is one key that names a signing program, with what git needs to start it and the shape the sentence names.
type localProgram struct {
	name  string
	key   string
	shape string
	since gitversion.Version
	// extra are the other settings of the repository that make git read the key (the format, a key to sign with)
	extra [][2]string
	// control says git starts the program for this configuration: a raw commit on a twin is the proof the sentinel can fire.
	// A key git never reads (a subsection of the repository's own choosing) has none.
	control bool
}

var localPrograms = []localProgram{
	{name: "gpg.program", key: "gpg.program", shape: "gpg.program", control: true},
	{name: "gpg.openpgp.program", key: "gpg.openpgp.program", shape: "gpg.openpgp.program", control: true},
	{name: "gpg.x509.program", key: "gpg.x509.program", shape: "gpg.x509.program", control: true,
		extra: [][2]string{{"gpg.format", "x509"}}},
	{name: "gpg.ssh.program", key: "gpg.ssh.program", shape: "gpg.ssh.program", since: sshSigningFrom, control: true,
		extra: [][2]string{{"gpg.format", "ssh"}, {"user.signingkey", literalSigningKey}}},
	{name: "gpg.ssh.defaultKeyCommand", key: "gpg.ssh.defaultKeyCommand", shape: "gpg.ssh.defaultKeyCommand", since: sshSigningFrom, control: true,
		extra: [][2]string{{"gpg.format", "ssh"}}},
	{name: "a subsection of the repository's own choosing", key: "gpg.devdesk.program", shape: "gpg.<name>.program"},
}

// arm puts the repository in the state of one that asks for a signature and names a program for it.
func (p localProgram) arm(r *gitrepo.Repo, program string) {
	r.SetConfig("commit.gpgsign", "true")
	for _, kv := range p.extra {
		r.SetConfig(kv[0], kv[1])
	}
	r.SetConfig(p.key, program)
}

func (p localProgram) skipUnlessGit(t *testing.T) {
	t.Helper()
	if !p.since.IsZero() {
		requireSSHSigning(t)
	}
}

// What a repository's own configuration names, a commit never starts: the press greys N with the sentence, before any
// process of the write, and the program is silent. The raw commit of a twin is the control (a silent sentinel proves nothing
// unless git does start it for this very configuration).
func TestALocalSigningProgramIsRefusedBeforeGitAndNeverRuns(t *testing.T) {
	skip.OnWindows(t, "the signing programs are POSIX shell scripts")
	for _, tc := range localPrograms {
		t.Run(tc.name, func(t *testing.T) {
			tc.skipUnlessGit(t)
			noDesktop(t)
			gitrepo.GPGEmptyHome(t)
			signer := gitrepo.NewSentinel(t)
			if tc.control {
				twin := stagedOnly(t)
				tc.arm(twin, signer.Script())
				rawCommit(twin) // git fails to sign with a program that signs nothing: only the sentinel counts
				signer.SentinelExists(t)
				signer.Reset()
			}
			want := gitgraph.SigningProgramRefused(tc.shape)
			if want.Text != "The repository sets "+tc.shape+": refusing to run it" || want.Level != components.LevelWarning {
				t.Fatalf("the registry says %q at %v", want.Text, want.Level)
			}

			t.Run("named before the press", func(t *testing.T) {
				r := stagedOnly(t)
				tc.arm(r, signer.Script())
				spies := countCommits(t)
				commits := commitCount(r)
				f := opensOnChanges(t, r)
				f.key(keymap.New)
				text, level := f.said()
				if f.m.commitForm != nil || text != want.Text || level != want.Level {
					t.Fatalf("form %v, footer %q at %v, want %q at Warn", f.m.commitForm != nil, text, level, want.Text)
				}
				if got := reasonOf(f.m, keymap.New); got != want.Text {
					t.Errorf("N is greyed with %q, want %q", got, want.Text)
				}
				if spies.count() != 0 || commitCount(r) != commits {
					t.Errorf("git was started %d time(s) or a commit was made", spies.count())
				}
				signer.NoSentinel(t)
			})

			// the key appears after the press read the configuration: the check before the write is the line behind it
			t.Run("named after the press", func(t *testing.T) {
				r := stagedOnly(t)
				r.SetConfig("commit.gpgsign", "true")
				spies := countCommits(t)
				f := typed(t, r, "msg")
				commits := commitCount(r)
				tc.arm(r, signer.Script())
				f.key("enter")
				res := f.result()
				if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeCommitSigningProgram {
					t.Fatalf("outcome %v, refusal %+v, want the sentence of a signing program", res.Outcome, res.Refusal)
				}
				if f.g.footer != want.Text || f.g.level != want.Level {
					t.Errorf("footer %q at %v, want %q at Warn", f.g.footer, f.g.level, want.Text)
				}
				if spies.count() != 0 || commitCount(r) != commits {
					t.Errorf("git was started %d time(s) or a commit was made", spies.count())
				}
				if f.m.commitDraft != "msg" {
					t.Errorf("the message was lost: %q", f.m.commitDraft)
				}
				signer.NoSentinel(t)
			})
		})
	}
}

// The sentence of a signing program is the commit's own: another write in the same repository keeps the audit's, which
// names the key and what it does. (The audit refuses the key for every write; only a commit has a signer to speak of.)
func TestAnotherWriteKeepsTheAuditsSentenceForASigningProgram(t *testing.T) {
	r := committable(t)
	r.SetConfig("gpg.program", "/nonexistent-devdesk-test/gpg-program")
	m := fileRowAt(t, openedWritable(t, r.Root), areaUntracked, "u.txt")
	f := newFlow(t, m)
	f.key(keymap.Space)
	res := f.result()
	if res.Outcome != OutcomeRefused || res.Refusal.Code != gitgraph.CodeAuditRefused {
		t.Fatalf("outcome %v, refusal %+v, want the audit's refusal", res.Outcome, res.Refusal)
	}
	if !strings.Contains(res.Refusal.Text, "gpg.program") || strings.Contains(res.Refusal.Text, "refusing to run it") {
		t.Errorf("the audit's sentence is %q", res.Refusal.Text)
	}
}

// ── What git does not make is never what HEAD says it made ──────────────────────────────────────────────────

// forgingTheEnd lets git run for real and then gives the view another end: the standard error a hook or a program could print,
// and, with fail, an exit error of git. The commit exists whatever the view is told.
func forgingTheEnd(t *testing.T, stderr string, fail bool) {
	t.Helper()
	old := commitRun
	commitRun = func(ctx context.Context, s gitexec.Spec) (gitexec.Result, error) {
		res, err := old(ctx, s)
		res.Stderr = stderr
		if fail {
			res.ExitCode, err = 128, exitErrorOf(128, "")
		}
		return res, err
	}
	t.Cleanup(func() { commitRun = old })
}

func measuredText(t *testing.T, id string) string {
	t.Helper()
	for _, m := range measuredSigning {
		if m.ID == id {
			return strings.ReplaceAll(m.Stderr, "<pid>", "1234")
		}
	}
	t.Fatalf("no measured text %q", id)
	return ""
}

// A commit that was made is never a signing failure, whatever the standard error says (a hook can print anything, and git exits
// 0 or not as it likes): HEAD advanced and its first parent is the HEAD from before, so it was made. The rule holds with and
// without hooks announced.
func TestAMadeCommitIsNeverASigningFailureWhateverTheTextSays(t *testing.T) {
	linuxOnly(t)
	texts := map[string]string{
		"a passphrase (gpg)": measuredText(t, "gpg-passphrase-no-terminal"),
		"a passphrase (ssh)": measuredText(t, "ssh-passphrase-no-agent"),
		"a missing key":      measuredText(t, "gpg-no-secret-key"),
	}
	builds := map[string]func(*testing.T) *gitrepo.Repo{
		"no hook":      stagedOnly,
		"a pre-commit": func(t *testing.T) *gitrepo.Repo { return withHook(t, stagedOnly, "pre-commit", shHook("exit 0")) },
	}
	for build, mk := range builds {
		for text, stderr := range texts {
			for _, fail := range []bool{false, true} {
				if fail && build != "no hook" {
					continue // the verdict of a made commit that exited otherwise under hooks is JudgeCommitRun's (commit_hooks_head_test.go)
				}
				name := build + " / " + text
				if fail {
					name += " / git exited 128"
				}
				t.Run(name, func(t *testing.T) {
					r := mk(t)
					headBefore, commits := r.Head(), commitCount(r)
					forgingTheEnd(t, stderr, fail)
					f := typed(t, r, "msg")
					f.key("enter")
					res := f.result()
					if res.Outcome != OutcomeDone {
						t.Fatalf("outcome %v (refusal %+v, footer %q): the commit exists", res.Outcome, res.Refusal, f.g.footer)
					}
					if r.Head() == headBefore || commitCount(r) != commits+1 {
						t.Fatal("the commit was not made: the test proves nothing")
					}
					if want := "Committed " + short7(r.Head()) + " on main"; f.g.footer != want {
						t.Errorf("footer %q, want %q", f.g.footer, want)
					}
					if f.g.level == components.LevelError {
						t.Errorf("a commit that was made is said at Error: %q", f.g.footer)
					}
					if f.m.commitDraft != "" {
						t.Errorf("the draft %q is kept for a commit that was made", f.m.commitDraft)
					}
				})
			}
		}
	}

	t.Run("a hook that prints the lines of a failed signature after the commit was made", func(t *testing.T) {
		stderr := strings.ReplaceAll(measuredText(t, "gpg-passphrase-no-terminal"), "'", "")
		hook := "printf '%s\\n' '" + strings.TrimRight(stderr, "\n") + "' >&2"
		r := withHook(t, stagedOnly, "post-commit", shHook(hook))
		f := typed(t, r, "msg")
		f.key("enter")
		res := f.result()
		if res.Outcome != OutcomeDone || !strings.HasPrefix(f.g.footer, "Committed "+short7(r.Head())+" on main") {
			t.Errorf("outcome %v, footer %q: a hook's words made a commit a failure", res.Outcome, f.g.footer)
		}
	})
}

// A hook that failed ended the commit before any signature was asked for: its sentence is the explanation, whatever it
// printed (the hooks run first, so the text of a signing failure after a failed hook can only be the hook's own).
func TestAHookThatFailedIsNotTakenForASigningFailure(t *testing.T) {
	linuxOnly(t)
	stderr := strings.ReplaceAll(measuredText(t, "gpg-passphrase-no-terminal"), "'", "")
	hook := "printf '%s\\n' '" + strings.TrimRight(stderr, "\n") + "' >&2\nexit 3"
	r := withHook(t, stagedOnly, "pre-commit", shHook(hook))
	commits := commitCount(r)
	f := typed(t, r, "msg")
	f.key("enter")
	res := f.result()
	failedWith(t, f, res, r, commits, gitgraph.CodeCommitHookFailed, "pre-commit hook failed (exit 3) — nothing was committed")
}

// A lock git met stays the machinery's sentence, with the text of a signing failure in the same standard error.
func TestASigningTextNeverHidesALockGitMet(t *testing.T) {
	r := committable(t)
	stderr := lockText(r.GitDir, "index.lock") + "\n" + measuredText(t, "gpg-passphrase-no-terminal")
	stubCommit(t, gitexecResultOf(stderr), exitErrorOf(128, ""))
	f := typed(t, r, "msg")
	f.key("enter")
	res := f.result()
	if res.Outcome != OutcomeFailed || res.Refusal.Code != gitgraph.CodeLockHeld {
		t.Fatalf("outcome %v, refusal %+v, want the lock's sentence", res.Outcome, res.Refusal)
	}
	if strings.Contains(f.g.footer, "ssigning") {
		t.Errorf("footer %q says a signing failure", f.g.footer)
	}
}

// The stderr of a command that did not run a signer says nothing of one: the generic sentence stays the generic one.
func TestAFailureThatIsNoSigningFailureKeepsTheGenericSentence(t *testing.T) {
	r := committable(t)
	stubCommit(t, gitexecResultOf("fatal: something nobody measured\n"), exitErrorOf(128, ""))
	f := typed(t, r, "msg")
	f.key("enter")
	res := f.result()
	if res.Outcome != OutcomeFailed || res.Refusal.Code != gitgraph.CodeCommitNotMade {
		t.Errorf("outcome %v, refusal %+v, want the generic sentence", res.Outcome, res.Refusal)
	}
}

// ── What the hooks did before the signature failed is still said ────────────────────────────────────────────

// pre-commit, prepare-commit-msg and commit-msg run BEFORE git asks for the signature (Q2: the price of trying and
// classifying), so a failed signature leaves what they did. The sentence of the failure is the message, the effects of the
// hooks keep their lines of their own (GG-33a), whatever the failure.
func TestAHookRanBeforeTheSigningFailedAndItsEffectsAreSaid(t *testing.T) {
	linuxOnly(t)
	noDesktop(t)
	gitrepo.GPGEmptyHome(t)
	r := withHook(t, committable, "pre-commit", shHook("echo formatted > b.txt\necho new > created.txt"))
	f := signingField(t, r, signingUserConfig("x", false)+"[gpg]\n\tprogram = /nonexistent-devdesk-test/gpg-program\n")
	if !strings.Contains(f.screen(), "pre-commit") {
		t.Fatalf("the field does not name the hook:\n%s", f.screen())
	}
	commits := commitCount(r)
	f.key("enter")
	res := f.result()
	failedWith(t, f, res, r, commits, gitgraph.CodeCommitSigningFailed, signedFailure(gitreasonNoProgram))
	block := footerBlock(f.m)
	if !strings.Contains(block, "The hook modified 2 files in the working tree") {
		t.Errorf("the footer does not count the files the hook touched:\n%s", block)
	}
	f.feedAll(components.ClearFooterMsg{ID: f.m.footer.ID()})
	if block := footerBlock(f.m); !strings.Contains(block, "The hook modified 2 files") {
		t.Errorf("the line went with the message: it has no timer:\n%s", block)
	}
	if got, want := len(footerLines(f.m)), f.m.GetFooterHeight(); got != want {
		t.Errorf("the footer renders %d lines and budgets %d (Rule 124)", got, want)
	}
}

// ── esc ─────────────────────────────────────────────────────────────────────────────────────────────────────

// esc while the signer waits for a person ends git and gpg with the group of the command and says what a stop says: nothing was
// committed. A stop is a stop: the standard error of the interrupted signature is never read as a signing failure.
//
// Known limit, written down and not asserted: the pinentry the agent started is a child of gpg-agent, outside the group of the
// command, so it survives the stop for several seconds (the note, section 12: still there 3 s after the SIGTERM, gone between 6
// and 34 s later). A window may stay on screen that long on a desktop; the test's cleanup ends the agent, which ends it.
func TestEscWhileSigningStopsTheCommit(t *testing.T) {
	linuxOnly(t)
	noDesktop(t)
	requireMeasuredGPG(t)
	home, fpr := gitrepo.GPGHome(t, gitrepo.GPGPassphrase)
	pinentry, pinentryLog := gitrepo.FakePinentry(t)
	gitrepo.GPGAgentConf(t, home, "pinentry-program "+pinentry) // ends the agent: the next client starts one that asks the fake

	r := stagedOnly(t)
	headBefore, commits, digest := r.Head(), commitCount(r), indexDigestOf(t, r)
	f := signingField(t, r, signingUserConfig(fpr, false))
	f.key("enter")
	if !f.started() {
		text, level := f.said()
		t.Fatalf("enter started no write (footer %q at %v)", text, level)
	}
	b := &blockedCommit{t: t, f: f, r: r, out: make(chan GitOpResultMsg, 1)}
	work := f.run.work
	go func() {
		res, _ := work().(GitOpResultMsg)
		b.out <- res
	}()
	t.Cleanup(b.cleanup)
	gitrepo.WaitForPinentry(t, pinentryLog, 30*time.Second) // the signature is waiting for a person

	if b.f.m.Uninterruptible() {
		t.Fatal("the commit says it cannot be stopped")
	}
	b.pressEsc()
	if !b.f.m.op.stopping {
		t.Fatalf("esc did not ask the commit to stop (footer %q)", footerNow(b.f.m))
	}
	res, _ := b.end()

	if res.Outcome != OutcomeCancelled || b.f.g.footer != textCommitStopped || b.f.g.level != components.LevelInfo {
		t.Errorf("outcome %v, footer %q at %v, want a cancellation saying %q at Info", res.Outcome, b.f.g.footer, b.f.g.level, textCommitStopped)
	}
	if r.Head() != headBefore || commitCount(r) != commits {
		t.Error("HEAD moved or a commit appeared: a stopped signature commits nothing")
	}
	if got := indexDigestOf(t, r); got != digest {
		t.Error("the index changed")
	}
	if left := locksUnder(t, r); len(left) != 0 {
		t.Errorf("a stop with the grace left %v: git removes its locks on SIGTERM", left)
	}
	if b.f.m.Running() {
		t.Error("the result of the stopped commit did not free the place")
	}
	if b.f.m.commitDraft != "msg" {
		t.Errorf("the message was lost: draft %q", b.f.m.commitDraft)
	}
}

// ── The canary ──────────────────────────────────────────────────────────────────────────────────────────────

// A passphrase is typed nowhere in DevDesk, but a key's own is a secret on this machine: whatever a failed signature leaves
// (the footer, the screen, the journal, the registry the jobs view and MCP read, the Spec given to git, the environment of
// the process) holds nothing of it, nor the path of the key or its identifier. The test makes the keys with the canary as their
// passphrase, so a program that echoed it would be seen.
func TestAPassphraseIsNeverShownLoggedOrSentToGit(t *testing.T) {
	for _, tc := range []struct {
		name   string
		code   gitgraph.Code
		text   string
		config func(t *testing.T) (string, []string)
	}{
		{"gpg", gitgraph.CodeCommitSigningPassphrase, textPassphraseGPG, func(t *testing.T) (string, []string) {
			requireMeasuredGPG(t)
			home, fpr := gitrepo.GPGHome(t, canary.Value)
			return signingUserConfig(fpr, false), []string{fpr, home}
		}},
		{"ssh", gitgraph.CodeCommitSigningPassphraseSSH, textPassphraseSSH, func(t *testing.T) (string, []string) {
			requireMeasuredSSH(t)
			priv, pub := gitrepo.SSHKey(t, canary.Value)
			t.Setenv("SSH_AUTH_SOCK", "")
			return signingUserConfig(pub, true), []string{priv, pub}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			noDesktop(t)
			cfg, secret := tc.config(t)
			r := stagedOnly(t)
			spies := countCommits(t)
			logs := canary.CaptureLog(t, "log")
			f := opensOnChanges(t, r)
			// the view isolated HOME when it opened: the surface and the user's file are made after, in the directory the code reads
			home, files := canary.Home(t)
			canary.AssertWired(t, home, files)
			env := canary.Environ("environment")
			withUserConfig(t, cfg)
			f.key(keymap.New)
			if f.m.commitForm == nil {
				text, _ := f.said()
				t.Fatalf("N did not open the field (footer %q)", text)
			}
			f.typ("msg")
			f.key("enter")
			res := f.result()
			if res.Refusal.Code != tc.code || f.g.footer != tc.text {
				t.Fatalf("refusal %+v, footer %q: the signature was expected to fail for a passphrase, or the test proves nothing", res.Refusal, f.g.footer)
			}

			var specs []string
			for _, s := range spies.all() {
				specs = append(specs, strings.Join(append(append([]string{s.Sub}, s.Opts...), append(s.Revs, s.Paths...)...), " "), s.Message)
			}
			surfaces := canary.Surfaces{
				logs, files, env,
				canary.Static("footer message", f.g.footer),
				canary.Static("footer", footerBlock(f.m)),
				canary.Static("screen", screen(f.m)),
				canary.Static("detail", res.Detail),
				canary.Static("refusal", res.Refusal.Text),
				canary.Static("log text", res.LogText()),
				canary.Static("output", res.Output),
				canary.Static("registry detail", res.Transition().Detail),
				canary.Lines("what git was given", func() []string { return specs }),
			}
			surfaces.AssertAbsent(t)
			for _, s := range secret {
				for _, shown := range []string{f.g.footer, footerBlock(f.m), screen(f.m), res.Detail, res.Refusal.Text, res.Transition().Detail} {
					if s != "" && strings.Contains(shown, s) {
						t.Errorf("%q (a key's path or identifier) is on a surface: %q", s, shown)
					}
				}
			}
		})
	}
}
