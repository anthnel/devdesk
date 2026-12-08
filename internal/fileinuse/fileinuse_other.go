//go:build !windows

package fileinuse

// probe proves nothing off Windows: no unlink fails there for want of a share mode (a file another program holds open
// is deleted all the same), so there is nothing to prove.
func probe(string) bool { return false }
