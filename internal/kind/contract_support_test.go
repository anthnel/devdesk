package kind

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/cluster"
	"github.com/anthnel/devdesk/internal/docker"
	"github.com/anthnel/devdesk/internal/engine"
	"github.com/anthnel/devdesk/internal/enginefixture"
	"github.com/anthnel/devdesk/internal/netproxy"
	"github.com/anthnel/devdesk/internal/testutil/enginecontract"
)

// The support of the cluster tool contracts (the *_contract_test.go files of this package). Every contract starts
// with requireEngine; it reaches a real engine and a real cluster tool, outside CI, in the test VMs
// (DEVDESK_ENGINE_CONTRACT=1 mise run cluster-contract). What a contract may ask of the tool is the allow list
// clusterArgvRule, which the recorder applies to every run before it starts; what a contract creates is a
// cluster named ddc-<run>-<role>, and only those are deleted by the cleanup.

// contractWorkers is the number of workers of the scenario of the lab (OC-91: one control plane and one worker,
// on the four configurations). Three workers do not get created reliably on the lab VMs: stop and start of that
// shape are proven by docs/measurements/2026-12-26-cluster-power-workers.md (OC-95).
const contractWorkers = 1

// The registry of the mirror scenario (OC-90): a host that resolves nowhere, its directory under the home of the
// contract (so the recorder's home placeholder covers it), and where the node's runtime reads it, written out here
// rather than computed by the code under test.
const (
	mirrorHost     = "ddc-probe.invalid"
	mirrorDirName  = "mirror"
	mirrorNodePath = "/etc/containerd/certs.d/" + mirrorHost
	mirrorHosts    = "server = \"http://127.0.0.1:9\"\n[host.\"http://127.0.0.1:9\"]\n  capabilities = [\"pull\",\"resolve\"]\n"
)

// reporter is what the recorder reports to: a testing.TB, or a spy.
type reporter interface {
	Helper()
	Errorf(format string, args ...any)
}

// errNotContracted is wrapped by the error of a run the contract may not make; errCutExchange by the error of
// an exchange whose output was cut, which no fixture may hold.
var (
	errNotContracted = errors.New("call refused: not allowed in a contract")
	errCutExchange   = errors.New("exchange refused: the output of the tool was cut")
)

// clusterExchange is one run of the tool the recorder saw.
type clusterExchange struct {
	Argv     []string
	Stdin    []byte
	Exit     int
	Stdout   []byte
	Stderr   []byte
	Duration time.Duration
}

// ruleFunc judges one run of the tool before it starts: nil lets it start.
type ruleFunc func(argv []string, stdin []byte) error

// rolePattern is what follows ddc-<run>- in the name of a cluster of the run.
var rolePattern = regexp.MustCompile(`^[a-z0-9]{1,16}$`)

// clusterArgvRule is the allow list of what a contract may ask the tool, read word by word: `version` and
// `get clusters` (no stdin), and `create cluster` and `delete cluster` on a cluster named ddc-<run>-<role> of a
// role the contract declares (a, port, w, m, g, i, and k0 to k3 for the Kubernetes versions; a deletion also ghost; the run id itself must be a valid one), whose words are exactly those of createArgv and
// deleteArgv for the dedicated kubeconfig under home, in that order, with nothing after them. A creation takes
// the configuration stdinOf returns for its role, byte for byte; a deletion takes no stdin. Anything else, an
// option where the verb belongs included, is refused with the argv in the message.
func clusterArgvRule(runID, home string, stdinOf func(role string) ([]byte, error)) ruleFunc {
	return func(argv []string, stdin []byte) error {
		refuse := func(format string, args ...any) error {
			return fmt.Errorf("%s: %q", fmt.Sprintf(format, args...), argv)
		}
		if !enginecontract.ValidRunID(runID) {
			return refuse("the run id %q is not a run id: no name can belong to it", runID)
		}
		if !filepath.IsAbs(home) {
			return refuse("the home of the contract is not an absolute path")
		}
		if len(argv) == 0 {
			return refuse("no argument")
		}
		if strings.HasPrefix(argv[0], "-") {
			return refuse("an option where the verb belongs")
		}
		switch {
		case slices.Equal(argv, []string{"version"}), slices.Equal(argv, []string{"get", "clusters"}):
			if len(stdin) != 0 {
				return refuse("this run takes no stdin")
			}
			return nil
		}
		if len(argv) < 2 || argv[1] != "cluster" || (argv[0] != "create" && argv[0] != "delete") {
			return refuse("not in the allow list")
		}
		if len(argv) < 4 || argv[2] != "--name" {
			return refuse("word 2 must be --name followed by the name")
		}
		name := argv[3]
		role, ok := strings.CutPrefix(name, "ddc-"+runID+"-")
		if !ok || !rolePattern.MatchString(role) {
			return refuse("the cluster %q is not ddc-%s-<role>", name, runID)
		}
		allowed := []string{"a", "port", "w", "m", "g", "i", "k0", "k1", "k2", "k3"}
		if argv[0] == "delete" {
			allowed = append(allowed, "ghost")
		}
		if !slices.Contains(allowed, role) {
			return refuse("the role %q of the cluster %q is not one of %v for %s", role, name, allowed, argv[0])
		}
		parsed, err := cluster.ParseName(name)
		if err != nil {
			return refuse("the name %q is not a cluster name: %v", name, err)
		}
		kubeconfig, err := cluster.KubeconfigPath(home, parsed)
		if err != nil {
			return refuse("no dedicated kubeconfig: %v", err)
		}
		var want []string
		if argv[0] == "create" {
			want = createArgv(parsed, kubeconfig, waitArg(0))
		} else {
			want = deleteArgv(parsed, kubeconfig)
		}
		for i, w := range want {
			if i >= len(argv) {
				return refuse("missing %q", w)
			}
			if argv[i] != w {
				return refuse("word %d is %q, want %q (the words come in this order, each one word)", i, argv[i], w)
			}
		}
		if len(argv) > len(want) {
			return refuse("unexpected word %q", argv[len(want)])
		}
		if argv[0] == "delete" {
			if len(stdin) != 0 {
				return refuse("a deletion takes no stdin")
			}
			return nil
		}
		wantStdin, err := stdinOf(role)
		if err != nil {
			return refuse("the contract wrote down no configuration for the role %q: %v", role, err)
		}
		if !bytes.Equal(stdin, wantStdin) {
			return refuse("the stdin is not the configuration the contract built for the role %q", role)
		}
		return nil
	}
}

