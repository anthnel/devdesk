package kind

import "testing"

// OC-87c (DEVDESK-983): the judgement of the dedicated kubeconfig by its security facts, the
// Windows equivalent of "0600 exactly, owned by the user, one name" (inspectDedicated on unix).
// The rules:
//
//   - a disk file, not a directory, not a reparse point, one name, on a volume that keeps ACLs and
//     is not a network share;
//   - the owner is the user or BUILTIN\Administrators (never SYSTEM, never anyone else), whether
//     the process is elevated or not (the trust depends on the user alone);
//   - the DACL exists (a NULL DACL is everyone), every allow entry that applies to the file names
//     a trusted principal (the user, SYSTEM, Administrators), whatever its mask: even a read-only
//     entry for Everyone, Users, Authenticated Users, All Application Packages, Interactive,
//     CREATOR GROUP or OWNER RIGHTS, or an unknown SID with mask 0, is a refusal. A deny entry
//     removes access and never refuses. An entry of a type the judge does not know (object,
//     callback) refuses, even inherit-only. An inherit-only allow entry does not apply to the file.
//   - what the tool leaves (the measured inherited DACL of three principals, not protected) passes:
//     a cluster made outside DevDesk must stay removable.
//   - the size alone tells the 28-byte residue (at most residueMaxBytes) from a kubeconfig that
//     holds credentials; the file is never read.

