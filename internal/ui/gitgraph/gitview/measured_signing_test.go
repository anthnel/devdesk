package gitview

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// measuredSigning is what a commit that had to sign printed on standard error when the signature could not be made, as it
// printed it (GG-34, DEVDESK-936, D245, step 4). The texts are the dated measurement docs/measurements/2026-12-20-commit-signing.md,
// taken with LC_ALL=C on Linux (git 2.47.3, GnuPG 2.4.7, pinentry 1.3.1, OpenSSH 10.0p2) with no terminal, copied from its code
// blocks line for line (a blank line before `fatal:` is part of the text). Rules, the ones of measured_commit_test.go:
//
//   - a text is added to this table only after it was observed; nothing here was measured on macOS, Windows or WSL2, nor with a
//     graphical pinentry, nor with an x509 key that needs a passphrase, nor on another version of the programs;
//   - what a machine would put in the text is the note's placeholder: `<path>`, `<pid>`, `<fpr>`;
//   - Section is the note's heading, Partial says the note gives only some lines of the text (the table then holds the whole
//     text composed from the full text of section 1 and the lines of the note, each of which must be in the note);
//   - Replay is the scenario that makes the real programs say it again through the executor (the Commit profile), empty when the
//     executor cannot produce it (NoReplay says why);
//   - TestMeasuredSigningTextsAreInTheMeasurement fails on a text the note does not hold, TestMeasuredSigningTextsLeakNothing on
//     anything of the machine, TestMeasuredSigningTextsReplayOnThisGit runs the scenarios with the real programs, and
//     TestTheViewReadsTheMeasuredSigningTexts holds what gitgraph.SigningFailure makes of each.
//
// Kind and Reason are what SigningFailure must answer for the text (the reason is a constant of the registry's closed list, an
// empty one for the kinds that have a sentence of their own).
var measuredSigning = []struct {
	ID       string
	Program  string
	Version  string
	Exit     int
	Section  string
	Partial  bool
	Stderr   string
	Kind     gitgraph.SigningKind
	Reason   string
	Replay   string
	NoReplay string
}{
	{ID: "gpg-passphrase-no-terminal", Program: "gpg", Version: "2.4.7, pinentry 1.3.1 (gnome3:curses)", Exit: 128, Section: "### 1. gpg, a key with a passphrase",
		Stderr: "error: gpg failed to sign the data:\n[GNUPG:] KEY_CONSIDERED <fpr> 2\n[GNUPG:] BEGIN_SIGNING H10\n" +
			"[GNUPG:] PINENTRY_LAUNCHED <pid> gnome3:curses 1.3.1 - - - - 1000/1000 -\ngpg: signing failed: Inappropriate ioctl for device\n" +
			"[GNUPG:] FAILURE sign 83918950\ngpg: signing failed: Inappropriate ioctl for device\n\nfatal: failed to write commit object\n",
		Kind: gitgraph.SigningPassphraseGPG, Replay: "gpg-passphrase"},
	{ID: "gpg-passphrase-agent-started-on-a-terminal", Program: "gpg", Version: "2.4.7, pinentry 1.3.1 (gnome3:curses)", Exit: 128, Section: "### 3. An agent started from a terminal",
		Stderr: "error: gpg failed to sign the data:\n[GNUPG:] KEY_CONSIDERED <fpr> 2\n[GNUPG:] BEGIN_SIGNING H10\n" +
			"[GNUPG:] PINENTRY_LAUNCHED <pid> gnome3:curses 1.3.1 - xterm - - 1000/1000 -\ngpg: signing failed: Inappropriate ioctl for device\n" +
			"[GNUPG:] FAILURE sign 83918950\ngpg: signing failed: Inappropriate ioctl for device\n\nfatal: failed to write commit object\n",
		Kind: gitgraph.SigningPassphraseGPG, NoReplay: "needs a held pseudo-terminal: the gitexec terminal test (note, section 15) runs it"},
	{ID: "gpg-passphrase-nobody-answered", Program: "gpg", Version: "2.4.7, pinentry 1.3.1 (gnome3:curses)", Exit: 128, Section: "### 2. The same with `GPG_TTY` inherited",
		Stderr: "error: gpg failed to sign the data:\n[GNUPG:] KEY_CONSIDERED <fpr> 2\n[GNUPG:] BEGIN_SIGNING H10\n" +
			"[GNUPG:] PINENTRY_LAUNCHED <pid> gnome3:curses 1.3.1 /dev/pts/1 xterm - 20600/1000/5 1000/1000 -\ngpg: signing failed: Timeout\n" +
			"[GNUPG:] FAILURE sign 83886142\ngpg: signing failed: Timeout\n\nfatal: failed to write commit object\n",
		Kind: gitgraph.SigningPassphraseGPG, NoReplay: "waits 60 s for a person with GPG_TTY, which a Commit never carries"},
	{ID: "gpg-passphrase-display-passed-on", Program: "gpg", Version: "2.4.7, pinentry 1.3.1 (gnome3:curses)", Exit: 128, Section: "### 4. `DISPLAY` and `WAYLAND_DISPLAY`", Partial: true,
		Stderr: "error: gpg failed to sign the data:\n[GNUPG:] KEY_CONSIDERED <fpr> 2\n[GNUPG:] BEGIN_SIGNING H10\n" +
			"[GNUPG:] PINENTRY_LAUNCHED <pid> gnome3:curses 1.3.1 - - :98 - 1000/1000 -\ngpg: signing failed: Inappropriate ioctl for device\n" +
			"[GNUPG:] FAILURE sign 83918950\ngpg: signing failed: Inappropriate ioctl for device\n\nfatal: failed to write commit object\n",
		Kind: gitgraph.SigningPassphraseGPG, Replay: "gpg-passphrase-display"},
	{ID: "gpg-no-secret-key", Program: "gpg", Version: "2.4.7", Exit: 128, Section: "### 6. A key that is not in the keyring",
		Stderr: "error: gpg failed to sign the data:\ngpg: keybox '<path>/pubring.kbx' created\ngpg: skipped \"<fpr>\": No secret key\n" +
			"[GNUPG:] INV_SGNR 9 <fpr>\n[GNUPG:] FAILURE sign 17\ngpg: signing failed: No secret key\n\nfatal: failed to write commit object\n",
		Kind: gitgraph.SigningOther, Reason: gitgraph.SigningReasonNoSecretKey, Replay: "gpg-no-secret-key"},
	{ID: "gpg-program-missing-by-path", Program: "gpg", Version: "git 2.47.3", Exit: 128, Section: "### 7. `gpg.program` that cannot be run",
		Stderr: "fatal: cannot exec '<path>': No such file or directory\nerror: gpg failed to sign the data:\n(no gpg output)\nfatal: failed to write commit object\n",
		Kind:   gitgraph.SigningOther, Reason: gitgraph.SigningReasonNoProgram, Replay: "gpg-program-by-path"},
	{ID: "gpg-program-missing-by-name", Program: "gpg", Version: "git 2.47.3", Exit: 128, Section: "### 7. `gpg.program` that cannot be run",
		Stderr: "error: cannot run gpg: No such file or directory\nerror: gpg failed to sign the data:\n(no gpg output)\nfatal: failed to write commit object\n",
		Kind:   gitgraph.SigningOther, Reason: gitgraph.SigningReasonNoProgram, Replay: "gpg-program-by-name"},
	{ID: "gpg-program-fails-silently", Program: "gpg", Version: "git 2.47.3", Exit: 128, Section: "### 7. `gpg.program` that cannot be run",
		Stderr: "error: gpg failed to sign the data:\n(no gpg output)\nfatal: failed to write commit object\n",
		Kind:   gitgraph.SigningOther, Reason: gitgraph.SigningReasonGeneric, Replay: "gpg-program-silent"},
	{ID: "ssh-passphrase-no-agent", Program: "ssh-keygen", Version: "OpenSSH 10.0p2", Exit: 128, Section: "### 8. ssh, an encrypted key",
		Stderr: "error: Enter passphrase for \"<path>\": Load key \"<path>\": incorrect passphrase supplied to decrypt private key?\n\nfatal: failed to write commit object\n",
		Kind:   gitgraph.SigningPassphraseSSH, Replay: "ssh-passphrase"},
	{ID: "ssh-askpass-cannot-start", Program: "ssh-keygen", Version: "OpenSSH 10.0p2", Exit: 128, Section: "### 9. ssh and the askpass program",
		Stderr: "error: ssh_askpass: exec(): No such file or directory?\nLoad key \"<path>\": incorrect passphrase supplied to decrypt private key?\n\nfatal: failed to write commit object\n",
		Kind:   gitgraph.SigningPassphraseSSH, NoReplay: "the Commit profile sets SSH_ASKPASS_REQUIRE=never, so ssh never consults an askpass program: the raw command says it (note, section 9)"},
	{ID: "ssh-askpass-ran-and-answered-nothing", Program: "ssh-keygen", Version: "OpenSSH 10.0p2", Exit: 128, Section: "### 9. ssh and the askpass program", Partial: true,
		Stderr: "error: Load key \"<path>\": incorrect passphrase supplied to decrypt private key?\n\nfatal: failed to write commit object\n",
		Kind:   gitgraph.SigningPassphraseSSH, NoReplay: "an askpass program is what the Commit profile forbids (SSH_ASKPASS_REQUIRE=never)"},
	{ID: "ssh-key-missing", Program: "ssh-keygen", Version: "OpenSSH 10.0p2", Exit: 128, Section: "### 10. ssh, a missing key",
		Stderr: "error: Couldn't load public key <path>: No such file or directory?\n\nfatal: failed to write commit object\n",
		Kind:   gitgraph.SigningOther, Reason: gitgraph.SigningReasonKeyUnreadable, Replay: "ssh-key-missing"},
	{ID: "ssh-default-key-command-returns-no-key", Program: "ssh-keygen", Version: "git 2.47.3", Exit: 128, Section: "### 11. `gpg.ssh.defaultKeyCommand`",
		Stderr: "warning: gpg.ssh.defaultKeyCommand succeeded but returned no keys:  \nerror: user.signingKey needs to be set for ssh signing\nfatal: failed to write commit object\n",
		Kind:   gitgraph.SigningOther, Reason: gitgraph.SigningReasonGeneric, NoReplay: "a defaultKeyCommand of the repository is refused: the executor empties it"},
	{ID: "ssh-default-key-command-cannot-run", Program: "ssh-keygen", Version: "git 2.47.3", Exit: 128, Section: "### 11. `gpg.ssh.defaultKeyCommand`",
		Stderr: "error: cannot run : No such file or directory\nwarning: gpg.ssh.defaultKeyCommand failed:  \nerror: user.signingKey needs to be set for ssh signing\nfatal: failed to write commit object\n",
		Kind:   gitgraph.SigningOther, Reason: gitgraph.SigningReasonGeneric, Replay: "ssh-no-key-configured"},
	{ID: "x509-certificate-not-trusted", Program: "gpgsm", Version: "2.4.7", Exit: 128, Section: "### 14. x509",
		Stderr: "error: gpg failed to sign the data:\ngpgsm: root certificate is not marked trusted\ngpgsm: fingerprint=<fpr with colons>\n" +
			"gpgsm: DBG: BEGIN Certificate 'issuer':\ngpgsm: DBG:      serial: <serial>\ngpgsm: DBG:   notBefore: <date>\ngpgsm: DBG:    notAfter: <date>\n" +
			"gpgsm: DBG:      issuer: CN=Test Signer,O=DevDesk Test,C=FR\ngpgsm: DBG:     subject: CN=Test Signer,O=DevDesk Test,C=FR\n" +
			"gpgsm: DBG:   hash algo: 1.2.840.113549.1.1.11\ngpgsm: DBG:   SHA1 Fingerprint: <fpr with colons>\ngpgsm: DBG: END Certificate\n" +
			"gpgsm: after checking the fingerprint, you may want to add it manually to the list of trusted certificates.\n" +
			"gpgsm: can't sign using '<fpr>': Not trusted\n[GNUPG:] INV_SGNR 10 <fpr>\n[GNUPG:] INV_RECP 10 <fpr>\n\nfatal: failed to write commit object\n",
		Kind: gitgraph.SigningOther, Reason: gitgraph.SigningReasonGeneric, NoReplay: "needs a gpgsm certificate, which the harness does not make"},
}