// recordingRunner is the toolRunner of a cluster contract: it judges each run with the allow list, checks the
// environment the child would get, runs it through inner and keeps the exchange. A refusal fails the test through
// rep and returns an error that wraps errNotContracted, so the tool never starts.
type recordingRunner struct {
	rep    reporter
	inner  toolRunner
	allow  ruleFunc
	engine string
	mu     sync.Mutex
	log    []clusterExchange
}

// newRecordingRunner wraps inner; engineName is the engine the tool must be pointed at.
func newRecordingRunner(rep reporter, inner toolRunner, allow ruleFunc, engineName string) *recordingRunner {
	return &recordingRunner{rep: rep, inner: inner, allow: allow, engine: engineName}
}

func (r *recordingRunner) LookPath() (string, error) { return r.inner.LookPath() }

// checkChildEnv checks the environment a run would give the tool: an explicit one (never the whole environment
// of the process), no KUBECONFIG, no KIND_ variable, the provider set once and equal to the engine of the run.
func checkChildEnv(env []string, engineName string) error {
	if env == nil {
		return errors.New("no environment: the child would get the whole one of the process")
	}
	providers := 0
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		switch {
		case name == kubeconfigVariable:
			return errors.New("the environment of the tool holds KUBECONFIG")
		case name == providerVariable:
			providers++
			if value != engineName {
				return fmt.Errorf("%s is not the engine of the run (%s)", providerVariable, engineName)
			}
		case strings.HasPrefix(name, variablePrefix):
			return fmt.Errorf("the environment of the tool holds %s", name)
		}
	}
	if providers != 1 {
		return fmt.Errorf("%s must be set exactly once, it is set %d times", providerVariable, providers)
	}
	return nil
}

func (r *recordingRunner) Run(ctx context.Context, env []string, inv invocation) (outcome, error) {
	r.rep.Helper()
	refuse := func(err error) (outcome, error) {
		err = fmt.Errorf("%w: %q: %w", errNotContracted, inv.Args, err)
		r.rep.Errorf("%v", err)
		return outcome{}, err
	}
	if err := r.allow(inv.Args, inv.Stdin); err != nil {
		return refuse(err)
	}
	if err := checkChildEnv(env, r.engine); err != nil {
		return refuse(err)
	}
	start := time.Now()
	out, err := r.inner.Run(ctx, env, inv)
	if err != nil {
		return out, err
	}
	if out.Truncated || out.StdoutCut {
		err := fmt.Errorf("%w: %q", errCutExchange, inv.Args)
		r.rep.Errorf("%v", err)
		return out, err
	}
	r.mu.Lock()
	r.log = append(r.log, clusterExchange{Argv: slices.Clone(inv.Args), Stdin: bytes.Clone(inv.Stdin), Exit: out.ExitCode,
		Stdout: bytes.Clone(out.Stdout), Stderr: bytes.Clone(out.Stderr), Duration: time.Since(start)})
	r.mu.Unlock()
	return out, nil
}

// count is the number of exchanges kept so far; since, discardSince and exchanges read and trim the journal.
func (r *recordingRunner) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.log)
}

func (r *recordingRunner) since(n int) []clusterExchange {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.log[min(n, len(r.log)):])
}

func (r *recordingRunner) discardSince(n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.log = r.log[:min(n, len(r.log))]
}

func (r *recordingRunner) exchanges() []clusterExchange { return r.since(0) }

// clusterOps is what the cleanup needs of a backend.
type clusterOps interface {
	List(ctx context.Context) ([]cluster.Cluster, error)
	Delete(ctx context.Context, name cluster.Name, kubeconfig string) error
}

