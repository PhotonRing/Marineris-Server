#!/bin/sh
# The checks to run before a push, in one command and side by side: Go (tidy,
# formatting, vet; tests with the race detector and the coverage gate;
# golangci-lint), shell scripts, forbidden files, the configuration of the
# Dockerfiles when Trivy is there and, when npm is there, the web build, type
# check and tests. Prints one line per part, and the whole output of a part that
# fails. With --browser, the browser tests too, at the same time
# (scripts/check-browser.sh).
# scripts/check-real-stack.sh runs the real-stack tests; only the CI runs the image, dependency and
# secret scans, and CodeQL.
# Without a Go toolchain (e.g. on Windows), the Go part runs in the same
# pinned image the Dockerfile builds with.
# Usage: scripts/check.sh [--browser]
set -eu
cd "$(dirname "$0")/.."
# mise refuses the mise.toml of a new clone or worktree until it is trusted:
# running this script is enough to trust it for this run.
export MISE_TRUSTED_CONFIG_PATHS="$PWD"

GO_IMAGE=golang:1.27-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa
GOLANGCI_VERSION=v2.15.0
GOIMPORTS_VERSION=v0.38.0
LOCAL_PREFIX=github.com/photonring/marineris-server

# One folder per run: several worktrees may run this at the same time.
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# start NAME COMMAND...: runs a part in the background.
start() {
  name=$1
  shift
  (set -e; "$@") >"$tmp/$name.log" 2>&1 &
  echo "$! $name" >>"$tmp/parts"
}

# finish waits for every part and fails if one did.
finish() {
  failed=0
  while read -r pid name; do
    if wait "$pid"; then
      echo "== $name: passed"
    else
      failed=1
      echo "== $name: FAILED"
      cat "$tmp/$name.log"
    fi
  done <"$tmp/parts"
  return $failed
}

go_static() {
  go mod tidy -diff >/dev/null || { echo "go.mod/go.sum are not tidy: run go mod tidy"; exit 1; }
  out=$(gofmt -l ./cmd ./internal ./test)
  [ -z "$out" ] || { echo "gofmt: run gofmt -w on:"; echo "$out"; exit 1; }
  out=$(go run golang.org/x/tools/cmd/goimports@$GOIMPORTS_VERSION -local $LOCAL_PREFIX -l ./cmd ./internal ./test)
  [ -z "$out" ] || { echo "goimports: third-party imports go in their own group before $LOCAL_PREFIX:"; echo "$out"; exit 1; }
  go vet ./...
  go vet -tags integration ./...
}
# As in the CI: results, race detector and coverage gate. A test that hangs ends
# after 5 minutes instead of 10: other worktrees wait for these checks.
go_test() { go test -race -gcflags='modernc.org/...=-d=checkptr=0' -count=1 -timeout 5m -coverprofile="$tmp/coverage.out" ./... | scripts/coverage-gate.sh; }
go_lint() { GOTOOLCHAIN=local go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$GOLANGCI_VERSION run --allow-parallel-runners --build-tags integration ./...; }
go_checks() {
  start go-static go_static
  start go-test go_test
  start go-lint go_lint
}
go_in_docker() {
  MSYS_NO_PATHCONV=1 docker run --rm -v "$PWD:/src" -w /src \
    -v marineris-gomod:/go/pkg/mod -v marineris-gocache:/root/.cache/go-build \
    -e GOFLAGS=-buildvcs=false -e CGO_ENABLED=1 \
    "$GO_IMAGE" sh -c 'apk add -q gcc musl-dev && sh scripts/check.sh --go-only'
}

shell_checks() {
  scripts/lint-shell.sh
  scripts/check-url-patterns.sh
  scripts/coverage-gate-test.sh
  scripts/ci-split-test.sh
  scripts/integration-parts-test.sh
}

web_checks() {
  cd web
  node ../scripts/npm-ci-if-needed.mjs
  # Not into internal/webui/dist: the Go build embeds it at the same time.
  npm run build -- --outDir "$tmp/web-dist"
  npm run check
  npm run test:scripts
}

# As in the CI, without what git ignores: worktrees and packages have
# Dockerfiles too.
config_scan() {
  trivy config --quiet --skip-version-check --skip-dirs .claude --skip-dirs '**/node_modules' \
    --ignorefile .trivyignore.yaml --exit-code 1 --severity HIGH,CRITICAL .
}

# The end of the builds is told by a file, also when they fail.
browser_checks() {
  trap 'touch "$tmp/built"' EXIT
  BUILT_FILE="$tmp/built" scripts/check-browser.sh
}

case "${1:-}" in
  --go-only)
    go_checks
    finish
    exit 0
    ;;
  --browser)
    # All of it fills the processor: worktrees take turns, or tests time out.
    if command -v flock >/dev/null 2>&1; then
      exec 9>"${TMPDIR:-/tmp}/marineris-check-$(id -u).lock"
      flock -n 9 || { echo "== waiting for the checks of another worktree"; flock 9; }
    fi
    # Its builds first: they replace internal/webui/dist, which the Go checks
    # embed, and Vite refuses two builds of web/ at the same time.
    start browser browser_checks
    while [ ! -e "$tmp/built" ]; do sleep 0.2; done
    ;;
  "") ;;
  *) echo "usage: scripts/check.sh [--browser]" >&2; exit 2 ;;
esac

# golangci-lint runs with GOTOOLCHAIN=local, so the Go on PATH must be the
# version go.mod names. A shell started before mise installed it keeps the
# older one first: put mise's copy in front when there is one (looked up
# from / so an untrusted mise.toml here does not get in the way).
go_want=$(sed -n 's/^go //p' go.mod)
if command -v go >/dev/null 2>&1 && command -v mise >/dev/null 2>&1 &&
  ! GOTOOLCHAIN=local go version 2>/dev/null | grep -q "go$go_want "; then
  if go_root=$(mise -C / where "go@$go_want" 2>/dev/null); then
    echo "== using Go $go_want from mise"
    GOROOT=$go_root PATH=$go_root/bin:$PATH
    export GOROOT PATH
  fi
fi

if command -v go >/dev/null 2>&1; then
  go_checks
else
  echo "== no Go toolchain: running the Go checks in $GO_IMAGE"
  start go go_in_docker
fi
start forbidden-files scripts/check-forbidden-files.sh
start shell shell_checks
if trivy --version >/dev/null 2>&1; then
  start config-scan config_scan
else
  echo "== trivy not found: configuration scan skipped (mise install)"
fi
if command -v node >/dev/null 2>&1; then start doc-links node scripts/check-links.mjs; fi
if command -v npm >/dev/null 2>&1; then
  start web web_checks
else
  echo "== npm not found: web build and check skipped"
fi
finish
echo "== all checks passed"
