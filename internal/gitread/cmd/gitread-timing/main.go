// Command gitread-timing measures how long the git view takes to open a repository, step by step,
// on the machine it runs on: the reads the view starts when it is entered, alone and the way it
// starts them (the ones that need nothing from another together, the status after the kind of the
// repository, no more than gitread.MaxInFlight git commands at once). It only reads: every command
// is a read of internal/gitread, which starts git through the executor's Read profile, runs no
// program of the repository and writes nothing, the index included.
//
// It prints durations, counts and the kind of repository (ordinary, bare, linked) and nothing else:
// no path, no name of a branch, no value of the repository, not even in an error. The path it was
// given is read to open the repository and is never printed.
//
//	gitread-timing [-n RUNS] [-inflight N] REPOSITORY
//
// A "command" is one `gitexec.Run`, which starts git processes one after another (the check of the
// repository, the reading of its configuration unless the form cannot start a filter driver, then
// the command); the process counts are what the executor reports it started (gitexec.Result.Processes),
// not a number assumed. -n is how many times each step is measured (3 by
// default); a duration is the median of the runs and the largest is shown next to it. The first
// run of a repository is the one that reads it cold, so a first measure after a clone, or after the
// machine was left alone, is worth keeping apart: run it with -n 1 first.
//
// -inflight N measures the opening with N git commands allowed at once instead of
// gitread.MaxInFlight (from 1 to maxInflight; 0 or absent is the bound of DevDesk), to compare bounds such as 4, 6 and 8 on a machine
// where starting a process is slow. It changes the bound of this run of the tool only: it is no
// setting of DevDesk, which reads none from its configuration or its environment.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/anthnel/devdesk/internal/gitexec"
	"github.com/anthnel/devdesk/internal/gitread"
)

// maxInflight is the largest bound the tool accepts: it compares a few values around the bound of
// DevDesk, not an unbounded start of processes.
const maxInflight = 16

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gitread-timing", flag.ContinueOnError)
	fs.SetOutput(stderr)
	runs := fs.Int("n", 3, "how many times each step is measured")
	inflight := fs.Int("inflight", 0, fmt.Sprintf("git commands allowed at once, from 1 to %d; 0 or absent is the bound of DevDesk (%d)", maxInflight, gitread.MaxInFlight))
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 || *runs < 1 || *runs > 50 || *inflight < 0 || *inflight > maxInflight {
		_, _ = fmt.Fprintf(stderr, "usage: gitread-timing [-n RUNS] [-inflight N] REPOSITORY   (RUNS from 1 to 50, N from 1 to %d, 0 or absent = the production bound)\n", maxInflight)
		return 2
	}
	if *inflight > 0 {
		defer gitread.SetLimitForMeasurement(*inflight)()
	}
	repo, err := filepath.Abs(fs.Arg(0))
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "gitread-timing: the repository cannot be read")
		return 2
	}
	ctx := context.Background()

	state, err := gitread.ReadState(ctx, repo)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "gitread-timing: the repository cannot be read")
		return 1
	}
	kind := "ordinary work tree"
	switch {
	case state.Bare:
		kind = "bare repository"
	case state.Linked:
		kind = "linked work tree"
	}
	version := "unknown"
	if v, err := gitexec.Version(ctx); err == nil {
		version = v.String()
	}
	_, _ = fmt.Fprintf(stdout, "git %s, %s, at most %d commands at once\n\n", version, kind, gitread.Limit())

	steps := stepsFor(repo, state)
	_, _ = fmt.Fprintln(stdout, "Each read alone (the commands of one read already start together):")
	_, _ = fmt.Fprintf(stdout, "%-10s %9s %10s %12s %10s\n", "read", "commands", "processes", "median (ms)", "max (ms)")
	var alone []time.Duration
	for _, s := range steps {
		m := measure(*runs, func() (int, int, bool) { return s.read(ctx) })
		alone = append(alone, m.median)
		_, _ = fmt.Fprintf(stdout, "%-10s %9d %10d %12s %10s%s\n", s.name, m.commands, m.processes, ms(m.median), ms(m.max), m.note())
	}
	total := time.Duration(0)
	for _, d := range alone {
		total += d
	}
	_, _ = fmt.Fprintf(stdout, "%-10s %9s %10s %12s\n\n", "sum", "", "", ms(total))

	_, _ = fmt.Fprintln(stdout, "The opening, as the view starts it:")
	var opens []opening
	for range *runs {
		opens = append(opens, open(ctx, repo))
	}
	slices.SortFunc(opens, func(a, b opening) int { return int(a.total - b.total) })
	mid := opens[len(opens)/2]
	_, _ = fmt.Fprintf(stdout, "  commands %d, processes %d, in a row %d commands = %d processes, at most %d at once\n",
		mid.commands, mid.processes, mid.depth, mid.processDepth, mid.peak)
	_, _ = fmt.Fprintf(stdout, "  %-10s %12s\n", "answered", "after (ms)")
	for _, a := range mid.answers {
		_, _ = fmt.Fprintf(stdout, "  %-10s %12s\n", a.name, ms(a.at))
	}
	_, _ = fmt.Fprintf(stdout, "  %-10s %12s   (median of %d; largest %s)\n", "all", ms(mid.total), *runs, ms(opens[len(opens)-1].total))
	return 0
}