// cleanupClusters deletes the clusters of the run, and only those: a listed name that is exactly
// ddc-<run>-<role> is deleted with its dedicated kubeconfig under home, then the list is read again and a name of
// the run that is still there is a failure. Any other name is returned as foreign and left alone (the node
// sentinel of contract.sh is one). It refuses a run id or a home that is not valid before it lists anything.
func cleanupClusters(ctx context.Context, b clusterOps, runID, home string) (foreign []string, err error) {
	if !enginecontract.ValidRunID(runID) {
		return nil, fmt.Errorf("cleanup refused: %q is not a run id", runID)
	}
	if !filepath.IsAbs(home) {
		return nil, fmt.Errorf("cleanup refused: the home %q is not absolute", home)
	}
	ours := regexp.MustCompile(`^ddc-` + regexp.QuoteMeta(runID) + `-[a-z0-9]{1,16}$`)
	list, err := b.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("cleanup: listing the clusters: %w", err)
	}
	var failures []error
	deleted := 0
	for _, c := range list {
		if !ours.MatchString(c.Name) {
			foreign = append(foreign, c.Name)
			continue
		}
		name, parseErr := cluster.ParseName(c.Name)
		var path string
		if parseErr == nil {
			path, parseErr = cluster.KubeconfigPath(home, name)
		}
		if parseErr != nil {
			failures = append(failures, fmt.Errorf("cleanup: %s: %w", c.Name, parseErr))
			continue
		}
		if err := b.Delete(ctx, name, path); err != nil {
			failures = append(failures, fmt.Errorf("cleanup: deleting %s: %w", c.Name, err))
			continue
		}
		deleted++
	}
	slices.Sort(foreign)
	if deleted > 0 {
		left, err := b.List(ctx)
		if err != nil {
			failures = append(failures, fmt.Errorf("cleanup: listing the clusters again: %w", err))
		}
		for _, c := range left {
			if ours.MatchString(c.Name) {
				failures = append(failures, fmt.Errorf("cleanup: %s is still listed after its deletion", c.Name))
			}
		}
	}
	return foreign, errors.Join(failures...)
}

// requireSentinelListed fails when the node sentinel of the run is not in the list: the tool then does not see
// the store the sentinel is in, and every "foreign clusters are left alone" assertion would pass on nothing.
func requireSentinelListed(clusters []cluster.Cluster, runID string) error {
	want := "ddc-sentinel-" + runID
	for _, c := range clusters {
		if c.Name == want {
			return nil
		}
	}
	return fmt.Errorf("the node sentinel %s is not listed: the tool does not see the store (HOME, XDG_DATA_HOME) the sentinel is in", want)
}

// createRetries is how many more attempts a creation gets after a failure of the kubeadm signature.
const createRetries = 2

// isKubeadmTimeout reports the one failure of a creation that a second attempt is expected to cure: kubeadm
// timing out at wait-control-plane on a ClusterRoleBinding it could not create, the class of a timeout with no
// cluster left. Anything else is a result, not noise.
func isKubeadmTimeout(err error) bool {
	var ce *cluster.Error
	if !errors.As(err, &ce) {
		return false
	}
	cause := ce.Cause()
	return ce.Class == cluster.ClassTimeout && !ce.ClusterLeft &&
		strings.Contains(cause, "wait-control-plane") && strings.Contains(cause, "unable to create ClusterRoleBinding")
}

// createRetrying runs create, and after a failure isKubeadmTimeout recognizes runs remove, tells onRetry and
// tries again, up to createRetries more times, unless the context ended. It returns how many attempts were made
// and the error of the last one.
func createRetrying(ctx context.Context, create, remove func(context.Context) error, onRetry func(attempt int, err error)) (int, error) {
	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return attempt - 1, err
		}
		err := create(ctx)
		if err == nil || !isKubeadmTimeout(err) || attempt > createRetries {
			return attempt, err
		}
		if cerr := ctx.Err(); cerr != nil {
			return attempt, cerr
		}
		if rmErr := remove(ctx); rmErr != nil {
			return attempt, fmt.Errorf("deleting the cluster before the next attempt: %w", rmErr)
		}
		onRetry(attempt, err)
	}
}

// contractHomeEnv is the environment that gives the contract a home of its own and keeps the engine store where
// it is: HOME is tempHome (the dedicated kubeconfigs and ~/.kube go there, never to the real home), while
// XDG_CONFIG_HOME and XDG_DATA_HOME are pinned to the values the machine had, or to their defaults under the real
// home, so the tool and the engine read the same store as the node sentinel. It refuses a relative real home or
// temporary home, and a temporary home that is the real one.
func contractHomeEnv(getenv func(string) string, tempHome string) ([]string, error) {
	real := getenv("HOME")
	if !filepath.IsAbs(real) {
		return nil, errors.New("HOME of the machine is not an absolute path: the engine store cannot be pinned")
	}
	if !filepath.IsAbs(tempHome) {
		return nil, fmt.Errorf("the temporary home %q must be an absolute path", tempHome)
	}
	if filepath.Clean(tempHome) == filepath.Clean(real) {
		return nil, errors.New("the temporary home is the real home of the user")
	}
	pin := func(name, fallback string) string {
		if v := getenv(name); filepath.IsAbs(v) {
			return name + "=" + v
		}
		return name + "=" + filepath.Join(real, fallback)
	}
	out := []string{"HOME=" + tempHome, pin("XDG_CONFIG_HOME", ".config"), pin("XDG_DATA_HOME", ".local/share")}
	slices.Sort(out)
	return out, nil
}

