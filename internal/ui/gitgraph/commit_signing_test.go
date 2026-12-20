package gitgraph

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// GG-34 (DEVDESK-936, D245), step 4: recognising a signature that failed, from the standard error of `git commit`. All of it is
// pure. The contract, for the code to be written against (internal/ui/gitgraph/commit_signing_failure.go, to be moved into
// commit_signing.go):
//
//	type SigningKind int // SigningNone | SigningPassphraseGPG | SigningPassphraseSSH | SigningOther
//	func SigningFailure(stderr string) (kind SigningKind, reason string)
//
//	Whole lines only, CRLF read as LF; a line that merely CONTAINS a marker is not the marker (a hook can print anything).
//	  GPG passphrase  a line `[GNUPG:] PINENTRY_LAUNCHED ...` AND a line `gpg: signing failed: ...` or `[GNUPG:] FAILURE sign ...`
//	  SSH passphrase  `error: [Enter passphrase for "...": ]Load key "...": incorrect passphrase supplied to decrypt private key?`
//	                  or `error: ssh_askpass: exec(): ...`
//	  other           `error: gpg failed to sign the data:`, `error: Couldn't load public key ...`,
//	                  `error: user.signingKey needs to be set...`, `fatal: cannot exec '...`,
//	                  `error: cannot run <name>: ...` (a NON-empty name: `error: cannot run : ...` is the ssh key command's, generic)
//	  none            anything else (an identity, a lock, a hook's output, nothing printed)
//	Precedence: a passphrase kind beats a specific reason, a specific reason beats the generic one (git prints its wrapper line
//	`error: gpg failed to sign the data:` in front of all of them).
//
//	The reason is ONLY a value of the closed list of the registry, never a piece of what the programs printed (a key ID, the
//	e-mail of user.signingkey and the path of a key are in their lines): SigningReasonNoSecretKey (gpg `No secret key`,
//	`INV_SGNR 9` only: x509's `INV_SGNR 10` (`gpgsm: can't sign using '<fpr>': Not trusted`) is generic), SigningReasonKeyUnreadable (`Couldn't load public key`), SigningReasonNoProgram (`cannot exec '...'`, `cannot run <name>:`),
//	SigningReasonGeneric for every other SigningOther. The two passphrase kinds have their own sentences and no reason (""), and
//	SigningNone has none either.

