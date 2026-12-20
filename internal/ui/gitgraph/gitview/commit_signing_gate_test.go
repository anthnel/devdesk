package gitview

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/anthnel/devdesk/internal/ui/gitgraph"
)

// GG-34 (DEVDESK-936, D245), review and audit corrections. Two things the first tests did not hold:
//
//   - the standard error is read for a failed signature only when the commit was to be signed (the configuration read right
//     before git says so): a hook that cannot be executed prints the same `fatal: cannot exec` a missing signing program does;
//   - what the journal keeps of a failed signature, or of any failed commit, is the lines of git made drawable, with the
//     credentials of a URL masked and bounded, never the raw text.

const execText = "fatal: cannot exec '.git/hooks/pre-commit': No such file or directory\n"

func isSigningCode(c gitgraph.Code) bool {
	return c == gitgraph.CodeCommitSigningFailed || c == gitgraph.CodeCommitSigningPassphrase || c == gitgraph.CodeCommitSigningPassphraseSSH
}

// A commit that is not to be signed never says "Signing failed", whatever the standard error looks like. The control signs, and
// the same text then IS a missing signing program: the test cannot pass by never reading the text at all.
func TestATextThatLooksLikeASignersIsNotOneWhenTheCommitIsNotSigned(t *testing.T) {
	linuxOnly(t)
	for _, hooked := range []bool{false, true} {
		name := "no hook"
		if hooked {
			name = "a pre-commit hook announced"
		}
		for _, signs := range []bool{false, true} {
			t.Run(name+" / signs "+map[bool]string{false: "false", true: "true"}[signs], func(t *testing.T) {
				r := stagedOnly(t)
				if hooked {
					r.WriteHook("pre-commit", shHook("exit 0"))
				}
				value := "false"
				if signs {
					value = "true"
				}
				r.SetConfig("commit.gpgsign", value)
				stubCommit(t, gitexecResultOf(execText), exitErrorOf(128, ""))
				f := typed(t, r, "msg")
				f.key("enter")
				res := f.result()
				if signs {
					if res.Refusal.Code != gitgraph.CodeCommitSigningFailed || f.g.footer != signedFailure(gitreasonNoProgram) {
						t.Fatalf("control: refusal %+v, footer %q: a commit that signs and cannot exec its program says so", res.Refusal, f.g.footer)
					}
					return
				}
				if isSigningCode(res.Refusal.Code) || strings.Contains(strings.ToLower(f.g.footer), "signing") {
					t.Errorf("refusal %+v, footer %q: a commit that is not signed was said to have failed to sign", res.Refusal, f.g.footer)
				}
				if res.Outcome != OutcomeFailed {
					t.Errorf("outcome %v, want a failure", res.Outcome)
				}
			})
		}
	}
}

// The journal of a failed signature holds the lines of the signing programs, drawable and masked, never the raw text; the
// footer holds one sentence of a closed list and nothing of the text (an e-mail, a key identifier, a path).
func TestTheJournalOfAFailedSignatureHoldsOnlyPurgedLines(t *testing.T) {
	linuxOnly(t)
	const email = "alice@example.invalid"
	stderr := "error: gpg failed to sign the data:\n" +
		"gpg: skipped \"" + email + "\": No secret key\n" +
		"gpg: \x1b[31mred\x1b[0m escape and https://user:s3cr3tpw@keys.example.invalid/x\n" +
		"gpg: signing failed: No secret key\n"
	r := stagedOnly(t)
	r.SetConfig("commit.gpgsign", "true")
	stubCommit(t, gitexecResultOf(stderr), exitErrorOf(128, "gpg: signing failed: No secret key"))
	logged := captureLog(t)
	f := typed(t, r, "msg")
	f.key("enter")
	res := f.result()
	if res.Refusal.Code != gitgraph.CodeCommitSigningFailed {
		t.Fatalf("refusal %+v, want a signing failure", res.Refusal)
	}
	for _, shown := range []string{f.g.footer, footerBlock(f.m), screen(f.m), res.Detail, res.Refusal.Text} {
		shown = ansi.Strip(shown) // the frame's own colours are not the signer's escape sequences
		for _, leak := range []string{email, "s3cr3tpw", "\x1b"} {
			if strings.Contains(shown, leak) {
				t.Errorf("%q is on screen or in the footer: %q", leak, shown)
			}
		}
	}
	journal := logged()
	if !strings.Contains(journal, email) {
		t.Errorf("the lines of the signer are not in the journal:\n%s", journal)
	}
	for _, leak := range []string{"s3cr3tpw", "\x1b"} {
		if strings.Contains(journal, leak) {
			t.Errorf("%q is in the journal:\n%s", leak, journal)
		}
	}
}

// The same for a failure nobody recognized: the journal gets the purged line, and the Detail of the error is not the raw last
// line of git's.
func TestTheJournalOfAnUnrecognizedFailureIsPurgedToo(t *testing.T) {
	linuxOnly(t)
	const email = "bob@example.invalid"
	raw := "fatal: something nobody measured for " + email + " \x1b[31mred\x1b[0m https://user:s3cr3tpw@h.example.invalid/x"
	r := stagedOnly(t)
	stubCommit(t, gitexecResultOf(raw+"\n"), exitErrorOf(128, raw))
	logged := captureLog(t)
	f := typed(t, r, "msg")
	f.key("enter")
	res := f.result()
	if res.Refusal.Code != gitgraph.CodeCommitNotMade {
		t.Fatalf("refusal %+v, want the generic sentence", res.Refusal)
	}
	if strings.Contains(f.g.footer, email) || strings.Contains(footerBlock(f.m), email) {
		t.Errorf("the e-mail is in the footer: %q", f.g.footer)
	}
	journal := logged()
	if !strings.Contains(journal, email) {
		t.Errorf("git's line is not in the journal:\n%s", journal)
	}
	for _, leak := range []string{"s3cr3tpw", "\x1b"} {
		if strings.Contains(journal, leak) {
			t.Errorf("%q is in the journal:\n%s", leak, journal)
		}
	}
}

// With hooks announced, what a hook printed is in the same standard error and never reaches the journal: only the lines of the
// family of a signer's are kept, and hookJournal says how much was not logged.
func TestTheJournalOfAFailedSignatureAfterHooksNeverHoldsWhatAHookPrinted(t *testing.T) {
	linuxOnly(t)
	const hookWords = "the hook says secret-hook-words"
	stderr := hookWords + "\n" +
		"error: gpg failed to sign the data:\ngpg: signing failed: No secret key\n"
	r := stagedOnly(t)
	r.WriteHook("pre-commit", shHook("exit 0"))
	r.SetConfig("commit.gpgsign", "true")
	stubCommit(t, gitexecResultOf(stderr), exitErrorOf(128, ""))
	logged := captureLog(t)
	f := typed(t, r, "msg")
	f.key("enter")
	res := f.result()
	if res.Refusal.Code != gitgraph.CodeCommitSigningFailed {
		t.Fatalf("refusal %+v, want a signing failure", res.Refusal)
	}
	journal := logged()
	if strings.Contains(journal, "secret-hook-words") {
		t.Errorf("what a hook printed is in the journal:\n%s", journal)
	}
	if !strings.Contains(journal, "gpg: signing failed") {
		t.Errorf("the line of the signer is not in the journal:\n%s", journal)
	}
}
