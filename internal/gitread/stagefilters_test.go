package gitread

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
	"github.com/anthnel/devdesk/internal/testutil/skip"
)

// The two reads staging needs to say WHY a repository refuses an indexation (GG-31, DEVDESK-923, D-c of the plan, Q1 b).
// The audit of the local configuration refuses every write in a repository whose own files declare a filter; the view
// sharpens the sentence when one of the files it was asked to stage goes through such a filter, with these two reads.
// The contract the tests hold, for the code to be written against (`internal/gitread/stagefilters.go`):
//
//	// the names of the filter drivers whose `clean` or `process` program a file of the repository's OWN configuration
//	// declares: scope `local` (.git/config and every file it includes, through include.path and includeIf) or
//	// `worktree` (config.worktree); never `global`, `system` or `command`; sorted, distinct, and a key with no value or
//	// an empty one names no program (git runs nothing for it). The name is the configuration's own text and may hold dots.
//	func ReadRepositoryFilterDrivers(ctx context.Context, repo string) ([]string, error)
//
//	// one record per path asked, in the order asked, the path as given (raw: escape sequences and all) and the driver
//	// the `filter` attribute names for it, as the work tree and the index say it ("" when the attribute is unspecified,
//	// unset, or set with no value).
//	type PathFilter struct{ Path, Driver string }
//	func ReadPathFilters(ctx context.Context, repo string, paths []string) ([]PathFilter, bool, error)
//
//	func scopedDriversOf(out string) []string                           // the pure half of the first
//	func pathFiltersOf(out string, truncated bool) ([]PathFilter, error) // the pure half of the second
//
// The first is `config --get-regexp --show-scope -z '^filter\..+\.(clean|process)$'` (a form of `noFilterForms`: 2
// processes), exit 1 is "none" and an output cut at its cap (maxConfigOutput) is an error, never a shorter list: a
// driver that is not listed could be the one that runs. The second is `check-attr -z --stdin filter` with the paths on the
// standard input (3 processes), bounded by maxTargetAttrOutput; a cut answer is `truncated`, with whole records only.

