package kind

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Helpers of the tests of the pure ACL judge (OC-87c, DEVDESK-983). They build facts from SDDL
// strings, the notation of the measurement (docs/measurements/2026-12-02-cluster-windows.md,
// section 2), so a case reads like what Windows reported. No test of this family touches the file
// system or Windows: the judge is pure and runs on every platform.

const (
	// testUser and testOther are placeholders for the SID of the user and of someone else: the
	// measured SID is the machine's own and is never written here.
	testUser  sid = "S-1-5-21-1111111111-2222222222-3333333333-1001"
	testOther sid = "S-1-5-21-1111111111-2222222222-3333333333-1002"
	// testLogon is a logon-session SID (S-1-5-5-X-Y), which an ACL may name for the session.
	testLogon sid = "S-1-5-5-0-123456"
)

// The measured DACLs, with {user} standing for the SID of the user (OC-87a, section 2).
const (
	// measuredKubeDir is ~\.kube as measured: three inherited entries, FullControl, for SYSTEM,
	// Administrators and the user, container and object inherit.
	measuredKubeDir = "D:(A;OICIID;FA;;;SY)(A;OICIID;FA;;;BA)(A;OICIID;FA;;;{user})"
	// measuredFile is the kubeconfig the tool created, and the residue it keeps: the same three
	// principals, FullControl, inherited only, DACL not protected.
	measuredFile = "D:(A;ID;FA;;;SY)(A;ID;FA;;;BA)(A;ID;FA;;;{user})"
	// measuredResidueSize and measuredKubeconfigSize are the lengths measured for the residue and
	// for a kubeconfig of a cluster that is up.
	measuredResidueSize    int64 = 28
	measuredKubeconfigSize int64 = 5628
)

var sddlSIDs = map[string]sid{
	"SY": sidSystem, "BA": sidAdministrators, "BU": sidUsers, "WD": sidEveryone, "AU": sidAuthenticatedUsers,
	"IU": sidInteractive, "CO": sidCreatorOwner, "CG": sidCreatorGroup, "OW": sidOwnerRights, "AC": sidAllAppPackages,
}

var sddlRights = map[string]uint32{
	"FA": fileAllAccess, "FR": fileGenericRead, "FW": fileGenericWrite, "FX": fileGenericExecute,
	"GA": maskGenericAll, "GR": maskGenericRead, "GW": maskGenericWrite, "GX": maskGenericExecute,
	"SD": rightDelete, "RC": rightReadControl, "WD": rightWriteDAC, "WO": rightWriteOwner,
	// LC is the directory-service "list children" bit, 0x4: on a file object it is FILE_APPEND_DATA,
	// FILE_ADD_SUBDIRECTORY on a folder. Windows prints it for the stock entry of C:\.
	"LC": fileAppendData,
}

// acesOf reads the entries of an SDDL DACL: "D:" and its flags are skipped, then each
// "(type;flags;rights;;;sid)". The types A and D are the plain ones; any other (OA, XA...) is read
// with Known false. {user} is the SID of testUser, {other} the one of testOther.
func acesOf(t testing.TB, sddl string) []aceEntry {
	t.Helper()
	sddl = strings.NewReplacer("{user}", string(testUser), "{other}", string(testOther), "{logon}", string(testLogon)).Replace(sddl)
	if i := strings.Index(sddl, "("); i >= 0 {
		sddl = sddl[i:]
	} else {
		return nil
	}
	var out []aceEntry
	for _, part := range strings.Split(strings.TrimSuffix(strings.TrimPrefix(sddl, "("), ")"), ")(") {
		fields := strings.Split(part, ";")
		if len(fields) != 6 {
			t.Fatalf("bad ACE %q: want 6 fields", part)
		}
		e := aceEntry{Known: fields[0] == "A" || fields[0] == "D", Allow: !strings.HasPrefix(fields[0], "D")}
		for i := 0; i+2 <= len(fields[1]); i += 2 {
			switch flag := fields[1][i : i+2]; flag {
			case "OI", "CI":
				e.Inherits = true
			case "IO":
				e.InheritOnly = true
			case "ID", "NP":
			default:
				t.Fatalf("bad ACE flag %q in %q", flag, part)
			}
		}
		e.Mask = rightsOf(t, fields[2])
		if id, ok := sddlSIDs[fields[5]]; ok {
			e.SID = id
		} else if strings.HasPrefix(fields[5], "S-1-") {
			e.SID = sid(fields[5])
		} else {
			t.Fatalf("bad SID %q in %q", fields[5], part)
		}
		out = append(out, e)
	}
	return out
}

