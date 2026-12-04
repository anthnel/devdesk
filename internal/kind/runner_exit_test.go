package kind

import "testing"

// OC-87f (DEVDESK-985): which ended tools are read as cut by the context where the exit status cannot say
// (Windows). The rule is pure, so it runs here whatever the platform.
func TestExitedOnItsOwn(t *testing.T) {
	const other = 1
	tests := []struct {
		name            string
		code            int
		cut, termFailed bool
		want            bool
	}{
		{"a tool that failed by itself, no cancellation", other, false, false, true},
		{"a tool that failed by itself while the cut came after, code its own", other, true, false, true},
		{"the job code with no cut of ours: the tool's own value", killedExitCode, false, false, true},
		{"the job code with no cut but a failed termination flag set alone", killedExitCode, false, true, true},
		{"cut by the context, the code the termination leaves", killedExitCode, true, false, false},
		{"cut by the context, termination failed, the kill of the job closing or of Go (code 1)", other, true, true, false},
		{"cut by the context, termination failed, any other code", 42, true, true, false},
		{"cut by the context, termination worked, but the process had already ended with its own code", other, true, false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := exitedOnItsOwn(tc.code, tc.cut, tc.termFailed); got != tc.want {
				t.Errorf("exitedOnItsOwn(%d, cut=%v, failed=%v) = %v, want %v", tc.code, tc.cut, tc.termFailed, got, tc.want)
			}
		})
	}
}
