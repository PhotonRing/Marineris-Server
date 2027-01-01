#!/bin/bash
# Runs parts of the integration suite in a CI job. With RETRIES=1, those that
# failed run once more, alone and on a new stack: only what fails twice fails the
# job. What passed the second time is shown on the run's page: it is unstable, and
# the weekly run, without RETRIES, fails on it.
#
# Usage: scripts/integration-parts.sh PART...
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1

out=$(mktemp)
trap 'rm -f "$out"' EXIT
run=${INTEGRATION_RUN:-test/integration/run.sh}

"$run" "$@" 2>&1 | tee "$out" && exit 0
[ "${RETRIES:-0}" -gt 0 ] || exit 1

# The parts asked for that Go names as failed, in TestStack or beside it. None:
# the stack did not start, or something was left behind. That is not retried.
failed=()
for part in "$@"; do
  if grep -qE -- "^ *--- FAIL: (TestStack/)?$part \(" "$out"; then failed+=("$part"); fi
done
[ ${#failed[@]} -gt 0 ] || exit 1

echo "== once more: ${failed[*]}"
"$run" "${failed[@]}" || exit 1
echo "::warning title=Unstable integration test::passed only the second time: ${failed[*]}"
