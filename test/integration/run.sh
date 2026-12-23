#!/bin/sh
# Runs the integration suite against a real Marineris stack with a test ACME
# CA. Needs Docker with its compose plugin, and Go; no sudo.
#
#   test/integration/run.sh            # build images, start, test, stop
#   test/integration/run.sh visitors-hub ...  # these parts of TestStack only
#   IT_CROWDSEC=0 test/integration/run.sh  # without the CrowdSec tests
#   KEEP=1 test/integration/run.sh     # leave the stack running afterwards
#
# Images are expected as marineris:$IT_TAG, marineris-caddy:$IT_TAG and
# marineris-it-pebble:dev (built here unless SKIP_BUILD=1).
#
# Ports 80 and 443 of 127.0.0.1 must be free. The stack takes the container
# names and volumes of a real installation, and deletes them at the end: it
# refuses to start next to one (or next to deploy/demo).
set -eu

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT"

# Go runs nothing, and passes, for a part that does not exist.
parts=$(sed -n 's/^	\(crowdsecP\|p\)art("\([a-z-]*\)".*/\2/p' test/integration/stack_test.go)
for p in "$@"; do
  echo "$parts" | grep -qxF -- "$p" || { echo "No part \"$p\". The parts:" >&2; echo "$parts" >&2; exit 2; }
done
only=$(IFS='|'; echo "$*")

IT_TAG="${IT_TAG:-dev}"
# As in deploy/demo/demo.sh: the containers' user cannot enter /root.
default_base="$HOME/.marineris-it"
case "$HOME" in /root | /root/*) default_base=/opt/marineris-it ;; esac
IT_BASE="${IT_BASE:-$default_base}"
export IT_TAG IT_CERTS="$IT_BASE/certs"
DATA="$IT_BASE/data"
ENVFILE="$IT_BASE/it.env"
export IT_ENV_FILE="$ENVFILE" # the tests recreate a container

if docker volume ls -q | grep -q '^marineris_' || docker ps -a --format '{{.Names}}' | grep -Eq '^marineris(-|$)'; then
  echo "A Marineris stack exists on this computer: this suite would delete it. Remove it first (demo: deploy/demo/demo.sh down)." >&2
  exit 1
fi

BUILD_ARGS="${BUILD_ARGS:-}"
if [ "${SKIP_BUILD:-0}" != "1" ]; then
  # shellcheck disable=SC2086
  docker build $BUILD_ARGS -t "marineris:$IT_TAG" .
  # shellcheck disable=SC2086
  docker build $BUILD_ARGS -t "marineris-caddy:$IT_TAG" deploy/caddy
  # shellcheck disable=SC2086
  docker build $BUILD_ARGS -t marineris-it-pebble:dev test/integration/pebble
fi

compose() {
  docker compose -p marineris --env-file "$ENVFILE" -f deploy/compose.yml -f test/integration/compose.it.yml "$@"
}

# Files that belong to the containers' user are made and deleted from a
# container: no sudo needed.
as_root() {
  docker run --rm --user 0 --entrypoint sh -v "$IT_BASE:/base" "marineris-caddy:$IT_TAG" -c "$1"
}
remove_base() {
  [ -d "$IT_BASE" ] || return 0
  as_root 'rm -rf /base/data /base/certs /base/it.env' && rmdir "$IT_BASE"
}

# What the tests deploy or create beside the Marineris project. A label finds
# the volumes and networks: a renamed stack keeps those of its first name.
remove_deployed() {
  docker rm -f -v it-web it-unsafe it-refusing it-oidc-app it-volumes >/dev/null 2>&1 || true
  for p in it-demo it-demo-renamed it-unsafe it-refusing it-update it-update-fails it-update-stack it-update-stack-fails it-old-compose it-volumes it-volumes-renamed it-routes it-routes-second it-routes-third; do
    docker ps -aq --filter "label=com.docker.compose.project=$p" | xargs -r docker rm -f -v >/dev/null 2>&1 || true
    docker network ls -q --filter "label=com.docker.compose.project=$p" | xargs -r docker network rm >/dev/null 2>&1 || true
    docker volume ls -q --filter "label=com.docker.compose.project=$p" | xargs -r docker volume rm >/dev/null 2>&1 || true
  done
}

cleanup() {
  status=$?
  if [ $status -ne 0 ] || [ "${KEEP:-0}" != "1" ]; then
    mkdir -p "$ROOT/test/integration/logs"
    for c in marineris marineris-caddy marineris-authelia marineris-valkey marineris-crowdsec marineris-socket-proxy marineris-it-pebble; do
      docker logs "$c" > "$ROOT/test/integration/logs/$c.log" 2>&1 || true
    done
  fi
  if [ "${KEEP:-0}" != "1" ]; then
    # First: the apps network cannot be removed while it is on it.
    remove_deployed
    compose down -v --remove-orphans >/dev/null 2>&1 || true
    docker network rm it-visitors it-scanners it-reloads >/dev/null 2>&1 || true
    remove_base || true
  fi
  exit $status
}
trap cleanup EXIT

remove_base
mkdir -p "$IT_BASE"
go run ./test/integration/gencerts "$IT_CERTS"
# shellcheck disable=SC2016 # $d belongs to the container's shell
as_root '
  set -e
  for d in "" stacks static authelia authelia-notify authelia-data authelia-sessions secrets; do
    install -d -o 65532 -g 65532 -m 0700 "/base/data/$d"
  done'

cat > "$ENVFILE" <<EOF
MARINERIS_DATA=$DATA
DOCKER_GID=$(stat -c %g /var/run/docker.sock)
MARINERIS_IMAGE=marineris:$IT_TAG
MARINERIS_CADDY_IMAGE=marineris-caddy:$IT_TAG
MARINERIS_ALLOWED_BIND_ROOTS=/srv,/mnt,/media
IT_CERTS=$IT_CERTS
EOF

# Who holds the ports Caddy publishes: empty before the stack starts, and the
# culprit when Docker answers "address already in use".
ports() {
  echo "== ports 80 and 443 $1:"
  # Only root sees the names of other users' programs (CI: sudo asks nothing).
  sudo -n ss -Hanptu '( sport = :80 or sport = :443 )' 2>/dev/null || ss -Hantu '( sport = :80 or sport = :443 )' || true
}
ports "before the stack starts"
compose up -d || { ports "after the failed start"; docker ps -a --format '{{.Names}}: {{.Status}} {{.Ports}}'; exit 1; }
go test -tags integration -count=1 -v -timeout 20m ${only:+-run "^TestStack$/^($only)$"} ./test/integration/
