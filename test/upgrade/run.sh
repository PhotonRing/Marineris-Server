#!/bin/sh
# Upgrades a published version to this checkout, on a real stack, then removes
# everything. The published version starts with its own compose file, which this
# checkout's images then run with first, as on a server where it was not replaced.
#
#   test/upgrade/run.sh          # from the last published version
#   test/upgrade/run.sh 0.2.6    # from this one
#
# Needs what deploy/demo/demo.sh needs, and Node.js.
set -eu
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT"

# demo.sh would take over what is there, and "down" delete it.
if docker volume ls -q | grep -q '^marineris_' || docker ps -a --format '{{.Names}}' | grep -Eq '^marineris(-|$)'; then
  echo "A Marineris stack exists on this computer: this test would delete it. Remove it first (demo: deploy/demo/demo.sh down)." >&2
  exit 1
fi

git fetch -q --tags origin
version=${1:-$(git tag -l --sort=-v:refname 'v*' | head -n 1)}
version=${version#v}
old=$(mktemp -d)
trap '"$ROOT/deploy/demo/demo.sh" down >/dev/null 2>&1 || echo "not everything was removed: run deploy/demo/demo.sh down" >&2; rm -rf "$old"' EXIT
git archive "v$version" deploy | tar -x -C "$old"

echo "==> Starting Marineris $version"
for image in marineris marineris-caddy; do
  docker pull -q "ghcr.io/photonring/$image:$version" >/dev/null
  docker tag "ghcr.io/photonring/$image:$version" "$image:demo"
done
SKIP_BUILD=1 "$old/deploy/demo/demo.sh" up >/dev/null

echo "==> Upgrading it to this checkout"
cd test/e2e
[ -d node_modules ] || npm ci --no-audit --no-fund
OLD_DEPLOY="$old/deploy" npx playwright test -c playwright.upgrade.config.js
echo "==> The upgrade from $version passed"
