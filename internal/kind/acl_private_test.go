package kind

import (
	"slices"
	"strings"
	"testing"
)

// OC-87d (DEVDESK-984): the pure half of the private creation on Windows. DevDesk builds the
// descriptor of ~\.kube and the DACL of the created kubeconfig from three identifiers (the user,
// SYSTEM, Administrators) and nothing else, and the judge that reads them back accepts what DevDesk
// sets. Nothing here touches Windows or the file system.
//
// The API under test (acl_private.go):
//
//	func privateDirSDDL(user sid) (string, error)             // "D:P(A;OICI;FA;;;<user>)(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
//	func privateFileSDDL(user sid) (string, error)            // "D:P(A;;FA;;;<user>)(A;;FA;;;SY)(A;;FA;;;BA)"
//	func privateFileDACLSpec(user sid) (daclSpec, error)      // the same file DACL, as entries
//	func judgeSecuredFile(f securityFacts, t trust) (bool, string) // judgeDedicated, plus the DACL must be protected
//	const reasonNotProtected                                  // in aclReasons

const (
	// testUserSID is a user account SID in the shape the system gives one.
	testUserSID sid = "S-1-5-21-1111111111-2222222222-3333333333-1001"
	// testAzureSID is the shape of an account of a Microsoft or Azure AD sign-in.
	testAzureSID sid = "S-1-12-1-1111111111-2222222222-3333333333-3444444444"
)

func TestPrivateDescriptorsAreBuiltFromThreeSIDs(t *testing.T) {
	for _, user := range []sid{testUserSID, testAzureSID} {
		t.Run(string(user), func(t *testing.T) {
			wantDir := "D:P(A;OICI;FA;;;" + string(user) + ")(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
			wantFile := "D:P(A;;FA;;;" + string(user) + ")(A;;FA;;;SY)(A;;FA;;;BA)"
			dir, err := privateDirSDDL(user)
			if err != nil || dir != wantDir {
				t.Errorf("privateDirSDDL = (%q, %v), want %q", dir, err, wantDir)
			}
			file, err := privateFileSDDL(user)
			if err != nil || file != wantFile {
				t.Errorf("privateFileSDDL = (%q, %v), want %q", file, err, wantFile)
			}
		})
	}
}

// What is typed, read from a file or taken from a name is never a SID of DevDesk's choosing: a value
// that is not the SID of one account is refused by the three builders, and nothing is built.
func TestPrivateDescriptorsRefuseAnInvalidSID(t *testing.T) {
	for _, tc := range []struct{ name, user string }{
		{"empty", ""},
		{"an SDDL alias", "SY"},
		{"an SDDL injection", "S-1-5-21-1-2-3-1001)(A;;FA;;;WD"},
		{"a second entry in the value", "S-1-5-21-1-2-3-1001)(A;OICI;FA;;;S-1-1-0"},
		{"lower case", "s-1-5-21-1-2-3-1001"},
		{"a trailing space", string(testUserSID) + " "},
		{"a trailing newline", string(testUserSID) + "\n"},
		{"a leading space", " " + string(testUserSID)},
		{"no sub-authority", "S-1-5"},
		{"a bare prefix", "S-1-"},
		{"a letter in a sub-authority", "S-1-5-21-a-b-c-1001"},
		{"an empty sub-authority", "S-1-5-21--1001"},
		{"a negative sub-authority", "S-1-5-21-1-2-3--1"},
		{"a sub-authority past 32 bits", "S-1-5-21-1-2-3-4294967296"},
		{"too many sub-authorities", "S-1-5-21-1-2-3-4-5-6-7-8-9-10-11-12-13-14-15-16"},
		{"a name", "DOMAIN\\user"},
		{"a path", `C:\Users\u`},
		{"unicode digits", "S-1-5-21-１-2-3-1001"},
		// Well-known principals are not an account: Everyone, Users and the like would widen the list,
		// SYSTEM and Administrators would repeat an entry, and a process that runs as SYSTEM is refused
		// by currentTrust already.
		{"Everyone", string(sidEveryone)},
		{"SYSTEM", string(sidSystem)},
		{"Administrators", string(sidAdministrators)},
		{"Users", string(sidUsers)},
		{"Authenticated Users", string(sidAuthenticatedUsers)},
		{"Interactive", string(sidInteractive)},
		{"All Application Packages", string(sidAllAppPackages)},
		{"CREATOR OWNER", string(sidCreatorOwner)},
		{"CREATOR GROUP", string(sidCreatorGroup)},
		{"OWNER RIGHTS", string(sidOwnerRights)},
		{"TrustedInstaller", string(sidTrustedInstaller)},
		{"a logon session", string(testLogon)},
		// Service and virtual accounts and the built-in groups are not the account of one user.
		{"LOCAL SERVICE", "S-1-5-19"},
		{"NETWORK SERVICE", "S-1-5-20"},
		{"an NT SERVICE account", "S-1-5-80-1111111111-2222222222-3333333333-4444444444-1"},
		{"an application pool identity", "S-1-5-82-1111111111-2222222222-3333333333-4444444444"},
		{"a virtual machine identity", "S-1-5-83-1-2-3-4-5"},
		{"a built-in group (Remote Desktop Users)", "S-1-5-32-555"},
		{"a built-in group (Guests)", "S-1-5-32-546"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := sid(tc.user)
			if got, err := privateDirSDDL(user); err == nil || got != "" {
				t.Errorf("privateDirSDDL(%q) = (%q, %v), want an error and nothing built", tc.user, got, err)
			}
			if got, err := privateFileSDDL(user); err == nil || got != "" {
				t.Errorf("privateFileSDDL(%q) = (%q, %v), want an error and nothing built", tc.user, got, err)
			}
			if got, err := privateFileDACLSpec(user); err == nil || len(got.ACEs) != 0 {
				t.Errorf("privateFileDACLSpec(%q) = (%v, %v), want an error and no entry", tc.user, got, err)
			}
		})
	}
}

