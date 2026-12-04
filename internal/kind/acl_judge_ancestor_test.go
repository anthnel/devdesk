package kind

import "testing"

// OC-87c (DEVDESK-983): the judgement of a parent of the profile (C:\Users, C:\), the StrictModes
// rule transposed. A parent is not DevDesk's to make private: it must not let anyone but a trusted
// principal replace the next component of the path.
//
//   - the owner is the user, SYSTEM, Administrators or NT SERVICE\TrustedInstaller (who owns C:\ and
//     C:\Users on a stock system); anyone else, Users included, is refused;
//   - a parent that is a reparse point (a profile redirected by a junction or by OneDrive) is
//     refused in this version;
//   - a NULL DACL, a volume without ACLs and a network share are refused;
//   - after the generic bits are mapped with FILE_GENERIC_MAPPING (an inheritable entry may carry
//     them: the stock C:\ does), no allow entry that APPLIES to the parent (an inherit-only entry
//     does not) and names a principal that is not trusted may hold DELETE, WRITE_DAC, WRITE_OWNER,
//     FILE_DELETE_CHILD or FILE_ADD_FILE, nor MAXIMUM_ALLOWED. FILE_ADD_SUBDIRECTORY is tolerated:
//     Authenticated Users have it on C:\ on a stock system, and a sibling folder does not change the
//     path. Read and execute rights are never a refusal here. A deny entry never refuses.
//
// The stock DACL below is reconstructed from the documented stock layout (an entry for Authenticated Users
// with FILE_ADD_SUBDIRECTORY on the folder only, one inherit-only with generic bits that include
// DELETE, Users with read and execute, CREATOR OWNER inherit-only): it is NOT a measurement; the
// real DACLs of C:\ and C:\Users are not measured.

const stockRootDACL = "D:PAI(A;OICIIO;GA;;;CO)(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1200a9;;;BU)(A;;0x4;;;AU)(A;OICIIO;SDGXGWGR;;;AU)"

