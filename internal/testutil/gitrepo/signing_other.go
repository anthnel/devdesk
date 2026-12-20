//go:build !unix

package gitrepo

import "os/exec"

// detach does nothing where there is no session to make: the signing helpers skip there (requireProgram).
func detach(*exec.Cmd) {}
