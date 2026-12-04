package kind

import (
	"errors"
	"strings"
)

// The pure half of the private creation on Windows (OC-87d, DEVDESK-984). The descriptors DevDesk sets
// on what it creates are built here from three identifiers (the user, SYSTEM, Administrators) and
// nothing else, so the Linux CI runs them and proves that the judge of acl_judge.go accepts what
// DevDesk sets. The reader and the writer that apply them to the machine are
// kubeconfig_private_windows.go (build tag windows), which was cross-compiled and never run.
//
// "Private" on Windows is a protected DACL with one allow entry per trusted principal. It is NOT the
// unix 0600: Administrators can read the key, and so can SYSTEM. The SID of the user comes from the
// token of the process (currentTrust) and is validated here before it is put in a descriptor string,
// so nothing typed, read from a file or taken from a name can add an entry.

// errPrivateSID is the refusal of an identifier that is not the SID of one user account. It holds
// no part of the value: it goes to a log.
var errPrivateSID = errors.New("the user identifier is not the SID of one user account")

// reasonNotProtected is the reason judgeSecuredFile gives for a DACL that still inherits from its
// parent: the point of secureCreated is the protection.
const reasonNotProtected = "the access list of the object still inherits from its parent"

// reasonNoUserAccess is the reason judgeSecuredFile gives for a DACL that grants the user nothing: a
// protected list that did not name the user would lock them out of their own kubeconfig.
const reasonNoUserAccess = "the access list does not grant the user access"

// reasonNotProtectable is the reason of a failure to set the protected access list through the
// handle. The Win32 code is appended by the caller.
const reasonNotProtectable = "the access list of the kubeconfig could not be protected"

// reasonNotAsSet is the reason judgeSecuredFile gives for a DACL that is not the one DevDesk sets
// (a principal missing, an entry twice, a deny entry, a reduced mask, an extra entry).
const reasonNotAsSet = "the access list is not the one DevDesk sets"

// maxSIDParts is the number of numbers a SID string can hold after "S-1-": the identifier authority
// and at most fifteen sub-authorities.
const maxSIDParts = 16

// sidLogonSessionPrefix is the prefix of a logon-session SID (S-1-5-5-X-Y), which names a session
// and not an account.
const sidLogonSessionPrefix = "S-1-5-5-"

// notAnAccountPrefixes are the families of identifiers that are not the account of one user: every
// built-in group (S-1-5-32-*: Administrators, Users...), and the service and virtual accounts (NT
// SERVICE S-1-5-80-, the application pool and the Window Manager identities S-1-5-82- and S-1-5-83-).
var notAnAccountPrefixes = []string{
	sidLogonSessionPrefix, "S-1-5-32-", "S-1-5-80-", "S-1-5-82-", "S-1-5-83-",
}

// wellKnownSIDs are the identifiers that are not the account of one user: a list that names them
// would widen the access, repeat an entry, or name a group (Everyone, Users...). SYSTEM and
// Administrators are the two entries DevDesk adds itself, and a process that runs as SYSTEM is refused
// by currentTrust already. LOCAL SERVICE and NETWORK SERVICE are service accounts, never a user.
var wellKnownSIDs = []sid{
	sidEveryone, sidInteractive, sidAuthenticatedUsers, sidSystem, sidAdministrators, sidUsers,
	sidTrustedInstaller, sidAllAppPackages, sidCreatorOwner, sidCreatorGroup, sidOwnerRights,
	"S-1-5-19", "S-1-5-20",
}

// validUserSID reports whether s is the SID of one user account in the shape the system gives one:
// "S-1-<authority>(-<sub-authority>){1,15}", ASCII digits only, each number within 32 bits, and not
// a well-known principal, a built-in group, a service or virtual account, nor a logon session.
func validUserSID(s sid) bool {
	rest, ok := strings.CutPrefix(string(s), "S-1-")
	if !ok {
		return false
	}
	parts := strings.Split(rest, "-")
	if len(parts) < 2 || len(parts) > maxSIDParts {
		return false
	}
	for _, p := range parts {
		if !isUint32(p) {
			return false
		}
	}
	for _, prefix := range notAnAccountPrefixes {
		if strings.HasPrefix(string(s), prefix) {
			return false
		}
	}
	for _, known := range wellKnownSIDs {
		if s == known {
			return false
		}
	}
	return true
}

