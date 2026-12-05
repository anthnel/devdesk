//go:build !linux

package gitrepo

import (
	"errors"
	"os/exec"
)

// attachTTY has no implementation off Linux: the pager trap is skipped there with a
// written reason (unsupportedOn).
func attachTTY(*exec.Cmd) (func(), error) {
	return nil, errors.New("no pseudo-terminal helper on this platform")
}