// probeEngine asks the engine the contract is about what it is, through docker.EngineIdentity. It answers a
// *enginecontract.SkipError when the run is not the cluster suite (Require then skips), and an error when the
// variable of the suite holds anything but the tool.
func probeEngine(tool enginefixture.Tool) (enginecontract.Engine, error) {
	if skip, refuse := enginecontract.DecideClusterSuite(os.Getenv); skip != "" {
		return enginecontract.Engine{}, &enginecontract.SkipError{Reason: skip}
	} else if refuse != "" {
		return enginecontract.Engine{}, errors.New(refuse)
	}
	previous := engine.Current()
	defer engine.SetCurrent(previous)
	engine.SetCurrent(engine.ShapeFor(string(tool)))
	id, err := docker.EngineIdentity(context.Background())
	if err != nil {
		return enginecontract.Engine{}, err
	}
	mode := enginefixture.Rootful
	if id.Rootless {
		mode = enginefixture.Rootless
	}
	return enginecontract.Engine{Tool: tool, Version: id.Version, Mode: mode}, nil
}

// contractCampaign is the campaign of the fixtures of the cluster tool.
const contractCampaign = "cluster-tool"

// clusterContract is what a cluster contract holds: the session, the backend opened on a home of the run, the
// recorder in front of the tool, and the requests built so far (the allow list reads the configuration of a
// role from them).
type clusterContract struct {
	t            testing.TB
	s            *enginecontract.Session
	b            cluster.Backend
	home         string
	toolVersion  string
	tool         cluster.Tool
	rec          *recordingRunner
	sentinelName string
	requests     map[string]cluster.Request
}

// requireEngine is the first statement of every contract (guard G5): the gate, the cluster suite, the lab mark,
// the engine and the tool on the same line of versions.env, the home of the run, the recorder and the cleanup.
func requireEngine(t *testing.T) *clusterContract {
	s := enginecontract.Require(t, probeEngine)
	return startContract(t, s)
}

// startContract builds the contract of a session Require accepted. The cleanup is registered before any
// creation, so it runs after the contract whatever the contract did.
func startContract(t *testing.T, s *enginecontract.Session) *clusterContract {
	t.Helper()
	s.RequireLab(t)
	c := &clusterContract{t: t, s: s, sentinelName: "ddc-sentinel-" + s.RunID, requests: map[string]cluster.Request{}}
	previousEngine := engine.Current()
	engine.SetCurrent(engine.ShapeFor(string(s.Engine.Tool)))
	t.Cleanup(func() { engine.SetCurrent(previousEngine) })

	c.home = t.TempDir()
	pairs, err := contractHomeEnv(os.Getenv, c.home)
	if err != nil {
		t.Fatal(err)
	}
	for _, kv := range pairs {
		name, value, _ := strings.Cut(kv, "=")
		t.Setenv(name, value)
	}
	b, err := Open(cluster.Env{Engine: string(s.Engine.Tool), Configured: string(s.Engine.Tool)})
	if err != nil {
		t.Fatalf("Open() = %v", err)
	}
	c.b = b
	previous := runner
	c.rec = newRecordingRunner(t, execRunner{}, clusterArgvRule(s.RunID, c.home, c.stdinOf), string(s.Engine.Tool))
	runner = c.rec
	t.Cleanup(func() { runner = previous })

	ctx, cancel := c.context(time.Minute)
	defer cancel()
	tool, err := b.Detect(ctx)
	if err != nil {
		t.Fatalf("Detect() = %v", err)
	}
	c.tool, c.toolVersion = tool, tool.Version
	versions, err := os.ReadFile(mustVersionsFile(t))
	if err != nil {
		t.Fatal(err)
	}
	supported, err := enginefixture.ParseVersions(versions)
	if err != nil {
		t.Fatal(err)
	}
	if err := enginecontract.CheckClusterLine(s.Engine, tool.Version, supported); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.cleanup) // before any creation: runs first, whatever the contract did
	return c
}

