package gitgraph

import "strings"

// The recognition of a failed signature (GG-34, DEVDESK-936, D245), from the standard error of `git commit`. It is pure
// and reads whole lines only (CRLF as LF): a hook can print anything, so a marker inside a longer line is not the
// marker. What it returns is a kind and, for SigningOther, one value of the closed list of reasons, never a piece of
// what the programs printed (a key ID, an e-mail and the path of a key are in their lines).

// SigningKind says what git's standard error tells of a signature that could not be made.
type SigningKind int

const (
	// SigningNone: no line of the signing programs or of git's wrapper around them.
	SigningNone SigningKind = iota
	// SigningPassphraseGPG: pinentry was launched and gpg gave up (a passphrase is needed and nobody can be asked).
	SigningPassphraseGPG
	// SigningPassphraseSSH: ssh-keygen needs a passphrase (or an askpass program) and nobody can be asked.
	SigningPassphraseSSH
	// SigningOther: a failure with a reason of the closed list (SigningReason...).
	SigningOther
)

// The lines of the measured texts (docs/measurements/2026-12-20-commit-signing.md), each read whole or by its start.
const (
	gitSigningWrapper = "error: gpg failed to sign the data:"

	gpgPinentryPrefix   = "[GNUPG:] PINENTRY_LAUNCHED "
	gpgFailedPrefix     = "gpg: signing failed: "
	gpgStatusFailure    = "[GNUPG:] FAILURE sign "
	gpgNoSecretKeyLine  = "gpg: signing failed: No secret key"
	gpgSkippedPrefix    = "gpg: skipped \""
	gpgNoSecretKeyEnd   = "\": No secret key"
	gpgInvalidSigner9   = "[GNUPG:] INV_SGNR 9 "
	sshAskpassPrefix    = "error: ssh_askpass: exec(): "
	sshErrorPrefix      = "error: "
	sshLoadKey          = "Load key \""
	sshBadPassphrase    = "\": incorrect passphrase supplied to decrypt private key?"
	sshPromptPrefix     = "Enter passphrase for \""
	sshPromptSuffix     = "\": "
	keyUnreadablePrefix = "error: Couldn't load public key "
	cannotExecPrefix    = "fatal: cannot exec '"
	cannotRunPrefix     = "error: cannot run "
	signingKeyUnsetLine = "error: user.signingKey needs to be set"
)

// signingScan collects what the lines of a standard error say.
type signingScan struct {
	wrapper      bool
	pinentry     bool
	gpgFailed    bool
	sshPassword  bool
	noSecretKey  bool
	keyFile      bool
	noProgram    bool
	genericOther bool
}

// SigningFailure reads git's standard error of a commit that did not sign. A passphrase kind beats a specific reason,
// which beats the generic one; the passphrase kinds and SigningNone have no reason.
func SigningFailure(stderr string) (kind SigningKind, reason string) {
	var s signingScan
	for line := range strings.SplitSeq(stderr, "\n") {
		s.read(strings.TrimSuffix(line, "\r"))
	}
	switch {
	case s.pinentry && s.gpgFailed:
		return SigningPassphraseGPG, ""
	case s.sshPassword:
		return SigningPassphraseSSH, ""
	case s.noProgram:
		return SigningOther, SigningReasonNoProgram
	case s.keyFile:
		return SigningOther, SigningReasonKeyUnreadable
	case s.wrapper && s.noSecretKey:
		return SigningOther, SigningReasonNoSecretKey
	case s.wrapper || s.genericOther:
		return SigningOther, SigningReasonGeneric
	}
	return SigningNone, ""
}

// read classifies one whole line.
func (s *signingScan) read(line string) {
	switch {
	case line == gitSigningWrapper:
		s.wrapper = true
	case strings.HasPrefix(line, gpgPinentryPrefix):
		s.pinentry = true
	case strings.HasPrefix(line, gpgStatusFailure):
		s.gpgFailed = true
	case line == gpgNoSecretKeyLine:
		s.gpgFailed = true
		s.noSecretKey = true
	case strings.HasPrefix(line, gpgFailedPrefix):
		s.gpgFailed = true
	case strings.HasPrefix(line, gpgInvalidSigner9):
		s.noSecretKey = true
	case strings.HasPrefix(line, gpgSkippedPrefix) && strings.HasSuffix(line, gpgNoSecretKeyEnd):
		s.noSecretKey = true
	case strings.HasPrefix(line, sshAskpassPrefix), isSSHPassphraseLine(line):
		s.sshPassword = true
	case strings.HasPrefix(line, keyUnreadablePrefix):
		s.keyFile = true
	case strings.HasPrefix(line, cannotExecPrefix), namesAProgramThatCannotRun(line):
		s.noProgram = true
	case strings.HasPrefix(line, cannotRunPrefix), strings.HasPrefix(line, signingKeyUnsetLine):
		// the ssh key command's own failure (an empty name), or no key configured: generic
		s.genericOther = true
	}
}

// isSSHPassphraseLine reads `error: [Enter passphrase for "<key>": ]Load key "<key>": incorrect passphrase supplied to
// decrypt private key?` whole: a bare `Load key` line, with no `error: ` in front, is not enough.
func isSSHPassphraseLine(line string) bool {
	rest, ok := strings.CutPrefix(line, sshErrorPrefix)
	if !ok || !strings.HasSuffix(rest, sshBadPassphrase) {
		return false
	}
	before, _, found := strings.Cut(rest, sshLoadKey)
	if !found {
		return false
	}
	if before == "" {
		return true
	}
	return strings.HasPrefix(before, sshPromptPrefix) && strings.HasSuffix(before, sshPromptSuffix)
}

// namesAProgramThatCannotRun reads `error: cannot run <name>: ...` with a NON-empty name (`error: cannot run : ...`
// is the ssh key command's and stays generic).
func namesAProgramThatCannotRun(line string) bool {
	rest, ok := strings.CutPrefix(line, cannotRunPrefix)
	if !ok {
		return false
	}
	return strings.Index(rest, ":") > 0
}
