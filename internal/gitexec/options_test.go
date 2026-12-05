package gitexec

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/anthnel/devdesk/internal/testutil/gitrepo"
)

// git reads `--grep <x>` as `--grep=<x>`: an option that takes a value and is written bare
// swallows the next element of the argument list, which is the --end-of-options the
// executor puts after the options, and the first revision is then read as an OPTION. So
// every option of the closed lists is exercised against the options a hostile revision
// would be: the ones that write a file, that start the program of a format and that start a
// transport program. Each form of each option must either be refused or leave the
// revision a revision: no file is written and no program starts.
func TestNoOptionTakesTheNextElementAsItsValue(t *testing.T) {
	r := gitrepo.New(t)
	tar := r.Arm(gitrepo.TarCommand)
	prog := gitrepo.NewSentinel(t)
	out := filepath.Join(t.TempDir(), "written")
	hostile := []string{"--output=" + out, "--format=tgz", "--upload-pack=" + prog.Script(), "--exec=" + prog.Script()}

	for p, subs := range rules {
		for sub, rl := range subs {
			t.Run(p.String()+"/"+sub, func(t *testing.T) {
				t.Parallel()
				names := make([]string, 0, len(rl.opts))
				for n := range rl.opts {
					names = append(names, n)
				}
				sort.Strings(names)
				for _, name := range names {
					for _, form := range optionForms(name, rl.opts[name]) {
						opts := form
						if len(rl.needOne) > 0 && !slices.Contains(rl.needOne, optName(form[0])) {
							opts = append([]string{rl.needOne[0]}, form...)
						}
						for _, h := range hostile {
							s := Spec{Repo: r.Root, Profile: p, Sub: sub, Opts: opts, Revs: []string{h}, Timeout: 20 * time.Second}
							for len(s.Revs) < rl.minRevs {
								s.Revs = append(s.Revs, "x")
							}
							if rl.maxRevs < 0 || rl.maxRevs >= 2 {
								s.Revs = append(s.Revs, "HEAD") // what a swallowed value leaves the command to read
							}
							_, err := Run(context.Background(), s)
							if _, statErr := os.Stat(out); statErr == nil {
								t.Fatalf("%s %s %q with the revision %q wrote a file (err %v)", p, sub, opts, h, err)
							}
							if calls := append(prog.Calls(), tar.Calls()...); len(calls) > 0 {
								t.Fatalf("%s %s %q with the revision %q started a program: %q", p, sub, opts, h, calls)
							}
						}
					}
				}
			})
		}
	}
}

// optionForms are the spellings of an option that pass the closed list: the bare name of
// a flag or an optional value, and the glued form of one that takes a value. The bare
// spelling of an option that takes a value is refused (TestAValueIsWrittenGlued).
func optionForms(name string, spec optSpec) [][]string {
	switch name {
	case "-<n>":
		return [][]string{{"-5"}}
	case "-n<n>":
		return [][]string{{"-n5"}}
	case "-U<n>":
		return [][]string{{"-U5"}}
	}
	value := "x"
	if len(spec.values) > 0 {
		value = spec.values[0]
	}
	switch spec.kind {
	case optFlag:
		return [][]string{{name}}
	case optOptional:
		return [][]string{{name}, {name + "=" + value}}
	}
	return [][]string{{name + "=" + value}}
}

// An option that takes a value is refused bare, and an option that takes none refuses one:
// the refusal is what keeps the next element from being read as the value.
func TestAValueIsWrittenGlued(t *testing.T) {
	for p, subs := range rules {
		for sub, rl := range subs {
			for name, spec := range rl.opts {
				if name[1] != '-' && len(name) > 2 { // the numeric forms
					continue
				}
				for _, bare := range [][]string{{name}} {
					s := Spec{Repo: absentRepo, Profile: p, Sub: sub, Opts: bare}
					err := s.validate()
					if spec.kind == optValued && !errors.Is(err, ErrInvalidSpec) {
						t.Errorf("%s %s: the bare %s was accepted, it takes a value: %v", p, sub, name, err)
					}
				}
				if spec.kind == optFlag {
					s := Spec{Repo: absentRepo, Profile: p, Sub: sub, Opts: []string{name + "=x"}}
					if err := s.validate(); !errors.Is(err, ErrInvalidSpec) {
						t.Errorf("%s %s: %s=x was accepted, it takes no value: %v", p, sub, name, err)
					}
				}
			}
		}
	}
}

// The classification of the options (a flag, a value that must be glued, an optional glued
// value) is checked against git itself: an option that takes no value leaves the next
// element to be read as what it is, so an unknown option after it is reported by name; one
// that takes a value swallows it and git is satisfied. A flag git answers that way for is a
// value-taking option written as a flag, which is the mistake that lets the next element
// through.
func TestGitReadsNoValueAfterAFlag(t *testing.T) {
	r := gitrepo.New(t)
	have := gitrepo.GitVersion(t)
	const bogus = "--bogus-option-for-the-probe"
	for p, subs := range rules {
		for sub, rl := range subs {
			base := strings.Split(sub, " ")
			// the control: this command refuses an unknown option, or the probe says nothing
			control := r.Try(append(append([]string(nil), base...), bogus)...)
			if control.Err == nil {
				t.Logf("%s %s accepts an unknown option: its flags are not probed", p, sub)
				continue
			}
			// a command that names the unknown option is held to say the same thing after a flag: a
			// value-taking option would have swallowed it, and the command fails for another reason
			// or names it as a value
			names := strings.Contains(control.Stderr, "bogus-option-for-the-probe")
			want := firstLine(control.Stderr)
			for name, spec := range rl.opts {
				if spec.kind == optValued || probeFalsePositive[name] {
					continue
				}
				if !spec.since.IsZero() && !have.IsZero() && have.Less(spec.since) {
					continue // this git does not have the option: TestEveryFormAboveTheMinimumDeclaresItsVersion says so
				}
				args := append([]string(nil), base...)
				if len(rl.needOne) > 0 && !slices.Contains(rl.needOne, name) {
					args = append(args, rl.needOne[0])
				}
				args = append(append(args, optionForms(name, spec)[0]...), bogus)
				res := r.Try(args...)
				// the status of a diff that asks for it is the answer of the diff: git 2.32.7 reports the
				// unknown option and goes on, so the command ends 0 and only the message is read
				if exitStatusIsTheDiff[name] && sub == "diff" {
					if firstLine(res.Stderr) != want {
						t.Errorf("%s %s %s: git did not report the unknown option that follows (%q)", p, sub, name, firstLine(res.Stderr))
					}
					continue
				}
				if res.Err == nil || (names && firstLine(res.Stderr) != want) {
					t.Errorf("%s %s %s: git took the next element as its value, so it is not a flag (%q)", p, sub, name, firstLine(res.Stderr))
				}
			}
		}
	}
}

// probeFalsePositive are flags whose command fails for its own reason before it reports an
// unknown option: --follow wants exactly one pathspec, and a diff of the index prints its usage.
var probeFalsePositive = set("--follow", "--cached", "--staged")

// exitStatusIsTheDiff are the options that make `git diff` end with the result of the diff (0 when
// nothing differs): on git 2.32.7 (measured, the `Git 2.32 (minimum)` job) an unknown option after
// one of them is reported on the standard error and the command still ends 0, where later gits
// end with their usage error.
var exitStatusIsTheDiff = set("--quiet", "--exit-code")

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}
