#!/usr/bin/env bash
# Summarizes the plain output of a `go test` run as Markdown (DEVDESK-981).
#
#   bash .github/scripts/go-test-summary.sh <log file> [outcome]
#
# `outcome` is what the step that ran the tests reported (success, failure,
# cancelled, skipped); it only heads the summary. The script reads the log and
# prints: how many packages passed, failed or did not build, then each failing
# package with the tests that failed in it (the leaves: a parent whose subtests
# failed is not listed or counted next to them). It never fails a build and needs
# only bash and awk. The tests of a package are printed before its
# `FAIL <package>` line, which is how a failed test is tied to its package.
#
# The log is written by the code under test, so every name that reaches the
# summary is made harmless first: only printable ASCII, no backtick, `|`, `<`,
# `>`, `[`, `]`, `&` or `*` (they become `_`), no `::` (a workflow command marker
# becomes `:_`), at most 120 characters. The summary never holds a line of the
# log as it is.
set -euo pipefail
# The log is bytes, not text: a test may print a name that is not UTF-8 (a file name the file system
# refused). In a UTF-8 locale the awk of macOS stops on it ("towc: multibyte conversion failure") and
# the step wrote no summary and no warning (DEVDESK-1057); in the C locale every awk reads bytes, and
# clean() turns every byte outside printable ASCII into `_`.
export LC_ALL=C

log=${1:?usage: go-test-summary.sh <log file> [outcome]}
outcome=${2:-unknown}
# A summary is capped so one run cannot fill the 1 MiB the job summary allows.
cap=${GO_TEST_SUMMARY_CAP:-150}

# The outcome comes from the workflow; it is made harmless all the same.
outcome=$(printf '%s' "$outcome" | tr -c 'A-Za-z0-9._ -' '_' | cut -c1-40)

title=$(printf '%s' "${GO_TEST_SUMMARY_TITLE:-Tests on Windows}" | tr -c 'A-Za-z0-9._ -' '_' | cut -c1-60)
echo "### ${title}: ${outcome}"
echo

if [ ! -s "$log" ]; then
  echo "The test step wrote no output."
  exit 0
fi

awk -v cap="$cap" '
  function clean(s) {
    gsub(/[^ -~]/, "_", s)
    gsub(/[]`|<>&*[]/, "_", s)
    gsub(/::/, ":_", s)
    if (length(s) > 120) s = substr(s, 1, 117) "..."
    return s
  }
  # hold moves the leaves of the tests seen since the last package line to pkg.
  function hold(pkg,    i, leaves) {
    leaves = 0
    held[pkg] = ""
    for (i = 1; i <= nfail; i++) {
      if (i == nfail || ind[i + 1] <= ind[i]) {
        held[pkg] = held[pkg] fails[i] "\n"
        leaves++
      }
    }
    nleaves[pkg] = leaves
    nfail = 0
  }
  /^(ok|FAIL|\?)[ \t]/ {
    kind = $1; pkg = $2
    sub("^github.com/anthnel/devdesk/", "", pkg)
    pkg = clean(pkg)
    if (kind == "ok") { passed++; nfail = 0 }
    else if (kind == "?") { untested++ }
    else if ($0 ~ /\[build failed\]|\[setup failed\]/) { built++; buildpkgs[++nb] = pkg; nfail = 0 }
    else { failed++; failpkgs[++nf] = pkg; hold(pkg) }
    next
  }
  /^[ \t]*--- FAIL: / {
    name = $0
    match(name, /^[ \t]*/)
    level = RLENGTH
    sub("^[ \t]*--- FAIL: ", "", name)
    sub(" \\([0-9.]+s\\)$", "", name)
    nfail++
    fails[nfail] = clean(name)
    ind[nfail] = level
    next
  }
  /^panic: test timed out/ { timedout++ }
  END {
    printf "| Packages | Count |\n|---|---:|\n"
    printf "| passed | %d |\n| failed | %d |\n| did not build | %d |\n| no test files | %d |\n", passed, failed, built, untested
    if (timedout > 0) printf "\nA test binary hit the timeout (%d).\n", timedout
    if (nb > 0) {
      printf "\n#### Packages that did not build\n\n"
      for (i = 1; i <= nb; i++) {
        if (lines < cap) { printf "- `%s`\n", buildpkgs[i]; lines++ } else { cut++ }
      }
    }
    if (nf > 0) {
      printf "\n#### Failing packages and tests\n\n"
      for (i = 1; i <= nf; i++) {
        pkg = failpkgs[i]
        n = split(held[pkg], tests, "\n")
        if (lines < cap) { printf "- `%s` (%d failing)\n", pkg, nleaves[pkg]; lines++ } else { cut++ }
        for (j = 1; j < n; j++) {
          if (lines < cap) { printf "  - `%s`\n", tests[j]; lines++ } else { cut++ }
        }
      }
    }
    if (cut > 0) printf "\n%d more lines are in the step log.\n", cut
  }
' "$log"
