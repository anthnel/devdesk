package testutil

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// DEVDESK-981 (D206): a Windows job runs the tests natively on a hosted runner,
// and it is NOT REQUIRED. It lives in its own workflow so ci.yml keeps exactly the
// two jobs main-protection requires (TestCIJobNamesAndOrderAreUnchanged), and it
// must stay out of that ruleset. Since D249 (DEVDESK-1057) a failing test turns it
// red, which a pull request shows without being blocked by it. These tests read
// windows.yml as YAML and mise.toml as text, like the guards of ci.yml.

const windowsJobName = "Test (Windows)"

type windowsStep struct {
	ID              string `yaml:"id"`
	If              string `yaml:"if"`
	Uses            string `yaml:"uses"`
	Run             string `yaml:"run"`
	Shell           string `yaml:"shell"`
	TimeoutMinutes  int    `yaml:"timeout-minutes"`
	ContinueOnError any    `yaml:"continue-on-error"`
}

type windowsDefaults struct {
	Run struct {
		Shell string `yaml:"shell"`
	} `yaml:"run"`
}

type windowsJob struct {
	Name            string            `yaml:"name"`
	RunsOn          string            `yaml:"runs-on"`
	ContinueOnError any               `yaml:"continue-on-error"`
	TimeoutMinutes  int               `yaml:"timeout-minutes"`
	Needs           any               `yaml:"needs"`
	Permissions     map[string]string `yaml:"permissions"`
	Defaults        windowsDefaults   `yaml:"defaults"`
	Steps           []windowsStep     `yaml:"steps"`
}

type windowsWorkflow struct {
	Permissions map[string]string `yaml:"permissions"`
	Concurrency struct {
		Group            string `yaml:"group"`
		CancelInProgress any    `yaml:"cancel-in-progress"`
	} `yaml:"concurrency"`
	Jobs map[string]windowsJob `yaml:"jobs"`
}

func readWindowsWorkflow(t *testing.T) (windowsWorkflow, []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(moduleRoot(t), ".github", "workflows", "windows.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var wf windowsWorkflow
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		t.Fatalf("windows.yml: %v", err)
	}
	return wf, raw
}

func windowsJobOf(t *testing.T) (windowsJob, []byte) {
	t.Helper()
	wf, raw := readWindowsWorkflow(t)
	var found []windowsJob
	for _, j := range wf.Jobs {
		found = append(found, j)
	}
	if len(found) != 1 || found[0].Name != windowsJobName {
		t.Fatalf("windows.yml has %d job(s), want exactly one named %q", len(found), windowsJobName)
	}
	return found[0], raw
}

func isTrue(v any) bool { return fmt.Sprint(v) == "true" }

// The check must never share a name with a required one: a required context is
// matched by name, and a Windows job that took it would block every merge.
func TestTheWindowsJobIsNotARequiredCheck(t *testing.T) {
	job, _ := windowsJobOf(t)
	for _, required := range []string{lintJobName, testJobName} {
		if job.Name == required {
			t.Errorf("the Windows job is named %q, which main-protection requires", required)
		}
	}
	if job.RunsOn != "windows-latest" {
		t.Errorf("runs-on = %q, want windows-latest (a hosted runner: a self-hosted one would run a pull request's code on the lab)", job.RunsOn)
	}
	if job.Needs != nil {
		t.Errorf("the Windows job has `needs: %v`: it must not wait for, or be gated by, another job", job.Needs)
	}
}

// Not required, but red on a failing test (D249): neither the job nor the step that
// runs the tests carries continue-on-error, so the failure is the job's and the
// run's; a green check that hid its failures is what kept Windows untested for a
// week (DEVDESK-1057).
func TestTheWindowsJobTurnsRedOnATestFailure(t *testing.T) {
	job, _ := windowsJobOf(t)
	if isTrue(job.ContinueOnError) {
		t.Errorf("job continue-on-error = %v, want none: a failing test must turn the job red (D249)", job.ContinueOnError)
	}
	var runs *windowsStep
	for i, s := range job.Steps {
		if strings.TrimSpace(s.Run) != "" && strings.Contains(s.Run, "mise run test-windows") {
			runs = &job.Steps[i]
		}
	}
	if runs == nil {
		t.Fatal("no step runs `mise run test-windows`")
	}
	if isTrue(runs.ContinueOnError) {
		t.Errorf("the step that runs the tests has continue-on-error = %v, want none: its failure is the job's (D249)", runs.ContinueOnError)
	}
	if strings.Contains(runs.Run, "|| true") || strings.Contains(runs.Run, "exit 0") {
		t.Errorf("the test step masks its status in the script (%q): a failing test must fail the step", runs.Run)
	}
}

func TestTheWindowsWorkflowHasReadOnlyPermissionsAndNoSecret(t *testing.T) {
	wf, raw := readWindowsWorkflow(t)
	if len(wf.Permissions) != 1 || wf.Permissions["contents"] != "read" {
		t.Errorf("workflow permissions = %v, want exactly contents: read", wf.Permissions)
	}
	job, _ := windowsJobOf(t)
	if len(job.Permissions) != 0 {
		t.Errorf("job permissions = %v: the workflow-level set is the whole of it", job.Permissions)
	}
	if strings.Contains(string(raw), "secrets.") {
		t.Error("windows.yml references a secret: the Windows job receives none")
	}
}

