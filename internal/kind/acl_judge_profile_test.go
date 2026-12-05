package kind

import (
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/cluster"
)

// DEVDESK-983: the first run of a creation on a real Windows 11 machine (a local account, Docker
// Desktop) was refused with "the object belongs to a principal that is not trusted". The chain below
// is what that machine reported with Get-Acl (owner and SDDL), the SID of the user replaced by
// {user}. Two things of a stock profile were refused:
//
//   - the profile is owned by SYSTEM: the User Profile Service, which runs as SYSTEM, creates it;
//   - the profile carries an entry that is not inheritable for an AppContainer capability SID
//     (S-1-15-3-...), with SYNCHRONIZE and FILE_TRAVERSE alone.
//
// The profile is now judged with its own owner set (the user, Administrators, SYSTEM) and lets an
// entry for a principal that is not trusted apply to the folder itself when it grants nothing but
// traverse, read attributes and SYNCHRONIZE. An inheritable entry for such a principal is still
// refused there, and ~\.kube and the dedicated file keep their rules.

const (
	capabilityRoot    sid = "S-1-15-3-65536-1888954469-739942743-1668119174-2468466756-4239452838-1296943325-355587736-700089176"
	capabilityUsers   sid = "S-1-15-3-65536-4045685566-1323397456-4055816110-285687253-194181-4019357623-1925838800-191844675"
	capabilityProfile sid = "S-1-15-3-65536-599108337-2355189375-1353122160-3480128286-3345335107-485756383-4087318168-230526575"

	// The measured DACLs of the chain (Windows 11, local account, 2026-12-05).
	measuredRootDACL    = "D:PAI(A;;LC;;;AU)(A;OICIIO;SDGXGWGR;;;AU)(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1200a9;;;BU)(A;;0x1000a1;;;" + string(capabilityRoot) + ")"
	measuredUsersDACL   = "D:PAI(A;OICIIO;GXGR;;;WD)(A;;0x1200a9;;;WD)(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;;0x1200a9;;;BU)(A;OICIIO;GXGR;;;BU)(A;;0x100021;;;" + string(capabilityUsers) + ")"
	measuredProfileDACL = "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;{user})(A;;0x100020;;;" + string(capabilityProfile) + ")"
)

// owned returns the facts of a directory with the DACL of sddl, owned by owner.
func owned(t testing.TB, owner sid, sddl string) securityFacts {
	t.Helper()
	f := dirFacts(t, sddl)
	f.Owner = owner
	return f
}

// The whole chain of a stock Windows 11 profile passes, as the machine reported it.
func TestTheMeasuredWindowsChainPasses(t *testing.T) {
	tr := newTrust(testUser)
	steps := []struct {
		name  string
		judge func(securityFacts, trust) (bool, string)
		facts securityFacts
	}{
		{"C:\\ (TrustedInstaller)", judgeAncestor, owned(t, sidTrustedInstaller, measuredRootDACL)},
		{"C:\\Users (SYSTEM)", judgeAncestor, owned(t, sidSystem, measuredUsersDACL)},
		{"the profile (SYSTEM, a capability that traverses)", judgeHome, owned(t, sidSystem, measuredProfileDACL)},
		{"~\\.kube (the user, inherited)", judgeKubeDir, owned(t, testUser, measuredKubeDir)},
	}
	for _, s := range steps {
		if ok, reason := s.judge(s.facts, tr); !ok {
			t.Errorf("%s is refused: %q", s.name, reason)
		}
	}
	if state, reason := judgeDedicated(fileFacts(t, measuredKubeconfigSize, measuredFile), tr); state == fileUnsafe {
		t.Errorf("the file the tool wrote is refused: %q", reason)
	}
}

