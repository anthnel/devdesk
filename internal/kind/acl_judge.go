package kind

import (
	"strconv"
	"strings"

	"github.com/anthnel/devdesk/internal/cluster"
)

// The pure half of the Windows file layer (OC-87c, DEVDESK-983): it judges the dedicated kubeconfig,
// the directory it lives in and every parent of that directory from facts the thin Windows reader
// (kubeconfig_windows.go, build tag windows) fills in by handle, with the equivalent of the unix
// rules: a private file of the user, one name, in a directory only trusted principals can use,
// under parents only trusted principals can replace. Nothing here reads the machine, so the rules
// run in the Linux CI. Every judge fails closed: a fact that was not read is a fact that refuses.

// sid is a security identifier in its string form, "S-1-5-18".
type sid string

// Well-known identifiers the judge names (measured on Windows in OC-87a, section 2, and the
// documented well-known SIDs).
const (
	sidEveryone           sid = "S-1-1-0"
	sidInteractive        sid = "S-1-5-4"
	sidAuthenticatedUsers sid = "S-1-5-11"
	sidSystem             sid = "S-1-5-18"
	sidAdministrators     sid = "S-1-5-32-544"
	sidUsers              sid = "S-1-5-32-545"
	sidTrustedInstaller   sid = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"
	sidAllAppPackages     sid = "S-1-15-2-1"
	sidCreatorOwner       sid = "S-1-3-0"
	sidCreatorGroup       sid = "S-1-3-1"
	sidOwnerRights        sid = "S-1-3-4"
)

// Access mask bits (winnt.h).
const (
	fileReadData        uint32 = 0x0001 // FILE_LIST_DIRECTORY
	fileWriteData       uint32 = 0x0002 // FILE_ADD_FILE
	fileAppendData      uint32 = 0x0004 // FILE_ADD_SUBDIRECTORY
	fileReadEA          uint32 = 0x0008
	fileWriteEA         uint32 = 0x0010
	fileExecute         uint32 = 0x0020 // FILE_TRAVERSE
	fileDeleteChild     uint32 = 0x0040
	fileReadAttributes  uint32 = 0x0080
	fileWriteAttributes uint32 = 0x0100

	rightDelete      uint32 = 0x00010000
	rightReadControl uint32 = 0x00020000
	rightWriteDAC    uint32 = 0x00040000
	rightWriteOwner  uint32 = 0x00080000
	rightSynchronize uint32 = 0x00100000

	maskMaximumAllowed uint32 = 0x02000000
	maskGenericAll     uint32 = 0x10000000
	maskGenericExecute uint32 = 0x20000000
	maskGenericWrite   uint32 = 0x40000000
	maskGenericRead    uint32 = 0x80000000

	// FILE_ALL_ACCESS and the FILE_GENERIC_MAPPING of a file object.
	fileAllAccess      uint32 = 0x001F01FF
	fileGenericRead    uint32 = 0x00120089
	fileGenericWrite   uint32 = 0x00120116
	fileGenericExecute uint32 = 0x001200A0
)

// The access a handle may carry and the way it is opened (guard N-W1: a handle of the file layer
// never holds a right to the data of the file, and never a generic or maximum-allowed right).
const (
	// handleRightsAllowed is the whole of what any handle of the file layer may ask for.
	handleRightsAllowed = rightReadControl | fileReadAttributes | rightWriteDAC | rightDelete | rightSynchronize

	accessJudge  = rightReadControl | fileReadAttributes                 // judge an object
	accessHold   = rightReadControl | fileReadAttributes                 // keep ~\.kube open from the judgement to the end
	accessSecure = rightReadControl | fileReadAttributes | rightWriteDAC // secureCreated
	accessRemove = rightDelete | fileReadAttributes | rightReadControl   // removeDedicated

	fileShareRead   uint32 = 0x1
	fileShareWrite  uint32 = 0x2
	fileShareDelete uint32 = 0x4

	// shareJudge lets any holder go on; shareHold is what the held ~\.kube grants: no delete, so
	// the directory cannot be renamed or removed while DevDesk holds it.
	shareJudge = fileShareRead | fileShareWrite | fileShareDelete
	shareHold  = fileShareRead | fileShareWrite

	fileFlagOpenReparsePoint uint32 = 0x00200000
	fileFlagBackupSemantics  uint32 = 0x02000000
)