// mustVersionsFile is the versions.env the run reads (the one contract.sh copied to the VM).
func mustVersionsFile(t testing.TB) string {
	t.Helper()
	file, err := enginecontract.VersionsFile(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

// cleanup deletes the clusters of the run, reports what it left alone and fails the test when it could not.
func (c *clusterContract) cleanup() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	foreign, err := cleanupClusters(ctx, c.b, c.s.RunID, c.home)
	if len(foreign) > 0 {
		c.t.Logf("cleanup: clusters outside the run, left alone: %v", foreign)
	}
	if err != nil {
		c.t.Errorf("%v", err)
	}
}

// stdinOf is the configuration the contract built for a role: what the allow list expects on stdin.
func (c *clusterContract) stdinOf(role string) ([]byte, error) {
	req, ok := c.requests[role]
	if !ok {
		return nil, errors.New("no request was built for the role")
	}
	return nativeConfig(req)
}

// in is the contract bound to the test t, for a subtest: a helper that fails the test must fail the one that
// is running, not the parent, whose goroutine it is not. The recorder, the requests and the session are shared.
func (c *clusterContract) in(t testing.TB) *clusterContract {
	bound := *c
	bound.t = t
	return &bound
}

// name is the cluster ddc-<run>-<role>.
func (c *clusterContract) name(role string) cluster.Name {
	n, err := cluster.ParseName(enginecontract.ResourceName(c.s.RunID, role))
	if err != nil {
		c.t.Fatalf("name(%s) = %v", role, err)
	}
	return n
}

// kubeconfigOf is the dedicated kubeconfig of a cluster under the home of the contract.
func (c *clusterContract) kubeconfigOf(n cluster.Name) string {
	p, err := cluster.KubeconfigPath(c.home, n)
	if err != nil {
		c.t.Fatalf("KubeconfigPath(%s) = %v", n, err)
	}
	return p
}

// request is a creation of the default profile of the tool under test, with the given ports, for a role; it
// records the request, so the allow list accepts the configuration it produces.
func (c *clusterContract) request(role string, ports ...cluster.PortMapping) cluster.Request {
	n := c.name(role)
	profile := cluster.DefaultProfile(c.b.Capabilities(), c.tool)
	profile.Ports = ports
	req := cluster.Request{Name: n, Profile: profile, Kubeconfig: c.kubeconfigOf(n)}
	c.requests[role] = req
	return req
}

// requestWorkers is request with n workers, through the path of the creation form (Profile.WithWorkers).
func (c *clusterContract) requestWorkers(role string, n int) cluster.Request {
	req := c.request(role)
	req.Profile = req.Profile.WithWorkers(n)
	c.requests[role] = req
	return req
}

// requestImage is request with the node image of a Kubernetes version, through the path of the creation form
// (Profile.WithNodeImage).
func (c *clusterContract) requestImage(role, image string) cluster.Request {
	req := c.request(role)
	req.Profile = req.Profile.WithNodeImage(image)
	c.requests[role] = req
	return req
}

// context is a context bounded by d.
func (c *clusterContract) context(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), d)
}

// redaction is what the recorder replaces in an exchange of a scenario; see clusterRedaction.
func (c *clusterContract) redaction(scenario, verb string) enginefixture.Redaction {
	return clusterRedaction(c.s.RunID, c.home, c.b.Capabilities(), c.toolVersion, scenario, verb)
}

// failingScenarioIDs is how many ids nobody owns the output of a refused creation may hold: the container the
// refused `run` made (the tool prints its id as the output of the command, then deletes the container) and the
// endpoint docker names in its refusal of a port. Both are new at every run, so they are replaced by placeholders
// in the order they appear; a third one is refused. A refusal that names fewer (Podman's rootlessport error) is fine.
const failingScenarioIDs = 2

// clusterRedaction is what the recorder replaces in an exchange the tool made: the run, the home, and for a
// creation its durations and its closing line, which move with the clock, and the host port the tool picks for the
// API server (it prints it in the command of a node that failed to start). The ids that may stay in the record are
// the public ones and nothing else:
//   - for a creation, the digest of the node image of the line under test (the node images the backend declares,
//     the table the default profile reads): it is in the configuration the tool reads on stdin and in the command
//     it prints when a node fails to start. Never a container of the run or of the sentinel: those are announced as
//     roles, or refused.
//   - for the scenario that is about a refused creation, up to failingScenarioIDs ids nobody owns (see above),
//     replaced by placeholders.
//
// Any other word of 64 hexadecimal characters is refused by the recorder.
func clusterRedaction(runID, home string, caps cluster.Capabilities, toolVersion, scenario, verb string) enginefixture.Redaction {
	r := enginefixture.Redaction{RunID: runID, Home: home, FixedGoDurations: verb == "create", FixedClosingLine: verb == "create", FixedAPIPort: verb == "create"}
	if verb != "create" {
		return r
	}
	if _, digest, ok := strings.Cut(caps.NodeImages[toolVersion], "@sha256:"); ok && nodeImageDigest.MatchString(digest) {
		r.Public = []string{digest}
	}
	if scenario == "create-port-taken" {
		r.Anonymous = failingScenarioIDs
	}
	return r
}

// nodeImageDigest is the 64 lower-case hexadecimal digits of a pinned digest.
var nodeImageDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