func TestJudgeAncestor(t *testing.T) {
	root := func(extra string) securityFacts { return ancestorFacts(t, stockRootDACL).plus(t, extra) }
	cases := []struct {
		name       string
		facts      securityFacts
		wantReason string // "": accepted
	}{
		// ── the stock system ─────────────────────────────────────────────────
		{name: "the stock DACL of C:\\, owned by TrustedInstaller", facts: ancestorFacts(t, stockRootDACL)},
		{name: "the same, owned by SYSTEM", facts: ancestorFacts(t, stockRootDACL).mutated(func(f *securityFacts) { f.Owner = sidSystem })},
		{name: "the same, owned by Administrators", facts: ancestorFacts(t, stockRootDACL).mutated(func(f *securityFacts) { f.Owner = sidAdministrators })},
		{name: "the same, owned by the user", facts: ancestorFacts(t, stockRootDACL).mutated(func(f *securityFacts) { f.Owner = testUser })},
		{name: "Authenticated Users with FILE_ADD_SUBDIRECTORY on the folder alone", facts: ancestorFacts(t, "D:(A;;FA;;;SY)(A;;0x4;;;AU)")},
		{name: "Everyone with read and execute (C:\\Users)", facts: ancestorFacts(t, "D:(A;;FA;;;SY)(A;OICI;0x1200a0;;;WD)")},
		{name: "Users with GENERIC_READ and GENERIC_EXECUTE, not inherit-only", facts: root("(A;;GRGX;;;BU)")},
		{name: "a trusted principal with every right", facts: root("(A;;FA;;;{user})(A;;GA;;;SY)(A;;0x1f01ff;;;BA)")},
		{name: "TrustedInstaller itself", facts: root("(A;;FA;;;" + string(sidTrustedInstaller) + ")")},

		// ── a right that replaces the next component, for a principal that is not trusted ─
		{name: "Authenticated Users with FILE_DELETE_CHILD", facts: root("(A;;0x40;;;AU)"), wantReason: reasonReplaceable},
		{name: "Authenticated Users with DELETE", facts: root("(A;;SD;;;AU)"), wantReason: reasonReplaceable},
		{name: "Authenticated Users with WRITE_DAC", facts: root("(A;;WD;;;AU)"), wantReason: reasonReplaceable},
		{name: "Authenticated Users with WRITE_OWNER", facts: root("(A;;WO;;;AU)"), wantReason: reasonReplaceable},
		{name: "Authenticated Users with FILE_ADD_FILE", facts: root("(A;;0x2;;;AU)"), wantReason: reasonReplaceable},
		{name: "Users with GENERIC_ALL that applies", facts: root("(A;;GA;;;BU)"), wantReason: reasonReplaceable},
		// FILE_GENERIC_WRITE holds FILE_ADD_FILE: refused once the generic bit is mapped. A
		// GENERIC_WRITE entry that applies is refused once mapped.
		{name: "Users with GENERIC_WRITE that applies (mapped, it holds FILE_ADD_FILE)", facts: root("(A;;GW;;;BU)"), wantReason: reasonReplaceable},
		{name: "Users with the mapped FILE_GENERIC_WRITE", facts: root("(A;;FW;;;BU)"), wantReason: reasonReplaceable},
		{name: "Users with MAXIMUM_ALLOWED", facts: root("(A;;0x2000000;;;BU)"), wantReason: reasonReplaceable},
		{name: "another user with FILE_DELETE_CHILD", facts: root("(A;;0x40;;;{other})"), wantReason: reasonReplaceable},
		{name: "Everyone with WRITE_DAC", facts: root("(A;;WD;;;WD)"), wantReason: reasonReplaceable},
		{name: "a right of the list, among harmless ones", facts: root("(A;;0x1301bf;;;AU)"), wantReason: reasonReplaceable},

		// ── what does not apply, or removes ──────────────────────────────────
		{name: "Authenticated Users with DELETE, inherit-only (it does not apply to the parent)", facts: root("(A;OICIIO;SD;;;AU)")},
		{name: "Users with GENERIC_ALL, inherit-only", facts: root("(A;OICIIO;GA;;;BU)")},
		{name: "Users with GENERIC_WRITE, inherit-only", facts: root("(A;CIIO;GW;;;BU)")},
		{name: "Authenticated Users with FILE_DELETE_CHILD, inherit-only", facts: root("(A;OICIIO;0x40;;;AU)")},
		{name: "a deny entry for Users with full control", facts: root("(D;;FA;;;BU)")},

		// ── the owner ────────────────────────────────────────────────────────
		{name: "the owner is Users", facts: ancestorFacts(t, stockRootDACL).mutated(func(f *securityFacts) { f.Owner = sidUsers }), wantReason: reasonOwner},
		{name: "the owner is another user", facts: ancestorFacts(t, stockRootDACL).mutated(func(f *securityFacts) { f.Owner = testOther }), wantReason: reasonOwner},
		{name: "the owner is Everyone", facts: ancestorFacts(t, stockRootDACL).mutated(func(f *securityFacts) { f.Owner = sidEveryone }), wantReason: reasonOwner},
		{name: "the owner could not be read", facts: ancestorFacts(t, stockRootDACL).mutated(func(f *securityFacts) { f.Owner = "" }), wantReason: reasonOwner},

		// ── what the object is ───────────────────────────────────────────────
		{name: "a reparse point (a redirected profile)", facts: ancestorFacts(t, stockRootDACL).mutated(func(f *securityFacts) { f.Reparse = true }), wantReason: reasonReparse},
		{name: "a NULL DACL", facts: ancestorFacts(t, stockRootDACL).mutated(func(f *securityFacts) { f.DACLPresent = false; f.ACEs = nil }), wantReason: reasonNullDACL},
		{name: "a volume that keeps no ACL", facts: ancestorFacts(t, stockRootDACL).mutated(func(f *securityFacts) { f.PersistentACLs = false }), wantReason: reasonNoACLs},
		{name: "a network share", facts: ancestorFacts(t, stockRootDACL).mutated(func(f *securityFacts) { f.Remote = true }), wantReason: reasonRemote},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, reason := judgeAncestor(tc.facts, newTrust(testUser))
			if want := tc.wantReason == ""; ok != want {
				t.Fatalf("ok = %v, want %v (reason %q)", ok, want, reason)
			}
			if tc.wantReason == "" {
				if reason != "" {
					t.Errorf("an accepted parent gives the reason %q, want none", reason)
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

// FILE_GENERIC_MAPPING: the generic bits of an inheritable entry become the specific and standard
// rights of a file object before they are compared. The mapping of GENERIC_WRITE holds no
// DELETE, WRITE_DAC or FILE_DELETE_CHILD; the specific bits that were there stay.
func TestMapGeneric(t *testing.T) {
	cases := []struct {
		name string
		in   uint32
		want uint32
	}{
		{"nothing", 0, 0},
		{"GENERIC_ALL is FILE_ALL_ACCESS", maskGenericAll, fileAllAccess},
		{"GENERIC_READ", maskGenericRead, fileGenericRead},
		{"GENERIC_WRITE", maskGenericWrite, fileGenericWrite},
		{"GENERIC_EXECUTE", maskGenericExecute, fileGenericExecute},
		{"GENERIC_READ and GENERIC_EXECUTE", maskGenericRead | maskGenericExecute, fileGenericRead | fileGenericExecute},
		{"GENERIC_WRITE keeps the specific bits next to it", maskGenericWrite | rightDelete, fileGenericWrite | rightDelete},
		{"a specific mask is unchanged", fileDeleteChild | fileAppendData, fileDeleteChild | fileAppendData},
		{"FILE_ALL_ACCESS is unchanged", fileAllAccess, fileAllAccess},
		{"MAXIMUM_ALLOWED is not a generic bit and stays", maskMaximumAllowed, maskMaximumAllowed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := mapGeneric(tc.in); got != tc.want {
				t.Errorf("mapGeneric(%#x) = %#x, want %#x", tc.in, got, tc.want)
			}
		})
	}
	if mapGeneric(maskGenericWrite)&(rightDelete|rightWriteDAC|rightWriteOwner|fileDeleteChild) != 0 {
		t.Error("GENERIC_WRITE maps to a right that replaces a component: the judge must refuse it through FILE_ADD_FILE, not through these")
	}
}
