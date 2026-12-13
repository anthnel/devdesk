package gitread

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// IndexDigest is a digest of what the index holds (GG-33a): a SHA-256 over the entries `ls-files --stage -z` lists
// (mode, object, stage and path), never their content and never the stat data, so an index rewritten with the same
// entries has the same digest. Complete is false when the listing was cut by its cap: the digest then says nothing.
type IndexDigest struct {
	Sum      [32]byte
	Entries  int
	Complete bool
}

// maxIndexDigestOutput caps the listing the digest is made of (16 MiB). A variable so a test lowers it.
var maxIndexDigestOutput int64 = 16 << 20

// ReadIndexDigest reads the digest of the index: ONE `ls-files --stage -z` of the Read profile, which writes nothing (a
// `write-tree` would take index.lock and rewrite the index). The listing is hashed as git prints it, NUL-terminated, so a
// path with a newline or an escape sequence is one entry and moves no field; nothing of it is kept. A listing cut by the
// cap is no error: the digest is then not Complete and says nothing.
func ReadIndexDigest(ctx context.Context, repo string) (IndexDigest, error) {
	d, err := doIndexDigest(ctx, repo)
	return d, fail("index digest", err)
}

func doIndexDigest(ctx context.Context, repo string) (IndexDigest, error) {
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "ls-files",
		Opts: []string{"--stage", "-z", "--cached", "--full-name", "--deduplicate"}, MaxOut: maxIndexDigestOutput,
	})
	if errors.Is(err, gitexec.ErrOutputTooLarge) {
		return IndexDigest{}, nil
	}
	if err != nil {
		return IndexDigest{}, err
	}
	if res.Stdout != "" && !strings.HasSuffix(res.Stdout, "\x00") {
		return IndexDigest{}, ErrUnexpectedOutput
	}
	return IndexDigest{
		Sum:      sha256.Sum256([]byte(res.Stdout)),
		Entries:  strings.Count(res.Stdout, "\x00"),
		Complete: true,
	}, nil
}