// pick is the one run of verb among the exchanges a call made; any other number fails the test.
func (c *clusterContract) pick(verb string, since []clusterExchange) enginefixture.Exchange {
	c.t.Helper()
	var found []clusterExchange
	for _, e := range since {
		if len(e.Argv) > 0 && e.Argv[0] == verb {
			found = append(found, e)
		}
	}
	if len(found) != 1 {
		c.t.Fatalf("%d run(s) of %q made by the call, want exactly one: %v", len(found), verb, since)
	}
	e := found[0]
	return enginefixture.Exchange{Argv: e.Argv, Stdin: e.Stdin, Exit: e.Exit, Stdout: e.Stdout, Stderr: e.Stderr}
}

// keep records the exchange when the session records, and verifies it against its fixture otherwise.
func (c *clusterContract) keep(scenario, text, verb string, cmp enginecontract.Comparer, ex enginefixture.Exchange) {
	c.t.Helper()
	if c.s.Mode == enginecontract.Record {
		c.s.RecordCluster(c.t, c.toolVersion, contractCampaign, scenario, text, ex, c.redaction(scenario, verb))
		return
	}
	c.s.VerifyCluster(c.t, c.toolVersion, contractCampaign, scenario, ex, c.redaction(scenario, verb), cmp)
}

// exchange runs call, takes the run of verb it made and keeps it (see keep) under the scenario.
func (c *clusterContract) exchange(scenario, text, verb string, cmp enginecontract.Comparer, call func()) enginefixture.Exchange {
	c.t.Helper()
	mark := c.rec.count()
	call()
	ex := c.pick(verb, c.rec.since(mark))
	c.keep(scenario, text, verb, cmp, ex)
	return ex
}

// observe is exchange without keeping: it returns the run of verb the call made, for a contract that asserts on
// it and has no fixture for it.
func (c *clusterContract) observe(verb string, call func()) enginefixture.Exchange {
	c.t.Helper()
	mark := c.rec.count()
	call()
	return c.pick(verb, c.rec.since(mark))
}

// failingCreations are the scenarios whose point is a creation that fails: only those keep a `create` run that
// failed. A failure of any other creation is unexpected, and an unexpected output is not recorded as a fixture.
var failingCreations = []string{"create-port-taken", "create-name-taken"}

// mayKeepCreate says whether the `create` run of a scenario may be recorded or verified: when it succeeded,
// or when the scenario is one of failingCreations.
func mayKeepCreate(scenario string, err error) bool {
	return err == nil || slices.Contains(failingCreations, scenario)
}

// createRecorded creates the cluster of req through the backend, retrying a failure of the kubeadm signature
// after deleting what the failed attempt left, and keeps the `create` run of the last attempt. It returns that
// exchange (zero when the tool never ran, or when the creation failed in a scenario that is not about a failure,
// see mayKeepCreate) and the error of the last attempt; a deletion made to retry is not part of what is kept.
func (c *clusterContract) createRecorded(scenario, text string, req cluster.Request) (enginefixture.Exchange, error) {
	c.t.Helper()
	ctx, cancel := c.context(20 * time.Minute)
	defer cancel()
	mark := 0
	create := func(ctx context.Context) error {
		mark = c.rec.count()
		return c.b.Create(ctx, req, nil)
	}
	remove := func(ctx context.Context) error {
		c.rec.discardSince(mark)
		return c.b.Delete(ctx, req.Name, req.Kubeconfig)
	}
	attempts, err := createRetrying(ctx, create, remove, func(attempt int, e error) {
		c.t.Logf("attempt %d of the creation of %s failed (%s): deleting it and trying again", attempt, req.Name, cluster.LogText(e))
	})
	c.t.Logf("creation of %s: %d attempt(s)", req.Name, attempts)
	var ex enginefixture.Exchange
	if !mayKeepCreate(scenario, err) {
		c.t.Logf("the creation of %s failed unexpectedly: nothing is recorded for scenario %q", req.Name, scenario)
		return ex, err
	}
	for _, e := range c.rec.since(mark) {
		if len(e.Argv) > 0 && e.Argv[0] == "create" {
			ex = c.pick("create", c.rec.since(mark))
			c.keep(scenario, text, "create", nil, ex)
			break
		}
	}
	return ex, err
}

// rawCreate runs a creation straight through the runner, bypassing the backend: the way to give the tool a
// request the backend would refuse, and to read what it says. The allow list still judges it.
func (c *clusterContract) rawCreate(req cluster.Request) (outcome, error) {
	cfg, err := nativeConfig(req)
	if err != nil {
		return outcome{}, err
	}
	ctx, cancel := c.context(5 * time.Minute)
	defer cancel()
	return runner.Run(ctx, childEnviron(os.Environ(), string(c.s.Engine.Tool), netproxy.Forward{}),
		invocation{Op: cluster.OpCreate, Args: createArgv(req.Name, req.Kubeconfig, waitArg(0)), Stdin: cfg})
}

// requireOnlyTheSentinel fails when the list holds a cluster that is not the node sentinel: the VM must be
// restored before a contract that expects an empty store.
func (c *clusterContract) requireOnlyTheSentinel(list []cluster.Cluster) {
	c.t.Helper()
	for _, l := range list {
		if l.Name != c.sentinelName {
			c.t.Fatalf("the VM holds a cluster outside the run: %s: a contract needs a restored VM", l.Name)
		}
	}
}