// The error of a refusal names nothing of the value: it goes to a log.
func TestPrivateDescriptorRefusalHoldsNoValue(t *testing.T) {
	_, err := privateDirSDDL("S-1-5-21-1-2-3-1001)(A;;FA;;;WD")
	if err == nil {
		t.Fatal("an injected value was accepted")
	}
	if strings.Contains(err.Error(), "WD") || strings.Contains(err.Error(), "S-1-") {
		t.Errorf("error %q holds the value it refused", err)
	}
}

// The judge accepts what DevDesk sets: ~\.kube as created (protected, three entries that reach what
// is created inside, all trusted) passes judgeKubeDir and judgeHome's rules for a directory.
func TestTheJudgeAcceptsTheDirectoryDevDeskCreates(t *testing.T) {
	sddl, err := privateDirSDDL(testUser)
	if err != nil {
		t.Fatal(err)
	}
	f := dirFacts(t, sddl)
	f.Protected = strings.HasPrefix(sddl, "D:P")
	if !f.Protected {
		t.Fatalf("%q is not protected: the directory would inherit the profile's list", sddl)
	}
	if ok, reason := judgeKubeDir(f, newTrust(testUser)); !ok {
		t.Errorf("judgeKubeDir refused the directory DevDesk creates: %q", reason)
	}
	for _, e := range f.ACEs {
		if !e.Allow || !e.Known || e.InheritOnly || !e.Inherits || e.Mask != fileAllAccess {
			t.Errorf("entry %+v: want an allow entry for FullControl that applies to the directory and to what is created in it", e)
		}
	}
	if got := principals(f.ACEs); !slices.Equal(got, []sid{testUser, sidSystem, sidAdministrators}) {
		t.Errorf("principals = %v, want the user, SYSTEM and Administrators in that order", got)
	}
}

// The judge accepts the file as DevDesk makes it private, whatever its size (a residue or a
// kubeconfig that holds credentials), once it is protected.
func TestTheJudgeAcceptsTheFileDevDeskMakesPrivate(t *testing.T) {
	spec, err := privateFileDACLSpec(testUser)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		size int64
		want fileState
	}{
		{measuredResidueSize, fileResidue},
		{measuredKubeconfigSize, fileCredentials},
	} {
		f := fileFacts(t, tc.size, "D:")
		f.ACEs, f.Protected = slices.Clone(spec.ACEs), spec.Protected
		if state, reason := judgeDedicated(f, newTrust(testUser)); state != tc.want {
			t.Errorf("judgeDedicated(size %d) = (%v, %q), want %v", tc.size, state, reason, tc.want)
		}
		if ok, reason := judgeSecuredFile(f, newTrust(testUser)); !ok {
			t.Errorf("judgeSecuredFile(size %d) refused the DACL DevDesk sets: %q", tc.size, reason)
		}
	}
}

// The two spellings of the file's DACL are one.
func TestTheFileSDDLAndItsSpecAgree(t *testing.T) {
	spec, err := privateFileDACLSpec(testUser)
	if err != nil {
		t.Fatal(err)
	}
	sddl, err := privateFileSDDL(testUser)
	if err != nil {
		t.Fatal(err)
	}
	if !spec.Protected || !strings.HasPrefix(sddl, "D:P") {
		t.Errorf("protected = %v, sddl %q: both must say the DACL does not inherit", spec.Protected, sddl)
	}
	if got := acesOf(t, sddl); !slices.Equal(got, spec.ACEs) {
		t.Errorf("spec entries = %+v\nsddl entries = %+v\nwant equal", spec.ACEs, got)
	}
	if len(spec.ACEs) != 3 {
		t.Fatalf("%d entries, want 3", len(spec.ACEs))
	}
	for _, e := range spec.ACEs {
		if !e.Allow || !e.Known || e.InheritOnly || e.Inherits || e.Mask != fileAllAccess {
			t.Errorf("entry %+v: want an allow entry for FullControl, no inheritance flag (a file has none to give)", e)
		}
	}
	if got := principals(spec.ACEs); !slices.Equal(got, []sid{testUser, sidSystem, sidAdministrators}) {
		t.Errorf("principals = %v, want the user, SYSTEM and Administrators in that order", got)
	}
}