func TestSigningFailureReadsEachMeasuredShape(t *testing.T) {
	const wrapper = "error: gpg failed to sign the data:\n"
	const tail = "fatal: failed to write commit object\n"
	cases := []struct {
		name   string
		stderr string
		kind   SigningKind
		reason string
	}{
		{"gpg with no way to ask for the passphrase",
			wrapper + "[GNUPG:] PINENTRY_LAUNCHED 4242 gnome3:curses 1.3.1 - - - - 1000/1000 -\ngpg: signing failed: Inappropriate ioctl for device\n[GNUPG:] FAILURE sign 83918950\n" + tail,
			SigningPassphraseGPG, ""},
		{"gpg, the failure line is the status one only",
			wrapper + "[GNUPG:] PINENTRY_LAUNCHED 4242 curses 1.3.1 - - - - 1000/1000 -\n[GNUPG:] FAILURE sign 83918950\n" + tail,
			SigningPassphraseGPG, ""},
		{"gpg, the failure line is the human one only",
			wrapper + "[GNUPG:] PINENTRY_LAUNCHED 4242 curses 1.3.1 - - - - 1000/1000 -\ngpg: signing failed: Operation cancelled\n" + tail,
			SigningPassphraseGPG, ""},
		{"gpg, a missing secret key",
			wrapper + "gpg: skipped \"0xDEADBEEF\": No secret key\n[GNUPG:] INV_SGNR 9 0xDEADBEEF\n[GNUPG:] FAILURE sign 17\ngpg: signing failed: No secret key\n" + tail,
			SigningOther, SigningReasonNoSecretKey},
		{"gpg, a missing secret key named by an e-mail",
			wrapper + "gpg: skipped \"ada@example.org\": No secret key\ngpg: signing failed: No secret key\n" + tail,
			SigningOther, SigningReasonNoSecretKey},
		{"gpg, the program is not there",
			"fatal: cannot exec '/nowhere/gpg': No such file or directory\n" + wrapper + "(no gpg output)\n" + tail,
			SigningOther, SigningReasonNoProgram},
		{"gpg, another failure of gpg",
			wrapper + "gpg: signing failed: Bad passphrase\n" + tail,
			SigningOther, SigningReasonGeneric},
		{"git's wrapper line alone",
			wrapper + tail,
			SigningOther, SigningReasonGeneric},
		{"gpg, the display passed on and no terminal",
			wrapper + "[GNUPG:] KEY_CONSIDERED <fpr> 2\n[GNUPG:] BEGIN_SIGNING H10\n[GNUPG:] PINENTRY_LAUNCHED 4242 gnome3:curses 1.3.1 - - :98 - 1000/1000 -\ngpg: signing failed: Inappropriate ioctl for device\n[GNUPG:] FAILURE sign 83918950\ngpg: signing failed: Inappropriate ioctl for device\n\n" + tail,
			SigningPassphraseGPG, ""},
		{"gpg, the program is given by name and absent from PATH",
			"error: cannot run gpg: No such file or directory\n" + wrapper + "(no gpg output)\n" + tail,
			SigningOther, SigningReasonNoProgram},
		{"gpg, a program that exits 1 and prints nothing",
			wrapper + "(no gpg output)\n" + tail,
			SigningOther, SigningReasonGeneric},
		{"x509, a certificate that is not trusted (INV_SGNR 10 is not a missing key)",
			wrapper + "gpgsm: root certificate is not marked trusted\ngpgsm: fingerprint=<fpr>\ngpgsm: DBG: BEGIN Certificate 'issuer':\ngpgsm: DBG: END Certificate\n" +
				"gpgsm: can't sign using '<fpr>': Not trusted\n[GNUPG:] INV_SGNR 10 <fpr>\n[GNUPG:] INV_RECP 10 <fpr>\n\n" + tail,
			SigningOther, SigningReasonGeneric},
		{"x509, the same without git's wrapper line",
			"gpgsm: can't sign using '<fpr>': Not trusted\n[GNUPG:] INV_SGNR 10 <fpr>\n",
			SigningNone, ""},
		{"ssh, an askpass that cannot start, the second line without a prefix",
			"error: ssh_askpass: exec(): No such file or directory?\nLoad key \"/k\": incorrect passphrase supplied to decrypt private key?\n\n" + tail,
			SigningPassphraseSSH, ""},
		{"ssh, an encrypted key and nobody to ask",
			"error: Enter passphrase for \"/home/ada/.ssh/id\": Load key \"/home/ada/.ssh/id\": incorrect passphrase supplied to decrypt private key?\n" + tail,
			SigningPassphraseSSH, ""},
		{"ssh, the key without the prompt in front of the error",
			"error: Load key \"/home/ada/.ssh/id\": incorrect passphrase supplied to decrypt private key?\n" + tail,
			SigningPassphraseSSH, ""},
		{"ssh, an askpass that cannot start",
			"error: ssh_askpass: exec(): No such file or directory?\n" + tail,
			SigningPassphraseSSH, ""},
		{"ssh, a key file that cannot be read",
			"error: Couldn't load public key /home/ada/.ssh/id.pub: No such file or directory?\n" + tail,
			SigningOther, SigningReasonKeyUnreadable},
		{"ssh, the key command returned nothing",
			"warning: gpg.ssh.defaultKeyCommand succeeded but returned no keys:  \nerror: user.signingKey needs to be set for ssh signing\n\n" + tail,
			SigningOther, SigningReasonGeneric},
		{"ssh, no key configured",
			"error: cannot run : No such file or directory\nwarning: gpg.ssh.defaultKeyCommand failed:\nerror: user.signingKey needs to be set for ssh signing\n" + tail,
			SigningOther, SigningReasonGeneric},
		{"ssh, the program is not there",
			"fatal: cannot exec '/nowhere/ssh-keygen': No such file or directory\n" + tail,
			SigningOther, SigningReasonNoProgram},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			kind, reason := SigningFailure(c.stderr)
			if kind != c.kind || reason != c.reason {
				t.Fatalf("SigningFailure = (%d, %q), want (%d, %q)\n%s", kind, reason, c.kind, c.reason, c.stderr)
			}
		})
	}
}

