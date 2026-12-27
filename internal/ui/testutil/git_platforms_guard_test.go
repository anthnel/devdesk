package testutil

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// GG-4 (DEVDESK-903, D211): git-platforms.yml runs the git packages on three
// hosted runners and on git 2.32. Like windows.yml it is NOT REQUIRED: filtered by
// paths, so it can never be a required check. Since D249 (DEVDESK-1057) a failing
// test turns its job red: no continue-on-error on a job nor on its test step, and
// every other step keeps it, so the summary and the warning are still written.
// These tests read it as YAML, like the guards of windows.yml.

type gitPlatformsStep struct {
	ID              string         `yaml:"id"`
	If              string         `yaml:"if"`
	Uses            string         `yaml:"uses"`
	Run             string         `yaml:"run"`
	With            map[string]any `yaml:"with"`
	TimeoutMinutes  any            `yaml:"timeout-minutes"`
	ContinueOnError any            `yaml:"continue-on-error"`
}

type gitPlatformsJob struct {
	Name            string             `yaml:"name"`
	RunsOn          string             `yaml:"runs-on"`
	ContinueOnError any                `yaml:"continue-on-error"`
	TimeoutMinutes  any                `yaml:"timeout-minutes"`
	Needs           any                `yaml:"needs"`
	Permissions     map[string]string  `yaml:"permissions"`
	Steps           []gitPlatformsStep `yaml:"steps"`
	Strategy        struct {
		Matrix struct {
			Include []map[string]any `yaml:"include"`
		} `yaml:"matrix"`
	} `yaml:"strategy"`
}

// legs are the jobs a job key starts: one per `include` entry, or itself.
func (j gitPlatformsJob) legs() []map[string]any {
	if len(j.Strategy.Matrix.Include) == 0 {
		return []map[string]any{{}}
	}
	return j.Strategy.Matrix.Include
}

// ofLeg resolves `${{ matrix.x }}` in a value of the workflow for one leg.
func ofLeg(v any, leg map[string]any) string {
	s := fmt.Sprint(v)
	for k, val := range leg {
		s = strings.ReplaceAll(s, "${{ matrix."+k+" }}", fmt.Sprint(val))
	}
	return s
}

func minutes(v any, leg map[string]any) int {
	n, _ := strconv.Atoi(ofLeg(v, leg))
	return n
}

type gitPlatformsWorkflow struct {
	Permissions map[string]string `yaml:"permissions"`
	Concurrency struct {
		Group            string `yaml:"group"`
		CancelInProgress any    `yaml:"cancel-in-progress"`
	} `yaml:"concurrency"`
	Jobs map[string]gitPlatformsJob `yaml:"jobs"`
}

func readGitPlatforms(t *testing.T) (gitPlatformsWorkflow, []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(moduleRoot(t), ".github", "workflows", "git-platforms.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var wf gitPlatformsWorkflow
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		t.Fatalf("git-platforms.yml: %v", err)
	}
	return wf, raw
}

func TestGitPlatformsJobsAreNotRequiredChecks(t *testing.T) {
	wf, _ := readGitPlatforms(t)
	if len(wf.Jobs) != 2 {
		t.Fatalf("git-platforms.yml has %d jobs, want 2", len(wf.Jobs))
	}
	for key, j := range wf.Jobs {
		for _, required := range []string{lintJobName, testJobName} {
			if j.Name == required || strings.HasPrefix(j.Name, required+" ") {
				t.Errorf("job %s is named %q, which main-protection requires", key, j.Name)
			}
		}
		if j.Name == "" {
			t.Errorf("job %s has no name", key)
		}
		if j.Needs != nil {
			t.Errorf("job %s has `needs`: it must not be gated by another job", key)
		}
		if j.RunsOn == "" || strings.Contains(j.RunsOn, "self-hosted") {
			t.Errorf("job %s runs-on %q: a hosted runner only (a self-hosted one would run a pull request's code on the lab)", key, j.RunsOn)
		}
		if j.RunsOn != "ubuntu-latest" && !strings.Contains(j.RunsOn, "matrix.os") {
			t.Errorf("job %s runs-on %q, want ubuntu-latest or the matrix", key, j.RunsOn)
		}
	}
	for _, j := range loadWorkflowJobs(t) {
		if strings.Contains(strings.ToLower(j.Name), "git") && strings.Contains(j.Name, "(") {
			t.Errorf("ci.yml job %q: the git platform jobs belong in git-platforms.yml", j.Name)
		}
	}
	body, _ := ciTaskBody(t)
	for _, s := range ciRunSteps(t, body) {
		if strings.HasPrefix(s, "test-git") {
			t.Errorf("[tasks.ci] runs %q: the git platform tests are not required, not a step of the required CI", s)
		}
	}
}