// handleAccessIsSafe reports whether mask asks for nothing but the rights of handleRightsAllowed.
func handleAccessIsSafe(mask uint32) bool { return mask&^handleRightsAllowed == 0 }

// openFlagsFor is the flags word of CreateFile: a link is never followed, and the backup
// semantics flag, which a directory needs, is set for a directory only.
func openFlagsFor(directory bool) uint32 {
	if directory {
		return fileFlagOpenReparsePoint | fileFlagBackupSemantics
	}
	return fileFlagOpenReparsePoint
}

// aceEntry is one access control entry as the judge needs it.
type aceEntry struct {
	Allow       bool // ACCESS_ALLOWED_ACE_TYPE; false for ACCESS_DENIED_ACE_TYPE
	Known       bool // one of the two plain types; any other (object, callback, conditional) is false
	InheritOnly bool // INHERIT_ONLY_ACE: does not apply to the object itself
	Inherits    bool // OBJECT_INHERIT_ACE or CONTAINER_INHERIT_ACE: reaches what is created inside
	Mask        uint32
	SID         sid
}

// securityFacts is what the file layer reads of one object, by handle, never by path.
type securityFacts struct {
	Owner          sid  // "" when it could not be read
	DACLPresent    bool // false for a NULL DACL (everyone), whether the DACL is not present or present with no pointer
	Protected      bool // SE_DACL_PROTECTED
	ACEs           []aceEntry
	Directory      bool
	Reparse        bool   // FILE_ATTRIBUTE_REPARSE_POINT: a link, a junction, a cloud placeholder
	DiskFile       bool   // GetFileType == FILE_TYPE_DISK
	Links          uint32 // NumberOfLinks, 0 when not read
	Size           int64
	PersistentACLs bool // the volume keeps ACLs (FILE_PERSISTENT_ACLS): false on FAT
	Remote         bool // the final path is \\?\UNC\...: a network share
}

// sidSet is a list of identifiers.
type sidSet []sid

// Has reports whether s holds x.
func (s sidSet) Has(x sid) bool {
	for _, have := range s {
		if have == x {
			return true
		}
	}
	return false
}

// trust is who the judge accepts. It depends on the user alone: not on the elevation of the process
// nor on the default owner of its token, so the same file is judged the same way elevated or not.
type trust struct {
	User       sid
	Owners     sidSet // User and BUILTIN\Administrators
	Trusted    sidSet // User, SYSTEM and BUILTIN\Administrators
	HomeOwners sidSet // Owners plus SYSTEM, who owns the profile the User Profile Service made
	Ancestors  sidSet // Trusted plus NT SERVICE\TrustedInstaller, who owns C:\ and C:\Users on a stock system
}

// newTrust builds the trust of a user.
func newTrust(user sid) trust {
	// An empty user (a token that could not be read) is left out of every set, so an object whose
	// owner or entry could not be read, which is also "", is never taken for the user's.
	owners, trusted := sidSet{sidAdministrators}, sidSet{sidSystem, sidAdministrators}
	if user != "" {
		owners, trusted = append(sidSet{user}, owners...), append(sidSet{user}, trusted...)
	}
	return trust{
		User:       user,
		Owners:     owners,
		Trusted:    trusted,
		HomeOwners: append(append(sidSet{}, owners...), sidSystem),
		Ancestors:  append(append(sidSet{}, trusted...), sidTrustedInstaller),
	}
}

// The reasons of a refusal. They go to the log only, are fixed phrases and never hold a SID, a
// path or a name.
const (
	reasonNotRegular     = "the dedicated kubeconfig is not a regular disk file"
	reasonNotDirectory   = "the directory of the kubeconfig is not a directory"
	reasonReparse        = "the object is a reparse point"
	reasonLinks          = "the dedicated kubeconfig has another name"
	reasonOwner          = "the object belongs to a principal that is not trusted"
	reasonNullDACL       = "the object has no access list, so everyone can use it"
	reasonForeignAccess  = "the access list grants access to a principal that is not trusted"
	reasonForeignInherit = "the access list reaches what is created inside for a principal that is not trusted"
	reasonUnknownACE     = "the access list holds an entry that cannot be judged"
	reasonNoACLs         = "the volume does not keep access lists"
	reasonRemote         = "the object is on a network share"
	reasonReplaceable    = "a parent of the kubeconfig directory can be replaced by a principal that is not trusted"
	reasonProfilePath    = "the profile path is not a path on a local drive"
	reasonFinalPath      = "the object is not where its path says"
	reasonSystemAccount  = "the process runs as a system account"
)

