#!/bin/sh
# Tests scripts/ci-split.sh: each part and each file is in one job, and in one
# only, also when nobody has measured it.
set -eu
cd "$(dirname "$0")/.."
bad=0
once() { # once SUITE NAMES
  for jobs in 1 3 4; do
    got=$(scripts/ci-split.sh "$1" $jobs 2>/dev/null)
    [ "$(echo "$got" | tr ',' '\n' | grep -c .)" = $jobs ] || { echo "ci-split: $1: not $jobs jobs: $got" >&2; bad=1; }
    [ "$(echo "$got" | tr -d '[]"' | tr ', ' '\n\n' | sort)" = "$(echo "$2" | sort)" ] || { echo "ci-split: $1 in $jobs jobs misses or repeats a test: $got" >&2; bad=1; }
  done
}
new=test/e2e/stack/ci-split-test-$$.spec.js
trap 'rm -f "$new"' EXIT
: > "$new" # not in ci-durations.txt
# Counted without the script's own way of finding them.
once e2e-stack "$(cd test/e2e && ls stack/*.spec.js)"
once integration "$(grep -ohE '	(crowdsecP|p)art\("[^"]+|^func Test[A-Za-z0-9_]+' test/integration/*_test.go | sed 's/.*[" ]//' | grep -vx TestStack)"
exit $bad