func TestGitPlatformsJobsTurnRedOnATestFailureOnly(t *testing.T) {
	wf, _ := readGitPlatforms(t)
	for key, j := range wf.Jobs {
		// D249: a job that turned a failure into a green check hid three platforms for a week (DEVDESK-1057)
		if isTrue(j.ContinueOnError) {
			t.Errorf("job %s: continue-on-error = %v, want none: a failing test must turn the job red (D249)", key, j.ContinueOnError)
		}
		for _, leg := range j.legs() {
			if minutes(j.TimeoutMinutes, leg) <= 0 {
				t.Errorf("job %s %v has no timeout-minutes", key, leg["label"])
			}
		}
		tests := -1
		for i, s := range j.Steps {
			if s.ID == "tests" {
				tests = i
				if isTrue(s.ContinueOnError) {
					t.Errorf("job %s: the tests step has continue-on-error = %v, want none: its failure is the job's (D249)", key, s.ContinueOnError)
				}
			} else if !isTrue(s.ContinueOnError) {
				t.Errorf("job %s step %d (%s%s): continue-on-error = %v, want true on every step but the tests: a setup step shows through the tests step, and the summary must still run", key, i, s.Uses, strings.TrimSpace(s.Run), s.ContinueOnError)
			}
			if strings.Contains(s.Run, "|| true") || strings.Contains(s.Run, "exit 0") {
				t.Errorf("job %s step %d masks its status in the script", key, i)
			}
		}
		if tests < 0 {
			t.Fatalf("job %s has no step with id tests", key)
		}
		for _, leg := range j.legs() {
			if run := ofLeg(j.Steps[tests].Run, leg); !strings.Contains(run, "mise run test-git") {
				t.Errorf("job %s: the tests step runs %q, want a `mise run test-git...` task", key, run)
			}
		}
		for _, leg := range j.legs() {
			if m, jm := minutes(j.Steps[tests].TimeoutMinutes, leg), minutes(j.TimeoutMinutes, leg); m <= 0 || m >= jm {
				t.Errorf("job %s %v: tests step timeout %d, job %d: the step must time out first so the summary runs", key, leg["label"], m, jm)
			}
		}
		last := j.Steps[len(j.Steps)-1]
		summary := -1
		for i, s := range j.Steps {
			if strings.Contains(s.Run, "go-test-summary.sh") {
				summary = i
				if strings.TrimSpace(s.If) != "always()" {
					t.Errorf("job %s: the summary step has `if: %s`, want always(): it runs after a failed test", key, s.If)
				}
				if !strings.Contains(s.Run, "::warning") || !strings.Contains(s.Run, "TEST_OUTCOME") {
					t.Errorf("job %s: the summary step raises no warning on the outcome of the tests", key)
				}
			}
		}
		if summary < tests {
			t.Errorf("job %s: summary step %d must come after the tests step %d", key, summary, tests)
		}
		if !strings.HasPrefix(last.Uses, "actions/cache/save@") {
			continue
		}
		cond := strings.Join(strings.Fields(last.If), " ")
		if !strings.Contains(cond, "refs/heads/main") || !strings.Contains(cond, "steps.tests.outcome == 'success'") {
			t.Errorf("job %s saves a cache on `if: %s`, want main and a passing run", key, cond)
		}
	}
}

func TestGitPlatformsWorkflowIsReadOnlyAndSecretFree(t *testing.T) {
	wf, raw := readGitPlatforms(t)
	if len(wf.Permissions) != 1 || wf.Permissions["contents"] != "read" {
		t.Errorf("permissions = %v, want exactly contents: read", wf.Permissions)
	}
	for key, j := range wf.Jobs {
		if len(j.Permissions) != 0 {
			t.Errorf("job %s sets permissions: the workflow-level set is the whole of it", key)
		}
	}
	for _, bad := range []string{"secrets.", "GITHUB_TOKEN", "github.token"} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("git-platforms.yml references %q: it receives no secret", bad)
		}
	}
	if !strings.Contains(string(raw), "persist-credentials: false") {
		t.Error("checkout must set persist-credentials: false")
	}
	g := wf.Concurrency.Group
	if !strings.Contains(g, "github.workflow") || !strings.Contains(g, "github.ref") || !strings.Contains(g, "github.event_name") || !strings.Contains(g, "github.event.schedule") {
		t.Errorf("concurrency group %q must hold the workflow, event, schedule and ref, so the crons and a push never cancel each other", g)
	}
	if c := strings.Join(strings.Fields(strings.TrimSpace(strings.Trim(strings.TrimSpace(wf.Concurrency.CancelInProgress.(string)), "${}"))), " "); c != "github.event_name == 'pull_request'" {
		t.Errorf("cancel-in-progress = %q, want it only for pull_request", c)
	}
}