// The objects a refusal names in the log (DEVDESK-983): a fixed category, never a path. A parent of
// the profile is named by its rank from the root of the volume (0 is the root, `C:\`), which tells
// the depth of the profile and nothing of its name.
const (
	objectProfile = "profile"
	objectKubeDir = "kube directory"
	objectFile    = "file"
)

// objectAncestor names the parent of the profile at rank from the root of the volume.
func objectAncestor(rank int) string { return "ancestor " + strconv.Itoa(rank) + " from the root" }

// ownerLabel names the owner of a refused object for the log: the user, a well-known principal by
// its English name, "unread" for an owner that could not be read, "other" for anything else. A SID
// is never written: an unknown one could name a person.
func ownerLabel(owner sid, t trust) string {
	if owner == "" {
		return "unread"
	}
	if owner == t.User {
		return "user"
	}
	switch owner {
	case sidSystem:
		return "SYSTEM"
	case sidTrustedInstaller:
		return "TrustedInstaller"
	case sidAdministrators:
		return "Administrators"
	case sidUsers:
		return "Users"
	case sidEveryone:
		return "Everyone"
	case sidAuthenticatedUsers:
		return "Authenticated Users"
	}
	return "other"
}

// refusalCause is the cause a refusal of the Windows layer keeps for the log: the object, the fixed
// reason and, for a refused owner, its label. Every part is a fixed phrase.
func refusalCause(object, reason string, owner sid, t trust) string {
	cause := object + ": " + reason
	if reason == reasonOwner {
		cause += " (owner: " + ownerLabel(owner, t) + ")"
	}
	return cause
}

// unsafeObject is the ClassKubeconfigUnsafe refusal of an object: Error() and the sentence are the
// fixed ones of the class, the cause (refusalCause) reaches the log only.
func unsafeObject(object, reason string, owner sid, t trust) error {
	return unsafeFile(refusalCause(object, reason, owner, t))
}

// aclReasons is every reason the judges and the path rules may give.
var aclReasons = []string{
	reasonNotRegular, reasonNotDirectory, reasonReparse, reasonLinks, reasonOwner, reasonNullDACL,
	reasonForeignAccess, reasonForeignInherit, reasonUnknownACE, reasonNoACLs, reasonRemote,
	reasonReplaceable, reasonProfilePath, reasonFinalPath, reasonSystemAccount,
	reasonNotProtected, reasonNoUserAccess, reasonNotProtectable, reasonNotAsSet,
}

// volumeRefusal is what holds for every object the judges look at: a volume that keeps ACLs, a
// disk object that is not on a network share and not a reparse point (a link, a junction, a cloud
// placeholder). A reparse point is refused here even though the object is opened without following
// it: what it stands for is not what was judged.
func volumeRefusal(f securityFacts) string {
	switch {
	case !f.PersistentACLs:
		return reasonNoACLs
	case f.Remote:
		return reasonRemote
	case f.Reparse:
		return reasonReparse
	}
	return ""
}

// unreadableACE reports an entry of a type the judge does not know (object, callback, compound):
// it cannot be judged, so it refuses, inherit-only or not.
func unreadableACE(aces []aceEntry) bool {
	for _, e := range aces {
		if !e.Known {
			return true
		}
	}
	return false
}