// Every call builds a fresh value: a caller that changes the entries changes nothing for the next.
func TestPrivateFileDACLSpecIsFresh(t *testing.T) {
	a, err := privateFileDACLSpec(testUser)
	if err != nil {
		t.Fatal(err)
	}
	a.ACEs[0].SID, a.Protected = testOther, false
	b, err := privateFileDACLSpec(testUser)
	if err != nil {
		t.Fatal(err)
	}
	if !b.Protected || b.ACEs[0].SID != testUser {
		t.Errorf("a second spec = %+v, want it unaffected by the first", b)
	}
}

// What the tool leaves (the DACL inherited from the profile) passes the judge before the file is
// made private, as OC-87c settled, and does NOT pass the read-back: the point of secureCreated is the
// protection, so a DACL that still inherits is refused after it.
func TestJudgeSecuredFileRequiresAProtectedDACL(t *testing.T) {
	trusted := newTrust(testUser)
	inherited := fileFacts(t, measuredKubeconfigSize, measuredFile)
	if state, _ := judgeDedicated(inherited, trusted); state != fileCredentials {
		t.Fatalf("judgeDedicated of the tool's file = %v, want fileCredentials: OC-87c accepts it", state)
	}
	if ok, reason := judgeSecuredFile(inherited, trusted); ok || reason != reasonNotProtected {
		t.Errorf("judgeSecuredFile(inherited, not protected) = (%v, %q), want (false, %q)", ok, reason, reasonNotProtected)
	}
	assertFixedReason(t, reasonNotProtected)

	protected := inherited.mutated(func(f *securityFacts) { f.Protected = true })
	if ok, reason := judgeSecuredFile(protected, trusted); !ok {
		t.Errorf("the same entries, protected: refused with %q", reason)
	}
}

// The read-back keeps every refusal of judgeDedicated, protected or not: it is the same judge plus
// one requirement.
func TestJudgeSecuredFileKeepsTheRefusalsOfTheDedicatedJudge(t *testing.T) {
	trusted := newTrust(testUser)
	spec, err := privateFileDACLSpec(testUser)
	if err != nil {
		t.Fatal(err)
	}
	base := fileFacts(t, measuredKubeconfigSize, "D:").mutated(func(f *securityFacts) {
		f.ACEs, f.Protected = slices.Clone(spec.ACEs), true
	})
	for _, tc := range []struct {
		name   string
		mut    func(*securityFacts)
		reason string
	}{
		{"another owner", func(f *securityFacts) { f.Owner = testOther }, reasonOwner},
		{"an entry for someone else", func(f *securityFacts) {
			f.ACEs = append(f.ACEs, aceEntry{Allow: true, Known: true, Mask: fileGenericRead, SID: testOther})
		}, reasonForeignAccess},
		{"an entry for Everyone", func(f *securityFacts) {
			f.ACEs = append(f.ACEs, aceEntry{Allow: true, Known: true, Mask: fileGenericRead, SID: sidEveryone})
		}, reasonForeignAccess},
		{"a second name", func(f *securityFacts) { f.Links = 2 }, reasonLinks},
		{"a link", func(f *securityFacts) { f.Reparse = true }, reasonReparse},
		{"a directory", func(f *securityFacts) { f.Directory = true }, reasonNotRegular},
		{"no access list", func(f *securityFacts) { f.DACLPresent = false }, reasonNullDACL},
		{"an entry of a type that cannot be judged", func(f *securityFacts) { f.ACEs = append(f.ACEs, aceEntry{}) }, reasonUnknownACE},
		{"a volume with no ACLs", func(f *securityFacts) { f.PersistentACLs = false }, reasonNoACLs},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if ok, reason := judgeSecuredFile(base, trusted); !ok {
				t.Fatalf("the base case is refused: %q", reason)
			}
			if ok, reason := judgeSecuredFile(base.mutated(tc.mut), trusted); ok || reason != tc.reason {
				t.Errorf("judgeSecuredFile = (%v, %q), want (false, %q)", ok, reason, tc.reason)
			}
		})
	}
}

// The new reason is one of the fixed phrases a log may hold.
func TestTheProtectionReasonIsOneOfTheFixedReasons(t *testing.T) {
	if !slices.Contains(aclReasons, reasonNotProtected) {
		t.Errorf("reasonNotProtected %q is not in aclReasons", reasonNotProtected)
	}
	if strings.TrimSpace(reasonNotProtected) == "" {
		t.Error("reasonNotProtected is empty")
	}
}

// principals lists the SIDs of entries in order.
func principals(aces []aceEntry) []sid {
	out := make([]sid, 0, len(aces))
	for _, e := range aces {
		out = append(out, e.SID)
	}
	return out
}
