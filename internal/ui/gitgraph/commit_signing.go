package gitgraph

import "slices"

// Signing a commit (GG-34, DEVDESK-936, D245). A commit signs when the user's own configuration says so, with the
// user's own programs; the view refuses nothing for the setting. What it refuses is a program the repository's OWN
// configuration names (the closed shapes below, drawn from gitread.CommitConfig.LocalProgram: the subsection of a key
// is the repository's text and never reaches a sentence), and what it says is a signature that could not be made.

// The fixed reasons of a signature that needed a passphrase nobody could be asked for: the story's sentence takes 83
// cells and the footer is cut from its end, so these two are the shortened ones (76 and 80 cells).
var (
	ReasonSigningPassphrase    = fixed(CodeCommitSigningPassphrase)
	ReasonSigningPassphraseSSH = fixed(CodeCommitSigningPassphraseSSH)
)

// closedSigningShapes are the shapes the sentence of a refused program can name.
var closedSigningShapes = []string{"gpg.program", "gpg.openpgp.program", "gpg.x509.program", "gpg.ssh.program",
	"gpg.ssh.defaultKeyCommand", "gpg.<name>.program"}

// SigningProgramRefused is `The repository sets <shape>: refusing to run it`, the shape one of the closed shapes of
// gitread.CommitConfig.LocalProgram.
func SigningProgramRefused(shape string) Refusal { return build(CodeCommitSigningProgram, shape) }

// The closed reasons a failed signature is said with: whatever the signing program printed is only in the log, and
// the footer takes one of these (each at most 40 cells, so the sentence fits 80). The recognition of a failed
// signature picks among them and falls back to SigningReasonGeneric.
const (
	SigningReasonNoSecretKey   = "no secret key"
	SigningReasonKeyUnreadable = "key file cannot be read"
	SigningReasonNoProgram     = "signing program not found"
	SigningReasonGeneric       = "signing failed"
)

// signingReasons is the closed list SigningFailed accepts.
var signingReasons = []string{SigningReasonNoSecretKey, SigningReasonKeyUnreadable, SigningReasonNoProgram, SigningReasonGeneric}

// SigningFailed is `Signing failed: <reason> — nothing was committed`, the reason one of signingReasons.
func SigningFailed(reason string) Refusal { return build(CodeCommitSigningFailed, reason) }

// signingReason reports whether a reason is one of the closed list.
func signingReason(s string) bool { return slices.Contains(signingReasons, s) }

// signingProgramShape reports whether a shape is one of the closed shapes.
func signingProgramShape(s string) bool { return slices.Contains(closedSigningShapes, s) }

// SignedWith is the line the commit field says when the configuration read at the press makes the commit sign (Q9): which
// kind of key signs, and the one thing the user can do before enter, since no terminal is attached and a passphrase cannot be
// asked for. The format is gitread.CommitConfig.Format: `ssh` is an SSH key, any other (openpgp, x509, empty) goes through the
// GPG agent. It fits 80 cells with the field's two spaces of indent.
func SignedWith(format string) string {
	kind := "GPG"
	if format == "ssh" {
		kind = "SSH"
	}
	return "Signed with your " + kind + " key — your key agent must be unlocked"
}

// SigningRefusal reads the standard error of a commit that was not made and gives the registry's sentence for a signature that
// could not be made, false when the text says nothing of one. The caller reads it only when HEAD did not move: a commit that was
// made is never a signing failure, whatever a hook printed.
func SigningRefusal(stderr string) (Refusal, bool) {
	switch kind, reason := SigningFailure(stderr); kind {
	case SigningPassphraseGPG:
		return ReasonSigningPassphrase, true
	case SigningPassphraseSSH:
		return ReasonSigningPassphraseSSH, true
	case SigningOther:
		return SigningFailed(reason), true
	}
	return Refusal{}, false
}
