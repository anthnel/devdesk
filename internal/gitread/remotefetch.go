package gitread

import (
	"context"
	"errors"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// FetchEntry is one `remote.<name>.fetch` value of the configuration.
type FetchEntry struct {
	// Remote is the name of the remote: the key without `remote.` and `.fetch`, dots and slashes kept.
	Remote string
	// Value is the refspec as written (a leading `+` and a negative `^` kept); empty when HasValue is false.
	Value string
	// HasValue is false for a key with no value (`[remote "v"] fetch`, a boolean to git).
	HasValue bool
}

// RemoteFetch is the refspecs of every remote of the repository, which is what git derives the remote of a
// remote-tracking reference from.
type RemoteFetch struct {
	Entries []FetchEntry
	// Complete is false when the output was cut by a cap or a key had no value: a decision that needs every refspec
	// must refuse then.
	Complete bool
}

// ReadRemoteFetch reads every `remote.<name>.fetch` of every scope, in the order git prints them (GG-30): ONE
// `config --get-regexp -z` of the Read profile (two processes, no listing of the configuration). No remote is a
// result, not an error: git prints nothing and exits 1.
func ReadRemoteFetch(ctx context.Context, repo string) (RemoteFetch, error) {
	got, err := doRemoteFetch(ctx, repo)
	return got, fail("remote fetch", err)
}

func doRemoteFetch(ctx context.Context, repo string) (RemoteFetch, error) {
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "config",
		Opts: []string{"--get-regexp", "-z"}, Revs: []string{`^remote\..+\.fetch$`}, MaxOut: maxConfigOutput,
	})
	truncated := false
	switch {
	case exitCode(err) == 1:
		return RemoteFetch{Complete: true}, nil
	case errors.Is(err, gitexec.ErrOutputTooLarge):
		truncated = true
	case err != nil:
		return RemoteFetch{}, err
	}
	return parseRemoteFetch(res.Stdout, truncated)
}

// parseRemoteFetch reads the output of `config --get-regexp -z`: NUL-terminated records, each the key, a line feed
// and the value (no line feed for a key with no value). A record a cap cut is dropped, never parsed as a shorter
// refspec; one that is not in the shape on an uncut output is ErrUnexpectedOutput with nothing returned.
func parseRemoteFetch(out string, truncated bool) (RemoteFetch, error) {
	records := strings.Split(out, "\x00")
	rest := records[len(records)-1] // after the final NUL: empty for a whole output, half a record for a cut one
	records = records[:len(records)-1]
	if rest != "" && !truncated {
		return RemoteFetch{}, ErrUnexpectedOutput
	}
	got := RemoteFetch{Complete: !truncated}
	for _, rec := range records {
		key, value, hasValue := strings.Cut(rec, "\n")
		name, ok := strings.CutPrefix(key, "remote.")
		if ok {
			name, ok = strings.CutSuffix(name, ".fetch")
		}
		if !ok || name == "" {
			return RemoteFetch{}, ErrUnexpectedOutput
		}
		if !hasValue {
			got.Complete = false
		}
		got.Entries = append(got.Entries, FetchEntry{Remote: name, Value: value, HasValue: hasValue})
	}
	return got, nil
}
