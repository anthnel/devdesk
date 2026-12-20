#!/usr/bin/env bash
# Package shards of `mise run test-race`, one CI job each.
#
#   test-shard.sh list <shard>   print the import paths of the shard, one per line
#   test-shard.sh run  <shard>   run them under the race detector
#
# The suite is split because three packages weigh as much as everything else
# together (internal/ui/containers 645 s, internal/ui/gitgraph/gitview 591 s and
# internal/ui/oci_resources 479 s under -race, measured on a CI runner), so one
# job ran for 17 minutes against a 20 minute limit. Each heavy package gets a
# runner of its own; `rest` is every other package.
#
# `rest` is defined as the COMPLEMENT of the heavy list in `go list ./...`, never
# as a list of its own: a package added tomorrow lands in `rest` without anyone
# editing this file, and no package can be tested twice or not at all.
# TestCIShardsPartitionTheSuite (internal/ui/testutil) checks that the shards
# are disjoint and that their union is exactly `go list ./...`.
#
# Move a package to its own shard here (and in mise.toml, and in the matrix of
# .github/workflows/ci.yml) once `mise run test-slow` shows it is heavy.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."

# The shards that name one package. Order is the order of the CI matrix.
HEAVY=(containers gitview oci)

heavy_dir() {
  case "$1" in
    containers) echo internal/ui/containers ;;
    gitview) echo internal/ui/gitgraph/gitview ;;
    oci) echo internal/ui/oci_resources ;;
    *) return 1 ;;
  esac
}

# packages <shard> fills the array `pkgs` with the import paths of the shard.
packages() {
  local shard=$1 module h
  module=$(go list -m)
  if [[ $shard == rest ]]; then
    local skip=() all=()
    for h in "${HEAVY[@]}"; do
      skip+=("$module/$(heavy_dir "$h")")
    done
    mapfile -t all < <(go list ./...)
    pkgs=()
    local p s drop
    for p in "${all[@]}"; do
      drop=0
      for s in "${skip[@]}"; do
        [[ $p == "$s" ]] && drop=1
      done
      [[ $drop == 1 ]] || pkgs+=("$p")
    done
    # A heavy package that was renamed or removed would leave `rest` equal to the
    # whole suite and run it twice: fail instead.
    if ((${#all[@]} - ${#pkgs[@]} != ${#HEAVY[@]})); then
      echo "test-shard.sh: the heavy packages are not all in the module (listed ${#HEAVY[@]}, found $((${#all[@]} - ${#pkgs[@]}))): update HEAVY" >&2
      return 1
    fi
  elif h=$(heavy_dir "$shard"); then
    pkgs=("$module/$h")
  else
    echo "test-shard.sh: unknown shard '$shard' (want ${HEAVY[*]} or rest)" >&2
    return 1
  fi
}

mode=${1:?usage: test-shard.sh list|run <shard>}
shard=${2:?usage: test-shard.sh list|run <shard>}
pkgs=()
packages "$shard"
((${#pkgs[@]} > 0)) || {
  echo "test-shard.sh: shard '$shard' has no package" >&2
  exit 1
}

case "$mode" in
  list) printf '%s\n' "${pkgs[@]}" ;;
  run) exec go test -race -timeout 15m "${pkgs[@]}" ;;
  *)
    echo "test-shard.sh: unknown mode '$mode' (want list or run)" >&2
    exit 1
    ;;
esac