func TestGitPlatformsTriggersAreSafeAndFiltered(t *testing.T) {
	_, raw := readGitPlatforms(t)
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var on *yaml.Node
	root := doc.Content[0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		if k := root.Content[i].Value; k == "on" || k == "true" {
			on = root.Content[i+1]
		}
	}
	if on == nil {
		t.Fatal("no `on:`")
	}
	got := triggerSet(on)
	for name := range got {
		switch name {
		case "push", "pull_request", "schedule", "workflow_dispatch":
		default:
			t.Errorf("triggers on %q: only push, pull_request, schedule and workflow_dispatch are allowed", name)
		}
	}
	for _, name := range []string{"push", "pull_request", "schedule", "workflow_dispatch"} {
		if _, ok := got[name]; !ok {
			t.Errorf("no %q trigger", name)
		}
	}
	for _, name := range []string{"push", "pull_request"} {
		n := got[name]
		var paths []string
		for i := 0; n != nil && i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == "paths" {
				for _, p := range n.Content[i+1].Content {
					paths = append(paths, p.Value)
				}
			}
		}
		joined := strings.Join(paths, " ")
		for _, want := range []string{"internal/git*/**", "internal/testutil/gitrepo/**", "internal/ui/gitgraph/**", ".github/workflows/git-platforms.yml"} {
			if !strings.Contains(joined, want) {
				t.Errorf("%s paths %v miss %q", name, paths, want)
			}
		}
	}
}

// The workflow is not in ci.yml's file, and ci.yml has neither its path filter nor
// its jobs: ci.yml keeps exactly the two required jobs.
func TestGitPlatformsStayOutOfCIYML(t *testing.T) {
	if strings.Contains(string(readWorkflow(t)), "test-git") {
		t.Error("ci.yml mentions test-git: the git platform jobs are not required and live in git-platforms.yml")
	}
}

// The three clocks are nested (DEVDESK-1057): go test's own -timeout (mise.toml) ends before the step that runs it,
// and the step before its job, so a hang is a failing test with its goroutines dumped, then a failed step, and the
// summary still runs. macOS ran gitview past the old 20 minutes; the limits were raised together.
func TestGitPlatformsTimeoutsAreNested(t *testing.T) {
	wf, _ := readGitPlatforms(t)
	for key, j := range wf.Jobs {
		for _, st := range j.Steps {
			if st.ID != "tests" {
				continue
			}
			for _, leg := range j.legs() {
				task := regexp.MustCompile(`mise run (test-git[a-z0-9:-]*)`).FindStringSubmatch(ofLeg(st.Run, leg))
				if task == nil {
					t.Fatalf("job %s: the tests step runs no test-git task", key)
				}
				m := regexp.MustCompile(`-timeout (\d+)m`).FindStringSubmatch(gitTaskRun(t, task[1]))
				if m == nil {
					t.Fatalf("[tasks.%s] has no `-timeout <n>m`", task[1])
				}
				goMin, _ := strconv.Atoi(m[1])
				step, job := minutes(st.TimeoutMinutes, leg), minutes(j.TimeoutMinutes, leg)
				if goMin >= step || step >= job {
					t.Errorf("job %s %v: go test %d min, step %d min, job %d min: want go test < step < job", key, leg["label"], goMin, step, job)
				}
			}
		}
	}
}

// gitTaskBody is the section of a task, its name quoted in the header when it holds a colon.
func gitTaskBody(t *testing.T, name string) string {
	t.Helper()
	header := name
	if strings.Contains(name, ":") {
		header = `"` + name + `"`
	}
	body, _ := miseSection(t, header)
	if body == "" {
		t.Fatalf("mise.toml has no [tasks.%s]", header)
	}
	return body
}

// gitTaskRun is the one-line command of a task.
func gitTaskRun(t *testing.T, name string) string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^run\s*=\s*"([^"]+)"`).FindStringSubmatch(gitTaskBody(t, name))
	if m == nil {
		t.Fatalf("[tasks.%s] has no one-line run", name)
	}
	return m[1]
}

// The task is one go command, without the race detector, so it runs under the cmd
// of mise on Windows and without a C compiler.
func TestGitPlatformsTasksAreOneGoCommandWithoutRace(t *testing.T) {
	for _, name := range []string{"test-git", "test-git:rest", "test-git:gitview-1", "test-git:gitview-2", "test-git-minimum"} {
		body, run := gitTaskBody(t, name), gitTaskRun(t, name)
		if !strings.HasPrefix(run, "go test ") {
			t.Fatalf("[tasks.%s] has no one-line `go test` run", name)
		}
		for _, bad := range []string{"-race", "&&", "|", ";", "$("} {
			if strings.Contains(run, bad) {
				t.Errorf("[tasks.%s] run holds %q", name, bad)
			}
		}
		if strings.Contains(body, "shell =") {
			t.Errorf("[tasks.%s] declares a shell", name)
		}
	}
}

