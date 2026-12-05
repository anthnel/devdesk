package kind

import (
	"slices"
	"testing"
)

// OC-87c (DEVDESK-983): the well-known identifiers and masks the judge names, tied to the
// measurement (docs/measurements/2026-12-02-cluster-windows.md, section 2) and to winnt.h, and the
// shape of the handles the Windows reader opens (guard N-W1: no right to the data of a file).

// The SDDL of the measurement, read by the test helper, is what the judge receives: three entries
// for SYSTEM, Administrators and the user, FullControl, inherited and container/object inherit on
// the directory, inherited only on the file.
func TestTheMeasuredDACLsReadAsTheJudgeExpectsThem(t *testing.T) {
	user := testUser
	want := func(inherits bool) []aceEntry {
		return []aceEntry{
			{Allow: true, Known: true, Inherits: inherits, Mask: fileAllAccess, SID: sidSystem},
			{Allow: true, Known: true, Inherits: inherits, Mask: fileAllAccess, SID: sidAdministrators},
			{Allow: true, Known: true, Inherits: inherits, Mask: fileAllAccess, SID: user},
		}
	}
	if got := acesOf(t, measuredKubeDir); !slices.Equal(got, want(true)) {
		t.Errorf("~\\.kube as measured = %+v, want %+v", got, want(true))
	}
	if got := acesOf(t, measuredFile); !slices.Equal(got, want(false)) {
		t.Errorf("the kubeconfig as measured = %+v, want %+v", got, want(false))
	}
}

func TestWellKnownSIDsAndMasks(t *testing.T) {
	for _, tc := range []struct {
		name string
		got  sid
		want string
	}{
		{"Everyone", sidEveryone, "S-1-1-0"},
		{"Interactive", sidInteractive, "S-1-5-4"},
		{"Authenticated Users", sidAuthenticatedUsers, "S-1-5-11"},
		{"SYSTEM", sidSystem, "S-1-5-18"},
		{"BUILTIN\\Administrators", sidAdministrators, "S-1-5-32-544"},
		{"BUILTIN\\Users", sidUsers, "S-1-5-32-545"},
		{"NT SERVICE\\TrustedInstaller", sidTrustedInstaller, "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"},
		{"All Application Packages", sidAllAppPackages, "S-1-15-2-1"},
		{"CREATOR OWNER", sidCreatorOwner, "S-1-3-0"},
		{"CREATOR GROUP", sidCreatorGroup, "S-1-3-1"},
		{"OWNER RIGHTS", sidOwnerRights, "S-1-3-4"},
	} {
		if string(tc.got) != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, tc.got, tc.want)
		}
	}
	for _, tc := range []struct {
		name      string
		got, want uint32
	}{
		{"FILE_ALL_ACCESS, SDDL FA, the mask measured on all three entries", fileAllAccess, 0x1F01FF},
		{"FILE_GENERIC_READ", fileGenericRead, 0x120089},
		{"FILE_GENERIC_WRITE", fileGenericWrite, 0x120116},
		{"FILE_GENERIC_EXECUTE", fileGenericExecute, 0x1200A0},
		{"DELETE", rightDelete, 0x10000},
		{"READ_CONTROL", rightReadControl, 0x20000},
		{"WRITE_DAC", rightWriteDAC, 0x40000},
		{"WRITE_OWNER", rightWriteOwner, 0x80000},
		{"FILE_DELETE_CHILD", fileDeleteChild, 0x40},
		{"FILE_ADD_FILE", fileWriteData, 0x2},
		{"FILE_ADD_SUBDIRECTORY", fileAppendData, 0x4},
		{"GENERIC_ALL", maskGenericAll, 0x10000000},
		{"GENERIC_WRITE", maskGenericWrite, 0x40000000},
		{"MAXIMUM_ALLOWED", maskMaximumAllowed, 0x02000000},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %#x, want %#x", tc.name, tc.got, tc.want)
		}
	}
	// FILE_ALL_ACCESS is made of the specific rights and the standard rights, and nothing else.
	if fileAllAccess != 0x1FF|rightDelete|rightReadControl|rightWriteDAC|rightWriteOwner|rightSynchronize {
		t.Errorf("FILE_ALL_ACCESS %#x is not the nine specific rights plus the five standard ones", fileAllAccess)
	}
}