// judgeDedicated judges the dedicated kubeconfig: fileResidue (at most residueMaxBytes) or
// fileCredentials (more) for a private file of the user, fileUnsafe with a reason for anything else.
// The reason is "" when the state is not fileUnsafe. "Private" is: a disk file with one name, owned
// by the user or by Administrators (whether the process is elevated or not), with a DACL whose
// every allow entry that applies to the file names the user, SYSTEM or Administrators, whatever its
// mask. A deny entry removes access and never refuses; an inherit-only entry does not apply. What
// the tool leaves, the DACL inherited from the profile, passes. The size alone tells the residue
// from a kubeconfig that holds credentials: the file is never read.
func judgeDedicated(f securityFacts, t trust) (fileState, string) {
	switch {
	case !f.PersistentACLs:
		return fileUnsafe, reasonNoACLs
	case f.Remote:
		return fileUnsafe, reasonRemote
	case f.Reparse:
		return fileUnsafe, reasonReparse
	case f.Directory || !f.DiskFile:
		return fileUnsafe, reasonNotRegular
	case f.Links != 1: // a count that was not read (0) is no proof
		return fileUnsafe, reasonLinks
	case !t.Owners.Has(f.Owner):
		return fileUnsafe, reasonOwner
	case !f.DACLPresent:
		return fileUnsafe, reasonNullDACL
	case unreadableACE(f.ACEs):
		return fileUnsafe, reasonUnknownACE
	}
	for _, e := range f.ACEs {
		if e.Allow && !e.InheritOnly && !t.Trusted.Has(e.SID) {
			return fileUnsafe, reasonForeignAccess
		}
	}
	if f.Size > residueMaxBytes {
		return fileCredentials, ""
	}
	return fileResidue, ""
}

// judgeDir judges a directory DevDesk relies on: what holds for the dedicated file, plus the
// entries that reach what is created inside (object or container inherit, inherit-only ones
// included) may name only a trusted principal or CREATOR OWNER. A file the tool writes there
// inherits them before secureCreated protects it, so an inheritable entry for another principal
// would let it read the key in the meantime. CREATOR OWNER (S-1-3-0) is replaced at inheritance
// by the creator; that is safe ONLY because no principal that is not trusted can create in the
// directory (an entry that applies to it names a trusted principal, or, on the profile alone, grants
// nothing but profileToleratedRights, which creates nothing): the admission of CREATOR OWNER depends
// on that rule and on nothing else. It is admitted for the inheritable entry alone (as a literal SID
// on the directory it grants nothing and is refused). CREATOR GROUP and OWNER RIGHTS are refused
// (OWNER RIGHTS is a false refusal, documented).
//
// owners is who may own the directory; tolerated is what an entry that applies to the directory
// itself (not inheritable) may grant a principal that is not trusted once its generic bits are
// mapped: 0 for ~\.kube, where no such entry passes.
func judgeDir(f securityFacts, t trust, owners sidSet, tolerated uint32) (bool, string) {
	if reason := volumeRefusal(f); reason != "" {
		return false, reason
	}
	switch {
	case !f.Directory || !f.DiskFile:
		return false, reasonNotDirectory
	case !owners.Has(f.Owner):
		return false, reasonOwner
	case !f.DACLPresent:
		return false, reasonNullDACL
	case unreadableACE(f.ACEs):
		return false, reasonUnknownACE
	}
	for _, e := range f.ACEs {
		if !e.Allow || t.Trusted.Has(e.SID) {
			continue
		}
		switch {
		case e.Inherits && e.SID != sidCreatorOwner:
			return false, reasonForeignInherit
		case e.InheritOnly: // CREATOR OWNER for what is created inside: does not apply to the directory
		case tolerated == 0 || mapGeneric(e.Mask)&^tolerated != 0:
			return false, reasonForeignAccess
		}
	}
	return true, ""
}

// judgeKubeDir judges ~\.kube: a directory of the user or Administrators that only trusted principals
// can use, whose inheritable entries reach nothing but trusted principals (see judgeDir).
func judgeKubeDir(f securityFacts, t trust) (ok bool, reason string) {
	return judgeDir(f, t, t.Owners, 0)
}

// profileToleratedRights is what an entry that applies to the profile itself may grant a principal
// that is not trusted: traverse the folder, read its attributes, wait on its handle. A stock Windows
// 11 profile grants exactly SYNCHRONIZE and FILE_TRAVERSE to an AppContainer capability (DEVDESK-983).
// None of these lets anyone create, rename, delete or replace ~\.kube, change the profile's DACL or
// owner, or list its content; and traverse is granted to everyone anyway by the privilege to bypass
// traverse checking. Reading the folder (FILE_LIST_DIRECTORY), its extended attributes or its
// security descriptor is not tolerated (a refusal that may prove false, written down).
const profileToleratedRights = rightSynchronize | fileExecute | fileReadAttributes

