package kind

import "testing"

// OC-87c (DEVDESK-983): the judgement of ~\.kube and of the profile directory. The profile is judged
// as strictly as ~\.kube because DevDesk may have to create .kube in it: whoever can create a
// folder there could put their own .kube first.
//
// On top of what holds for the dedicated file (owner, no NULL DACL, no unknown entry, every allow
// entry that applies names a trusted principal, a disk directory that is not a reparse point on a
// volume that keeps ACLs and is not remote), the entries that reach what is created inside
// (object or container inherit, inherit-only ones included) may name only a trusted principal or
// CREATOR OWNER. A file the tool writes into the directory inherits them before secureCreated
// protects it, so an inheritable entry for Users would let another principal read the key in the
// meantime. CREATOR OWNER (S-1-3-0) is replaced at inheritance by the creator, who can only be a
// principal allowed to create in the directory, so only a trusted one: that is a dependency on the
// rule that only trusted principals may add files there, and it holds only for the inheritable
// entry. CREATOR GROUP and OWNER RIGHTS are refused.
//
// The owner of ~\.kube is the user or Administrators. The profile may also be owned by SYSTEM (the
// User Profile Service creates it), and an entry that applies to it for a principal that is not
// trusted passes when it grants traverse, read attributes and SYNCHRONIZE alone (DEVDESK-983, see
// acl_judge_profile_test.go); the cases where the two judges differ say so with homeAccepts.

var dirJudges = []struct {
	name  string
	judge func(securityFacts, trust) (bool, string)
}{
	{"judgeKubeDir", judgeKubeDir},
	{"judgeHome", judgeHome},
}