func TestJudgeHomeOwnerAndApplicableEntries(t *testing.T) {
	profile := func(extra string) securityFacts { return owned(t, sidSystem, measuredProfileDACL).plus(t, extra) }
	cases := []struct {
		name       string
		facts      securityFacts
		wantReason string // "": accepted
	}{
		// ── the owner ────────────────────────────────────────────────────────
		{name: "owned by SYSTEM", facts: owned(t, sidSystem, measuredProfileDACL)},
		{name: "owned by the user", facts: owned(t, testUser, measuredProfileDACL)},
		{name: "owned by Administrators", facts: owned(t, sidAdministrators, measuredProfileDACL)},
		{name: "owned by TrustedInstaller (a parent's owner only)", facts: owned(t, sidTrustedInstaller, measuredProfileDACL), wantReason: reasonOwner},
		{name: "owned by Users", facts: owned(t, sidUsers, measuredProfileDACL), wantReason: reasonOwner},
		{name: "owned by Everyone", facts: owned(t, sidEveryone, measuredProfileDACL), wantReason: reasonOwner},
		{name: "owned by another user", facts: owned(t, testOther, measuredProfileDACL), wantReason: reasonOwner},
		{name: "owned by a capability", facts: owned(t, capabilityProfile, measuredProfileDACL), wantReason: reasonOwner},
		{name: "an owner that could not be read", facts: owned(t, "", measuredProfileDACL), wantReason: reasonOwner},

		// ── what an entry that applies may grant to a principal that is not trusted ─
		{name: "traverse, read attributes and SYNCHRONIZE for Users", facts: profile("(A;;0x1000a0;;;BU)")},
		{name: "an entry with no right for another user", facts: profile("(A;;0x0;;;{other})")},
		{name: "a read of the folder for Users is refused (it lists the profile)", facts: profile("(A;;0x1;;;BU)"), wantReason: reasonForeignAccess},
		{name: "GENERIC_READ for Everyone is refused", facts: profile("(A;;GR;;;WD)"), wantReason: reasonForeignAccess},
		{name: "READ_CONTROL for Users is refused", facts: profile("(A;;RC;;;BU)"), wantReason: reasonForeignAccess},
		{name: "a capability with write rights is refused", facts: profile("(A;;0x100026;;;" + string(capabilityProfile) + ")"), wantReason: reasonForeignAccess},
		{name: "a deny entry for Everyone refuses nothing", facts: profile("(D;;FA;;;WD)")},
	}
	// Every right that writes, adds, deletes or takes over the folder, for every principal that is not
	// trusted: refused when the entry applies to the profile.
	dangerous := map[string]string{
		"FILE_ADD_FILE (write data)":          "0x2",
		"FILE_ADD_SUBDIRECTORY (append data)": "0x4",
		"FILE_WRITE_EA":                       "0x10",
		"FILE_DELETE_CHILD":                   "0x40",
		"FILE_WRITE_ATTRIBUTES":               "0x100",
		"DELETE":                              "SD",
		"WRITE_DAC":                           "WD",
		"WRITE_OWNER":                         "WO",
		"MAXIMUM_ALLOWED":                     "0x2000000",
		"GENERIC_WRITE":                       "GW",
		"GENERIC_ALL":                         "GA",
		"FILE_GENERIC_WRITE":                  "FW",
		"traverse plus FILE_ADD_SUBDIRECTORY": "0x100024",
	}
	principals := map[string]string{
		"Users": "BU", "Everyone": "WD", "Authenticated Users": "AU", "another user": "{other}",
		"a capability": string(capabilityProfile),
	}
	for right, mask := range dangerous {
		for who, p := range principals {
			cases = append(cases, struct {
				name       string
				facts      securityFacts
				wantReason string
			}{name: right + " for " + who, facts: profile("(A;;" + mask + ";;;" + p + ")"), wantReason: reasonForeignAccess})
		}
	}
	// An inheritable entry for a principal that is not trusted reaches what is created inside: still
	// refused on the profile, whatever it grants.
	for who, p := range principals {
		cases = append(cases,
			struct {
				name       string
				facts      securityFacts
				wantReason string
			}{name: "an inheritable traverse entry for " + who, facts: profile("(A;OICI;0x100020;;;" + p + ")"), wantReason: reasonForeignInherit},
			struct {
				name       string
				facts      securityFacts
				wantReason string
			}{name: "an inherit-only read entry for " + who, facts: profile("(A;OIIO;FR;;;" + p + ")"), wantReason: reasonForeignInherit},
		)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, reason := judgeHome(tc.facts, newTrust(testUser))
			if want := tc.wantReason == ""; ok != want {
				t.Fatalf("ok = %v, want %v (reason %q)", ok, want, reason)
			}
			if tc.wantReason != "" && reason != tc.wantReason {
				t.Errorf("reason = %q, want %q", reason, tc.wantReason)
			}
			if tc.wantReason != "" {
				assertFixedReason(t, reason)
			}
		})
	}
}