// judgeHome judges the profile directory almost as strictly as ~\.kube, since DevDesk may have to
// create .kube in it and whoever can create a folder there could put their own .kube first. Two
// things differ, both seen on a stock Windows 11 profile (DEVDESK-983): SYSTEM may own it (the User
// Profile Service, which runs as SYSTEM, creates it; SYSTEM is trusted and already holds every right
// on it, so owning it gives SYSTEM nothing more and nobody else anything), and an entry that applies
// to the profile alone may grant a principal that is not trusted profileToleratedRights and nothing
// else. TrustedInstaller owns a parent only; an inheritable entry for a principal that is not trusted
// is still refused, whatever it grants.
func judgeHome(f securityFacts, t trust) (ok bool, reason string) {
	return judgeDir(f, t, t.HomeOwners, profileToleratedRights)
}

// rightsToReplace are the rights that let a principal replace the next component of a path once
// the generic bits are mapped: delete or take over the folder (DELETE, WRITE_DAC, WRITE_OWNER),
// delete what is in it (FILE_DELETE_CHILD), add a file (FILE_ADD_FILE: the conservative choice, a
// stock C:\ gives Authenticated Users only an inherit-only Modify, which does not apply to it) and
// MAXIMUM_ALLOWED, which is not a right but a request for whatever is granted. FILE_ADD_SUBDIRECTORY
// is not here: Authenticated Users have it on C:\ on a stock system, and a sibling folder does not
// change the path.
const rightsToReplace = rightDelete | rightWriteDAC | rightWriteOwner | fileDeleteChild | fileWriteData | maskMaximumAllowed

// judgeAncestor judges a parent of the profile (C:\Users, C:\): nobody but a trusted principal may
// hold a right that replaces the next component. It is the StrictModes rule transposed. The owner
// is a trusted principal or NT SERVICE\TrustedInstaller (who owns C:\ and C:\Users on a stock
// system). A parent that is a reparse point (a redirected profile, OneDrive) is refused in this
// version. An entry that applies to the parent (not inherit-only) for a principal that is not
// trusted, whose mask once mapped holds one of rightsToReplace, refuses; a deny entry never does,
// and read and execute rights are never a refusal.
func judgeAncestor(f securityFacts, t trust) (ok bool, reason string) {
	if reason := volumeRefusal(f); reason != "" {
		return false, reason
	}
	switch {
	case !f.Directory || !f.DiskFile:
		return false, reasonNotDirectory
	case !t.Ancestors.Has(f.Owner):
		return false, reasonOwner
	case !f.DACLPresent:
		return false, reasonNullDACL
	case unreadableACE(f.ACEs):
		return false, reasonUnknownACE
	}
	for _, e := range f.ACEs {
		if e.Allow && !e.InheritOnly && !t.Ancestors.Has(e.SID) && mapGeneric(e.Mask)&rightsToReplace != 0 {
			return false, reasonReplaceable
		}
	}
	return true, ""
}

// mapGeneric maps the generic bits of an access mask to the specific and standard rights of a file
// object (FILE_GENERIC_MAPPING) and clears them; the other bits are kept.
func mapGeneric(mask uint32) uint32 {
	out := mask &^ (maskGenericRead | maskGenericWrite | maskGenericExecute | maskGenericAll)
	if mask&maskGenericRead != 0 {
		out |= fileGenericRead
	}
	if mask&maskGenericWrite != 0 {
		out |= fileGenericWrite
	}
	if mask&maskGenericExecute != 0 {
		out |= fileGenericExecute
	}
	if mask&maskGenericAll != 0 {
		out |= fileAllAccess
	}
	return out
}

