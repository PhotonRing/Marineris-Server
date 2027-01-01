#!/bin/sh
# Runs the browser tests of the real stack on a new demo, then removes it.
#
#   test/e2e/stack/run.sh                          # every file
#   test/e2e/stack/run.sh stack/users.spec.js...   # these ones
#
# With RETRIES=1, files that fail run once more, on another new demo: the tests
# of a file follow one another, and one alone would find what the first try left.
# The weekly run, without RETRIES, fails on what is unstable.
#
# Outside the CI, the stack and the browser are in a Docker of their own
# (test/isolated/run.sh). DIRECT=1 uses this computer's.
set -eu
cd "$(dirname "$0")/../../.."

if [ -z "${CI:-}${ISOLATED:-}${DIRECT:-}" ]; then
  ISOLATED_OUT='test/e2e/test-results test/e2e/playwright-report' exec test/isolated/run.sh test/e2e/stack/run.sh "$@"
fi

# In the tests' own Docker, the stack that "run.sh --keep" left is nobody's.
[ -z "${ISOLATED:-}" ] || test/integration/run.sh --down

# demo.sh would take over what is there, and "down" delete it.
if docker volume ls -q | grep -q '^marineris_' || docker ps -a --format '{{.Names}}' | grep -Eq '^marineris(-|$)'; then
  echo "A Marineris stack exists on this computer: this test would delete it. Remove it first (demo: deploy/demo/demo.sh down)." >&2
  exit 1
fi
trap 'deploy/demo/demo.sh down >/dev/null 2>&1 || echo "not everything was removed: run deploy/demo/demo.sh down" >&2' EXIT

(cd test/e2e && node ../../scripts/npm-ci-if-needed.mjs)
rm -rf test/e2e/test-results test/e2e/playwright-report

try() { # try N [FILE...]: each has its own report, with the logs when it fails
  n=$1
  shift
  deploy/demo/demo.sh up >/dev/null
  (cd test/e2e && PLAYWRIGHT_HTML_OUTPUT_DIR="playwright-report/$n" \
    npx playwright test -c playwright.stack.config.js --output "test-results/$n" "$@") && return 0
  mkdir -p "test/e2e/playwright-report/$n/logs"
  for c in marineris marineris-caddy marineris-authelia marineris-valkey; do
    docker logs "$c" > "test/e2e/playwright-report/$n/logs/$c.log" 2>&1 || true
  done
  return 1
}

try 1 "$@" && exit 0
[ "${RETRIES:-0}" -gt 0 ] || exit 1
echo "== once more, on a new stack"
deploy/demo/demo.sh down >/dev/null 2>&1
SKIP_BUILD=1
export SKIP_BUILD
try 2 "$@" || exit 1
echo "::warning title=Unstable browser test on the real stack::passed only the second time: $*"
