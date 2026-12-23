#!/bin/sh
# Spreads a long suite over parallel CI jobs, balanced by the durations of
# scripts/ci-durations.txt: prints a JSON list with one string per job, the names
# to run separated by spaces. The names come from the suite itself, so that a
# part or a file added later runs without being listed anywhere.
#
# Usage: scripts/ci-split.sh integration|e2e-stack JOBS
set -eu
cd "$(dirname "$0")/.."

case "$1" in
  integration) names=$(test/integration/run.sh --list) ;;
  # Every file Playwright takes for a test.
  e2e-stack) names=$(cd test/e2e && find stack -type f | grep -E '\.(spec|test)\.[cm]?[jt]sx?$' | sort) ;;
  *) echo "unknown suite: $1" >&2; exit 2 ;;
esac
[ "$(echo "$names" | grep -c .)" -ge "$2" ] || { echo "$1: fewer tests than jobs; found: $names" >&2; exit 1; }

# The longest first, each to the job that has the least to do.
echo "$names" | awk 'NR == FNR { if ($1 !~ /^#/) seconds[$1] = $2; next }
    { print ($1 in seconds ? seconds[$1] : 60), $1 }' scripts/ci-durations.txt - | sort -k1,1nr -k2 |
  awk -v jobs="$2" '
    { least = 1; for (j = 2; j <= jobs; j++) if (total[j] + 0 < total[least] + 0) least = j
      total[least] += $1; list[least] = list[least] (list[least] ? " " : "") $2 }
    END { for (j = 1; j <= jobs; j++) {
        printf "%s\"%s\"", (j > 1 ? "," : "["), list[j]
        printf "job %d: %d s: %s\n", j, total[j], list[j] > "/dev/stderr" }
      print "]" }'
