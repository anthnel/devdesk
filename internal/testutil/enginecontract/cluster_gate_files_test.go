package enginecontract_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The cluster suite has its own variable (DEVDESK_CLUSTER_CONTRACT_TOOL, which contract.sh writes in the
// environment of the test binary in the VM) and its own tasks. Neither may open anything on its own:
//
//   - no line of mise.toml or of a workflow sets the variable of the suite, in a comment or in the
//     description of a task excepted (the engine gate's own guard, gate_files_test.go, already covers
//     every name that starts with DEVDESK_ENGINE_CONTRACT);
//   - `cluster-contract` and `cluster-contract:record` run contract.sh with --suite cluster, say in their
//     description that the gate is opened by the user for the one command, and are not a dependency or a
//     step of ci, check, test or test-race;
//   - no workflow runs them.
//
// The opt-in of the versions check (DEVDESK_CLUSTER_CONTRACT_IMAGES, OC-97) is stricter: contract.sh
// is the one file that may set it.
//
// Limits: same as gate_files_test.go (a name assembled at run time, a script a task calls).

const clusterGateVariable = "DEVDESK_CLUSTER_CONTRACT"

// namesVariable reports the lines of text that name variable where it could be set.
func namesVariable(text, variable string, mise bool) []int {
	var lines []int
	for i, line := range strings.Split(text, "\n") {
		if !strings.Contains(line, variable) {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") || (mise && strings.HasPrefix(trimmed, "description")) {
			continue
		}
		lines = append(lines, i+1)
	}
	return lines
}

func TestNothingOpensTheClusterContractGate(t *testing.T) {
	root := repoRoot(t)
	mise := readFile(t, filepath.Join(root, "mise.toml"))
	if !strings.Contains(mise, "[tasks.ci]") {
		t.Fatal("mise.toml is not the one of the project (the guard would pass on nothing)")
	}
	for _, line := range namesVariable(mise, clusterGateVariable, true) {
		t.Errorf("mise.toml:%d names %s outside a comment or a description: a task must never choose the suite", line, clusterGateVariable)
	}
	workflows, err := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.y*ml"))
	if err != nil || len(workflows) == 0 {
		t.Fatalf("no workflow found (%v): the guard would pass on nothing", err)
	}
	for _, w := range workflows {
		for _, line := range namesVariable(readFile(t, w), clusterGateVariable, false) {
			t.Errorf("%s:%d names %s: a workflow must never open the cluster contracts", filepath.Base(w), line, clusterGateVariable)
		}
	}
}

func TestNamesVariableOnSources(t *testing.T) {
	tests := []struct {
		name string
		text string
		mise bool
		want []int
	}{
		{"an env table", "[tasks.x]\nenv = { DEVDESK_CLUSTER_CONTRACT_TOOL = \"kind\" }\n", true, []int{2}},
		{"a run line", "[tasks.x]\nrun = \"DEVDESK_CLUSTER_CONTRACT_TOOL=kind go test ./...\"\n", true, []int{2}},
		{"a description", "[tasks.x]\ndescription = \"DEVDESK_CLUSTER_CONTRACT_TOOL\"\n", true, nil},
		{"a comment", "# DEVDESK_CLUSTER_CONTRACT_TOOL\n", true, nil},
		{"a workflow description key is not an exemption", "      description: DEVDESK_CLUSTER_CONTRACT_TOOL\n", false, []int{1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := namesVariable(tt.text, clusterGateVariable, tt.mise); !slices.Equal(got, tt.want) {
				t.Errorf("namesVariable() = %v, want %v", got, tt.want)
			}
		})
	}
}

const (
	clusterImagesVariable = "DEVDESK_CLUSTER_CONTRACT_IMAGES"
	contractScript        = "tools/engine-vms/contract.sh"
)

// holdersOf lists the files under root, by slash path, that name variable outside a comment. Go tests
// (they read it), documentation and the plans are not read.
func holdersOf(t *testing.T, root, variable string) []string {
	t.Helper()
	var holders []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			switch rel {
			case ".git", ".worktrees", ".claude", ".entire", "bin", "docs", "docs-site":
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || strings.HasSuffix(rel, "_test.go") || strings.HasSuffix(rel, ".md") {
			return nil
		}
		for _, line := range strings.Split(readFile(t, path), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.Contains(line, variable) && !strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, "//") {
				holders = append(holders, rel)
				break
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return holders
}

func TestOnlyTheContractScriptSetsTheEveryNodeImageOptIn(t *testing.T) {
	got := holdersOf(t, repoRoot(t), clusterImagesVariable)

	if want := []string{contractScript}; !slices.Equal(got, want) {
		t.Errorf("files that name %s = %v, want %v: it is set by contract.sh --all-node-images and nowhere else", clusterImagesVariable, got, want)
	}
}

// task is the body of a [tasks.<name>] table of mise.toml: every line up to the next table.
func task(t *testing.T, mise, name string) string {
	t.Helper()
	header := regexp.MustCompile(`(?m)^\[tasks\.(` + regexp.QuoteMeta(name) + `|"` + regexp.QuoteMeta(name) + `")\]\s*$`)
	loc := header.FindStringIndex(mise)
	if loc == nil {
		t.Fatalf("mise.toml has no task %q", name)
	}
	body := mise[loc[1]:]
	if next := regexp.MustCompile(`(?m)^\[`).FindStringIndex(body); next != nil {
		body = body[:next[0]]
	}
	return body
}

func TestTheClusterContractTasksRunTheClusterSuite(t *testing.T) {
	mise := readFile(t, filepath.Join(repoRoot(t), "mise.toml"))
	tests := []struct {
		name string
		run  string
		// words the description says: what the user must know before running a task that creates clusters
		says []string
	}{
		{"cluster-contract", `run = "bash tools/engine-vms/contract.sh --suite cluster verify"`,
			[]string{"DEVDESK_ENGINE_CONTRACT=1", "never exported", "CI", "kind <n|n1>", "--engine"}},
		{"cluster-contract:record", `run = "bash tools/engine-vms/contract.sh --suite cluster record"`,
			[]string{"DEVDESK_ENGINE_CONTRACT=1", "never exported", "CI", "DEVDESK_FIXTURE_DENYLIST", "kind <n|n1>", "--engine", "--keep-out"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := task(t, mise, tt.name)

			if !strings.Contains(body, tt.run) {
				t.Errorf("task %s does not contain the line %s:\n%s", tt.name, tt.run, body)
			}
			var description string
			for _, line := range strings.Split(body, "\n") {
				if strings.HasPrefix(strings.TrimSpace(line), "description") {
					description = line
				}
			}
			if description == "" {
				t.Fatalf("task %s has no description", tt.name)
			}
			for _, w := range tt.says {
				if !strings.Contains(description, w) {
					t.Errorf("the description of %s does not say %q:\n%s", tt.name, w, description)
				}
			}
			for _, banned := range []string{"DEVDESK_ENGINE_CONTRACT=1 ", "env =", "depends"} {
				if strings.Contains(strings.Join(nonDescription(body), "\n"), banned) {
					t.Errorf("task %s outside its description contains %q: it must open nothing and chain nothing:\n%s", tt.name, banned, body)
				}
			}
		})
	}
}

func nonDescription(body string) []string {
	var out []string
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "description") {
			out = append(out, line)
		}
	}
	return out
}

// A task that creates clusters for minutes is run by hand: nothing a check runs may reach it.
func TestTheClusterContractTasksAreOutsideTheStandardChecks(t *testing.T) {
	root := repoRoot(t)
	mise := readFile(t, filepath.Join(root, "mise.toml"))
	for _, name := range []string{"ci", "check", "test", "test-race", "build", "lint"} {
		body := task(t, mise, name)
		if strings.Contains(body, "cluster-contract") {
			t.Errorf("task %s mentions cluster-contract: the standard checks must never create a cluster:\n%s", name, body)
		}
	}
	workflows, err := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.y*ml"))
	if err != nil || len(workflows) == 0 {
		t.Fatalf("no workflow found (%v)", err)
	}
	for _, w := range workflows {
		if strings.Contains(readFile(t, w), "cluster-contract") {
			t.Errorf("%s mentions cluster-contract: a workflow must never run the cluster contracts", filepath.Base(w))
		}
	}
	// The same task list, read the other way: nothing but the two tasks and the script names the suite.
	var holders []string
	for _, section := range regexp.MustCompile(`(?m)^\[tasks\.("?[^\]"]+"?)\]`).FindAllStringSubmatch(mise, -1) {
		name := strings.Trim(section[1], `"`)
		if strings.Contains(task(t, mise, name), "--suite cluster") {
			holders = append(holders, name)
		}
	}
	slices.Sort(holders)
	if want := []string{"cluster-contract", "cluster-contract:record"}; !slices.Equal(holders, want) {
		t.Errorf("tasks that run the cluster suite = %v, want %v", holders, want)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