// ~\.kube and the dedicated file keep their rules: the owner is the user or Administrators, and no
// entry for a principal that is not trusted applies, not even the traverse entry a profile carries.
func TestTheKubeDirectoryAndTheFileKeepTheirRules(t *testing.T) {
	tr := newTrust(testUser)
	for _, owner := range []sid{sidSystem, sidTrustedInstaller} {
		if ok, reason := judgeKubeDir(owned(t, owner, measuredKubeDir), tr); ok || reason != reasonOwner {
			t.Errorf("~\\.kube owned by %s: ok = %v, reason %q, want refused for the owner", owner, ok, reason)
		}
		f := fileFacts(t, measuredResidueSize, measuredFile)
		f.Owner = owner
		if state, reason := judgeDedicated(f, tr); state != fileUnsafe || reason != reasonOwner {
			t.Errorf("the file owned by %s: state %v, reason %q, want refused for the owner", owner, state, reason)
		}
		if ok, reason := judgeSecuredFile(f, tr); ok || reason != reasonOwner {
			t.Errorf("the secured file owned by %s: ok = %v, reason %q, want refused for the owner", owner, ok, reason)
		}
	}
	traverse := "(A;;0x100020;;;" + string(capabilityProfile) + ")"
	if ok, reason := judgeKubeDir(dirFacts(t, measuredKubeDir).plus(t, traverse), tr); ok || reason != reasonForeignAccess {
		t.Errorf("~\\.kube with a traverse entry for a capability: ok = %v, reason %q, want %q", ok, reason, reasonForeignAccess)
	}
	if state, reason := judgeDedicated(fileFacts(t, measuredResidueSize, measuredFile).plus(t, traverse), tr); state != fileUnsafe || reason != reasonForeignAccess {
		t.Errorf("the file with a traverse entry for a capability: state %v, reason %q, want %q", state, reason, reasonForeignAccess)
	}
}