// isUint32 reports a non-empty string of ASCII digits that fits in 32 bits.
func isUint32(p string) bool {
	if p == "" || len(p) > 10 {
		return false
	}
	var n uint64
	for i := range len(p) {
		c := p[i]
		if c < '0' || c > '9' {
			return false
		}
		n = n*10 + uint64(c-'0')
	}
	return n <= 0xFFFFFFFF
}

// The access rights, inheritance flags and trustees of the descriptors, in SDDL. FA is FILE_ALL_ACCESS.
const (
	sddlProtected   = "D:P"
	sddlFullControl = "FA"
	sddlSystem      = "SY"
	sddlAdmins      = "BA"
	sddlInheritAll  = "OICI" // applies to the directory and to what is created in it
)

// privateSDDL is a protected DACL that allows FullControl to the user, SYSTEM and Administrators, in
// that order. flags is the inheritance flags of each entry ("" for a file).
func privateSDDL(user sid, flags string) (string, error) {
	if !validUserSID(user) {
		return "", errPrivateSID
	}
	var b strings.Builder
	b.WriteString(sddlProtected)
	for _, trustee := range []string{string(user), sddlSystem, sddlAdmins} {
		b.WriteString("(A;" + flags + ";" + sddlFullControl + ";;;" + trustee + ")")
	}
	return b.String(), nil
}

// privateDirSDDL is the descriptor ~\.kube is created with: protected, three entries that apply to the
// directory and to what is created in it, so a file the tool writes there carries those three
// principals from its first byte.
func privateDirSDDL(user sid) (string, error) { return privateSDDL(user, sddlInheritAll) }

// privateFileSDDL is the descriptor of the created file, as a string.
func privateFileSDDL(user sid) (string, error) { return privateSDDL(user, "") }

// daclSpec is the DACL DevDesk sets on the kubeconfig it makes private: protected, one allow entry
// per principal.
type daclSpec struct {
	Protected bool
	ACEs      []aceEntry
}

// privateFileDACLSpec is the DACL of the created file, as entries. A call builds a fresh value.
func privateFileDACLSpec(user sid) (daclSpec, error) {
	if !validUserSID(user) {
		return daclSpec{}, errPrivateSID
	}
	spec := daclSpec{Protected: true}
	for _, trustee := range []sid{user, sidSystem, sidAdministrators} {
		spec.ACEs = append(spec.ACEs, aceEntry{Allow: true, Known: true, Mask: fileAllAccess, SID: trustee})
	}
	return spec, nil
}

// judgeSecuredFile judges the dedicated kubeconfig read back after secureCreated: everything
// judgeDedicated requires, plus the DACL must be protected (it no longer inherits) and must be
// exactly the one DevDesk sets (privateFileDACLSpec): one allow entry for each of the three principals
// that applies to the file, with the full mask, and no other entry (so no deny entry either). A
// missing or reduced entry for the user is its own reason (reasonNoUserAccess), because a protected
// list that did not grant the user would lock them out of their own kubeconfig.
func judgeSecuredFile(f securityFacts, t trust) (ok bool, reason string) {
	if state, reason := judgeDedicated(f, t); state == fileUnsafe {
		return false, reason
	}
	if !f.Protected {
		return false, reasonNotProtected
	}
	spec, err := privateFileDACLSpec(t.User)
	if err != nil {
		return false, reasonNoUserAccess
	}
	for _, want := range spec.ACEs {
		if !hasExactlyOne(f.ACEs, want) {
			if want.SID == t.User {
				return false, reasonNoUserAccess
			}
			return false, reasonNotAsSet
		}
	}
	if len(f.ACEs) != len(spec.ACEs) {
		return false, reasonNotAsSet
	}
	return true, ""
}

// hasExactlyOne reports that aces holds one entry for want.SID and that it is want: an allow entry
// that applies to the file and holds at least the mask asked for.
func hasExactlyOne(aces []aceEntry, want aceEntry) bool {
	var found *aceEntry
	for i := range aces {
		if aces[i].SID != want.SID {
			continue
		}
		if found != nil {
			return false
		}
		found = &aces[i]
	}
	return found != nil && found.Known && found.Allow == want.Allow && !found.InheritOnly && found.Mask&want.Mask == want.Mask
}