// The workflow runs the mise task and the task does what the workflow promises:
// native tests without the race detector (it needs cgo and a C compiler there).
func TestTheWindowsTaskIsNativeAndWithoutRace(t *testing.T) {
	body, all := miseSection(t, "test-windows")
	if !all["test-windows"] || body == "" {
		t.Fatal("mise.toml has no [tasks.test-windows]")
	}
	run := regexp.MustCompile(`(?m)^run\s*=\s*"([^"]+)"`).FindStringSubmatch(body)
	if run == nil {
		t.Fatal("[tasks.test-windows] has no one-line run")
	}
	cmd := run[1]
	if !strings.HasPrefix(cmd, "go test ") {
		t.Errorf("run = %q, want a single go test command (no POSIX syntax: mise runs it under cmd on Windows)", cmd)
	}
	for _, bad := range []string{"-race", "&&", "|", ";", "$("} {
		if strings.Contains(cmd, bad) {
			t.Errorf("run = %q holds %q", cmd, bad)
		}
	}
	if strings.Contains(body, "shell =") {
		t.Error("[tasks.test-windows] declares a shell: it must run under the default one on every platform")
	}
	job, _ := windowsJobOf(t)
	runsTask := false
	for _, s := range job.Steps {
		if strings.Contains(s.Run, "mise run test-windows") {
			runsTask = true
		}
	}
	if !runsTask {
		t.Error("no step of the Windows job runs `mise run test-windows`")
	}
}

// ci.yml stays the two required jobs, and `mise run ci` (which mirrors it) does
// not grow a Windows step: the Windows run is a separate thing, not required.
func TestTheWindowsJobIsNotPartOfCIOrMiseCI(t *testing.T) {
	for _, j := range loadWorkflowJobs(t) {
		if strings.Contains(strings.ToLower(j.Name), "windows") {
			t.Errorf("ci.yml job %q: the Windows job belongs in windows.yml", j.Name)
		}
	}
	body, _ := ciTaskBody(t)
	for _, s := range ciRunSteps(t, body) {
		if strings.Contains(s, "windows") && s != "vet-windows" && s != "lint-windows" {
			t.Errorf("[tasks.ci] runs %q: the Windows tests are not required, not a step of the required CI", s)
		}
	}
}

// triggersOf reads the `on:` of a workflow from the decoded YAML, in the three
// forms GitHub accepts (a name, a list of names, a map of names), so a trigger
// cannot be hidden from a text search by writing it in flow style.
func triggersOf(t *testing.T, raw []byte) map[string]*yaml.Node {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	root := doc.Content[0]
	var on *yaml.Node
	for i := 0; i+1 < len(root.Content); i += 2 {
		if k := root.Content[i].Value; k == "on" || k == "true" {
			on = root.Content[i+1]
		}
	}
	if on == nil {
		t.Fatal("windows.yml has no `on:`")
	}
	return triggerSet(on)
}

func triggerSet(on *yaml.Node) map[string]*yaml.Node {
	out := map[string]*yaml.Node{}
	switch on.Kind {
	case yaml.ScalarNode:
		out[on.Value] = nil
	case yaml.SequenceNode:
		for _, c := range on.Content {
			out[c.Value] = nil
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(on.Content); i += 2 {
			out[on.Content[i].Value] = on.Content[i+1]
		}
	}
	return out
}

// The code a pull request brings never runs with the repository's token or
// secrets: only pull_request (read-only for a fork) and push to main.
func TestTheWindowsWorkflowRunsOnPullRequestAndPushToMainOnly(t *testing.T) {
	_, raw := readWindowsWorkflow(t)
	got := triggersOf(t, raw)
	for name := range got {
		if name != "pull_request" && name != "push" {
			t.Errorf("windows.yml triggers on %q: only pull_request and push to main are allowed (pull_request_target and workflow_run run a pull request's code with the token)", name)
		}
	}
	for _, name := range []string{"pull_request", "push"} {
		if _, ok := got[name]; !ok {
			t.Errorf("windows.yml has no %q trigger", name)
		}
	}
	push := got["push"]
	var branches []string
	if push != nil && push.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(push.Content); i += 2 {
			if push.Content[i].Value == "branches" {
				for _, b := range push.Content[i+1].Content {
					branches = append(branches, b.Value)
				}
			}
		}
	}
	if strings.Join(branches, ",") != "main" {
		t.Errorf("push branches = %v, want [main]", branches)
	}
	if pr := got["pull_request"]; pr != nil && len(pr.Content) > 0 {
		t.Errorf("pull_request has a filter: a path or branch filter must not hide the job from a pull request")
	}
}

