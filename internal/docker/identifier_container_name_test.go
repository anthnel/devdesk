package docker

import "testing"

// OC-26 (DEVDESK-824), step 1: a launch is matched with the refusal of the engine
// only when its name has the form of an engine name, the alphabet of a volume name.
func TestIsContainerName(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{"a word", "web", true},
		{"a contract name", "ddc-fixture-run-c1", true},
		{"dots underscores and dashes", "a.b_c-1", true},
		{"upper case", "Web", true},
		{"a digit first", "1web", true},
		{"a single character", "w", true},
		{"a 64 digit hex name", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", true},

		{"empty", "", false},
		{"a dash first", "-web", false},
		{"a dot first", ".web", false},
		{"an underscore first", "_web", false},
		{"a slash first", "/web", false},
		{"a slash inside", "we/b", false},
		{"a space", "w e", false},
		{"a non ASCII letter", "wéb", false},
		{"an escape character", "web\x1b", false},
		{"an ANSI sequence", "web\x1b[31m", false},
		{"a newline", "web\n", false},
		{"a colon", "web:1", false},
		{"a quote", "we'b", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsContainerName(tt.in); got != tt.want {
				t.Errorf("IsContainerName(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

// It is the same alphabet as a volume name, so one rule is not declared twice.
func TestIsContainerNameIsTheVolumeNameAlphabet(t *testing.T) {
	for _, s := range []string{"web", "-web", "a.b_c-1", "wéb", "", "w e", "web\x1b"} {
		if IsContainerName(s) != IsVolumeName(s) {
			t.Errorf("IsContainerName(%q) = %v but IsVolumeName = %v", s, IsContainerName(s), IsVolumeName(s))
		}
	}
}