func rightsOf(t testing.TB, s string) uint32 {
	t.Helper()
	if hex, ok := strings.CutPrefix(s, "0x"); ok {
		v, err := strconv.ParseUint(hex, 16, 32)
		if err != nil {
			t.Fatalf("bad rights %q: %v", s, err)
		}
		return uint32(v)
	}
	var mask uint32
	for i := 0; i+2 <= len(s); i += 2 {
		bits, ok := sddlRights[s[i:i+2]]
		if !ok {
			t.Fatalf("bad rights %q", s)
		}
		mask |= bits
	}
	return mask
}

// fileFacts is a dedicated kubeconfig as the tool leaves it: a disk file of the user with one
// name on a volume that keeps ACLs, with the DACL of sddl.
func fileFacts(t testing.TB, size int64, sddl string) securityFacts {
	t.Helper()
	return securityFacts{
		Owner: testUser, DACLPresent: true, ACEs: acesOf(t, sddl), DiskFile: true, Links: 1, Size: size,
		PersistentACLs: true,
	}
}

// dirFacts is a directory of the user on a volume that keeps ACLs, with the DACL of sddl.
func dirFacts(t testing.TB, sddl string) securityFacts {
	t.Helper()
	return securityFacts{
		Owner: testUser, DACLPresent: true, ACEs: acesOf(t, sddl), DiskFile: true, Directory: true, Links: 1,
		PersistentACLs: true,
	}
}

// ancestorFacts is a parent of the profile as a stock system has it: owned by TrustedInstaller.
func ancestorFacts(t testing.TB, sddl string) securityFacts {
	t.Helper()
	f := dirFacts(t, sddl)
	f.Owner = sidTrustedInstaller
	return f
}

// plus returns f with the entries of sddl added; f is not changed.
func (f securityFacts) plus(t testing.TB, sddl string) securityFacts {
	t.Helper()
	f.ACEs = append(slices.Clone(f.ACEs), acesOf(t, sddl)...)
	return f
}

// mutated returns f after mut; f is not changed.
func (f securityFacts) mutated(mut func(*securityFacts)) securityFacts {
	f.ACEs = slices.Clone(f.ACEs)
	mut(&f)
	return f
}

// assertFixedReason fails when a reason is not one of the fixed phrases or holds anything of the
// machine: a SID, a path, a name.
func assertFixedReason(t testing.TB, reason string) {
	t.Helper()
	if !slices.Contains(aclReasons, reason) {
		t.Errorf("reason %q is not one of the fixed reasons", reason)
	}
	for _, leak := range []string{"S-1-", string(testUser), string(testOther), `\`, "/", "Users"} {
		if strings.Contains(reason, leak) {
			t.Errorf("reason %q holds %q: a reason names no SID, path or name", reason, leak)
		}
	}
}

// ownerLabels is every label ownerLabel may write.
var ownerLabels = []string{"user", "SYSTEM", "TrustedInstaller", "Administrators", "Users", "Everyone", "Authenticated Users", "unread", "other"}

// splitRefusalCause reads the cause a refusal of the Windows layer keeps for the log (refusalCause)
// and fails the test when parseRefusalCause finds anything but fixed phrases in it.
func splitRefusalCause(t testing.TB, cause string) (object, reason string) {
	t.Helper()
	object, reason, problem := parseRefusalCause(cause)
	if problem != "" {
		t.Fatalf("cause %q: %s", cause, problem)
	}
	return object, reason
}

// parseRefusalCause reads a fixed object category, ": ", a reason of aclReasons and, for a refused
// owner only, " (owner: <label>)" with a label of ownerLabels. problem is "" when the cause is that and
// holds no SID, path or name; it says what is wrong otherwise.
func parseRefusalCause(cause string) (object, reason, problem string) {
	for _, leak := range []string{"S-1-", string(testUser), string(testOther), `\`, "/"} {
		if strings.Contains(cause, leak) {
			return "", "", "it holds " + leak + ": a cause names no SID, path or name"
		}
	}
	object, reason, found := strings.Cut(cause, ": ")
	if !found || !isRefusalObject(object) {
		return "", "", "it does not start with a fixed object category"
	}
	if head, label, owned := strings.Cut(reason, " (owner: "); owned {
		label, closed := strings.CutSuffix(label, ")")
		if !closed || head != reasonOwner || !slices.Contains(ownerLabels, label) {
			return "", "", "its owner part is not a fixed label of an owner refusal"
		}
		reason = head
	}
	if !slices.Contains(aclReasons, reason) {
		return "", "", "its reason is not one of the fixed reasons"
	}
	return object, reason, ""
}

// isRefusalObject reports one of the fixed object categories of refusalCause.
func isRefusalObject(object string) bool {
	switch object {
	case objectProfile, objectKubeDir, objectFile:
		return true
	}
	rank, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(object, "ancestor "), " from the root"))
	return err == nil && rank >= 0 && object == objectAncestor(rank)
}
