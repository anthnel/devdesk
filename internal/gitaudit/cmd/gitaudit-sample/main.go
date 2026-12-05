// Command gitaudit-sample runs the audit of the local configuration of git repositories on
// this machine and prints counts, so the user can tell how often the git view would refuse
// a write. It only reads: it starts git through the executor's Read profile, which runs no
// program of a repository, and it writes nothing.
//
// It prints counts per class and nothing else: no path, no value, no key name unless
// -shapes is given, and then only the shape of the key (`merge.<name>.driver`), never its
// subsection. The paths it was given are read to open the repositories and are never
// printed, not even in an error.
//
//	gitaudit-sample [-shapes] [-scan DIR] [REPOSITORY...]
//
// -scan DIR adds every immediate subfolder of DIR that has a .git. A REPOSITORY is the top
// of a work tree (a subfolder of one is counted as unreadable).
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/anthnel/devdesk/internal/gitaudit"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gitaudit-sample", flag.ContinueOnError)
	fs.SetOutput(stderr)
	shapes := fs.Bool("shapes", false, "also print the shapes of the refused and unknown keys, with the number of repositories that hold each")
	scan := fs.String("scan", "", "add every immediate subfolder of `DIR` that holds a .git")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	repos := fs.Args()
	if *scan != "" {
		found, err := children(*scan)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "gitaudit-sample: the folder to scan cannot be read")
			return 2
		}
		repos = append(repos, found...)
	}
	if len(repos) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: gitaudit-sample [-shapes] [-scan DIR] [REPOSITORY...]")
		return 2
	}
	var t gitaudit.Tally
	for _, r := range repos {
		abs, err := filepath.Abs(r)
		if err != nil {
			t.Add(gitaudit.Verdict{}, err)
			continue
		}
		v, err := gitaudit.Audit(context.Background(), abs)
		t.Add(v, err)
	}
	if err := t.Write(stdout, *shapes); err != nil {
		return 1
	}
	return 0
}

// children lists the immediate subfolders of dir that hold a .git (a folder, or the file a
// linked worktree has).
func children(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if _, err := os.Lstat(filepath.Join(p, ".git")); err == nil {
			out = append(out, p)
		}
	}
	return out, nil
}