// A passphrase beats a specific reason, which beats the generic one, whatever the order of the lines.
func TestSigningFailurePrecedence(t *testing.T) {
	gpgAsks := "[GNUPG:] PINENTRY_LAUNCHED 4242 curses 1.3.1 - - - - 1000/1000 -\ngpg: signing failed: Inappropriate ioctl for device\n"
	for name, stderr := range map[string]string{
		"passphrase then a missing program line": gpgAsks + "fatal: cannot exec '/x': No such file or directory\n",
		"a missing program line then passphrase": "fatal: cannot exec '/x': No such file or directory\n" + gpgAsks,
		"passphrase and the wrapper":             "error: gpg failed to sign the data:\n" + gpgAsks,
		"passphrase and a missing secret key":    gpgAsks + "gpg: skipped \"x\": No secret key\n",
	} {
		if kind, reason := SigningFailure(stderr); kind != SigningPassphraseGPG || reason != "" {
			t.Errorf("%s: SigningFailure = (%d, %q), want the GPG passphrase", name, kind, reason)
		}
	}
	// ssh: a passphrase beats a key file that cannot be read
	both := "error: Couldn't load public key /k.pub: No such file or directory?\nerror: ssh_askpass: exec(): No such file or directory?\n"
	if kind, _ := SigningFailure(both); kind != SigningPassphraseSSH {
		t.Errorf("an ssh passphrase and an unreadable key: kind %d, want the SSH passphrase", kind)
	}
	// a specific reason beats the generic one
	specific := "error: gpg failed to sign the data:\nfatal: cannot exec '/x': No such file or directory\n"
	if kind, reason := SigningFailure(specific); kind != SigningOther || reason != SigningReasonNoProgram {
		t.Errorf("the wrapper and a missing program: (%d, %q), want the missing program", kind, reason)
	}
}

// Both halves of the GPG rule are needed: a pinentry that was launched and a failure said, otherwise it is not a passphrase.
func TestSigningFailureGPGPassphraseNeedsBothLines(t *testing.T) {
	for name, stderr := range map[string]string{
		"pinentry alone, the signature worked or failed otherwise": "[GNUPG:] PINENTRY_LAUNCHED 4242 curses 1.3.1 - - - - 1000/1000 -\n",
		"a failure alone, no pinentry":                             "gpg: signing failed: Inappropriate ioctl for device\n[GNUPG:] FAILURE sign 83918950\n",
	} {
		if kind, _ := SigningFailure(stderr); kind == SigningPassphraseGPG {
			t.Errorf("%s: read as a GPG passphrase", name)
		}
	}
}

// Whole lines, CRLF read as LF; a marker inside a longer line is not the marker.
func TestSigningFailureReadsWholeLinesAndCRLF(t *testing.T) {
	asks := "[GNUPG:] PINENTRY_LAUNCHED 4242 curses 1.3.1 - - - - 1000/1000 -\ngpg: signing failed: Inappropriate ioctl for device\n"
	if kind, _ := SigningFailure(strings.ReplaceAll(asks, "\n", "\r\n")); kind != SigningPassphraseGPG {
		t.Errorf("CRLF: kind %d, want the GPG passphrase", kind)
	}
	if kind, reason := SigningFailure(strings.ReplaceAll("error: gpg failed to sign the data:\nfatal: failed to write commit object\n", "\n", "\r\n")); kind != SigningOther || reason != SigningReasonGeneric {
		t.Errorf("CRLF wrapper: (%d, %q), want other, generic", kind, reason)
	}
	for name, stderr := range map[string]string{
		"a hook echoing the wrapper in a longer line":       "hook: error: gpg failed to sign the data: not really\n",
		"a hook echoing a cannot-exec phrase mid-line":      "lint: fatal: cannot exec 'x': nope? said the linter\n",
		"a pinentry marker in the middle of a line":         "x [GNUPG:] PINENTRY_LAUNCHED 1 a\nx gpg: signing failed: y\n",
		"an ssh askpass phrase quoted by a hook":            "my hook says error: ssh_askpass: exec(): oops\n",
		"the wrapper with text after the colon on its line": "error: gpg failed to sign the data: and more\n",
		"an unreadable key phrase with a prefix":            "warning: error: Couldn't load public key /k.pub\n",
	} {
		if kind, reason := SigningFailure(stderr); kind != SigningNone || reason != "" {
			t.Errorf("%s: SigningFailure = (%d, %q), want none", name, kind, reason)
		}
	}
}

