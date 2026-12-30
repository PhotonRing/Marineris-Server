#!/bin/sh
# Upgrades a published version to this checkout, on a real stack, then removes
# everything. The published version starts with its own compose file, which this
# checkout's images then run with first, as on a server where it was not replaced.
#
#   test/upgrade/run.sh          # from the last published version
#   test/upgrade/run.sh 0.2.6    # from this one
#
# Outside the CI, the stack and the browser are in a Docker of their own
# (test/isolated/run.sh). DIRECT=1 uses this computer's, and then needs what
# deploy/demo/demo.sh needs, and Node.js.
set -eu
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT"

if [ -z "${ISOLATED:-}" ]; then
  git fetch -q --tags origin
  version=${1:-$(git tag -l --sort=-v:refname 'v*' | head -n 1)}
  version=${version#v}
  rm -rf test/upgrade/old
  mkdir test/upgrade/old
  git archive "v$version" deploy | tar -x -C test/upgrade/old
  if [ -z "${CI:-}${DIRECT:-}" ]; then
    ISOLATED_ALSO=test/upgrade/old ISOLATED_OUT=test/e2e/test-results exec test/isolated/run.sh test/upgrade/run.sh "$version"
  fi
else
  version=$1
fi

# In the tests' own Docker, the stack that "run.sh --keep" left is nobody's.
[ -z "${ISOLATED:-}" ] || test/integration/run.sh --down

# demo.sh would take over what is there, and "down" delete it.
if docker volume ls -q | grep -q '^marineris_' || docker ps -a --format '{{.Names}}' | grep -Eq '^marineris(-|$)'; then
  echo "A Marineris stack exists on this computer: this test would delete it. Remove it first (demo: deploy/demo/demo.sh down)." >&2
  exit 1
fi

old=$ROOT/test/upgrade/old
trap '"$ROOT/deploy/demo/demo.sh" down >/dev/null 2>&1 || echo "not everything was removed: run deploy/demo/demo.sh down" >&2; rm -rf "$old"' EXIT

echo "==> Starting Marineris $version"
for image in marineris marineris-caddy; do
  docker pull -q "ghcr.io/photonring/$image:$version" >/dev/null
  docker tag "ghcr.io/photonring/$image:$version" "$image:demo"
done
SKIP_BUILD=1 "$old/deploy/demo/demo.sh" up >/dev/null

echo "==> Upgrading it to this checkout"
cd test/e2e
node ../../scripts/npm-ci-if-needed.mjs
OLD_DEPLOY="$old/deploy" npx playwright test -c playwright.upgrade.config.js
echo "==> The upgrade from $version passed"