// volumesLeftBehind compares the volumes the engine held before a creation and after the deletion. The
// assertion is enforced on Docker only: Podman was never measured (a node's anonymous volume is its own to
// remove there), so on Podman the difference is logged and does not fail the contract.
func volumesLeftBehind(tool enginefixture.Tool, before, after int) (msg string, enforced bool) {
	if before == after {
		return "", false
	}
	return fmt.Sprintf("%d volume(s) after the deletion, %d before the creation: the anonymous volume of the node was left", after, before),
		tool == enginefixture.Docker
}

// nodeVolumes is how many volumes the engine holds, which a deletion must bring back to what it was.
func (c *clusterContract) nodeVolumes() int {
	vols, err := docker.ListVolumes()
	if err != nil {
		c.t.Fatalf("ListVolumes() = %v", err)
	}
	return len(vols)
}

// sentinelRuns reports whether the node sentinel container is still running, read from the engine.
func (c *clusterContract) sentinelRuns() bool {
	ctx, cancel := c.context(time.Minute)
	defer cancel()
	found, err := docker.ListLabeledContainers(ctx, docker.LabelQuery{Filter: labelCluster, Keep: []string{labelCluster}})
	if err != nil {
		c.t.Fatalf("ListLabeledContainers() = %v", err)
	}
	for _, f := range found {
		if f.Labels[labelCluster] == c.sentinelName {
			return f.State == "running"
		}
	}
	return false
}

// deletedNodesLine is the line of a deletion that names the nodes; the tool lists them in the order the engine
// answers, which nothing fixes for several nodes.
var deletedNodesLine = regexp.MustCompile(`(?m)^Deleted nodes: \[(.*)\]$`)

// sameDeletedNodes compares two deletions of a cluster of several nodes: everything byte for byte but the order
// of the names on the line of the deleted nodes.
func sameDeletedNodes(recorded, got enginefixture.Exchange) error {
	ordered := func(stream []byte) []byte {
		return deletedNodesLine.ReplaceAllFunc(stream, func(line []byte) []byte {
			names := strings.Fields(string(deletedNodesLine.FindSubmatch(line)[1]))
			slices.Sort(names)
			return []byte("Deleted nodes: [" + strings.Join(names, " ") + "]")
		})
	}
	if !bytes.Equal(ordered(recorded.Stdout), ordered(got.Stdout)) || !bytes.Equal(ordered(recorded.Stderr), ordered(got.Stderr)) {
		return errors.New("the output of the deletion differs from the recorded one beyond the order of the nodes")
	}
	return nil
}

// stopper is the backend as the one that stops and starts a cluster.
func (c *clusterContract) stopper() cluster.Stopper {
	c.t.Helper()
	s, ok := c.b.(cluster.Stopper)
	if !ok {
		c.t.Fatal("the backend is not a cluster.Stopper")
	}
	return s
}

// nodesOfRun is the nodes of the cluster name as the list answers them now.
func (c *clusterContract) nodesOfRun(ctx context.Context, name cluster.Name) []cluster.Node {
	c.t.Helper()
	list, err := c.b.List(ctx)
	if err != nil {
		c.t.Fatalf("List() = %v", err)
	}
	i := slices.IndexFunc(list, func(l cluster.Cluster) bool { return l.Name == name.String() })
	if i < 0 {
		c.t.Fatalf("List() = %d cluster(s), none is %s", len(list), name)
	}
	return list[i].Nodes
}

// controlPlanePorts is what the control plane publishes on the host: the API server, which a start must give back.
func (c *clusterContract) controlPlanePorts(nodes []cluster.Node) []cluster.HostPort {
	c.t.Helper()
	i := slices.IndexFunc(nodes, func(n cluster.Node) bool { return n.Role == cluster.RoleControlPlane })
	if i < 0 || len(nodes[i].HostPorts) == 0 {
		c.t.Fatalf("no control plane that publishes a port in %+v", nodes)
	}
	return slices.Clone(nodes[i].HostPorts)
}

// requireSameFile fails when the file at path is not the one before, unchanged; it is never read (D194).
func (c *clusterContract) requireSameFile(before os.FileInfo, path string) {
	c.t.Helper()
	after, err := os.Lstat(path)
	if err != nil {
		c.t.Errorf("the dedicated kubeconfig: %v", err)
		return
	}
	if !os.SameFile(before, after) || before.Size() != after.Size() || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) {
		c.t.Errorf("the dedicated kubeconfig changed: %v %d %v, was %v %d %v",
			after.Mode(), after.Size(), after.ModTime(), before.Mode(), before.Size(), before.ModTime())
	}
}

// everyNodeImageVariable opts a run of the cluster suite into one creation per Kubernetes version
// offered for the tool (OC-97). contract.sh --all-node-images sets it in the VM, nothing else does.
const everyNodeImageVariable = "DEVDESK_CLUSTER_CONTRACT_IMAGES"

