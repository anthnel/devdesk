package skip

import "testing"

// recorder observes what the helper asks of the test.
type recorder struct {
	skipped, failed bool
	message         string
}

func (r *recorder) Helper() {}
func (r *recorder) Skip(args ...any) {
	r.skipped = true
	r.message = args[0].(string)
}
func (r *recorder) Fatal(args ...any) { r.failed = true }

func TestOnlyWindowsSkips(t *testing.T) {
	tests := []struct {
		goos string
		skip bool
	}{
		{"windows", true},
		{"linux", false},
		{"darwin", false},
	}
	for _, tt := range tests {
		t.Run(tt.goos, func(t *testing.T) {
			var r recorder
			onGOOS(&r, tt.goos, "an executable is recognised by its extension")
			if r.skipped != tt.skip || r.failed {
				t.Errorf("skipped=%v failed=%v, want skipped=%v and no failure", r.skipped, r.failed, tt.skip)
			}
		})
	}
}

func TestTheSkipMessageNamesTheReason(t *testing.T) {
	var r recorder
	onGOOS(&r, "windows", "the VM scripts are bash")
	if want := "skipped on Windows: the VM scripts are bash"; r.message != want {
		t.Errorf("message = %q, want %q", r.message, want)
	}
}

func TestAReasonIsRequiredOnEveryPlatform(t *testing.T) {
	for _, goos := range []string{"windows", "linux"} {
		for _, reason := range []string{"", "   ", "\t"} {
			var r recorder
			onGOOS(&r, goos, reason)
			if !r.failed || r.skipped {
				t.Errorf("%s with reason %q: failed=%v skipped=%v, want a failure and no skip", goos, reason, r.failed, r.skipped)
			}
		}
	}
}