func TestJudgeKubeDirAndHome(t *testing.T) {
	cases := []struct {
		name       string
		facts      securityFacts
		wantReason string // "": accepted
		// homeAccepts: judgeHome accepts what judgeKubeDir refuses with wantReason.
		homeAccepts bool
	}{
		{name: "~\\.kube and the profile as measured (three inherited entries)", facts: dirFacts(t, measuredKubeDir)},
		{name: "a protected DACL of the three principals", facts: dirFacts(t, "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;{user})").mutated(func(f *securityFacts) { f.Protected = true })},
		{name: "a present, empty DACL", facts: dirFacts(t, "D:")},
		{name: "a NULL DACL", facts: dirFacts(t, measuredKubeDir).mutated(func(f *securityFacts) { f.DACLPresent = false; f.ACEs = nil }), wantReason: reasonNullDACL},

		// ── what applies to the directory itself ─────────────────────────────
		{name: "an allow entry for Users that applies here", facts: dirFacts(t, measuredKubeDir).plus(t, "(A;;FR;;;BU)"), wantReason: reasonForeignAccess},
		{name: "an allow entry for Everyone that applies here, read only", facts: dirFacts(t, measuredKubeDir).plus(t, "(A;;FR;;;WD)"), wantReason: reasonForeignAccess},
		{name: "CREATOR OWNER with no inherit flag is a literal SID here", facts: dirFacts(t, measuredKubeDir).plus(t, "(A;;FA;;;CO)"), wantReason: reasonForeignAccess},
		{name: "an unknown SID with the mask 0", facts: dirFacts(t, measuredKubeDir).plus(t, "(A;;0x0;;;{other})"), wantReason: reasonForeignAccess, homeAccepts: true},

		// ── what is inherited by what is created inside ──────────────────────
		{name: "an object-inherit entry for Users", facts: dirFacts(t, measuredKubeDir).plus(t, "(A;OI;FR;;;BU)"), wantReason: reasonForeignInherit},
		{name: "an object-inherit, inherit-only entry for Users (it still reaches the file)", facts: dirFacts(t, measuredKubeDir).plus(t, "(A;OIIO;FR;;;BU)"), wantReason: reasonForeignInherit},
		{name: "a container-inherit entry alone for Everyone", facts: dirFacts(t, measuredKubeDir).plus(t, "(A;CI;FR;;;WD)"), wantReason: reasonForeignInherit},
		{name: "an inheritable entry for Authenticated Users", facts: dirFacts(t, measuredKubeDir).plus(t, "(A;OICI;FR;;;AU)"), wantReason: reasonForeignInherit},
		{name: "an inheritable entry for CREATOR GROUP", facts: dirFacts(t, measuredKubeDir).plus(t, "(A;OICIIO;FA;;;CG)"), wantReason: reasonForeignInherit},
		{name: "an inheritable entry for OWNER RIGHTS (a false refusal, documented)", facts: dirFacts(t, measuredKubeDir).plus(t, "(A;OICIIO;FA;;;OW)"), wantReason: reasonForeignInherit},
		{name: "an inheritable entry for another user", facts: dirFacts(t, measuredKubeDir).plus(t, "(A;OICI;FA;;;{other})"), wantReason: reasonForeignInherit},
		{name: "CREATOR OWNER, object and container inherit, inherit-only", facts: dirFacts(t, measuredKubeDir).plus(t, "(A;OICIIO;FA;;;CO)")},
		{name: "a deny entry for Everyone that is inheritable removes access and refuses nothing", facts: dirFacts(t, "D:(D;OICI;FA;;;WD)(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;{user})")},
		{name: "an inherit-only entry for a trusted principal", facts: dirFacts(t, measuredKubeDir).plus(t, "(A;OICIIO;FA;;;SY)")},

		// ── entries the judge cannot read ────────────────────────────────────
		{name: "a callback entry", facts: dirFacts(t, measuredKubeDir).plus(t, "(XA;OICI;FA;;;SY)"), wantReason: reasonUnknownACE},
		{name: "an object entry", facts: dirFacts(t, measuredKubeDir).plus(t, "(OA;;FA;;;BA)"), wantReason: reasonUnknownACE},

		// ── the owner ────────────────────────────────────────────────────────
		{name: "the owner is Administrators (elevated or not)", facts: dirFacts(t, measuredKubeDir).mutated(func(f *securityFacts) { f.Owner = sidAdministrators })},
		{name: "the owner is SYSTEM", facts: dirFacts(t, measuredKubeDir).mutated(func(f *securityFacts) { f.Owner = sidSystem }), wantReason: reasonOwner, homeAccepts: true},
		{name: "the owner is TrustedInstaller (a parent's owner, not this directory's)", facts: dirFacts(t, measuredKubeDir).mutated(func(f *securityFacts) { f.Owner = sidTrustedInstaller }), wantReason: reasonOwner},
		{name: "the owner is another user", facts: dirFacts(t, measuredKubeDir).mutated(func(f *securityFacts) { f.Owner = testOther }), wantReason: reasonOwner},
		{name: "the owner could not be read", facts: dirFacts(t, measuredKubeDir).mutated(func(f *securityFacts) { f.Owner = "" }), wantReason: reasonOwner},

		// ── what the object is ───────────────────────────────────────────────
		{name: "not a directory", facts: dirFacts(t, measuredKubeDir).mutated(func(f *securityFacts) { f.Directory = false }), wantReason: reasonNotDirectory},
		{name: "a junction or a link", facts: dirFacts(t, measuredKubeDir).mutated(func(f *securityFacts) { f.Reparse = true }), wantReason: reasonReparse},
		{name: "a volume that keeps no ACL", facts: dirFacts(t, measuredKubeDir).mutated(func(f *securityFacts) { f.PersistentACLs = false }), wantReason: reasonNoACLs},
		{name: "a network share", facts: dirFacts(t, measuredKubeDir).mutated(func(f *securityFacts) { f.Remote = true }), wantReason: reasonRemote},
		{name: "not a disk object", facts: dirFacts(t, measuredKubeDir).mutated(func(f *securityFacts) { f.DiskFile = false }), wantReason: reasonNotDirectory},
	}
	for _, judge := range dirJudges {
		for _, tc := range cases {
			t.Run(judge.name+"/"+tc.name, func(t *testing.T) {
				ok, reason := judge.judge(tc.facts, newTrust(testUser))
				if tc.homeAccepts && judge.name == "judgeHome" {
					if !ok {
						t.Fatalf("judgeHome refuses it (reason %q), want accepted", reason)
					}
					return
				}
				if want := tc.wantReason == ""; ok != want {
					t.Fatalf("ok = %v, want %v (reason %q)", ok, want, reason)
				}
				if tc.wantReason == "" {
					if reason != "" {
						t.Errorf("an accepted directory gives the reason %q, want none", reason)
					}
					return
				}
				if reason != tc.wantReason {
					t.Errorf("reason = %q, want %q", reason, tc.wantReason)
				}
				assertFixedReason(t, reason)
			})
		}
	}
}
