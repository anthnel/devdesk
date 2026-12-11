package gitread

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// What staging reads to say WHY a repository refuses an indexation (GG-31, D-c of the plan). The audit of the local
// configuration refuses every write in a repository whose own files declare a filter; the view sharpens that sentence
// when a file it was asked to stage goes through such a filter. Both reads only look: `config` and `check-attr` start
// no driver.

// repositoryDriverKeys are the settings that make git start a program when it STAGES a file: the clean program of a
// filter driver and its long-running process (the smudge program runs when a file is written to the work tree).
const repositoryDriverKeys = `^filter\..+\.(clean|process)$`

// ReadRepositoryFilterDrivers lists the filter drivers whose clean or process program a file of the repository's OWN
// configuration declares: `.git/config` and every file it includes (git reports them as scope `local`), and
// `config.worktree`. The user's files (`global`, `system`) and the command line are not the repository's. A key with no
// value or an empty one gives git nothing to run. The names are the configuration's own text, sorted and distinct. An
// output cut at its cap is an error: a driver not in the list could be the one that runs.
func ReadRepositoryFilterDrivers(ctx context.Context, repo string) ([]string, error) {
	v, err := doRepositoryFilterDrivers(ctx, repo)
	return v, fail("repository filter drivers", err)
}

func doRepositoryFilterDrivers(ctx context.Context, repo string) ([]string, error) {
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "config",
		Opts: []string{"--get-regexp", "--show-scope", "-z"}, Revs: []string{repositoryDriverKeys}, MaxOut: maxConfigOutput,
	})
	if exitCode(err) == 1 { // no key matches
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return scopedDriversOf(res.Stdout), nil
}

// scopedDriversOf reads the output of `config --get-regexp --show-scope -z`: each entry is the scope, a NUL, the key, a
// line feed, the value and a NUL (a key with no value has no line feed). Only the scopes `local` and `worktree` count.
// The name of a driver is what stands between `filter.` and the last dot, which may itself hold dots.
func scopedDriversOf(out string) []string {
	fields := strings.Split(out, "\x00")
	fields = fields[:len(fields)-1]
	var names []string
	for i := 0; i+1 < len(fields); i += 2 {
		if scope := fields[i]; scope != "local" && scope != "worktree" {
			continue
		}
		key, value, hasValue := strings.Cut(fields[i+1], "\n")
		if !hasValue || value == "" {
			continue
		}
		rest, ok := strings.CutPrefix(key, "filter.")
		last := strings.LastIndexByte(rest, '.')
		if !ok || last <= 0 {
			continue
		}
		if v := rest[last+1:]; v != "clean" && v != "process" {
			continue
		}
		names = append(names, rest[:last])
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// PathFilter is the driver the `filter` attribute names for one path, as the work tree and the index say it: "" when
// the attribute is unspecified, unset, or set with no value. Path is the text that was asked, kept raw.
type PathFilter struct{ Path, Driver string }

// ReadPathFilters reads the `filter` attribute of each path the way git reads attributes when it stages a file (the
// `.gitattributes` files of the work tree, tracked or not, ignored or not, and the index's): ONE `check-attr -z
// --stdin filter`, the paths on the standard input and never on the command line. It gives one record per path, in
// the order asked. truncated says git was stopped at the cap on its output: the records are the whole ones before it,
// and a path past them may be routed to a driver this does not say. No path asks nothing.
func ReadPathFilters(ctx context.Context, repo string, paths []string) ([]PathFilter, bool, error) {
	v, cut, err := doPathFilters(ctx, repo, paths)
	return v, cut, fail("path filters", err)
}

func doPathFilters(ctx context.Context, repo string, paths []string) ([]PathFilter, bool, error) {
	var in strings.Builder
	for _, p := range paths {
		if p == "" || strings.ContainsRune(p, 0) {
			return nil, false, ErrInvalidRequest
		}
		in.WriteString(p)
		in.WriteByte(0)
	}
	if in.Len() == 0 {
		return nil, false, nil
	}
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "check-attr",
		Opts: []string{"-z", "--stdin"}, Revs: []string{"filter"},
		Stdin: strings.NewReader(in.String()), MaxOut: maxTargetAttrOutput,
	})
	cut := errors.Is(err, gitexec.ErrOutputTooLarge)
	if err != nil && !cut {
		return nil, false, err
	}
	records, err := pathFiltersOf(res.Stdout, cut)
	if err != nil {
		return nil, false, err
	}
	return records, cut, nil
}

// pathFiltersOf reads the output of `check-attr -z filter`: three NUL-terminated fields (path, attribute, value) for
// each path. On an output that was cut, what the cap left of the last record is dropped; on one that was not, an output
// that is not whole records of the `filter` attribute is ErrUnexpectedOutput with nothing returned.
func pathFiltersOf(out string, truncated bool) ([]PathFilter, error) {
	if out == "" {
		return nil, nil
	}
	fields := strings.Split(out, "\x00")
	// the text after the last NUL is empty on a whole answer and half a field on a cut one
	tail := fields[len(fields)-1]
	fields = fields[:len(fields)-1]
	if !truncated && (tail != "" || len(fields)%3 != 0) {
		return nil, ErrUnexpectedOutput
	}
	var records []PathFilter
	for i := 0; i+2 < len(fields); i += 3 {
		if fields[i+1] != "filter" {
			return nil, ErrUnexpectedOutput
		}
		driver := fields[i+2]
		switch driver {
		case "unspecified", "unset", "set":
			driver = ""
		}
		records = append(records, PathFilter{Path: fields[i], Driver: driver})
	}
	return records, nil
}
