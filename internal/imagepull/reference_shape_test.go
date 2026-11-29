package imagepull

import (
	"errors"
	"strings"
	"testing"
)

// OC-48 review: an @ is only the one before a digest, and the length is bounded. The sentences
// are fixed, one line, and never carry the value.

func TestAnAtThatIsNotBeforeADigestIsRefused(t *testing.T) {
	for name, ref := range map[string]string{
		"a credential before a host": "user:secret@registry.example.com/img",
		"an @ and no digest":         "nginx@",
		"an @ and a tag":             "nginx@latest",
		"a short digest":             "nginx@sha256:abc",
		"an unknown algorithm":       "nginx@md5:" + strings.Repeat("a", 32),
		"uppercase hex":              "nginx@sha256:" + strings.Repeat("A", 64),
		"a sha256 name, sha512 hex":  "nginx@sha256:" + strings.Repeat("a", 128),
		"two @":                      "nginx@" + digest + "@" + digest,
		"a digest and more":          "nginx@" + digest + "x",
	} {
		t.Run(name, func(t *testing.T) {
			err := ValidateReference(ref)
			if !errors.Is(err, ErrInvalidReference) {
				t.Fatalf("ValidateReference(%q) = %v, want a refusal", ref, err)
			}
			if err.Error() != reasonAt || strings.ContainsAny(err.Error(), "\n") || strings.Contains(err.Error(), "secret") {
				t.Errorf("sentence = %q", err.Error())
			}
		})
	}
	for _, ref := range []string{"nginx@" + digest, "nginx:1.27@" + digest, "ghcr.io/org/app@" + sha512Digest()} {
		if err := ValidateReference(ref); err != nil {
			t.Errorf("ValidateReference(%q) = %v, want it accepted", ref, err)
		}
	}
}

func sha512Digest() string { return "sha512:" + strings.Repeat("0123456789abcdef", 8) }

func TestALongReferenceIsRefusedWithAFixedSentence(t *testing.T) {
	ok := "registry.example.com/" + strings.Repeat("a", maxReferenceLen-len("registry.example.com/"))
	if len(ok) != maxReferenceLen {
		t.Fatalf("setup: %d bytes", len(ok))
	}
	if err := ValidateReference(ok); err != nil {
		t.Errorf("a reference of %d bytes is refused: %v", len(ok), err)
	}
	err := ValidateReference(ok + "a")
	if !errors.Is(err, ErrInvalidReference) || err.Error() != reasonLong {
		t.Errorf("a reference of %d bytes: %v, want %q", len(ok)+1, err, reasonLong)
	}
	if strings.Contains(err.Error(), "aaa") {
		t.Errorf("the sentence repeats the value: %q", err)
	}
}
