#!/bin/sh
# The real Marineris stack for trying real apps (see README.md).
#   stack.sh up|update|down      SKIP_BUILD=1 reuses the images
# Domain mars.test (certificates from Pebble, a test ACME CA). Nothing on the
# host changes: the browser maps *.mars.test to 127.0.0.1 itself (lib.mjs).
set -eu
BASE="$HOME/.marineris-trial"
DATA="$BASE/data"
ENVFILE="$BASE/trial.env"
export IT_CERTS="$BASE/certs"
cd "$(dirname "$0")/../.."
compose() {
  docker compose -p marineris --env-file "$ENVFILE" -f deploy/compose.yml -f test/integration/compose.it.yml "$@"
}
as_root() { docker run --rm --user 0 --entrypoint sh -v "$BASE:/base" marineris-caddy:trial -c "$1"; }

up() {
  if docker volume ls -q | grep -q '^marineris_' || docker ps -a --format '{{.Names}}' | grep -Eq '^marineris(-|$)'; then
    echo "a Marineris stack exists already" >&2; exit 1
  fi
  [ ! -e "$BASE" ] || { echo "$BASE exists" >&2; exit 1; }
  if [ "${SKIP_BUILD:-0}" != 1 ]; then
    docker build -q -t marineris:trial .
    docker build -q -t marineris-caddy:trial deploy/caddy
    docker image inspect marineris-it-pebble:dev >/dev/null 2>&1 || docker build -q -t marineris-it-pebble:dev test/integration/pebble
  fi
  mkdir -p "$BASE/ca"
  go run ./test/integration/gencerts "$IT_CERTS"
  # shellcheck disable=SC2016 # expanded in the container
  as_root 'set -e
    for d in "" stacks static authelia authelia-notify authelia-data authelia-sessions secrets; do
      install -d -o 65532 -g 65532 -m 0700 "/base/data/$d"
    done'
  # The apps' stacks may mount the folder of the test CA, and nothing else.
  cat > "$ENVFILE" <<EOT
MARINERIS_DATA=$DATA
DOCKER_GID=$(stat -c %g /var/run/docker.sock)
MARINERIS_IMAGE=marineris:trial
MARINERIS_CADDY_IMAGE=marineris-caddy:trial
MARINERIS_ALLOWED_BIND_ROOTS=$BASE/ca
IT_CERTS=$IT_CERTS
EOT
  compose up -d --quiet-pull
  i=0
  until docker exec marineris /usr/local/bin/marineris healthcheck >/dev/null 2>&1; do
    i=$((i + 1)); [ "$i" -lt 60 ] || { echo "Marineris did not start" >&2; exit 1; }; sleep 2
  done
  # Pebble makes a new root at each start: this is the CA the apps must trust.
  docker run --rm --network marineris_edge --entrypoint wget marineris-caddy:trial -q --no-check-certificate -O - https://pebble:15000/roots/0 > "$BASE/ca/ca.pem"
  chmod 755 "$BASE/ca"; chmod 644 "$BASE/ca/ca.pem"
  grep -c BEGIN "$BASE/ca/ca.pem"
}

down() {
  # The apps first: their containers hold the apps network.
  for s in $(docker ps -a --filter network=marineris-apps --format '{{.Label "com.docker.compose.project"}}' | sort -u | grep '^trial-' || true); do
    docker compose -p "$s" down -v --remove-orphans
  done
  compose down -v --remove-orphans
  as_root 'rm -rf /base/data /base/certs /base/ca /base/trial.env'
  rmdir "$BASE"
}
# After a change to the code or the presets: Marineris only, its data stays.
update() { docker build -q -t marineris:trial . && compose up -d --no-deps marineris; }
case "${1:-}" in up) up ;; update) update ;; down) down ;; *) echo "usage: stack.sh up|update|down" >&2; exit 2 ;; esac