// What is not a signature is none: git's other refusals, a lock, a hook's output, nothing printed.
func TestSigningFailureIsNoneForWhatIsNotASignature(t *testing.T) {
	for name, stderr := range map[string]string{
		"nothing":                      "",
		"blank":                        "\n\n",
		"an identity":                  "Author identity unknown\n\n*** Please tell me who you are.\n\nfatal: no email was given and auto-detection is disabled\n",
		"a lock":                       "fatal: Unable to create '<git dir>/index.lock': File exists.\n",
		"a hook":                       "lint: 3 problems\npre-commit hook failed\n",
		"empty message":                "Aborting commit due to empty commit message.\n",
		"a hook that needs a terminal": "/dev/tty: No such device or address\n",
	} {
		if kind, reason := SigningFailure(stderr); kind != SigningNone || reason != "" {
			t.Errorf("%s: SigningFailure = (%d, %q), want none", name, kind, reason)
		}
	}
}

// A text nobody measured, under git's wrapper, is a signing failure with the generic reason: git said the signature failed,
// and DevDesk never guesses a cause from words it has not seen.
func TestSigningFailureOfAnUnmeasuredTextIsOtherAndGeneric(t *testing.T) {
	for name, stderr := range map[string]string{
		"the wrapper and a word nobody saw":  "error: gpg failed to sign the data:\ngpg: some future message\nfatal: failed to write commit object\n",
		"the wrapper and nothing from gpg":   "error: gpg failed to sign the data:\n(no gpg output)\n",
		"the wrapper after a hook's lines":   "running hook\nerror: gpg failed to sign the data:\n",
		"an ssh key command that cannot run": "error: user.signingKey needs to be set for ssh signing\n",
	} {
		if kind, reason := SigningFailure(stderr); kind != SigningOther || reason != SigningReasonGeneric {
			t.Errorf("%s: SigningFailure = (%d, %q), want other with the generic reason", name, kind, reason)
		}
	}
}

// The reason is only ever a value of the closed list: nothing a program printed (a key ID, an e-mail, a path, a fingerprint)
// comes out of it, in any of the texts.
func TestSigningFailureReasonNeverCarriesWhatTheProgramPrinted(t *testing.T) {
	const (
		keyID = "0xCAFEF00DCAFEF00D"
		mail  = "canary.person@example.invalid"
		path  = "/home/canary-user/.ssh/id_canary"
	)
	for name, stderr := range map[string]string{
		"missing secret key by ID":     "error: gpg failed to sign the data:\ngpg: skipped \"" + keyID + "\": No secret key\ngpg: signing failed: No secret key\n",
		"missing secret key by e-mail": "error: gpg failed to sign the data:\ngpg: skipped \"" + mail + "\": No secret key\ngpg: signing failed: No secret key\n",
		"unreadable public key":        "error: Couldn't load public key " + path + ".pub: No such file or directory?\n",
		"missing program":              "fatal: cannot exec '" + path + "': No such file or directory\n",
		"ssh passphrase":               "error: Enter passphrase for \"" + path + "\": Load key \"" + path + "\": incorrect passphrase supplied to decrypt private key?\n",
		"gpg human failure with a key": "error: gpg failed to sign the data:\ngpg: signing failed: No secret key for " + mail + " " + keyID + "\n",
	} {
		kind, reason := SigningFailure(stderr)
		if kind == SigningNone {
			t.Errorf("%s: read as no signing failure at all", name)
		}
		for _, bad := range []string{keyID, mail, path, "canary", "No such file", "skipped"} {
			if strings.Contains(reason, bad) {
				t.Errorf("%s: the reason %q holds %q", name, reason, bad)
			}
		}
		if reason != "" && !slices.Contains(signingReasons, reason) {
			t.Errorf("%s: the reason %q is not in the closed list %q", name, reason, signingReasons)
		}
		if kind != SigningOther && reason != "" {
			t.Errorf("%s: kind %d has a reason %q, only SigningOther has one", name, kind, reason)
		}
		if kind == SigningOther && reason == "" {
			t.Errorf("%s: SigningOther has no reason, the generic one is the fallback", name)
		}
	}
}

