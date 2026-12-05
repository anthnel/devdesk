package gitversion

import "testing"

func TestParseReadsTheAnswersGitGives(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want Version
	}{
		{"plain", "git version 2.47.3", Version{2, 47, 3}},
		{"newline", "git version 2.47.3\n", Version{2, 47, 3}},
		{"already cleaned by scan.CleanVersion", "2.47.3", Version{2, 47, 3}},
		{"Apple build", "git version 2.39.5 (Apple Git-154)", Version{2, 39, 5}},
		{"Windows build", "git version 2.51.0.windows.1", Version{2, 51, 0}},
		{"Windows build with a fourth number", "git version 2.45.1.windows.2", Version{2, 45, 1}},
		{"release candidate", "git version 2.50.0-rc1", Version{2, 50, 0}},
		// A release candidate reads as the release it announces: rc is not ordered before it, so a
		// 2.32.0-rc1 is taken for 2.32.0.
		{"a release candidate is not ordered before its release", "git version 2.32.0-rc1", Version{2, 32, 0}},
		{"release candidate git style", "git version 2.50.0.rc1", Version{2, 50, 0}},
		{"no patch", "git version 2.32", Version{2, 32, 0}},
		{"only the first line counts", "git version 2.40.1\nsomething else 9.9.9", Version{2, 40, 1}},
		{"surrounding space", "  git version 2.40.1  ", Version{2, 40, 1}},
		{"a distribution suffix after the number", "git version 2.43.0-1ubuntu1", Version{2, 43, 0}},
		{"a build metadata suffix", "git version 2.43.0+custom", Version{2, 43, 0}},
		{"two digits and three digits", "git version 10.100.1000", Version{10, 100, 1000}},
		{"leading zeros are numbers", "git version 2.032.0", Version{2, 32, 0}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse(tc.in)
			if err != nil {
				t.Fatalf("Parse(%q) = error %v, want %v", tc.in, err, tc.want)
			}
			if got != tc.want {
				t.Errorf("Parse(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

// What cannot be read is an error, never a guess: a version taken for 2.3 where git said 2.3x
// would be too old, and one taken for 2.99 would be fine.
func TestParseRefusesWhatItCannotReadWithCertainty(t *testing.T) {
	for _, in := range []string{
		"",
		"   ",
		"git version",
		"git version ",
		"git version unknown",
		"git version 2",
		"git version 2.",
		"git version 2.x",
		"git version 2.3x.1",
		"git version 2.32x",
		"git version v2.32.0",
		"git version .2.32",
		"git version 2..32",
		"git version -2.32.0",
		"git version 2.-1.0",
		"git version 2.32.x",
		"git version 99999999999999999999.1.0",
		"git version 2.99999999999999999999.0",
		"git version 2.40.0-",
		"git version 2.40.0+",
		"git version 2.40.0.",
		"git version 2.40.0.windows.",
		"git version 2.40.0..1",
		"git version 2.9999999999.0",
		"git version 2.32.9999999999",
		"git version \n2.47.3",
		"git: command not found",
		"fatal: not a git repository",
		"2,32,0",
		"git version \x00",
		"2.32.0\x00",
	} {
		if v, err := Parse(in); err == nil {
			t.Errorf("Parse(%q) = %v, want an error", in, v)
		}
	}
}

func TestParseDoesNotReadTheVersionOfSomethingElseOnALaterLine(t *testing.T) {
	if v, err := Parse("warning: something\ngit version 2.47.3"); err == nil {
		t.Errorf("a version on the second line was read as %v", v)
	}
}

func TestLessIsAnOrderOnMajorMinorPatch(t *testing.T) {
	tests := []struct {
		a, b Version
		less bool
	}{
		{Version{2, 31, 9}, Version{2, 32, 0}, true},
		{Version{2, 32, 0}, Version{2, 32, 0}, false},
		{Version{2, 32, 1}, Version{2, 32, 0}, false},
		{Version{1, 99, 99}, Version{2, 0, 0}, true},
		{Version{3, 0, 0}, Version{2, 32, 0}, false},
		{Version{2, 5, 0}, Version{2, 32, 0}, true},
		{Version{2, 100, 0}, Version{2, 32, 0}, false},
		{Version{2, 32, 0}, Version{2, 32, 1}, true},
	}
	for _, tc := range tests {
		if got := tc.a.Less(tc.b); got != tc.less {
			t.Errorf("%v.Less(%v) = %v, want %v", tc.a, tc.b, got, tc.less)
		}
	}
}

func TestTheMinimumIs232(t *testing.T) {
	if Minimum != (Version{2, 32, 0}) {
		t.Fatalf("Minimum = %v", Minimum)
	}
	if got := Minimum.MajorMinor(); got != "2.32" {
		t.Errorf("MajorMinor = %q", got)
	}
	if !(Version{2, 31, 1}).TooOld() || (Version{2, 32, 0}).TooOld() || (Version{3, 0, 0}).TooOld() {
		t.Error("TooOld does not draw its line at 2.32.0")
	}
}

func TestStringIsTheThreeNumbers(t *testing.T) {
	if got := (Version{2, 30, 2}).String(); got != "2.30.2" {
		t.Errorf("String = %q", got)
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{"git version 2.47.3", "2.32", "", "git version 2.51.0.windows.1", "9999999999.1.1"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, err := Parse(s)
		if err != nil {
			return
		}
		if v.Major < 0 || v.Minor < 0 || v.Patch < 0 {
			t.Fatalf("Parse(%q) = %v, a negative number", s, v)
		}
		back, err := Parse(v.String())
		if err != nil || back != v {
			t.Fatalf("Parse(%q) = %v, which does not read back as itself: %v %v", s, v, back, err)
		}
	})
}

func TestAtLeastIsTheOppositeOfLess(t *testing.T) {
	v := Version{Major: 2, Minor: 36}
	for _, tc := range []struct {
		have Version
		want bool
	}{
		{Version{2, 35, 9}, false},
		{Version{2, 36, 0}, true},
		{Version{2, 36, 1}, true},
		{Version{2, 47, 3}, true},
		{Version{3, 0, 0}, true},
		{Version{}, false},
	} {
		if got := tc.have.AtLeast(v); got != tc.want {
			t.Errorf("%v.AtLeast(%v) = %v, want %v", tc.have, v, got, tc.want)
		}
		if tc.have.AtLeast(v) == tc.have.Less(v) {
			t.Errorf("%v: AtLeast and Less agree on %v", tc.have, v)
		}
	}
}

func TestTheZeroValueIsRecognized(t *testing.T) {
	if !(Version{}).IsZero() {
		t.Error("the zero value is not zero")
	}
	for _, v := range []Version{{2, 0, 0}, {0, 1, 0}, {0, 0, 1}, Minimum} {
		if v.IsZero() {
			t.Errorf("%v is zero", v)
		}
	}
}