// The log says which object was refused, in a fixed category, and for an owner refusal the name of a
// well-known principal; never a SID, a path or a name of the user.
func TestARefusalNamesItsObjectAndNoIdentity(t *testing.T) {
	tr := newTrust(testUser)
	cases := []struct {
		object, reason string
		owner          sid
		want           string
	}{
		{objectProfile, reasonOwner, sidSystem, "profile: " + reasonOwner + " (owner: SYSTEM)"},
		{objectKubeDir, reasonOwner, testOther, "kube directory: " + reasonOwner + " (owner: other)"},
		{objectFile, reasonOwner, testUser, "file: " + reasonOwner + " (owner: user)"},
		{objectAncestor(0), reasonOwner, sidTrustedInstaller, "ancestor 0 from the root: " + reasonOwner + " (owner: TrustedInstaller)"},
		{objectAncestor(1), reasonReplaceable, sidSystem, "ancestor 1 from the root: " + reasonReplaceable},
		{objectProfile, reasonForeignAccess, sidSystem, "profile: " + reasonForeignAccess},
		{objectFile, reasonOwner, "", "file: " + reasonOwner + " (owner: unread)"},
	}
	for _, tc := range cases {
		if got := refusalCause(tc.object, tc.reason, tc.owner, tr); got != tc.want {
			t.Errorf("refusalCause(%q, %q, %q) = %q, want %q", tc.object, tc.reason, tc.owner, got, tc.want)
		}
	}
	labels := map[sid]string{
		testUser: "user", sidSystem: "SYSTEM", sidTrustedInstaller: "TrustedInstaller", sidAdministrators: "Administrators",
		sidUsers: "Users", sidEveryone: "Everyone", sidAuthenticatedUsers: "Authenticated Users", testOther: "other",
		capabilityProfile: "other", testLogon: "other", "": "unread",
	}
	objects := []string{objectProfile, objectKubeDir, objectFile, objectAncestor(0), objectAncestor(3)}
	for owner, label := range labels {
		if got := ownerLabel(owner, tr); got != label {
			t.Errorf("ownerLabel(%q) = %q, want %q", owner, got, label)
		}
		for _, object := range objects {
			for _, reason := range aclReasons {
				err := unsafeObject(object, reason, owner, tr)
				for _, text := range []string{err.Error(), cluster.LogText(err), cluster.UserMessage(err)} {
					for _, leak := range []string{"S-1-", string(testUser), string(testOther), `\`, "/", ":\\"} {
						if strings.Contains(text, leak) {
							t.Errorf("a refusal of %q for %q holds %q: %q", object, owner, leak, text)
						}
					}
				}
				if strings.Contains(cluster.UserMessage(err), object) || strings.Contains(err.Error(), object) {
					t.Errorf("the category %q reached the sentence or Error(): only the log says it", object)
				}
				if !strings.Contains(cluster.LogText(err), object+": "+reason) {
					t.Errorf("the log of a refusal of %q does not say it: %q", object, cluster.LogText(err))
				}
			}
		}
	}
}

// Every bit of an access mask, alone, in an entry that applies to the profile for a principal that is
// not trusted: only SYNCHRONIZE, FILE_TRAVERSE and FILE_READ_ATTRIBUTES pass. The tolerated bits are
// written here by hand, not read from profileToleratedRights, so widening the whitelist by one bit
// (FILE_READ_EA, ACCESS_SYSTEM_SECURITY, READ_CONTROL...) fails this test.
func TestEveryRightOutsideTheProfileWhitelistIsRefused(t *testing.T) {
	tolerated := map[uint32]string{
		0x00000020: "FILE_TRAVERSE",
		0x00000080: "FILE_READ_ATTRIBUTES",
		0x00100000: "SYNCHRONIZE",
	}
	tr := newTrust(testUser)
	for bit := range 32 {
		mask := uint32(1) << bit
		for who, p := range map[string]sid{"Users": sidUsers, "a capability": capabilityProfile} {
			f := owned(t, sidSystem, measuredProfileDACL)
			f.ACEs = append(f.ACEs, aceEntry{Allow: true, Known: true, Mask: mask, SID: p})
			ok, reason := judgeHome(f, tr)
			name, want := tolerated[mask]
			if want {
				if !ok {
					t.Errorf("%s (%#08x) for %s is refused (%q), want accepted", name, mask, who, reason)
				}
				continue
			}
			if ok || reason != reasonForeignAccess {
				t.Errorf("bit %d (%#08x) for %s: ok = %v, reason %q, want refused with %q", bit, mask, who, ok, reason, reasonForeignAccess)
			}
		}
	}
	// The three together pass; GENERIC_EXECUTE does not, since it maps to READ_CONTROL as well
	// (FILE_GENERIC_EXECUTE is 0x1200A0).
	for _, tc := range []struct {
		name   string
		mask   string
		accept bool
	}{
		{"the three tolerated rights together", "0x1000a0", true},
		{"GENERIC_EXECUTE", "GX", false},
		{"FILE_GENERIC_EXECUTE", "FX", false},
		{"GENERIC_READ", "GR", false},
	} {
		f := owned(t, sidSystem, measuredProfileDACL).plus(t, "(A;;"+tc.mask+";;;BU)")
		if ok, reason := judgeHome(f, tr); ok != tc.accept {
			t.Errorf("%s for Users: ok = %v (reason %q), want %v", tc.name, ok, reason, tc.accept)
		}
	}
}

// splitRefusalCause, which the native Windows tests use on the cause of a real refusal, reads every
// cause refusalCause can build and refuses a bare reason, an unknown category or an owner label
// outside the fixed list.
func TestSplitRefusalCauseReadsEveryCause(t *testing.T) {
	tr := newTrust(testUser)
	objects := []string{objectProfile, objectKubeDir, objectFile, objectAncestor(0), objectAncestor(12)}
	for _, object := range objects {
		for _, reason := range aclReasons {
			for _, owner := range []sid{sidSystem, testOther, ""} {
				gotObject, gotReason := splitRefusalCause(t, refusalCause(object, reason, owner, tr))
				if gotObject != object || gotReason != reason {
					t.Errorf("split(%q, %q) = (%q, %q)", object, reason, gotObject, gotReason)
				}
			}
		}
	}
	for _, bad := range []string{
		reasonNotRegular,
		"home: " + reasonNotRegular,
		"ancestor x from the root: " + reasonNotRegular,
		objectFile + ": " + reasonOwner + " (owner: " + string(testOther) + ")",
		objectFile + ": " + reasonNotRegular + " (owner: SYSTEM)",
		objectFile + ": not a reason of the list",
	} {
		if _, _, problem := parseRefusalCause(bad); problem == "" {
			t.Errorf("parseRefusalCause accepted %q", bad)
		}
	}
}