func appendToConfig(t *testing.T, r *gitrepo.Repo, text string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(r.GitDir, "config"), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func repositoryDrivers(t *testing.T, r *gitrepo.Repo) []string {
	t.Helper()
	got, err := ReadRepositoryFilterDrivers(t.Context(), r.Root)
	if err != nil {
		t.Fatalf("ReadRepositoryFilterDrivers: %v", err)
	}
	return got
}

// A program the repository's own files declare is the repository's; the user's is the user's (they run it, it is
// their program), and a setting of the command line is the executor's. Every file a repository's configuration
// includes is the repository's too, measured on git 2.47.3: its entries are scope `local`.
func TestReadRepositoryFilterDriversKeepsTheRepositorysScopesOnly(t *testing.T) {
	userConfig(t, "[filter \"fromglobal\"]\n\tclean = gprog\n[filter \"alsoglobal\"]\n\tprocess = gserve\n")
	r := gitrepo.New(t)
	r.SetConfig("filter.loc.clean", "cat")
	r.WriteFile(".git/included", "[filter \"inc\"]\n\tprocess = serve\n")
	r.SetConfig("include.path", filepath.Join(r.GitDir, "included"))
	r.WriteFile(".git/conditional", "[filter \"cond\"]\n\tclean = condprog\n")
	r.SetConfig("includeIf.gitdir:"+gitDirCondition(t, r)+".path", filepath.Join(r.GitDir, "conditional"))
	r.SetConfig("extensions.worktreeConfig", "true")
	r.Git("config", "--worktree", "filter.wt.clean", "wtprog")

	got := repositoryDrivers(t, r)
	want := []string{"cond", "inc", "loc", "wt"}
	if !slices.Equal(got, want) {
		t.Errorf("drivers = %q, want %q (local, included, conditionally included and worktree; none of the user's)", got, want)
	}
}

// Names are the configuration's own text; the variable is read from the end, so a subsection with dots is a name, and a
// program that is empty or missing is no program.
func TestReadRepositoryFilterDriversIgnoresWhatRunsNothing(t *testing.T) {
	r := gitrepo.New(t)
	appendToConfig(t, r, "[filter \"novalue\"]\n\tclean\n"+
		"[filter \"empty\"]\n\tclean =\n\tprocess =\n"+
		"[filter \"smudgeonly\"]\n\tsmudge = x\n"+
		"[filter \"a.b\"]\n\tclean = c\n"+
		"[filter \"MixedCase\"]\n\tPROCESS = p\n"+
		"[filter \"lfs\"]\n\tclean = git-lfs clean -- %f\n\tprocess = git-lfs filter-process\n")
	got := repositoryDrivers(t, r)
	want := []string{"MixedCase", "a.b", "lfs"}
	if !slices.Equal(got, want) {
		t.Errorf("drivers = %q, want %q", got, want)
	}
}

func TestReadRepositoryFilterDriversNoneIsNotAnError(t *testing.T) {
	r := gitrepo.New(t)
	got, err := ReadRepositoryFilterDrivers(t.Context(), r.Root)
	if err != nil || len(got) != 0 {
		t.Errorf("%q, %v: a repository that declares no filter has an empty list and no error (git exits 1)", got, err)
	}
}

// A driver that is not in the list could be the one that runs, so a cut answer is an error and not a shorter list.
func TestReadRepositoryFilterDriversACutAnswerIsAnError(t *testing.T) {
	r := gitrepo.New(t)
	appendToConfig(t, r, "[filter \"aaaaaaaa\"]\n\tclean = x\n[filter \"bbbbbbbb\"]\n\tclean = x\n[filter \"cccccccc\"]\n\tclean = x\n")
	old := maxConfigOutput
	maxConfigOutput = 40
	t.Cleanup(func() { maxConfigOutput = old })
	got, err := ReadRepositoryFilterDrivers(t.Context(), r.Root)
	if err == nil || len(got) != 0 {
		t.Fatalf("%q, %v: want an error and no list", got, err)
	}
	if !errors.Is(err, ErrUnreadableRepository) {
		t.Errorf("err = %v, want the class ErrUnreadableRepository", err)
	}
}

// One command, the `Read` profile, two processes (config is a form without the listing), nothing of the repository
// in an option.
func TestReadRepositoryFilterDriversCostsTwoProcesses(t *testing.T) {
	r := gitrepo.New(t)
	r.SetConfig("filter.secret-driver-name.clean", "cat")
	rec := recordSpecs(t)
	var events []Event
	stop := Observe(func(e Event) { events = append(events, e) })
	defer stop()
	if got := repositoryDrivers(t, r); !slices.Equal(got, []string{"secret-driver-name"}) {
		t.Fatalf("drivers = %q", got)
	}
	stop()
	var subs []string
	for _, e := range events {
		if e.Done {
			subs = append(subs, e.Sub)
		}
	}
	if !slices.Equal(subs, []string{"config"}) || ProcessCount(events) != 2 {
		t.Errorf("commands %q, %d processes, want [config] and 2", subs, ProcessCount(events))
	}
	for _, s := range rec.all() {
		if s.Profile != gitexec.Read {
			t.Errorf("%s runs under %s", s.Sub, s.Profile)
		}
	}
}

// The scope is the first field of each record: scope NUL key [LF value] NUL. A key with no value has no line feed, an
// empty value has one and nothing after it, and the records still alternate scope, entry.
func TestScopedDriversOfIsPureSortedAndKeepsTheRepositorysScopesOnly(t *testing.T) {
	out := "local\x00filter.z.clean\ncat\x00" +
		"global\x00filter.g.clean\nx\x00" +
		"system\x00filter.s.process\nx\x00" +
		"command\x00filter.c.clean\ncat\x00" +
		"worktree\x00filter.a.process\nserve\x00" +
		"local\x00filter.novalue.clean\x00" + // a key with no value: no program
		"local\x00filter.empty.clean\n\x00" + // an empty value: no program
		"local\x00filter.a.b.clean\nprog\x00" + // dots in the name
		"local\x00filter.z.process\nagain\x00" + // the same driver twice
		"local\x00filter.x.smudge\nnot-a-clean\x00" + // not what staging runs
		"unknown\x00filter.u.clean\nx\x00" // a scope nobody knows is not the repository's
	if got, want := scopedDriversOf(out), []string{"a", "a.b", "z"}; !slices.Equal(got, want) {
		t.Errorf("scopedDriversOf = %q, want %q", got, want)
	}
	for _, out := range []string{"", "local", "local\x00", "\x00", "local\x00filter.a.clean", "local\x00filter.a.clean\nx"} {
		_ = scopedDriversOf(out) // never panics on a cut or a malformed answer
	}
	if got := scopedDriversOf(""); len(got) != 0 {
		t.Errorf("scopedDriversOf(\"\") = %q", got)
	}
}

func FuzzParseScopedDrivers(f *testing.F) {
	f.Add("local\x00filter.a.clean\ncat\x00global\x00filter.b.clean\nx\x00")
	f.Add("local\x00filter.a.b.clean\nprog\x00local\x00filter.a.b.process\nx\x00")
	f.Add("worktree\x00filter.w.clean\n\x00local\x00filter.n.clean\x00")
	f.Add("local\x00filter..clean\nx\x00local\x00filter.clean\nx\x00")
	f.Add("local")
	f.Add("")
	f.Fuzz(func(t *testing.T, out string) {
		got := scopedDriversOf(out)
		if !slices.IsSorted(got) || len(slices.Compact(slices.Clone(got))) != len(got) {
			t.Fatalf("not sorted and distinct: %q", got)
		}
		for _, name := range got {
			if name == "" || strings.ContainsAny(name, "\x00\n") {
				t.Fatalf("a name that cannot be one: %q", name)
			}
		}
	})
}

func pathFilters(t *testing.T, r *gitrepo.Repo, paths ...string) ([]PathFilter, bool) {
	t.Helper()
	got, cut, err := ReadPathFilters(t.Context(), r.Root, paths)
	if err != nil {
		t.Fatalf("ReadPathFilters: %v", err)
	}
	return got, cut
}

// One record per path, in the order asked, whatever the name looks like; a path no rule routes is "" (unspecified,
// unset, or set with no value all name no driver). A folder written with its slash is read as a folder (a pattern that
// ends in a slash matches it and not the files under it: measured on git 2.47.3).
func TestReadPathFiltersIsOneRecordPerPath(t *testing.T) {
	skip.OnWindows(t, "names with * and escape sequences are not valid file names on Windows")
	r := gitrepo.New(t)
	r.WriteFile(".gitattributes", "*.bin filter=lfs\nd/ filter=dirfilter\n*.dat -filter\n*.set filter\n*.crypt filter=crypt\n")
	paths := []string{"a.bin", "d/", "d/x.bin", "-x", "*", "a b", ":(top)x", "z.dat", "q.set", "nothing", "HEAD", "--",
		"a\x1b[2Jb.crypt", "src/deeper/file.bin"}
	want := []PathFilter{
		{"a.bin", "lfs"}, {"d/", "dirfilter"}, {"d/x.bin", "lfs"}, {"-x", ""}, {"*", ""}, {"a b", ""}, {":(top)x", ""},
		{"z.dat", ""}, {"q.set", ""}, {"nothing", ""}, {"HEAD", ""}, {"--", ""},
		{"a\x1b[2Jb.crypt", "crypt"}, {"src/deeper/file.bin", "lfs"},
	}
	got, cut := pathFilters(t, r, paths...)
	if cut {
		t.Error("truncated on a short list")
	}
	if !slices.Equal(got, want) {
		t.Errorf("records:\n got %q\nwant %q", got, want)
	}
}

// The attributes are read the way git reads them when it writes a file: the rules the branch carries, an attribute file
// nobody tracks, and one that is ignored. A staged attribute file the user emptied on disk is the index's.
func TestReadPathFiltersSeesTheAttributeFilesGitSees(t *testing.T) {
	r := gitrepo.New(t)
	r.CommitFile(".gitattributes", "*.bin filter=lfs\n", "a rule")
	r.WriteFile("loose/.gitattributes", "*.enc filter=crypt\n") // untracked
	r.WriteFile(".git/info/exclude", "ignored/.gitattributes\n")
	r.WriteFile("ignored/.gitattributes", "*.sec filter=vault\n")
	r.WriteFile("override/.gitattributes", "* -filter\n")
	got, _ := pathFilters(t, r, "a.bin", "loose/b.enc", "ignored/c.sec", "override/d.bin", "plain.txt")
	want := []PathFilter{{"a.bin", "lfs"}, {"loose/b.enc", "crypt"}, {"ignored/c.sec", "vault"}, {"override/d.bin", ""}, {"plain.txt", ""}}
	if !slices.Equal(got, want) {
		t.Errorf("records:\n got %q\nwant %q", got, want)
	}
}

func TestReadPathFiltersRefusesWhatIsNotARequestAndAsksNothingForNoPath(t *testing.T) {
	r := gitrepo.New(t)
	for _, bad := range [][]string{{""}, {"a", ""}, {"a\x00b"}} {
		if _, _, err := ReadPathFilters(t.Context(), r.Root, bad); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("paths %q: err = %v, want ErrInvalidRequest", bad, err)
		}
	}
	var events []Event
	stop := Observe(func(e Event) { events = append(events, e) })
	defer stop()
	got, cut, err := ReadPathFilters(t.Context(), r.Root, nil)
	stop()
	if err != nil || len(got) != 0 || cut {
		t.Errorf("no path: %q, %v, %v", got, cut, err)
	}
	if len(events) != 0 {
		t.Errorf("no path started %d commands, want none", len(events))
	}
}

