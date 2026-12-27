package testutil

import (
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// DEVDESK-1061: on macOS and Windows `test-git` runs split in three jobs, every package but gitview and two
// shards of gitview. These tests prove that the split forgets nothing and runs nothing twice, and that
// Test (Windows), which no longer runs the git packages, leaves none of them untested on Windows.

const gitviewPkg = "./internal/ui/gitgraph/gitview"

var gitShardTasks = []string{"test-git:gitview-1", "test-git:gitview-2", "test-git:rest"}

// taskPackages lists the import paths the package patterns of a task stand for on a platform.
func taskPackages(t *testing.T, task, goos string) []string {
	t.Helper()
	var patterns []string
	for _, f := range strings.Fields(gitTaskRun(t, task)) {
		if strings.HasPrefix(f, "./") {
			patterns = append(patterns, f)
		}
	}
	return goList(t, goos, patterns...)
}

func goList(t *testing.T, goos string, args ...string) []string {
	t.Helper()
	cmd := exec.Command("go", append([]string{"list"}, args...)...)
	cmd.Dir = moduleRoot(t)
	cmd.Env = append(os.Environ(), "GOOS="+goos, "CGO_ENABLED=0")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("GOOS=%s go list %v: %v", goos, args, err)
	}
	return strings.Fields(string(out))
}

func TestGitShardsHoldEveryPackageOfTestGitOnce(t *testing.T) {
	for _, goos := range []string{"linux", "darwin", "windows"} {
		want := taskPackages(t, "test-git", goos)
		gitview := goList(t, goos, gitviewPkg)
		// The two gitview shards are one package between them: counted once.
		got := append(taskPackages(t, "test-git:rest", goos), gitview...)
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("GOOS=%s: test-git:rest and gitview hold\n%v\nwant the packages of test-git, each once\n%v", goos, got, want)
		}
		for _, task := range gitShardTasks[:2] {
			if p := taskPackages(t, task, goos); !slices.Equal(p, gitview) {
				t.Errorf("GOOS=%s: %s runs %v, want only %v", goos, task, p, gitview)
			}
		}
	}
}

// Shard 2 skips exactly what shard 1 runs: the two are complements by construction, whatever test is added.
func TestGitShardsOfGitviewAreComplements(t *testing.T) {
	re := regexp.MustCompile(`^go test -count=1 -timeout \d+m -(run|skip) (\S+) ` + regexp.QuoteMeta(gitviewPkg) + `$`)
	one := re.FindStringSubmatch(gitTaskRun(t, "test-git:gitview-1"))
	two := re.FindStringSubmatch(gitTaskRun(t, "test-git:gitview-2"))
	if one == nil || two == nil {
		t.Fatal("the gitview shards must be `go test -count=1 -timeout <n>m -run|-skip <pattern> " + gitviewPkg + "` and nothing else")
	}
	if one[1] != "run" || two[1] != "skip" || one[2] != two[2] {
		t.Errorf("shard 1 is -%s %s and shard 2 -%s %s, want -run and -skip of one pattern", one[1], one[2], two[1], two[2])
	}
	// A `/` would split the pattern between a test and its subtests; the others are read by cmd or sh.
	if strings.ContainsAny(one[2], "/^|&<>()%$'\"*?") {
		t.Errorf("pattern %q holds a character of subtests or of a shell", one[2])
	}
	if strings.Contains(gitTaskRun(t, "test-git:rest"), " -run") || strings.Contains(gitTaskRun(t, "test-git:rest"), " -skip") {
		t.Error("test-git:rest filters tests: it runs its packages whole")
	}
}

func TestGitShardsRunOnceOnMacOSAndWindows(t *testing.T) {
	wf, _ := readGitPlatforms(t)
	got := map[string][]string{}
	saver := map[string]int{}
	for _, leg := range wf.Jobs["git-platforms"].legs() {
		os := ofLeg(leg["os"], nil)
		got[os] = append(got[os], ofLeg(leg["task"], nil))
		if leg["save_cache"] == true {
			saver[os]++
		}
	}
	want := map[string][]string{"ubuntu-latest": {"test-git"}, "macos-latest": gitShardTasks, "windows-latest": gitShardTasks}
	if len(got) != len(want) {
		t.Errorf("platforms = %v", got)
	}
	for os, tasks := range want {
		slices.Sort(got[os])
		if !slices.Equal(got[os], tasks) {
			t.Errorf("%s runs %v, want %v", os, got[os], tasks)
		}
		if saver[os] != 1 {
			t.Errorf("%s has %d jobs that save the Go cache, want 1", os, saver[os])
		}
	}
}

// Test (Windows) no longer runs the git packages: each testutil package is run on Windows by one of the two
// jobs, and no package by both.
func TestWindowsJobsShareNoPackageAndForgetNoTestutil(t *testing.T) {
	cluster := taskPackages(t, "test-windows", "windows")
	git := taskPackages(t, "test-git", "windows")
	for _, p := range cluster {
		if slices.Contains(git, p) {
			t.Errorf("%s is in test-windows and in test-git: it would run twice on Windows", p)
		}
	}
	for _, p := range goList(t, "windows", "./internal/testutil/...") {
		if !slices.Contains(cluster, p) && !slices.Contains(git, p) {
			t.Errorf("%s is run on Windows by neither test-windows nor test-git", p)
		}
	}
}

// The packages that left Test (Windows) ran on every pull request: the path filters of git-platforms.yml name
// what they, and their tests, import directly. Deeper imports are left to the nightly run.
func TestGitPlatformsPathsCoverWhatTheMovedPackagesImport(t *testing.T) {
	_, raw := readGitPlatforms(t)
	got := triggersOf(t, raw)
	module := goList(t, "linux", "-m")[0]
	moved := []string{"./internal/gitexec/...", "./internal/gitaudit/...", "./internal/gitread/...", "./internal/testutil/gitrepo/..."}
	imports := goList(t, "windows", append([]string{"-f", `{{join .Imports " "}} {{join .TestImports " "}} {{join .XTestImports " "}}`}, moved...)...)
	for _, name := range []string{"push", "pull_request"} {
		var filters []string
		for i, n := 0, got[name]; n != nil && i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == "paths" {
				for _, p := range n.Content[i+1].Content {
					filters = append(filters, p.Value)
				}
			}
		}
		for _, imp := range imports {
			dir, ok := strings.CutPrefix(imp, module+"/")
			if !ok {
				continue
			}
			covered := slices.ContainsFunc(filters, func(f string) bool {
				prefix, ok := strings.CutSuffix(f, "/**")
				if !ok {
					return false
				}
				for d := dir; d != "."; d = path.Dir(d) {
					if m, _ := path.Match(prefix, d); m {
						return true
					}
				}
				return false
			})
			if !covered {
				t.Errorf("%s paths miss %s, imported by a package Test (Windows) no longer runs", name, dir)
			}
		}
	}
}
