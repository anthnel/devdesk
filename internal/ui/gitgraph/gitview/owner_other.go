//go:build !unix

package gitview

// ownedByAnotherUser is false where the owner of a folder is not read: the view then says that
// it cannot read the repository, with the fixed phrase of an ErrWrongRepository (git does not
// find a repository there), and does not name the check.
func ownedByAnotherUser(string) bool { return false }