// A cut answer says so and keeps whole records only, the first ones, in the order asked.
func TestReadPathFiltersACutAnswerIsSaidAndHoldsWholeRecordsOnly(t *testing.T) {
	r := gitrepo.New(t)
	r.WriteFile(".gitattributes", "*.bin filter=lfs\n")
	paths := []string{"a.bin", "b.bin", "c.bin", "d.bin", "e.bin"}
	old := maxTargetAttrOutput
	maxTargetAttrOutput = 30 // a record is "a.bin\0filter\0lfs\0": 17 bytes, so one and a half
	t.Cleanup(func() { maxTargetAttrOutput = old })
	got, cut, err := ReadPathFilters(t.Context(), r.Root, paths)
	if err != nil || !cut {
		t.Fatalf("%q, truncated %v, %v: a cut answer is Truncated and no error", got, cut, err)
	}
	if len(got) == 0 || len(got) >= len(paths) {
		t.Fatalf("%d records of %d: want some, not all", len(got), len(paths))
	}
	for i, rec := range got {
		if rec != (PathFilter{paths[i], "lfs"}) {
			t.Errorf("record %d = %q, want the whole record of %q", i, rec, paths[i])
		}
	}
}

// ONE command and three processes (check-attr is not a form without the listing of the configuration), the Read
// profile, the paths on the standard input and never in an option: a name of the repository is not a pathspec.
func TestReadPathFiltersCostsThreeProcessesAndTheNamesStayOffTheCommandLine(t *testing.T) {
	r := gitrepo.New(t)
	rec := recordSpecs(t)
	var events []Event
	stop := Observe(func(e Event) { events = append(events, e) })
	defer stop()
	pathFilters(t, r, "src/a.txt", "--output=x")
	stop()
	var subs []string
	for _, e := range events {
		if e.Done {
			subs = append(subs, e.Sub)
		}
	}
	if !slices.Equal(subs, []string{"check-attr"}) || ProcessCount(events) != 3 {
		t.Errorf("commands %q, %d processes, want [check-attr] and 3", subs, ProcessCount(events))
	}
	for _, s := range rec.all() {
		if s.Profile != gitexec.Read {
			t.Errorf("%s runs under %s", s.Sub, s.Profile)
		}
		for _, o := range append(append(slices.Clone(s.Opts), s.Revs...), s.Paths...) {
			if strings.Contains(o, "src/a.txt") || strings.Contains(o, "--output") {
				t.Errorf("%s: %q names a path of the request", s.Sub, o)
			}
		}
	}
}