// The git 2.32 job builds from a pinned source: official host, pinned sum, a check
// before anything is unpacked, and the version asserted before the tests run.
func TestGitMinimumJobBuildsFromAPinnedSource(t *testing.T) {
	wf, raw := readGitPlatforms(t)
	src := string(raw)
	if !regexp.MustCompile(`GIT_SHA256:\s*[0-9a-f]{64}\b`).MatchString(src) {
		t.Error("GIT_SHA256 is not a pinned 64-hex digest")
	}
	if !regexp.MustCompile(`GIT_VERSION:\s*2\.32\.\d+`).MatchString(src) {
		t.Error("GIT_VERSION is not a 2.32.x release")
	}
	if !strings.Contains(src, "https://mirrors.edge.kernel.org/pub/software/scm/git/") {
		t.Error("the source does not come from kernel.org")
	}
	var build, tests string
	for _, j := range wf.Jobs {
		for _, s := range j.Steps {
			if strings.Contains(s.Run, "sha256sum") {
				build = s.Run
			}
			if s.ID == "tests" && strings.Contains(s.Run, "test-git-minimum") {
				tests = s.Run
			}
		}
	}
	if build == "" {
		t.Fatal("no step checks the tarball with sha256sum")
	}
	if strings.Index(build, "sha256sum") > strings.Index(build, "tar -x") {
		t.Error("the tarball is unpacked before its checksum is verified")
	}
	if tests == "" {
		t.Fatal("no tests step runs test-git-minimum")
	}
	if !strings.Contains(tests, "git --version") || !strings.Contains(tests, "exit 1") {
		t.Error("the tests step must check `git --version` and refuse to run on another git")
	}
}

// Same actions as ci.yml, at the same version; none is added here.
func TestGitPlatformsUseOnlyTheActionsCIAdmits(t *testing.T) {
	admitted := map[string]bool{}
	for _, j := range loadWorkflowJobs(t) {
		for _, s := range j.Steps {
			if s.Uses != "" {
				admitted[s.Uses] = true
			}
		}
	}
	wf, _ := readGitPlatforms(t)
	for key, j := range wf.Jobs {
		for _, s := range j.Steps {
			if s.Uses != "" && !admitted[s.Uses] {
				t.Errorf("job %s uses %q, which ci.yml does not", key, s.Uses)
			}
		}
	}
}

// A cache key holds nothing a fork controls: no ref, branch, head or event text.
func TestGitPlatformsCacheKeysHoldNothingAForkControls(t *testing.T) {
	wf, _ := readGitPlatforms(t)
	forbidden := regexp.MustCompile(`github\.(head_ref|ref_name|ref|actor|event\.|sha)`)
	for key, j := range wf.Jobs {
		for _, s := range j.Steps {
			if !strings.HasPrefix(s.Uses, "actions/cache") {
				continue
			}
			k, _ := s.With["key"].(string)
			if k == "" {
				t.Errorf("job %s: a cache step has no key", key)
			}
			if forbidden.MatchString(k) {
				t.Errorf("job %s: cache key %q holds something a fork controls", key, k)
			}
		}
	}
}

// Nothing an attacker writes (a title, a branch name, a secret) is interpolated
// into a shell script.
func TestGitPlatformsRunFieldsInterpolateNothingUntrusted(t *testing.T) {
	wf, _ := readGitPlatforms(t)
	for key, j := range wf.Jobs {
		for i, s := range j.Steps {
			for _, bad := range []string{"github.event", "head_ref", "secrets[", "secrets."} {
				if strings.Contains(s.Run, bad) {
					t.Errorf("job %s step %d: run holds %q", key, i, bad)
				}
			}
		}
	}
}

// The sanitizing `tr` of the summary must run: GNU tr refuses a reversed range, and
// the step would die silently under pipefail.
func TestGitPlatformsSummaryTrCommandRuns(t *testing.T) {
	_, raw := readGitPlatforms(t)
	m := regexp.MustCompile(`tr -c ('[^']*') '_'`).FindStringSubmatch(string(raw))
	if m == nil {
		t.Fatal("no `tr -c '<set>' '_'` in the workflow")
	}
	set := strings.Trim(m[1], "'")
	cmd := exec.Command("tr", "-c", set, "_")
	cmd.Stdin = strings.NewReader("a)-b é\nc\n")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("tr -c %q: %v", set, err)
	}
	if got := string(out); got != "a)-b __\nc\n" {
		t.Errorf("tr output = %q", got)
	}
}
