#!/usr/bin/env bash
# Ranks the slowest tests and packages of a `go test -json` stream (DEVDESK-958).
#
#   bash .github/scripts/slowest-tests.sh [file] [count]
#
# Reads the stream from `file` ("-" or no argument: standard input) and prints the
# `count` (default 10) slowest packages, then the `count` slowest tests, as
# Markdown tables. It only reads: it never fails a build, and it needs jq (on the
# GitHub runners, to install locally; `mise run test-slow` calls it). A subtest
# is listed under its own name; its parent's time includes it, so a parent and
# its children can both appear.
set -euo pipefail

file=${1:--}
count=${2:-10}
[ "$file" = "-" ] && file=/dev/stdin

jq -R 'fromjson? // empty' "$file" | jq -rs --argjson n "$count" '
  def rank: sort_by(-.Elapsed) | .[:$n];
  (map(select(.Action == "pass" or .Action == "fail") | select(.Elapsed != null))) as $done
  | ($done | map(select(.Test == null)) | rank) as $pkgs
  | ($done | map(select(.Test != null)) | rank) as $tests
  | "### Slowest packages\n\n| Seconds | Package |\n|---:|---|",
    ($pkgs[] | "| \(.Elapsed) | \(.Package) |"),
    "\n### Slowest tests\n\n| Seconds | Test |\n|---:|---|",
    ($tests[] | "| \(.Elapsed) | \(.Package | sub("^github.com/anthnel/devdesk/"; "")) \(.Test) |")
'
