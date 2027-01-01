#!/bin/sh
# The whole integration suite on this computer, before a push: spread as in the CI
# over several Dockers (test/isolated/run.sh), each with 4 processors and the
# version of Docker the CI has. Prints a line per group, and the end of the output
# of one that fails. Nothing is retried.
#
# Usage: scripts/check-real-stack.sh [GROUPS]     # 4 by default, fewer on a small computer
set -eu
cd "$(dirname "$0")/.."

room=$(($(nproc) / 4))
groups=${1:-4}
[ "$groups" -le "$room" ] || groups=$room
[ "$groups" -ge 1 ] || groups=1

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
scripts/ci-split.sh integration "$groups" 2>/dev/null | tr -d '[]' | tr ',' '\n' | tr -d '"' > "$tmp/groups"

n=0
pids=''
while read -r parts; do
  n=$((n + 1))
  # shellcheck disable=SC2086 # one word per part
  TEST_BOX=$n IT_CROWDSEC=1 test/integration/run.sh $parts > "$tmp/$n" 2>&1 < /dev/null &
  pids="$pids $!"
done < "$tmp/groups"

failed=0
n=0
for pid in $pids; do
  n=$((n + 1))
  parts=$(sed -n "${n}p" "$tmp/groups")
  if wait "$pid"; then
    echo "== group $n: passed: $parts"
  else
    failed=1
    echo "== group $n: FAILED: $parts"
    grep -E -- '--- FAIL|_test\.go:[0-9]+: ' "$tmp/$n" | tail -n 40 || true
    tail -n 15 "$tmp/$n"
  fi
  # The first one is every script's: it stays up.
  [ "$n" = 1 ] || TEST_BOX=$n test/isolated/run.sh --stop
done
[ $failed = 0 ] || exit 1
echo "== the whole integration suite passed"
