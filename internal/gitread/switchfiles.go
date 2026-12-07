package gitread

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/anthnel/devdesk/internal/gitexec"
)

// What a switch asks of the work tree and of the attributes of the branch it goes to (GG-26b), beside the paths
// two commits differ on (changed.go): the ignored files the work tree holds, the filter drivers the machine gives
// a program, and the drivers the attributes of a commit route some paths to. Three reads of the Read profile; none
// opens a file of the work tree, and none starts a program (a driver is only named, never run).

// The caps on what git may print to these reads. They are variables only so that a test lowers one instead of
// filling it.
var (
	maxIgnoredOutput    int64 = 8 << 20
	maxTargetAttrOutput int64 = 32 << 20
)

// MaxIgnoredUnder is how many directories ReadIgnoredFiles may be asked about at once: they are pathspecs on the
// command line, so the number is bounded, and a caller that has more says it could not check.
const MaxIgnoredUnder = 64

// IgnoredFiles is what the work tree holds that git ignores.
type IgnoredFiles struct {
	// Paths are the ignored files, as git printed them, relative to the top of the work tree, not quoted (the output
	// is NUL-separated). When the read was not narrowed to directories, a directory whose every file is ignored is
	// one entry with a trailing slash instead of its files (what makes the list short where a build folder holds a
	// hundred thousand of them).
	Paths []string
	// Truncated says git was stopped at the cap on its output: Paths is what was read before it, and an ignored
	// file may not be in it.
	Truncated bool
}

// ReadIgnoredFiles lists the ignored files of the work tree: `ls-files -z --others --ignored --exclude-standard`,
// which reads the ignore files and the directories and opens no other file. With no under, a directory whose
// content is all ignored is collapsed to one entry (`--directory`). With under, the directories given (paths from
// the top of the work tree, read literally) are listed file by file, with nothing collapsed, and nothing outside
// them. The files are the work tree's own text and are kept raw.
func ReadIgnoredFiles(ctx context.Context, repo string, under []string) (IgnoredFiles, error) {
	v, err := doIgnoredFiles(ctx, repo, under)
	return v, fail("ignored files", err)
}

func doIgnoredFiles(ctx context.Context, repo string, under []string) (IgnoredFiles, error) {
	if len(under) > MaxIgnoredUnder {
		return IgnoredFiles{}, ErrInvalidRequest
	}
	for _, u := range under {
		if u == "" || strings.ContainsRune(u, 0) {
			return IgnoredFiles{}, ErrInvalidRequest
		}
	}
	spec := gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "ls-files", MaxOut: maxIgnoredOutput,
		Opts: []string{"-z", "--others", "--ignored", "--exclude-standard"},
	}
	if len(under) == 0 {
		spec.Opts = append(spec.Opts, "--directory")
	} else {
		spec.Paths = under
	}
	res, err := run(ctx, spec)
	cut := errors.Is(err, gitexec.ErrOutputTooLarge)
	if err != nil && !cut {
		return IgnoredFiles{}, err
	}
	paths, err := wholePaths(res.Stdout, cut)
	if err != nil {
		return IgnoredFiles{}, err
	}
	return IgnoredFiles{Paths: paths, Truncated: cut}, nil
}

// filterDriverKeys are the settings that make git start a program when it writes a file of the work tree: the
// smudge program of a filter driver and its long-running process (the clean program runs when a file is staged and
// is no concern of a checkout).
const filterDriverKeys = `^filter\..+\.(smudge|process)$`

// ReadFilterDrivers lists the filter drivers the configuration, in any file, gives a program a checkout runs: one
// `config --get-regexp` and nothing over the tracked paths. A key with no value or an empty one gives git nothing
// to run. The names are the configuration's own text, sorted and distinct. An output cut at its cap is an error: a
// driver not in the list could be the one that runs.
func ReadFilterDrivers(ctx context.Context, repo string) ([]string, error) {
	v, err := doFilterDrivers(ctx, repo)
	return v, fail("filter drivers", err)
}

func doFilterDrivers(ctx context.Context, repo string) ([]string, error) {
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "config",
		Opts: []string{"--get-regexp", "-z"}, Revs: []string{filterDriverKeys}, MaxOut: maxConfigOutput,
	})
	if exitCode(err) == 1 { // no key matches
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return driversOf(res.Stdout), nil
}