// Every reason SigningFailure can give is accepted by the registry and fits the footer (the sentence is built by SigningFailed,
// never by this recognition).
func TestEveryReasonOfSigningFailureIsOneThatTheRegistrySays(t *testing.T) {
	for _, reason := range signingReasons {
		r := SigningFailed(reason)
		if r.Code != CodeCommitSigningFailed || !strings.Contains(r.Text, reason) {
			t.Errorf("SigningFailed(%q) = %+v, want the registry's sentence with the reason in it", reason, r)
		}
		if w := ansi.StringWidth(r.Text); w > maxFooterCells {
			t.Errorf("SigningFailed(%q) takes %d cells, the footer holds %d", reason, w, maxFooterCells)
		}
		if _, ok := r.Checked(); !ok {
			t.Errorf("SigningFailed(%q) is not rebuilt by Checked", reason)
		}
	}
}

func FuzzSigningFailure(f *testing.F) {
	for _, s := range []string{
		"",
		"error: gpg failed to sign the data:\n[GNUPG:] PINENTRY_LAUNCHED 4242 gnome3:curses 1.3.1 - - - - 1000/1000 -\ngpg: signing failed: Inappropriate ioctl for device\n[GNUPG:] FAILURE sign 83918950\nfatal: failed to write commit object\n",
		"error: gpg failed to sign the data:\ngpg: skipped \"0xAB\": No secret key\ngpg: signing failed: No secret key\n",
		"fatal: cannot exec '/x': No such file or directory\nerror: gpg failed to sign the data:\n",
		"error: Enter passphrase for \"/k\": Load key \"/k\": incorrect passphrase supplied to decrypt private key?\n",
		"error: ssh_askpass: exec(): No such file or directory?\n",
		"error: Couldn't load public key /k.pub: No such file or directory?\n",
		"error: user.signingKey needs to be set for ssh signing\r\n",
		"\x1b[31m error: gpg failed to sign the data:\x00\n\xff\xfe",
		strings.Repeat("[GNUPG:] PINENTRY_LAUNCHED 1 a\n", 1000),
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, stderr string) {
		kind, reason := SigningFailure(stderr)
		// deterministic, and the line ending does not matter
		if k2, r2 := SigningFailure(stderr); k2 != kind || r2 != reason {
			t.Fatalf("two readings differ: (%d, %q) then (%d, %q)", kind, reason, k2, r2)
		}
		if !strings.Contains(stderr, "\r") {
			if k2, r2 := SigningFailure(strings.ReplaceAll(stderr, "\n", "\r\n")); k2 != kind || r2 != reason {
				t.Fatalf("CRLF changes the reading: (%d, %q) then (%d, %q)", kind, reason, k2, r2)
			}
		}
		switch kind {
		case SigningNone, SigningPassphraseGPG, SigningPassphraseSSH:
			if reason != "" {
				t.Fatalf("kind %d has a reason %q", kind, reason)
			}
		case SigningOther:
			if !slices.Contains(signingReasons, reason) {
				t.Fatalf("the reason %q is not in the closed list", reason)
			}
		default:
			t.Fatalf("an unknown kind %d", kind)
		}
		// the reason is never free text: whatever the input, it is drawable, short and one of the constants
		if reason != "" && (!utf8.ValidString(reason) || ansi.StringWidth(reason) > 40) {
			t.Fatalf("the reason %q is not drawable or over 40 cells", reason)
		}
		// idempotent in the sense of the registry: the reason read again as a standard error is no signing failure of its own
		if reason != "" {
			if k2, _ := SigningFailure(reason); k2 != SigningNone {
				t.Fatalf("the reason %q read as a standard error is kind %d", reason, k2)
			}
		}
	})
}
