//go:build !linux

package gitexec

import "testing"

// supervise is only used by the terminal test, which needs the Linux pseudo-terminal.
func supervise(t *testing.T, _ string) { t.Helper() }