// A new push to the same ref cancels the older run, as in ci.yml, and a workflow
// of another name does not share the group.
func TestTheWindowsWorkflowCancelsOlderRuns(t *testing.T) {
	wf, _ := readWindowsWorkflow(t)
	if g := wf.Concurrency.Group; !strings.Contains(g, "github.workflow") || !strings.Contains(g, "github.ref") {
		t.Errorf("concurrency group = %q, want one made of github.workflow and github.ref", g)
	}
	if !isTrue(wf.Concurrency.CancelInProgress) {
		t.Errorf("concurrency cancel-in-progress = %v, want true", wf.Concurrency.CancelInProgress)
	}
}

// The summary runs whatever the tests did, a failure included, and raises a warning
// on it; the steps run under bash with pipefail (the test step pipes to tee, and a
// pipe without it would report tee's status); and every step but the tests carries
// continue-on-error, the setup and the cache ones included, so a failed checkout or
// toolchain shows through the tests step (which then fails) and the summary still runs.
func TestTheWindowsJobSummarizesWhateverHappensAndRunsUnderBash(t *testing.T) {
	job, _ := windowsJobOf(t)
	summary, tests := -1, -1
	for i, s := range job.Steps {
		if s.ID != "tests" && !isTrue(s.ContinueOnError) {
			t.Errorf("step %d (%s%s) has continue-on-error = %v, want true on every step but the tests", i, s.Uses, strings.TrimSpace(s.Run), s.ContinueOnError)
		}
		if strings.Contains(s.Run, "go-test-summary.sh") {
			summary = i
		}
		if strings.Contains(s.Run, "mise run test-windows") {
			tests = i
		}
	}
	if summary < 0 || tests < 0 {
		t.Fatalf("the job has a summary step at %d and a test step at %d, want both", summary, tests)
	}
	if summary < tests {
		t.Errorf("the summary step (%d) runs before the test step (%d)", summary, tests)
	}
	if got := strings.TrimSpace(job.Steps[summary].If); got != "always()" {
		t.Errorf("the summary step has `if: %s`, want `always()`", got)
	}
	if run := job.Steps[summary].Run; !strings.Contains(run, "::warning") || !strings.Contains(run, "TEST_OUTCOME") {
		t.Error("the summary step raises no warning on the outcome of the tests")
	}
	for _, i := range []int{tests, summary} {
		shell := job.Steps[i].Shell
		if shell == "" {
			shell = job.Defaults.Run.Shell
		}
		if shell != "bash" {
			t.Errorf("step %d runs under shell %q, want bash (explicit `bash` adds -eo pipefail)", i, shell)
		}
	}
	if m := job.Steps[tests].TimeoutMinutes; m <= 0 || m >= job.TimeoutMinutes {
		t.Errorf("the test step has timeout-minutes %d and the job %d: the step must time out first, so the summary step has time to run", m, job.TimeoutMinutes)
	}
	save := -1
	for i, s := range job.Steps {
		if strings.HasPrefix(s.Uses, "actions/cache/save@") {
			save = i
		}
	}
	if save < 0 {
		t.Fatal("the job has no actions/cache/save step")
	}
	cond := strings.Join(strings.Fields(job.Steps[save].If), " ")
	if !strings.Contains(cond, "steps.tests.outcome == 'success'") || !strings.Contains(cond, "refs/heads/main") {
		t.Errorf("the cache is saved on `if: %s`, want main and `steps.tests.outcome == 'success'`: a failed run never writes a cache", cond)
	}
	if job.Steps[tests].ID != "tests" {
		t.Errorf("the test step has id %q, want tests (the cache condition reads steps.tests.outcome)", job.Steps[tests].ID)
	}
}

// The actions are the ones ci.yml already admits, at the same version: a new
// action in a workflow that runs a pull request's code is a decision, not a side
// effect.
func TestTheWindowsJobUsesOnlyTheActionsCIAdmits(t *testing.T) {
	admitted := map[string]bool{}
	for _, j := range loadWorkflowJobs(t) {
		for _, s := range j.Steps {
			if s.Uses != "" {
				admitted[s.Uses] = true
			}
		}
	}
	job, _ := windowsJobOf(t)
	for _, s := range job.Steps {
		if s.Uses != "" && !admitted[s.Uses] {
			t.Errorf("windows.yml uses %q, which ci.yml does not: add it there first, or reuse an admitted action", s.Uses)
		}
	}
}

// The detector reads every spelling of `on:`.
func TestTheTriggerReaderSeesEveryForm(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{"a name", "on: pull_request_target\n", []string{"pull_request_target"}},
		{"a flow list", "on: [pull_request, workflow_run]\n", []string{"pull_request", "workflow_run"}},
		{"a block list", "on:\n  - push\n  - pull_request_target\n", []string{"push", "pull_request_target"}},
		{"a map", "on:\n  push:\n    branches: [main]\n  workflow_run: {}\n", []string{"push", "workflow_run"}},
		{"a flow map", "on: {pull_request_target: {}}\n", []string{"pull_request_target"}},
		{"an empty flow map", "on: {}\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for name := range triggersOf(t, []byte(tt.src)) {
				got = append(got, name)
			}
			slices.Sort(got)
			want := slices.Clone(tt.want)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("triggers = %v, want %v", got, want)
			}
		})
	}
}