func TestJudgeDedicatedFile(t *testing.T) {
	everyoneRead := "(A;;FR;;;WD)"
	allowed := "(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;{user})"

	cases := []struct {
		name       string
		facts      securityFacts
		want       fileState
		wantReason string
	}{
		// ── the measured file ────────────────────────────────────────────────
		{name: "the residue the tool keeps, as measured (28 bytes)", facts: fileFacts(t, measuredResidueSize, measuredFile), want: fileResidue},
		{name: "the kubeconfig of a cluster that is up, as measured (5628 bytes)", facts: fileFacts(t, measuredKubeconfigSize, measuredFile), want: fileCredentials},
		{name: "an empty file is a residue", facts: fileFacts(t, 0, measuredFile), want: fileResidue},
		{name: "64 bytes is the largest residue", facts: fileFacts(t, residueMaxBytes, measuredFile), want: fileResidue},
		{name: "65 bytes holds credentials", facts: fileFacts(t, residueMaxBytes+1, measuredFile), want: fileCredentials},

		// ── the DACL ─────────────────────────────────────────────────────────
		{name: "a protected DACL of the same three principals", facts: fileFacts(t, 28, "D:P"+allowed).mutated(func(f *securityFacts) { f.Protected = true }), want: fileResidue},
		{name: "a protected DACL of the user alone", facts: fileFacts(t, 28, "D:P(A;;FA;;;{user})").mutated(func(f *securityFacts) { f.Protected = true }), want: fileResidue},
		{name: "a present, empty DACL (nobody has access) is accepted", facts: fileFacts(t, 28, "D:"), want: fileResidue},
		{name: "a NULL DACL is everyone", facts: fileFacts(t, 28, measuredFile).mutated(func(f *securityFacts) { f.DACLPresent = false; f.ACEs = nil }), want: fileUnsafe, wantReason: reasonNullDACL},

		// ── an allow entry for a principal that is not trusted: refused whatever the mask ─
		{name: "Everyone, full control", facts: fileFacts(t, 28, measuredFile).plus(t, "(A;;FA;;;WD)"), want: fileUnsafe, wantReason: reasonForeignAccess},
		{name: "Everyone, read only", facts: fileFacts(t, 28, measuredFile).plus(t, everyoneRead), want: fileUnsafe, wantReason: reasonForeignAccess},
		{name: "BUILTIN Users, read only", facts: fileFacts(t, 28, measuredFile).plus(t, "(A;;FR;;;BU)"), want: fileUnsafe, wantReason: reasonForeignAccess},
		{name: "Authenticated Users, read only", facts: fileFacts(t, 28, measuredFile).plus(t, "(A;;FR;;;AU)"), want: fileUnsafe, wantReason: reasonForeignAccess},
		{name: "All Application Packages, read only", facts: fileFacts(t, 28, measuredFile).plus(t, "(A;;FR;;;AC)"), want: fileUnsafe, wantReason: reasonForeignAccess},
		{name: "Interactive, read only", facts: fileFacts(t, 28, measuredFile).plus(t, "(A;;FR;;;IU)"), want: fileUnsafe, wantReason: reasonForeignAccess},
		{name: "CREATOR GROUP, read only", facts: fileFacts(t, 28, measuredFile).plus(t, "(A;;FR;;;CG)"), want: fileUnsafe, wantReason: reasonForeignAccess},
		{name: "CREATOR OWNER is a literal SID on a file, not a principal", facts: fileFacts(t, 28, measuredFile).plus(t, "(A;;FA;;;CO)"), want: fileUnsafe, wantReason: reasonForeignAccess},
		{name: "OWNER RIGHTS is refused by the allow list (a false refusal, documented)", facts: fileFacts(t, 28, measuredFile).plus(t, "(A;;FR;;;OW)"), want: fileUnsafe, wantReason: reasonForeignAccess},
		{name: "another user, read only", facts: fileFacts(t, 28, measuredFile).plus(t, "(A;;FR;;;{other})"), want: fileUnsafe, wantReason: reasonForeignAccess},
		{name: "an unknown SID with the mask 0 is still a principal that is not trusted", facts: fileFacts(t, 28, measuredFile).plus(t, "(A;;0x0;;;{other})"), want: fileUnsafe, wantReason: reasonForeignAccess},
		{name: "the logon-session SID (a false refusal, documented)", facts: fileFacts(t, 28, measuredFile).plus(t, "(A;;FR;;;{logon})"), want: fileUnsafe, wantReason: reasonForeignAccess},

		// ── what does not refuse ─────────────────────────────────────────────
		{name: "a deny entry for Everyone before three allowed principals", facts: fileFacts(t, 28, "D:(D;;FA;;;WD)"+allowed), want: fileResidue},
		{name: "a deny entry for another user removes access and refuses nothing", facts: fileFacts(t, 28, measuredFile).plus(t, "(D;;FA;;;{other})"), want: fileResidue},
		{name: "an inherit-only allow entry does not apply to the file", facts: fileFacts(t, 28, measuredFile).plus(t, "(A;OICIIO;FR;;;BU)"), want: fileResidue},

		// ── entries the judge cannot read ────────────────────────────────────
		{name: "a callback entry, even for a trusted principal", facts: fileFacts(t, 28, measuredFile).plus(t, "(XA;;FA;;;SY)"), want: fileUnsafe, wantReason: reasonUnknownACE},
		{name: "an object entry", facts: fileFacts(t, 28, measuredFile).plus(t, "(OA;;FA;;;BA)"), want: fileUnsafe, wantReason: reasonUnknownACE},
		{name: "an unknown entry is refused even when it is inherit-only (fail closed)", facts: fileFacts(t, 28, measuredFile).plus(t, "(XA;IO;FA;;;{other})"), want: fileUnsafe, wantReason: reasonUnknownACE},

		// ── the owner ────────────────────────────────────────────────────────
		{name: "the owner is the user", facts: fileFacts(t, 28, measuredFile), want: fileResidue},
		// newTrust takes the SID of the user and nothing else: this verdict is the same with an
		// elevated token, whose default owner is Administrators, and with one that is not.
		{name: "the owner is Administrators (elevated or not)", facts: fileFacts(t, 28, measuredFile).mutated(func(f *securityFacts) { f.Owner = sidAdministrators }), want: fileResidue},
		{name: "the owner is SYSTEM", facts: fileFacts(t, 28, measuredFile).mutated(func(f *securityFacts) { f.Owner = sidSystem }), want: fileUnsafe, wantReason: reasonOwner},
		{name: "the owner is TrustedInstaller (an ancestor owner, not a file owner)", facts: fileFacts(t, 28, measuredFile).mutated(func(f *securityFacts) { f.Owner = sidTrustedInstaller }), want: fileUnsafe, wantReason: reasonOwner},
		{name: "the owner is another user", facts: fileFacts(t, 28, measuredFile).mutated(func(f *securityFacts) { f.Owner = testOther }), want: fileUnsafe, wantReason: reasonOwner},
		{name: "the owner could not be read", facts: fileFacts(t, 28, measuredFile).mutated(func(f *securityFacts) { f.Owner = "" }), want: fileUnsafe, wantReason: reasonOwner},

		// ── what the object is ───────────────────────────────────────────────
		{name: "a file with two names", facts: fileFacts(t, 28, measuredFile).mutated(func(f *securityFacts) { f.Links = 2 }), want: fileUnsafe, wantReason: reasonLinks},
		{name: "a link count that was not read is no proof", facts: fileFacts(t, 28, measuredFile).mutated(func(f *securityFacts) { f.Links = 0 }), want: fileUnsafe, wantReason: reasonLinks},
		{name: "a reparse point (a link, a junction, a placeholder)", facts: fileFacts(t, 28, measuredFile).mutated(func(f *securityFacts) { f.Reparse = true }), want: fileUnsafe, wantReason: reasonReparse},
		{name: "a directory", facts: fileFacts(t, 28, measuredFile).mutated(func(f *securityFacts) { f.Directory = true }), want: fileUnsafe, wantReason: reasonNotRegular},
		{name: "a pipe or a device (not a disk file)", facts: fileFacts(t, 28, measuredFile).mutated(func(f *securityFacts) { f.DiskFile = false }), want: fileUnsafe, wantReason: reasonNotRegular},
		{name: "a volume that keeps no ACL (FAT)", facts: fileFacts(t, 28, measuredFile).mutated(func(f *securityFacts) { f.PersistentACLs = false }), want: fileUnsafe, wantReason: reasonNoACLs},
		{name: "a network share", facts: fileFacts(t, 28, measuredFile).mutated(func(f *securityFacts) { f.Remote = true }), want: fileUnsafe, wantReason: reasonRemote},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, reason := judgeDedicated(tc.facts, newTrust(testUser))
			if got != tc.want {
				t.Fatalf("state = %v, want %v (reason %q)", got, tc.want, reason)
			}
			if tc.want == fileUnsafe {
				if reason != tc.wantReason {
					t.Errorf("reason = %q, want %q", reason, tc.wantReason)
				}
				assertFixedReason(t, reason)
			} else if reason != "" {
				t.Errorf("an accepted file gives the reason %q, want none", reason)
			}
		})
	}
}

// The judge changes nothing it is given: a test that reuses a facts value sees it unchanged.
func TestJudgeDedicatedFileDoesNotChangeItsInput(t *testing.T) {
	f := fileFacts(t, 28, measuredFile)
	before := f.mutated(func(*securityFacts) {})
	judgeDedicated(f, newTrust(testUser))
	if f.Owner != before.Owner || len(f.ACEs) != len(before.ACEs) || f.Size != before.Size || f.Links != before.Links {
		t.Errorf("facts changed: %+v, was %+v", f, before)
	}
	for i := range f.ACEs {
		if f.ACEs[i] != before.ACEs[i] {
			t.Errorf("ACE %d changed: %+v, was %+v", i, f.ACEs[i], before.ACEs[i])
		}
	}
}
