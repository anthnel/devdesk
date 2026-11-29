// Package imagepull is the one way DevDesk pulls an image (§3.82): resolve the
// tag to a digest, verify that digest's signature, pull the digest, then name
// it the way it was asked for.
//
// Every pull goes through Pull — the registry browser, G, the MCP — and a test
// holds that no other package calls docker.PullImageContext. A second path
// would be a pull nobody verified.
package imagepull

import (
	"context"
	"strings"

	"github.com/anthnel/devdesk/internal/trust"
)

// Deps are the calls a pull makes, injected so the sequence runs without an
// engine, a registry or cosign.
type Deps struct {
	// Enabled is scan.image_verification. Off pulls the tag as it always did.
	Enabled bool
	// Policy loads ~/.devdesk/trust.yaml. Read on every pull, so an edit takes
	// effect without restarting.
	Policy func() (trust.Policy, error)
	// Verifier checks a signature — cosign, cached.
	Verifier trust.Verifier
	// Digest is the digest the registry says ref's tag points to now.
	Digest func(ref string) (string, error)
	// Current is the local image ref names, pinned by digest ("" when there is
	// none): the image continuity compares with.
	Current func(ref string) string
	// Pull fetches a reference; Tag names source as target.
	Pull func(ctx context.Context, ref string) error
	Tag  func(source, target string) error
}

// BlockedError is a pull refused because of what the signature check found.
// Its message is the Result's reason, which names the rule.
type BlockedError struct{ Result trust.Result }

func (e *BlockedError) Error() string { return e.Result.Reason() }

// Pull verifies, then pulls. The Result says what the check found; a Warn is
// carried there, for the caller to show. An error is either a *BlockedError or
// the engine's own failure.
//
// The shape of the reference is judged first (ValidateReference), whoever asks: this is the
// one place every pull passes, so a name that reads as an option, holds a credential before an @
// or a control character never reaches cosign, a log line or the engine's argv.
func Pull(ctx context.Context, ref string, d Deps) (trust.Result, error) {
	if err := ValidateReference(ref); err != nil {
		return trust.Result{}, err
	}
	if !d.Enabled {
		return trust.Result{}, d.Pull(ctx, ref)
	}
	res, pinned := trust.Check(ctx, ref, d.Current(ref), d.checkDeps())
	if res.Decision == trust.Block {
		return res, &BlockedError{Result: res}
	}
	if pinned == "" {
		// The digest could not be had: nothing was verified, and the decision
		// above said that may go ahead — pull the tag as asked.
		return res, d.Pull(ctx, ref)
	}
	if err := d.Pull(ctx, pinned); err != nil {
		return res, err
	}
	if pinned == ref {
		return res, nil
	}
	// The digest is pulled nameless; the tag it was asked for points at it
	// only once named.
	return res, d.Tag(pinned, ref)
}

// Replacing is d for a pull that replaces the image pinned as current: the
// update of an image to a newer tag (§3.89's G). Continuity then compares with
// the image being replaced, rather than with whatever the target's name holds
// locally — nothing, for a tag never pulled. "" keeps d as it is: an image with
// no registry digest has no signature to continue.
func (d Deps) Replacing(current string) Deps {
	if current == "" {
		return d
	}
	d.Current = func(string) string { return current }
	return d
}

// Check answers for ref without pulling it — what the Remediation tab shows
// next to a candidate. current is the image ref would replace, as a tag or
// pinned; "" for none. Off answers nothing: a zero Result.
func Check(ctx context.Context, ref, current string, d Deps) trust.Result {
	if !d.Enabled {
		return trust.Result{}
	}
	res, _ := trust.Check(ctx, ref, current, d.checkDeps())
	return res
}

func (d Deps) checkDeps() trust.CheckDeps {
	return trust.CheckDeps{Policy: d.Policy, Verifier: d.Verifier, Digest: d.Digest}
}

// LocalDigest picks, among an image's repo digests, the one of ref's own
// repository — an image pulled under two names carries both — as a reference
// pinned by digest. "" when none is: the image was built or loaded here.
func LocalDigest(ref string, repoDigests []string) string {
	repo := trust.Repository(ref)
	for _, rd := range repoDigests {
		name, digest, ok := strings.Cut(rd, "@")
		if ok && trust.Repository(name) == repo {
			return repo + "@" + digest
		}
	}
	return ""
}