// checkProfilePath refuses, before any input or output, a profile path that is not a plain path on
// a local drive: a device or extended-length prefix, a UNC path or anything but `X:\...` (opening
// without following a link protects the last component only, so what the path names must be plain
// before anything is opened). Forward slashes, empty, `.` and `..` components, a colon after the
// drive (an alternate data stream), a wildcard, a control character and a trailing backslash are
// refused; any other character, non-ASCII included, is a name.
func checkProfilePath(p string) (ok bool, reason string) {
	if len(p) < 3 || !isASCIILetter(p[0]) || p[1] != ':' || p[2] != '\\' {
		return false, reasonProfilePath
	}
	rest := p[3:]
	if rest == "" {
		return true, "" // the root of a drive
	}
	if strings.HasSuffix(rest, `\`) {
		return false, reasonProfilePath
	}
	for _, c := range []byte(rest) {
		if c < 0x20 || strings.IndexByte(`/:<>"|?*`, c) >= 0 {
			return false, reasonProfilePath
		}
	}
	for part := range strings.SplitSeq(rest, `\`) {
		if part == "" || part == "." || part == ".." {
			return false, reasonProfilePath
		}
	}
	return true, ""
}

func isASCIILetter(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

// extendedPrefix is how GetFinalPathNameByHandle (VOLUME_NAME_DOS) spells a path on a drive;
// extendedUNC is its spelling of a network share.
const (
	extendedPrefix = `\\?\`
	extendedUNC    = `\\?\UNC\`
)

// finalPathMatches compares the path of an object as the handle reports it (GetFinalPathNameByHandle,
// VOLUME_NAME_DOS, "\\?\C:\...") with the path that was asked for: only a difference of ASCII case
// is tolerated (an 8.3 name, a junction or a redirection is not), and a `\\?\UNC\` answer is a
// network share.
func finalPathMatches(expected, final string) (ok bool, reason string) {
	if isNetworkPath(final) {
		return false, reasonRemote
	}
	got, found := strings.CutPrefix(final, extendedPrefix)
	if !found || !asciiEqualFold(got, expected) {
		return false, reasonFinalPath
	}
	return true, ""
}

// isNetworkPath reports a final path spelled as a network share (`\\?\UNC\...`).
func isNetworkPath(final string) bool {
	return len(final) >= len(extendedUNC) && asciiEqualFold(final[:len(extendedUNC)], extendedUNC)
}

// asciiEqualFold compares two strings without regard to the case of ASCII letters and of nothing
// else: a byte of 0x80 or more must be identical (the Kelvin sign is not a K).
func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range len(a) {
		x, y := a[i], b[i]
		if isASCIILetter(x) && isASCIILetter(y) {
			x, y = x|0x20, y|0x20
		}
		if x != y {
			return false
		}
	}
	return true
}

// ancestorPaths lists the parents of a profile path, nearest first, up to and including the root of
// the volume ("C:\Users\dev" gives "C:\Users", "C:\"). A path that is not `X:\...` has none: the
// caller has refused it with checkProfilePath.
func ancestorPaths(profile string) []string {
	if len(profile) < 3 || profile[1] != ':' || profile[2] != '\\' {
		return nil
	}
	root := profile[:3]
	var out []string
	for cur := profile; len(cur) > len(root); {
		parent := cur[:strings.LastIndexByte(cur, '\\')]
		if len(parent) < len(root) {
			parent = root
		}
		out = append(out, parent)
		cur = parent
	}
	return out
}

// Win32 error codes the file layer tells apart.
const (
	errorFileNotFound     uint32 = 2
	errorPathNotFound     uint32 = 3
	errorAccessDenied     uint32 = 5
	errorSharingViolation uint32 = 32
	errorDeletePending    uint32 = 303
)

// isAbsentWinError reports the codes that mean there is nothing at the path.
func isAbsentWinError(code uint32) bool {
	return code == errorFileNotFound || code == errorPathNotFound
}

// classifyWinFileError turns the Win32 error code of a failed file call into the classified failure
// the caller returns (the caller sets the operation and the name with withOperation): a sharing
// violation is cluster.ClassKubeconfigInUse; every other code is cluster.ClassUnknown, never
// success. What is kept is the code alone: no path, no SID, no localized message.
func classifyWinFileError(code uint32) error {
	class := cluster.ClassUnknown
	if code == errorSharingViolation {
		class = cluster.ClassKubeconfigInUse
	}
	return cluster.NewError(class, "", cluster.Name{}, "windows error "+strconv.FormatUint(uint64(code), 10), nil)
}
