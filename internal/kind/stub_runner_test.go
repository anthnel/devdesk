//go:build unix

package kind

import (
	"context"
	"testing"
)

// OC-59b2 (DEVDESK-970), plan D55: what fakecli cannot do (write or replace a file while the tool
// "runs", look at the machine at the moment of the call) is done through the internal seam
// `runner`, the same one the runner tests use. A stubRunner replaces it for the test; it never
// starts a process, so guard G1 is not involved, and it is global like the seam: no t.Parallel.

// stubRunner is a toolRunner that calls fn instead of starting the tool, and journals the calls.
type stubRunner struct {
	fn    func(ctx context.Context, env []string, inv invocation) (outcome, error)
	calls []invocation
	envs  [][]string
}

func (s *stubRunner) LookPath() (string, error) { return "/stub/kind", nil }

func (s *stubRunner) Run(ctx context.Context, env []string, inv invocation) (outcome, error) {
	s.calls = append(s.calls, inv)
	s.envs = append(s.envs, env)
	if s.fn == nil {
		return outcome{}, nil
	}
	return s.fn(ctx, env, inv)
}

// useRunner swaps the runner for the duration of the test.
func useRunner(t testing.TB, r toolRunner) {
	t.Helper()
	previous := runner
	runner = r
	t.Cleanup(func() { runner = previous })
}
