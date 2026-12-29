#!/bin/sh
# Builds what the browser tests need, then runs them on free ports: several
# worktrees may do so at the same time. The whole-stack tests are elsewhere
# (docs/testing.md).
#
#   scripts/check-browser.sh                  # both suites
#   scripts/check-browser.sh demo [ARG...]    # the static demo (test/e2e/demo)
#   scripts/check-browser.sh ui               # a real binary (test/e2e/tests)
#
# BUILT_FILE, when set, is created once the builds are over (scripts/check.sh --browser).
#
# ARGs go to Playwright: a file, --repeat-each=5, -g "a title". The tests of
# "ui" follow one another, from the first setup on: run them all.
# A demo (deploy/demo) that starts or stops on this computer makes Chromium drop what it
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
playwright() { (cd test/e2e && npx playwright test "$@"); }

node scripts/ci-free-ports.mjs E2E_EDGE_PORT E2E_LOCAL_PORT E2E_DEMO_PORT >"$tmp/ports"
while IFS= read -r line; do export "${line?}"; done <"$tmp/ports"

(cd web && node ../scripts/npm-ci-if-needed.mjs)
(cd test/e2e && node ../../scripts/npm-ci-if-needed.mjs)

# One after the other: Vite refuses two builds of web/ at the same time.
if [ "$suite" != ui ]; then quiet "demo build" npm --prefix web run build:demo; fi
if [ "$suite" != demo ]; then
  quiet "web build" npm --prefix web run build
  go_want=$(sed -n 's/^go //p' go.mod)
  if command -v mise >/dev/null 2>&1 && go_root=$(mise -C / where "go@$go_want" 2>/dev/null); then
    export GOROOT="$go_root" PATH="$go_root/bin:$PATH"
  fi
  quiet "Go build" env CGO_ENABLED=0 go build -o "$tmp/marineris" ./cmd/marineris
  export MARINERIS_BIN="$tmp/marineris"
fi

[ -z "${BUILT_FILE:-}" ] || touch "$BUILT_FILE"

case "$suite" in
  demo) playwright -c playwright.demo.config.js "$@" ;;
  ui) playwright "$@" ;;
  all)
    # Side by side; the shorter one is printed whole once the other is over.
    playwright >"$tmp/ui.log" 2>&1 &
    failed=0
    playwright -c playwright.demo.config.js || failed=1
    wait $! || failed=1
    cat "$tmp/ui.log"
    exit $failed
    ;;
esac
