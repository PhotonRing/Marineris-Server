#!/bin/sh
# Builds what the browser tests need, then runs them on free ports: several
# worktrees may do so at the same time. The whole-stack tests are elsewhere
# (docs/testing.md).
#
#   scripts/check-browser.sh                  # both suites
#   scripts/check-browser.sh demo [ARG...]    # the static demo (test/e2e/demo)
#   scripts/check-browser.sh ui [ARG...]      # a real binary (test/e2e/tests)
#
# ARGs go to Playwright: a file, --repeat-each=5, -g "a title".
# A real stack that starts or stops on this computer makes Chromium drop what it
# loads (ERR_NETWORK_CHANGED): run the tests again once it is quiet.
set -eu
cd "$(dirname "$0")/.."
root=$PWD
# As in scripts/check.sh.
export MISE_TRUSTED_CONFIG_PATHS="$root"

suite=${1:-all}
case "$suite" in
  all) ;;
  demo | ui) shift ;;
  *) echo "usage: scripts/check-browser.sh [demo|ui [playwright argument...]]" >&2; exit 2 ;;
esac

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# quiet NAME COMMAND...: prints the output only when it fails.
quiet() {
  name=$1
  shift
  "$@" >"$tmp/$name.log" 2>&1 || { echo "== $name: FAILED"; cat "$tmp/$name.log"; exit 1; }
}
# shellcheck disable=SC2329 # called by quiet
npm_ci() { (cd "$1" && node "$root/scripts/npm-ci-if-needed.mjs"); }
playwright() { (cd test/e2e && npx playwright test "$@"); }

node scripts/ci-free-ports.mjs E2E_EDGE_PORT E2E_LOCAL_PORT E2E_DEMO_PORT >"$tmp/ports"
while IFS= read -r line; do export "${line?}"; done <"$tmp/ports"

quiet "npm ci (web)" npm_ci web
quiet "npm ci (tests)" npm_ci test/e2e

demo() {
  quiet "demo build" npm --prefix web run build:demo
  playwright -c playwright.demo.config.js "$@"
}
ui() {
  quiet "web build" npm --prefix web run build
  go_want=$(sed -n 's/^go //p' go.mod)
  if command -v mise >/dev/null 2>&1 && go_root=$(mise -C / where "go@$go_want" 2>/dev/null); then
    export GOROOT="$go_root" PATH="$go_root/bin:$PATH"
  fi
  quiet "Go build" env CGO_ENABLED=0 go build -o "$tmp/marineris" ./cmd/marineris
  MARINERIS_BIN="$tmp/marineris" playwright "$@"
}

if [ "$suite" != all ]; then
  "$suite" "$@"
  exit
fi
# Side by side; the shorter one is printed whole once the other is over.
ui "$@" >"$tmp/ui.log" 2>&1 &
failed=0
demo "$@" || failed=1
wait $! || failed=1
cat "$tmp/ui.log"
exit $failed