const signingMeasurementFile = "../../../../docs/measurements/2026-12-20-commit-signing.md"

// A table row is true when the note holds its text: the whole text as one block of the note, or, for a partial row, every line of
// it as a line of the note (the lines of section 1 and the one the section names).
func TestMeasuredSigningTextsAreInTheMeasurement(t *testing.T) {
	raw, err := os.ReadFile(signingMeasurementFile)
	if err != nil {
		t.Fatalf("the measurement note: %v", err)
	}
	doc := string(raw)
	lines := strings.Split(doc, "\n")
	for _, m := range measuredSigning {
		if !strings.Contains(doc, m.Section) {
			t.Errorf("%s: the section %q is not in the note", m.ID, m.Section)
		}
		if !m.Partial {
			if !strings.Contains(doc, m.Stderr) {
				t.Errorf("%s: this text is not a block of the note:\n%s", m.ID, m.Stderr)
			}
			continue
		}
		for _, l := range strings.Split(strings.TrimRight(m.Stderr, "\n"), "\n") {
			if l != "" && !slices.Contains(lines, l) && !strings.Contains(doc, l) {
				t.Errorf("%s: the line %q is not in the note", m.ID, l)
			}
		}
	}
	for _, v := range []string{"2.47.3", "2.4.7", "10.0p2"} {
		if !strings.Contains(doc, v) {
			t.Errorf("the note does not say which version it was measured on: %s", v)
		}
	}
}