// step is one read the view makes when it opens a repository.
type step struct {
	name string
	// read runs the read once and returns how many commands and git processes it started and
	// whether it failed.
	read func(ctx context.Context) (commands, processes int, failed bool)
}

// stepsFor lists the reads of a repository of this kind, in the order the view asks for them.
func stepsFor(repo string, state gitread.RepoState) []step {
	steps := []step{
		{"state", counted(func(ctx context.Context) error { _, err := gitread.ReadState(ctx, repo); return err })},
		{"head", counted(func(ctx context.Context) error { _, err := gitread.ReadHead(ctx, repo); return err })},
		{"commits", counted(func(ctx context.Context) error {
			_, err := gitread.ReadCommits(ctx, repo, gitread.CommitsRequest{})
			return err
		})},
		{"refs", counted(func(ctx context.Context) error {
			_, err := gitread.ReadRefs(ctx, repo, gitread.RefsRequest{})
			return err
		})},
		{"stashes", counted(func(ctx context.Context) error { _, err := gitread.ReadStashes(ctx, repo); return err })},
	}
	if !state.Bare {
		steps = append(steps, step{"status", counted(func(ctx context.Context) error {
			_, err := gitread.ReadStatus(ctx, repo, gitread.StatusRequest{})
			return err
		})})
	}
	if state.Linked {
		steps = append(steps, step{"worktrees", counted(func(ctx context.Context) error {
			_, err := gitread.ReadWorktrees(ctx, repo)
			return err
		})})
	}
	return steps
}

// counted wraps a read so that it says how many commands and git processes it started.
func counted(read func(ctx context.Context) error) func(ctx context.Context) (int, int, bool) {
	return func(ctx context.Context) (int, int, bool) {
		var mu sync.Mutex
		commands, processes := 0, 0
		stop := gitread.Observe(func(e gitread.Event) {
			mu.Lock()
			defer mu.Unlock()
			if e.Done {
				processes += e.Processes
				return
			}
			commands++
		})
		defer stop()
		err := read(ctx)
		mu.Lock()
		defer mu.Unlock()
		return commands, processes, err != nil
	}
}

// measured is what a step took over its runs.
type measured struct {
	commands  int
	processes int
	median    time.Duration
	max       time.Duration
	failed    int
}

func (m measured) note() string {
	if m.failed > 0 {
		return fmt.Sprintf("   (%d of the runs failed)", m.failed)
	}
	return ""
}

func measure(runs int, once func() (int, int, bool)) measured {
	var m measured
	var ds []time.Duration
	for range runs {
		start := time.Now()
		n, p, failed := once()
		ds = append(ds, time.Since(start))
		m.commands = max(m.commands, n)
		m.processes = max(m.processes, p)
		if failed {
			m.failed++
		}
	}
	slices.Sort(ds)
	m.median, m.max = ds[len(ds)/2], ds[len(ds)-1]
	return m
}

// answer is when a read of the opening answered, from the start of the opening.
type answer struct {
	name string
	at   time.Duration
}

// opening is one opening of the repository the way the view makes it.
type opening struct {
	total        time.Duration
	commands     int
	processes    int
	depth        int
	processDepth int
	peak         int
	answers      []answer
}

// open starts the reads the way the view starts them: the state, HEAD, the commits, the
// references and the stashes together, then the status (unless the repository is bare) and the
// work trees (when it is linked) from the answer about the state.
func open(ctx context.Context, repo string) opening {
	var (
		mu     sync.Mutex
		events []gitread.Event
		out    opening
		live   int
	)
	stop := gitread.Observe(func(e gitread.Event) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, e)
		if e.Done {
			live--
			return
		}
		live++
		out.peak = max(out.peak, live)
	})
	defer stop()

	start := time.Now()
	var wg sync.WaitGroup
	say := func(name string) {
		mu.Lock()
		out.answers = append(out.answers, answer{name, time.Since(start)})
		mu.Unlock()
	}
	spawn := func(name string, fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn()
			say(name)
		}()
	}
	spawn("state", func() {
		state, err := gitread.ReadState(ctx, repo)
		if err != nil {
			return
		}
		if !state.Bare {
			spawn("status", func() { _, _ = gitread.ReadStatus(ctx, repo, gitread.StatusRequest{}) })
		}
		if state.Linked {
			spawn("worktrees", func() { _, _ = gitread.ReadWorktrees(ctx, repo) })
		}
	})
	spawn("head", func() { _, _ = gitread.ReadHead(ctx, repo) })
	spawn("commits", func() { _, _ = gitread.ReadCommits(ctx, repo, gitread.CommitsRequest{}) })
	spawn("refs", func() { _, _ = gitread.ReadRefs(ctx, repo, gitread.RefsRequest{}) })
	spawn("stashes", func() { _, _ = gitread.ReadStashes(ctx, repo) })
	wg.Wait()
	out.total = time.Since(start)

	mu.Lock()
	defer mu.Unlock()
	for _, e := range events {
		if !e.Done {
			out.commands++
		}
	}
	out.depth = gitread.Depth(events)
	out.processes = gitread.ProcessCount(events)
	out.processDepth = gitread.ProcessDepth(events)
	slices.SortFunc(out.answers, func(a, b answer) int { return int(a.at - b.at) })
	return out
}

func ms(d time.Duration) string { return fmt.Sprintf("%.1f", float64(d.Microseconds())/1000) }
