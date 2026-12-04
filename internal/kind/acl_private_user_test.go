package kind

import (
	"slices"
	"testing"
)

// OC-87d (DEVDESK-984): a protected DACL that does not name the user would lock the user out of
// their own kubeconfig, and the read-back is the list DevDesk sets: one allow entry per principal,
// nothing else.
func TestJudgeSecuredFileRequiresTheUsersOwnEntry(t *testing.T) {
	trusted := newTrust(testUser)
	spec, err := privateFileDACLSpec(testUser)
	if err != nil {
		t.Fatal(err)
	}
	base := fileFacts(t, measuredKubeconfigSize, "D:").mutated(func(f *securityFacts) {
		f.ACEs, f.Protected = slices.Clone(spec.ACEs), true
	})
	for _, tc := range []struct {
		name string
		mut  func(*securityFacts)
		ok   bool
		why  string
	}{
		{"the three entries", func(*securityFacts) {}, true, ""},
		{"the same entries in another order", func(f *securityFacts) { slices.Reverse(f.ACEs) }, true, ""},
		{"the user alone", func(f *securityFacts) { f.ACEs = f.ACEs[:1] }, false, reasonNotAsSet},
		{"no entry for SYSTEM", func(f *securityFacts) { f.ACEs = slices.Delete(f.ACEs, 1, 2) }, false, reasonNotAsSet},
		{"an entry for Administrators that denies", func(f *securityFacts) { f.ACEs[2].Allow = false }, false, reasonNotAsSet},
		{"a reduced mask for SYSTEM", func(f *securityFacts) { f.ACEs[1].Mask = fileGenericRead }, false, reasonNotAsSet},
		{"an entry for the user twice", func(f *securityFacts) { f.ACEs = append(f.ACEs, f.ACEs[0]) }, false, reasonNoUserAccess},
		{"a deny entry for SYSTEM next to its allow entry", func(f *securityFacts) {
			f.ACEs = append(f.ACEs, aceEntry{Known: true, Mask: fileAllAccess, SID: sidSystem})
		}, false, reasonNotAsSet},
		{"SYSTEM and Administrators without the user", func(f *securityFacts) { f.ACEs = f.ACEs[1:] }, false, reasonNoUserAccess},
		{"the user's entry is a deny entry", func(f *securityFacts) { f.ACEs[0].Allow = false }, false, reasonNoUserAccess},
		{"the user's entry does not apply to the file", func(f *securityFacts) { f.ACEs[0].InheritOnly = true }, false, reasonNoUserAccess},
		{"the user's entry grants nothing", func(f *securityFacts) { f.ACEs[0].Mask = 0 }, false, reasonNoUserAccess},
		{"no entry at all", func(f *securityFacts) { f.ACEs = nil }, false, reasonNoUserAccess},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := base.mutated(tc.mut)
			f.ACEs = slices.Clone(f.ACEs)
			ok, reason := judgeSecuredFile(f, trusted)
			if ok != tc.ok || reason != tc.why {
				t.Errorf("judgeSecuredFile = (%v, %q), want (%v, %q)", ok, reason, tc.ok, tc.why)
			}
			if tc.why != "" {
				assertFixedReason(t, tc.why)
			}
		})
	}
}

// A SID of a logon session or of a well-known group is refused, as is one the 32 bits do not hold.
func TestValidUserSIDShape(t *testing.T) {
	for _, s := range []sid{testUserSID, testAzureSID, "S-1-5-21-1-2-3-4294967295"} {
		if !validUserSID(s) {
			t.Errorf("%q refused, want accepted", s)
		}
	}
	for _, s := range []sid{
		"", "S-1-5-21-1-2-3-4294967296", "S-1-5-5-0-123456", "S-1-5-18", "S-1-1-0",
		"S-1-5-19", "S-1-5-20", // LOCAL SERVICE, NETWORK SERVICE
		"S-1-5-80-1-2-3-4-5", "S-1-5-82-1-2-3-4-5", "S-1-5-83-0", "S-1-5-83-1-2-3-4-5", // service and virtual accounts
		"S-1-5-32-544", "S-1-5-32-545", "S-1-5-32-555", "S-1-5-32-1", // every built-in group
	} {
		if validUserSID(s) {
			t.Errorf("%q accepted, want refused", s)
		}
	}
}