// The trust of a user: Owners and Trusted do not depend on the token (an elevated token's
// default owner is Administrators, a non-elevated one's is the user, and the same file must be
// judged the same way), SYSTEM owns the profile and the parents only, TrustedInstaller the parents only.
func TestNewTrust(t *testing.T) {
	tr := newTrust(testUser)
	if tr.User != testUser {
		t.Errorf("User = %q, want %q", tr.User, testUser)
	}
	for _, tc := range []struct {
		name string
		set  sidSet
		want []sid
	}{
		{"Owners", tr.Owners, []sid{testUser, sidAdministrators}},
		{"Trusted", tr.Trusted, []sid{testUser, sidSystem, sidAdministrators}},
		{"HomeOwners", tr.HomeOwners, []sid{testUser, sidAdministrators, sidSystem}},
		{"Ancestors", tr.Ancestors, []sid{testUser, sidSystem, sidAdministrators, sidTrustedInstaller}},
	} {
		got := slices.Clone([]sid(tc.set))
		want := slices.Clone(tc.want)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s = %q, want %q", tc.name, got, want)
		}
	}
	for _, other := range []sid{sidSystem, sidTrustedInstaller, sidUsers, sidEveryone, testOther, ""} {
		if tr.Owners.Has(other) {
			t.Errorf("Owners holds %q: only the user and Administrators own what DevDesk judges", other)
		}
	}
	if tr.Trusted.Has(sidTrustedInstaller) || tr.Trusted.Has(sidCreatorOwner) || tr.Trusted.Has("") {
		t.Error("Trusted holds TrustedInstaller, CREATOR OWNER or the empty SID")
	}
	if a, b := newTrust(testUser), newTrust(testOther); a.Owners.Has(testOther) || b.Owners.Has(testUser) {
		t.Error("the trust of one user holds the other")
	}
}

// Guard N-W1: a handle of the file layer never carries a right to the data of a file, never a
// generic right and never MAXIMUM_ALLOWED. The access words below are the ones the reader passes to
// CreateFile; the reader may not invent another.
func TestNoHandleOfTheFileLayerCarriesADataRight(t *testing.T) {
	for _, tc := range []struct {
		name string
		mask uint32
	}{
		{"judge an object", accessJudge},
		{"hold ~\\.kube", accessHold},
		{"protect the created file", accessSecure},
		{"remove the dedicated file", accessRemove},
	} {
		if !handleAccessIsSafe(tc.mask) {
			t.Errorf("%s: %#x is not within the rights a handle may carry (%#x)", tc.name, tc.mask, uint32(handleRightsAllowed))
		}
		if tc.mask&(fileReadData|fileWriteData|fileAppendData|fileReadEA|fileWriteEA|fileExecute|fileDeleteChild|fileWriteAttributes|rightWriteOwner|maskGenericRead|maskGenericWrite|maskGenericExecute|maskGenericAll|maskMaximumAllowed) != 0 {
			t.Errorf("%s: %#x holds a data, generic or maximum-allowed right", tc.name, tc.mask)
		}
	}
	// The judge itself only reads attributes and the security descriptor.
	if accessJudge != rightReadControl|fileReadAttributes {
		t.Errorf("accessJudge = %#x, want READ_CONTROL | FILE_READ_ATTRIBUTES", accessJudge)
	}
	for _, tc := range []struct {
		name string
		mask uint32
	}{
		{"GENERIC_READ", maskGenericRead},
		{"GENERIC_ALL", maskGenericAll},
		{"MAXIMUM_ALLOWED", maskMaximumAllowed},
		{"FILE_GENERIC_READ", fileGenericRead},
		{"FILE_READ_DATA", fileReadData},
		{"FILE_WRITE_DATA", fileWriteData},
		{"FILE_APPEND_DATA", fileAppendData},
		{"FILE_ALL_ACCESS", fileAllAccess},
		{"WRITE_OWNER", rightWriteOwner},
		{"READ_CONTROL | FILE_READ_DATA", rightReadControl | fileReadData},
	} {
		if handleAccessIsSafe(tc.mask) {
			t.Errorf("handleAccessIsSafe(%s = %#x) = true, want false", tc.name, tc.mask)
		}
	}
	for _, mask := range []uint32{accessJudge, rightDelete, rightWriteDAC, rightSynchronize, 0} {
		if !handleAccessIsSafe(mask) {
			t.Errorf("handleAccessIsSafe(%#x) = false, want true", mask)
		}
	}
}

// A link is never followed (FILE_FLAG_OPEN_REPARSE_POINT on every open); a directory needs the
// backup semantics flag and a file never gets it. ~\.kube is held without sharing delete, so it
// cannot be renamed or removed from the judgement to the end of the operation (the effect of
// that on the tool is not verified on Windows); every other open lets a holder go on.
func TestOpenFlagsAndShareModes(t *testing.T) {
	if got, want := openFlagsFor(false), fileFlagOpenReparsePoint; got != want {
		t.Errorf("openFlagsFor(file) = %#x, want %#x", got, want)
	}
	if got, want := openFlagsFor(true), fileFlagOpenReparsePoint|fileFlagBackupSemantics; got != want {
		t.Errorf("openFlagsFor(directory) = %#x, want %#x", got, want)
	}
	if shareHold&fileShareDelete != 0 || shareHold&(fileShareRead|fileShareWrite) != fileShareRead|fileShareWrite {
		t.Errorf("shareHold = %#x, want read and write sharing without delete", shareHold)
	}
	if shareJudge != fileShareRead|fileShareWrite|fileShareDelete {
		t.Errorf("shareJudge = %#x, want read, write and delete sharing", shareJudge)
	}
}