func TestPathFiltersOfIsPure(t *testing.T) {
	out := "a.bin\x00filter\x00lfs\x00b\x00filter\x00unspecified\x00c\x00filter\x00unset\x00d\x00filter\x00set\x00e e\x00filter\x00crypt\x00"
	got, err := pathFiltersOf(out, false)
	if err != nil {
		t.Fatal(err)
	}
	want := []PathFilter{{"a.bin", "lfs"}, {"b", ""}, {"c", ""}, {"d", ""}, {"e e", "crypt"}}
	if !slices.Equal(got, want) {
		t.Errorf("pathFiltersOf = %q, want %q", got, want)
	}
	// a record the cap cut is not read, and a whole answer that is not in the shape is an error with nothing in it
	cutOut := out + "g\x00filter\x00half"
	if got, err := pathFiltersOf(cutOut, true); err != nil || !slices.Equal(got, want) {
		t.Errorf("a cut answer: %q, %v, want the %d whole records", got, err, len(want))
	}
	if got, err := pathFiltersOf(cutOut, false); !errors.Is(err, ErrUnexpectedOutput) || got != nil {
		t.Errorf("an uncut answer that is not whole: %q, %v, want ErrUnexpectedOutput and nothing", got, err)
	}
	if got, err := pathFiltersOf("", false); err != nil || len(got) != 0 {
		t.Errorf("an empty answer: %q, %v", got, err)
	}
}

func FuzzParsePathFilters(f *testing.F) {
	f.Add("a\x00filter\x00lfs\x00", false)
	f.Add("a\x00filter\x00unspecified\x00b\x00filter\x00set\x00", false)
	f.Add("a\x00filter\x00lfs\x00b\x00filter", true)
	f.Add("a\x00attr\x00lfs\x00", false)
	f.Add("", true)
	f.Fuzz(func(t *testing.T, out string, cut bool) {
		got, err := pathFiltersOf(out, cut)
		if err != nil {
			if got != nil {
				t.Fatal("an error and records")
			}
			return
		}
		if len(got)*3 > strings.Count(out, "\x00") {
			t.Fatalf("%d records out of %d fields", len(got), strings.Count(out, "\x00"))
		}
		for _, rec := range got {
			if strings.ContainsRune(rec.Path, 0) || strings.ContainsRune(rec.Driver, 0) {
				t.Fatalf("a NUL in %q", rec)
			}
			if rec.Driver == "unspecified" || rec.Driver == "unset" || rec.Driver == "set" {
				t.Fatalf("a word of git is a driver: %q", rec)
			}
		}
	})
}