// driversOf reads the output of `config --get-regexp -z` for filterDriverKeys: an entry is the key, a line feed and
// the value, NUL-terminated. The name of a driver is what stands between `filter.` and the last dot, which may
// itself hold dots.
func driversOf(out string) []string {
	var names []string
	for _, entry := range strings.Split(out, "\x00") {
		key, value, hasValue := strings.Cut(entry, "\n")
		if !hasValue || value == "" {
			continue
		}
		rest, ok := strings.CutPrefix(key, "filter.")
		last := strings.LastIndexByte(rest, '.')
		if !ok || last <= 0 {
			continue
		}
		if v := rest[last+1:]; v != "smudge" && v != "process" {
			continue
		}
		names = append(names, rest[:last])
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// TargetFilters says which filter drivers the attributes of a commit give a list of paths.
type TargetFilters struct {
	// Drivers are the values of the `filter` attribute that name a driver, sorted and distinct (an attribute that is
	// unset, set with no value or unspecified names none). They are the repository's own text.
	Drivers []string
	// Truncated says git was stopped at the cap on its output: a path past it may be routed to a driver this does
	// not list.
	Truncated bool
}

// ReadTargetFilters reads the `filter` attribute of every path as the commit's own attribute files say it:
// `check-attr -z --stdin --source=<commit> filter`, with the paths on the standard input (macros resolved by git, the
// attributes of the work tree and the index left out). It needs git 2.40 (NeedsNewerGit says so on an older one and
// nothing has been run). `check-attr` only reads attributes: no driver, textconv or other program starts. The commit
// is a full hash.
func ReadTargetFilters(ctx context.Context, repo, commit string, paths []string) (TargetFilters, error) {
	if !isHash(commit) {
		return TargetFilters{}, ErrInvalidRequest
	}
	v, err := doTargetFilters(ctx, repo, commit, false, paths)
	return v, fail("target filters", err)
}

// ReadWorktreeFilters reads the same attribute of the same paths as the work tree and the index of the repository say
// it, the way git reads attributes when it writes a file: the `.gitattributes` files of the work tree, tracked or not,
// ignored or not, and the index's for the directories that have none there. It is what covers what a commit cannot
// say: a rule the branch does not change (the current branch has it too), an attribute file nobody tracks, and every
// git from the minimum (`--source` is 2.40). The attributes of a branch that changes its own are the other read's.
func ReadWorktreeFilters(ctx context.Context, repo string, paths []string) (TargetFilters, error) {
	v, err := doTargetFilters(ctx, repo, "", false, paths)
	return v, fail("work tree filters", err)
}

// ReadIndexFilters reads the same attribute of the same paths from the index alone (`check-attr --cached`): the
// attribute files that are staged, whatever the work tree holds in their place. A checkout reads the index before the
// work tree, and a staged `.gitattributes` the user emptied on disk is the one git uses; the read of the work tree
// does not see it.
func ReadIndexFilters(ctx context.Context, repo string, paths []string) (TargetFilters, error) {
	v, err := doTargetFilters(ctx, repo, "", true, paths)
	return v, fail("index filters", err)
}

func doTargetFilters(ctx context.Context, repo, commit string, cached bool, paths []string) (TargetFilters, error) {
	if commit != "" && !isHash(commit) {
		return TargetFilters{}, ErrInvalidRequest
	}
	var in strings.Builder
	for _, p := range paths {
		if p == "" || strings.ContainsRune(p, 0) {
			return TargetFilters{}, ErrInvalidRequest
		}
		in.WriteString(p)
		in.WriteByte(0)
	}
	if in.Len() == 0 {
		return TargetFilters{}, nil
	}
	opts := []string{"-z", "--stdin"}
	if commit != "" {
		opts = append(opts, "--source="+commit)
	}
	if cached {
		opts = append(opts, "--cached")
	}
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "check-attr",
		Opts: opts, Revs: []string{"filter"},
		Stdin: strings.NewReader(in.String()), MaxOut: maxTargetAttrOutput,
	})
	cut := errors.Is(err, gitexec.ErrOutputTooLarge)
	if err != nil && !cut {
		return TargetFilters{}, err
	}
	return TargetFilters{Drivers: driversRoutedTo(res.Stdout), Truncated: cut}, nil
}

// driversRoutedTo reads the output of `check-attr -z filter`: three NUL-terminated fields (path, attribute, value)
// for each path. A record cut by the cap on the output is not read.
func driversRoutedTo(out string) []string {
	fields := strings.Split(out, "\x00")
	fields = fields[:len(fields)-1]
	var names []string
	for i := 0; i+2 < len(fields); i += 3 {
		if fields[i+1] != "filter" {
			continue
		}
		switch v := fields[i+2]; v {
		case "", "unspecified", "unset", "set":
		default:
			names = append(names, v)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// wholePaths reads NUL-terminated paths. On an output that was cut, what follows the last NUL is half a path and is
// dropped; on one that was not, anything that does not end in a NUL, or an empty record, is ErrUnexpectedOutput.
func wholePaths(out string, truncated bool) ([]string, error) {
	if out == "" {
		return nil, nil
	}
	parts := strings.Split(out, "\x00")
	if parts[len(parts)-1] != "" && !truncated {
		return nil, ErrUnexpectedOutput
	}
	paths := parts[:len(parts)-1]
	if slices.Contains(paths, "") {
		return nil, ErrUnexpectedOutput
	}
	return paths, nil
}

// MaxUntrackedAmong is how many paths ReadUntrackedAmong may be asked about at once: they are pathspecs on the command
// line, so the number is bounded, and a caller that has more says it could not check.
const MaxUntrackedAmong = 256

// ReadUntrackedAmong says which of the paths are files of the work tree that the index does not track, ignored or
// not: `ls-files -z --others` with no ignore option lists both, and only those given (literal pathspecs, a file or a
// folder) are looked at. It is how a `.gitattributes` that no commit and no index holds is found: git reads it when it
// writes a file under its folder, and a commit's attributes do not hold it. Nothing is opened.
func ReadUntrackedAmong(ctx context.Context, repo string, paths []string) ([]string, error) {
	v, err := doUntrackedAmong(ctx, repo, paths)
	return v, fail("untracked files", err)
}

func doUntrackedAmong(ctx context.Context, repo string, paths []string) ([]string, error) {
	if len(paths) > MaxUntrackedAmong {
		return nil, ErrInvalidRequest
	}
	for _, p := range paths {
		if p == "" || strings.ContainsRune(p, 0) {
			return nil, ErrInvalidRequest
		}
	}
	if len(paths) == 0 {
		return nil, nil
	}
	res, err := run(ctx, gitexec.Spec{
		Repo: repo, Profile: gitexec.Read, Sub: "ls-files", MaxOut: maxIgnoredOutput,
		Opts: []string{"-z", "--others"}, Paths: paths,
	})
	cut := errors.Is(err, gitexec.ErrOutputTooLarge)
	if err != nil && !cut {
		return nil, err
	}
	return wholePaths(res.Stdout, cut)
}
