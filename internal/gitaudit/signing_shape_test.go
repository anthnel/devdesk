package gitaudit

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// GG-34 (DEVDESK-936, D245), step 5: the audit refuses every key that names a signing program, and the view says which one in
// the sentence of a commit (`The repository sets gpg.ssh.program: refusing to run it`). The shape of such a key keeps its
// subsection when it is one of the three formats git knows (openpgp, x509, ssh): those are names of git's, not the repository's
// text. Any other subsection is still `<name>`, so a hostile one never reaches a sentence or a log (the rule of the shapes:
// TestAHostileSubsectionNeverReachesTheVerdict).
//
// The subsection is case-sensitive in git (gpg.SSH.program is read by nobody), so only the lower-case names are kept.
func TestASigningProgramKeepsTheFormatItIsFor(t *testing.T) {
	for _, tc := range []struct {
		key   string
		shape string
	}{
		{"gpg.program", "gpg.program"},
		{"gpg.openpgp.program", "gpg.openpgp.program"},
		{"gpg.x509.program", "gpg.x509.program"},
		{"gpg.ssh.program", "gpg.ssh.program"},
		{"gpg.ssh.defaultkeycommand", "gpg.ssh.defaultkeycommand"},
		{"gpg.SSH.program", "gpg.<name>.program"},
		{"gpg.hostile.program", "gpg.<name>.program"},
		{"gpg.user:p4ss@evil.example.program", "gpg.<name>.program"},
		{"gpg.hostile.defaultkeycommand", "gpg.<name>.defaultkeycommand"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			r := gitrepo.New(t)
			r.SetConfig(tc.key, "/tmp/never-run")
			v := audited1(t, r)
			f, refused := v.Refusal(RefuseProgramKeys)
			if !refused || f.Key != tc.shape || f.Class != Refused {
				t.Fatalf("refusal = %+v, %v; want %s refused", f, refused, tc.shape)
			}
			text := f.Key + "|" + f.Message()
			for _, leak := range []string{"hostile", "p4ss", "evil.example", "SSH."} {
				if strings.Contains(text, leak) {
					t.Errorf("%q reached %q", leak, text)
				}
			}
			if !strings.Contains(f.Message(), tc.shape) {
				t.Errorf("the message does not name the shape: %q", f.Message())
			}
		})
	}
}

// The same key through an included file: the origin changes, the shape does not.
func TestASigningProgramOfAnIncludedFileKeepsItsShape(t *testing.T) {
	r := gitrepo.New(t)
	tr := r.Arm(gitrepo.GPGSSHProgram, gitrepo.ViaInclude())
	tr.NoSentinel(t)
	v := audited1(t, r)
	f, refused := v.Refusal(RefuseProgramKeys)
	if !refused || f.Key != "gpg.ssh.program" || f.Origin != OriginIncluded {
		t.Errorf("refusal = %+v, %v; want gpg.ssh.program from an included file", f, refused)
	}
}