// A measured text holds nothing of the machine, and no key identifier, e-mail or path survives: those are placeholders.
func TestMeasuredSigningTextsLeakNothing(t *testing.T) {
	for _, m := range measuredSigning {
		for _, bad := range []string{"/home/", "/tmp/", "/var/", "/run/", "/Users/", `C:\`, os.TempDir(), "@", "0x", "s3cret"} {
			if bad != "" && strings.Contains(m.Stderr, bad) {
				t.Errorf("%s holds %q: %s", m.ID, bad, strconv.Quote(m.Stderr))
			}
		}
		for _, field := range []string{m.Program, m.Version} {
			if strings.ContainsAny(field, "/\\@") {
				t.Errorf("%s: %q looks like a path or an address", m.ID, field)
			}
		}
		if m.Exit == 0 {
			t.Errorf("%s: a signature that failed leaves a commit that was not made, exit %d", m.ID, m.Exit)
		}
		if (m.Replay == "") == (m.NoReplay == "") {
			t.Errorf("%s: say how it is replayed, or why it is not (and only one of the two)", m.ID)
		}
	}
}

// What the view makes of each measured text. Every row of the commit table (measured_commit_test.go) is read too: none but the
// missing signing program is a signing failure.
func TestTheViewReadsTheMeasuredSigningTexts(t *testing.T) {
	for _, m := range measuredSigning {
		t.Run(m.ID, func(t *testing.T) {
			kind, reason := gitgraph.SigningFailure(m.Stderr)
			if kind != m.Kind || reason != m.Reason {
				t.Fatalf("SigningFailure = (%d, %q), want (%d, %q)\n%s", kind, reason, m.Kind, m.Reason, m.Stderr)
			}
		})
	}
	for _, m := range measuredCommit {
		kind, reason := gitgraph.SigningFailure(m.Stderr)
		if m.ID == "signing-program-missing" {
			if kind != gitgraph.SigningOther || reason != gitgraph.SigningReasonNoProgram {
				t.Errorf("%s: SigningFailure = (%d, %q), want other, no program", m.ID, kind, reason)
			}
			continue
		}
		if kind != gitgraph.SigningNone || reason != "" {
			t.Errorf("%s is no signing failure: SigningFailure = (%d, %q)", m.ID, kind, reason)
		}
	}
}

// An x509 certificate that is not trusted is not a passphrase and not a missing key, whatever else the text holds: its
// INV_SGNR line carries the reason 10, not 9.
func TestAnX509FailureIsOtherAndNeverAPassphraseOrAMissingKey(t *testing.T) {
	for _, m := range measuredSigning {
		if m.Program != "gpgsm" {
			continue
		}
		kind, reason := gitgraph.SigningFailure(m.Stderr)
		if kind == gitgraph.SigningPassphraseGPG || kind == gitgraph.SigningPassphraseSSH || kind != gitgraph.SigningOther {
			t.Errorf("%s: kind %d, want other", m.ID, kind)
		}
		if reason == gitgraph.SigningReasonNoSecretKey {
			t.Errorf("%s: read as a missing secret key", m.ID)
		}
	}
}

// The reason a row gives is always a value of the registry's closed list: none of the rows lets a program's words through.
func TestEveryMeasuredSigningReasonIsOneOfTheClosedList(t *testing.T) {
	closed := []string{gitgraph.SigningReasonNoSecretKey, gitgraph.SigningReasonKeyUnreadable, gitgraph.SigningReasonNoProgram, gitgraph.SigningReasonGeneric}
	for _, m := range measuredSigning {
		_, reason := gitgraph.SigningFailure(m.Stderr)
		if reason != "" && !slices.Contains(closed, reason) {
			t.Errorf("%s: the reason %q is not in the closed list", m.ID, reason)
		}
	}
}

// A signature that failed is not a hook that wanted a terminal: the signing programs print ENOTTY (`Inappropriate ioctl for
// device`), never the ENXIO phrase a shell prints for /dev/tty (GG-33b). A forged line is decided by HEAD, not by this test.
func TestASigningFailureIsNeverReadAsAHookThatNeedsATerminal(t *testing.T) {
	for _, m := range measuredSigning {
		if gitgraph.NeedsTerminal(m.Stderr) {
			t.Errorf("%s is read as a hook that needs a terminal: %s", m.ID, strconv.Quote(m.Stderr))
		}
	}
}

// signedReplay is one scenario: it builds the repository and the signer, runs the commit through the executor the way the view
// does (the Commit profile: no terminal, no GPG_TTY, SSH_ASKPASS_REQUIRE=never), and says what to put back to a placeholder.
type signedReplay struct {
	res   gitexec.Result
	err   error
	scrub [][2]string
}

func unsetEnv(t *testing.T, names ...string) {
	t.Helper()
	for _, n := range names {
		t.Setenv(n, "")
		_ = os.Unsetenv(n)
	}
}

// signedCommit stages a file in a repository of the harness and commits it with the user's global configuration text.
func signedCommit(t *testing.T, config string) (gitexec.Result, error) {
	t.Helper()
	isolate(t)
	withUserConfig(t, "[user]\n\tname = "+adaName+"\n\temail = "+adaEmail+"\n"+config)
	unsetEnv(t, "TERM", "DISPLAY", "WAYLAND_DISPLAY", "SSH_AUTH_SOCK", "SSH_ASKPASS", "GPG_TTY")
	r := gitrepo.New(t)
	r.WriteFile("s", "staged\n")
	literalAdd(t, r, "s")
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	return gitexec.Run(ctx, gitexec.Spec{Repo: r.Root, Profile: gitexec.Commit, Sub: "commit", Opts: []string{"--quiet"}, Message: "m"})
}

// programVersion is the first line a program prints for --version, or "" when it is absent.
func programVersion(name string, arg string) string {
	out, _ := exec.Command(name, arg).CombinedOutput() //nolint:gosec // gpg, ssh: a version question
	first, _, _ := strings.Cut(string(out), "\n")
	return first
}

// The scenarios, run with the real programs on the git of the machine through the executor: the table is not a memory of what
// the programs once said, it is what they say now, and the test fails on a version that words a line otherwise. The rows are run
// only on the versions of the note (git 2.47, GnuPG 2.4 with pinentry-gnome3, OpenSSH 10); a row with no Replay is not run, and says why.
func TestMeasuredSigningTextsReplayOnThisGit(t *testing.T) {
	skipNoSentinel(t)
	if v := gitrepo.GitVersion(t); v.Major != 2 || v.Minor != 47 {
		t.Skipf("the texts were measured on git 2.47.3, this git is %s", v)
	}
	needGPG := func(t *testing.T) {
		t.Helper()
		if v := programVersion("gpg", "--version"); !strings.Contains(v, " 2.4.") {
			t.Skipf("the texts were measured with GnuPG 2.4.7, this gpg is %q", v)
		}
		if _, err := exec.LookPath("pinentry-gnome3"); err != nil {
			t.Skip("the texts name pinentry-gnome3 (gnome3:curses), which is not installed")
		}
	}
	needSSH := func(t *testing.T) {
		t.Helper()
		if v := programVersion("ssh", "-V"); !strings.HasPrefix(v, "OpenSSH_10.") {
			t.Skipf("the texts were measured with OpenSSH 10.0p2, this ssh is %q", v)
		}
	}
	identity := fmt.Sprintf("%d/%d", os.Getuid(), os.Getgid())
	gpgConfig := func(key string) string {
		return "[commit]\n\tgpgsign = true\n[user]\n\tsigningkey = " + key + "\n"
	}
	gpgScrub := func(fpr string) [][2]string {
		return [][2]string{{fpr, "<fpr>"}, {identity, "1000/1000"}}
	}
	// the pid of the pinentry is a number of the machine
	pid := func(s string) string {
		const marker = "PINENTRY_LAUNCHED "
		out, rest := "", s
		for {
			i := strings.Index(rest, marker)
			if i < 0 {
				return out + rest
			}
			out += rest[:i+len(marker)]
			rest = rest[i+len(marker):]
			j := strings.IndexByte(rest, ' ')
			if j < 0 {
				return out + rest
			}
			out += "<pid>"
			rest = rest[j:]
		}
	}
	silentGPG := func(t *testing.T) string {
		t.Helper()
		p, err := exec.LookPath("false")
		if err != nil {
			t.Skip("no `false` program: the silent signer is it")
		}
		return p
	}
	scenarios := map[string]func(t *testing.T) signedReplay{
		"gpg-passphrase": func(t *testing.T) signedReplay {
			needGPG(t)
			_, fpr := gitrepo.GPGHome(t, gitrepo.GPGPassphrase)
			res, err := signedCommit(t, gpgConfig(fpr))
			return signedReplay{res, err, gpgScrub(fpr)}
		},
		"gpg-passphrase-display": func(t *testing.T) signedReplay {
			needGPG(t)
			_, fpr := gitrepo.GPGHome(t, gitrepo.GPGPassphrase)
			isolate(t)
			t.Setenv("DISPLAY", ":98")
			withUserConfig(t, "[user]\n\tname = "+adaName+"\n\temail = "+adaEmail+"\n"+gpgConfig(fpr))
			unsetEnv(t, "TERM", "WAYLAND_DISPLAY", "SSH_AUTH_SOCK", "GPG_TTY")
			r := gitrepo.New(t)
			r.WriteFile("s", "staged\n")
			literalAdd(t, r, "s")
			res, err := gitexec.Run(t.Context(), gitexec.Spec{Repo: r.Root, Profile: gitexec.Commit, Sub: "commit", Opts: []string{"--quiet"}, Message: "m"})
			return signedReplay{res, err, gpgScrub(fpr)}
		},
		"gpg-no-secret-key": func(t *testing.T) signedReplay {
			needGPG(t)
			home := filepath.Join(t.TempDir(), "g")
			if err := os.Mkdir(home, 0o700); err != nil {
				t.Fatal(err)
			}
			if real, err := filepath.EvalSymlinks(home); err == nil {
				home = real
			}
			t.Setenv("GNUPGHOME", home)
			t.Cleanup(func() { _ = exec.Command("gpgconf", "--homedir", home, "--kill", "gpg-agent").Run() })
			fpr := strings.Repeat("AB", 20)
			res, err := signedCommit(t, gpgConfig(fpr))
			return signedReplay{res, err, [][2]string{{fpr, "<fpr>"}, {home, "<path>"}}}
		},
		"gpg-program-by-path": func(t *testing.T) signedReplay {
			const prog = "/nonexistent-devdesk-test/gpg-program"
			res, err := signedCommit(t, gpgConfig("x")+"[gpg]\n\tprogram = "+prog+"\n")
			return signedReplay{res, err, [][2]string{{prog, "<path>"}}}
		},
		"gpg-program-by-name": func(t *testing.T) signedReplay {
			res, err := signedCommit(t, gpgConfig("x")+"[gpg]\n\tprogram = devdesk-no-such-gpg\n")
			return signedReplay{res, err, [][2]string{{"cannot run devdesk-no-such-gpg", "cannot run gpg"}}}
		},
		"gpg-program-silent": func(t *testing.T) signedReplay {
			res, err := signedCommit(t, gpgConfig("x")+"[gpg]\n\tprogram = "+silentGPG(t)+"\n")
			return signedReplay{res, err, nil}
		},
		"ssh-passphrase": func(t *testing.T) signedReplay {
			needSSH(t)
			priv, pub := gitrepo.SSHKey(t, gitrepo.GPGPassphrase)
			res, err := signedCommit(t, "[commit]\n\tgpgsign = true\n[gpg]\n\tformat = ssh\n[user]\n\tsigningkey = "+pub+"\n")
			return signedReplay{res, err, [][2]string{{pub, "<path>"}, {priv, "<path>"}}}
		},
		"ssh-key-missing": func(t *testing.T) signedReplay {
			needSSH(t)
			const key = "/nonexistent-devdesk-test/id.pub"
			res, err := signedCommit(t, "[commit]\n\tgpgsign = true\n[gpg]\n\tformat = ssh\n[user]\n\tsigningkey = "+key+"\n")
			return signedReplay{res, err, [][2]string{{key, "<path>"}}}
		},
		"ssh-no-key-configured": func(t *testing.T) signedReplay {
			needSSH(t)
			res, err := signedCommit(t, "[commit]\n\tgpgsign = true\n[gpg]\n\tformat = ssh\n")
			return signedReplay{res, err, nil}
		},
	}
	for _, m := range measuredSigning {
		if m.Replay == "" {
			continue
		}
		t.Run(m.ID, func(t *testing.T) {
			scenario, ok := scenarios[m.Replay]
			if !ok {
				t.Fatalf("no scenario %q replays %s", m.Replay, m.ID)
			}
			got := scenario(t)
			var exit *gitexec.ExitError
			if !errors.As(got.err, &exit) || exit.Code != m.Exit {
				t.Fatalf("err = %v, the measured exit code is %d\n%s", got.err, m.Exit, got.res.Stderr)
			}
			stderr := got.res.Stderr
			for _, s := range got.scrub {
				stderr = strings.ReplaceAll(stderr, s[0], s[1])
			}
			stderr = pid(stderr)
			if stderr != m.Stderr {
				t.Errorf("standard error %q, measured %q", stderr, m.Stderr)
			}
		})
	}
}