// everyNodeImageSkip is why the versions check does not run, "" when it was asked for.
func everyNodeImageSkip(getenv func(string) string) string {
	if getenv(everyNodeImageVariable) == "all" {
		return ""
	}
	return everyNodeImageVariable + "=all is not set: the check of every node image runs with contract.sh --all-node-images"
}

// checkKubernetesImage creates a cluster with the image of entry, through the path of the creation
// form, reads the version its API server answers and deletes it.
func (c *clusterContract) checkKubernetesImage(role string, entry cluster.KubernetesImage) (deleted bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	req := c.requestImage(role, entry.Image)

	start := time.Now()
	attempts, err := createRetrying(ctx,
		func(ctx context.Context) error { return c.b.Create(ctx, req, nil) },
		func(ctx context.Context) error { return c.b.Delete(ctx, req.Name, req.Kubeconfig) },
		func(attempt int, e error) {
			c.t.Logf("attempt %d of the creation of %s failed (%s): deleting it and trying again", attempt, req.Name, cluster.LogText(e))
		})
	if err != nil {
		c.t.Fatalf("Create() = %v after %d attempt(s)", err, attempts)
	}
	c.t.Logf("creation took %s in %d attempt(s)", time.Since(start), attempts)

	nodes := c.nodesOfRun(ctx, req.Name)
	i := slices.IndexFunc(nodes, func(n cluster.Node) bool { return n.Role == cluster.RoleControlPlane && n.Running })
	if i < 0 {
		c.t.Fatalf("no running control plane in %+v", nodes)
	}
	got, err := docker.ReadAPIServerVersion(ctx, nodes[i].ContainerID, nodeKubeconfig)
	if err != nil || got != "v"+entry.Version {
		c.t.Errorf("ReadAPIServerVersion() = (%q, %v), want v%s", got, err, entry.Version)
	}
	c.t.Logf("the API server says %s for %s", got, entry.Image)

	start = time.Now()
	if err := c.b.Delete(ctx, req.Name, req.Kubeconfig); err != nil {
		c.t.Fatalf("Delete() = %v", err)
	}
	c.t.Logf("deletion took %s", time.Since(start))
	if _, err := os.Lstat(req.Kubeconfig); !os.IsNotExist(err) {
		c.t.Errorf("the dedicated kubeconfig is still there after the deletion: %v", err)
	}
	if !c.sentinelRuns() {
		c.t.Error("the node sentinel is not running after the deletion of the cluster of the run")
	}
	return true
}

// requestMirror is requestWorkers with one registry, whose directory it writes under the home of the contract.
func (c *clusterContract) requestMirror(role string) cluster.Request {
	c.t.Helper()
	dir := filepath.Join(c.home, mirrorDirName)
	if err := os.Mkdir(dir, 0o700); err != nil {
		c.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "hosts.toml"), []byte(mirrorHosts), 0o600); err != nil {
		c.t.Fatal(err)
	}
	req := c.requestWorkers(role, contractWorkers)
	req.Profile.Registries = []cluster.Registry{{Host: mirrorHost, ConfigDir: dir}}
	c.requests[role] = req
	return req
}

// engineOutput runs one command of the engine of the run and returns what it printed on both streams.
func (c *clusterContract) engineOutput(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return exec.CommandContext(ctx, engine.Current().Binary, args...).CombinedOutput() //nolint:gosec // the engine of the run and words of the contract
}

// requireReadOnlyMount fails unless the engine says the node holds source at destination, read-only.
func (c *clusterContract) requireReadOnlyMount(ctx context.Context, id, destination, source string) {
	c.t.Helper()
	out, err := c.engineOutput(ctx, "inspect", "--format", "{{json .Mounts}}", id)
	if err != nil {
		c.t.Fatalf("inspect of the node: %v: %s", err, out)
	}
	var mounts []struct {
		Source, Destination string
		RW                  bool
	}
	if err := json.Unmarshal(out, &mounts); err != nil {
		c.t.Fatalf("the mounts of the node: %v: %s", err, out)
	}
	for _, m := range mounts {
		if m.Destination == destination {
			if m.RW || m.Source != source {
				c.t.Errorf("mount at %s = %+v, want %s read-only", destination, m, source)
			}
			return
		}
	}
	c.t.Errorf("the node has no mount at %s: %+v", destination, mounts)
}

// requireMirrorRead pulls from the fake host inside the node: the runtime that reads the directory is refused on
// 127.0.0.1:9, one that does not looks the name up.
func (c *clusterContract) requireMirrorRead(ctx context.Context, id string) {
	c.t.Helper()
	out, err := c.engineOutput(ctx, "exec", id, "crictl", "pull", mirrorHost+"/p:1")
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		c.t.Fatalf("crictl pull = %v, want a pull that ran and failed: %s", err, out)
	}
	text := string(out)
	if !strings.Contains(text, "127.0.0.1:9: connect: connection refused") || strings.Contains(text, "lookup "+mirrorHost) {
		c.t.Errorf("the node did not read the directory of %s: %s", mirrorHost, text)
	}
}
