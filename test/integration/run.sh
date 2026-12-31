#!/bin/sh
# Runs the integration suite against a real Marineris stack with a test ACME
# CA. Needs Docker; no sudo. Outside the CI, everything below happens in a Docker
# of its own (test/isolated/run.sh); DIRECT=1 uses this computer's, and then needs
# Go and Docker's compose plugin.
#
#   test/integration/run.sh                  # build images, start, test, stop
#   test/integration/run.sh visitors-hub ... # these parts only
#   test/integration/run.sh --keep visitors-hub ...  # on a stack that stays
#   test/integration/run.sh --down           # remove the stack that stayed
#   test/integration/run.sh --list           # the parts
#
# A part is one of TestStack, or another test of this folder.
# IT_CROWDSEC=0 leaves the CrowdSec tests out, 1 prepares CrowdSec for any part;
# by default, it is prepared when a part asked for needs it.
#
# --keep starts the stack when there is none. Otherwise it gives the one that
# is there an empty Marineris: its container and data are new, the other
# containers stay unless their image or configuration changed. After a run that
# failed or was stopped, Caddy and CrowdSec are new too. The line of a part that
# cannot do with that ends with "// needs a new stack", and gets one.
# What the stack mounts is copied to $IT_BASE: it works from any worktree, and
# outlives it.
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

# --- What is asked for ----------------------------------------------------
declared() { # declared REGEXP: the parts of TestStack whose line matches it
  sed -n "/$1/s/^	\(crowdsecP\|p\)art(\"\([a-z0-9-]*\)\".*/\2/p" test/integration/stack_test.go
}
alone=$(sed -n 's/^func \(Test[A-Za-z0-9_]*\)(t \*testing\.T).*/\1/p' test/integration/*_test.go | grep -vx TestStack)
parts=$(declared . && echo "$alone")

mode=once
case "${1:-}" in
  --list) echo "$parts"; exit 0 ;;
  --keep | --down) mode=${1#--}; shift ;;
esac
in_stack='' others='' crowdsec=0 new=0
for p in "$@"; do
  echo "$parts" | grep -qxF -- "$p" || { echo "No part \"$p\". The parts:" >&2; echo "$parts" >&2; exit 2; }
  if echo "$alone" | grep -qxF -- "$p"; then others="$others|$p"; else in_stack="$in_stack|$p"; fi
  if { declared '^	crowdsecPart'; echo "$alone" | grep CrowdSec; } | grep -qxF -- "$p"; then crowdsec=1; fi
  if declared '\/\/ needs a new stack$' | grep -qxF -- "$p"; then new=1; fi
done
[ $# -gt 0 ] || crowdsec=1
IT_CROWDSEC="${IT_CROWDSEC:-$crowdsec}"
# TestStack fails on a part this script did not find: no job of the CI would run it.
IT_PARTS=$(echo "$parts" | tr '\n' ' ')
export IT_CROWDSEC IT_PARTS

# --- In a Docker of its own ----------------------------------------------------
if [ -z "${CI:-}${ISOLATED:-}${DIRECT:-}" ]; then
  [ "$mode" = once ] || set -- "--$mode" "$@"
  ISOLATED_OUT=test/integration/logs exec test/isolated/run.sh test/integration/run.sh "$@"
fi

# --- Where ------------------------------------------------------------------
IT_TAG="${IT_TAG:-dev}"
# As in deploy/demo/demo.sh: the containers' user cannot enter /root.
default_base="$HOME/.marineris-it"
case "$HOME" in /root | /root/*) default_base=/opt/marineris-it ;; esac
IT_BASE="${IT_BASE:-$default_base}"
export IT_TAG IT_CERTS="$IT_BASE/certs"
DATA="$IT_BASE/data"
ENVFILE="$IT_BASE/it.env"
export IT_ENV_FILE="$ENVFILE" IT_COMPOSE_DIR="$IT_BASE/compose" # the tests recreate containers

# --- One at a time ------------------------------------------------------------
# The system frees the lock when this script and what it started are over.
lock="$HOME/.cache/marineris-it.lock"
mkdir -p "$HOME/.cache"
exec 9<>"$lock"
if ! flock -n 9; then
  echo "Waiting for the test stack, held by $(cat "$lock")"
  flock 9
fi
echo "process $$ ($ROOT) since $(date '+%F %T'): ${*:-every part}" > "$lock"

# --- The stack there is ---------------------------------------------------------
# One line per container and volume with the names of an installation, and what
# tells that this script made it.
existing() {
  docker ps -a --format '{{.Names}} {{.Label "com.docker.compose.project.working_dir"}}' | grep -E '^marineris(-| )' || true
  docker volume ls --format '{{.Name}} {{.Label "io.marineris.test"}}' | grep '^marineris_' || true
}
refuse() {
  echo "A Marineris stack exists on this computer: this suite would delete it. Remove it first (demo: deploy/demo/demo.sh down$1)." >&2
  exit 1
}
stack=$(existing)
if echo "$stack" | grep -v '^$' | grep -qvxE "[^ ]+ ($IT_COMPOSE_DIR|integration)"; then refuse ''; fi
# In the tests' own Docker, the one of "--keep" is nobody's: it is removed below.
[ -z "$stack" ] || [ "$mode" != once ] || [ -n "${ISOLATED:-}" ] || refuse '; the one of "--keep": test/integration/run.sh --down'

compose() {
  docker compose -p marineris --env-file "$ENVFILE" -f "$IT_COMPOSE_DIR/compose.yml" -f "$IT_COMPOSE_DIR/compose.it.yml" "$@"
}

# Files that belong to the containers' user are made and deleted from a
# container: no sudo needed.
as_root() {
  docker run --rm --user 0 --network none --entrypoint sh -v "$IT_BASE:/base" "marineris-caddy:$IT_TAG" -c "$1"
}
remove_base() {
  [ -d "$IT_BASE" ] || return 0
  as_root 'rm -rf /base/data /base/certs /base/compose /base/it.env /base/unfinished' && rmdir "$IT_BASE"
}

# The projects of the stacks the tests deployed: those the tests name, "it-...",
# with a container, a network or a volume left. Marineris started their
# containers: a project with one started from another folder is someone else's.
deployed() {
  elsewhere=$(docker ps -a --format '{{.Label "com.docker.compose.project"}} {{.Label "com.docker.compose.project.working_dir"}}' |
    awk -v ours=" $DATA/stacks/" 'index($0, ours) == 0 { print $1 }')
  for kind in 'ps -a' 'network ls' 'volume ls'; do
    # shellcheck disable=SC2086 # two words
    docker $kind --format '{{.Label "com.docker.compose.project"}}'
  done | sort -u | grep -xF -- "$(grep -ohE '"it-[a-z0-9-]+"' test/integration/*_test.go | tr -d '"')" |
    grep -vxF -- "$elsewhere" || true
}

# What the tests deploy or create beside the Marineris project. A label finds
# the volumes and networks: a renamed stack keeps those of its first name.
remove_deployed() {
  docker rm -f -v it-oidc-app >/dev/null 2>&1 || true
  docker ps -aq --filter 'name=^it-takes-address-' | xargs -r docker rm -f >/dev/null 2>&1 || true
  projects=$(deployed)
  # Every container first: a renamed stack uses the volumes and networks of
  # another project, its first name.
  for p in $projects; do
    docker ps -aq --filter "label=com.docker.compose.project=$p" | xargs -r docker rm -f -v >/dev/null 2>&1 || true
  done
  for p in $projects; do
    docker network ls -q --filter "label=com.docker.compose.project=$p" | xargs -r docker network rm >/dev/null 2>&1 || true
    docker volume ls -q --filter "label=com.docker.compose.project=$p" | xargs -r docker volume rm >/dev/null 2>&1 || true
  done
  # After the stacks that mount its shares: a share without its server can block
  # processes until the computer restarts.
  docker rm -f -v it-nfs-server it-smb-server >/dev/null 2>&1 || true
  for n in $(docker network ls --format '{{.Name}}' | grep -xE 'it-(visitors|scanners|reloads)'); do
    docker network disconnect -f "$n" marineris-caddy >/dev/null 2>&1 || true
    docker network rm "$n" >/dev/null 2>&1 || true
  done
}

remove_stack() {
  # First: the apps network cannot be removed while it is on it.
  remove_deployed
  if [ -f "$ENVFILE" ]; then compose down -v --remove-orphans >/dev/null 2>&1 || true; fi
  remove_base || true
}

if [ "$mode" = down ]; then
  remove_stack
  [ -z "$(existing)" ] || { echo "Not everything was removed:" >&2; existing >&2; exit 1; }
  echo "The test stack is removed."
  exit 0
fi

if [ "$mode" = once ] && [ -n "$stack" ]; then
  echo "== removing the stack that was kept"
  remove_stack
  stack=$(existing)
  [ -z "$stack" ] || { echo "Not everything was removed:" >&2; echo "$stack" >&2; exit 1; }
fi

# The versions of the CI and of this computer differ: some failures only show on one.
echo "== Docker $(docker version --format '{{.Server.Version}}')"

# --- Images -------------------------------------------------------------------
# Without the provenance, which names the commit, the same files give the same
# image: a kept container is only replaced when its own files changed.
BUILD_ARGS="${BUILD_ARGS:-}"
if [ "${SKIP_BUILD:-0}" != "1" ]; then
  # shellcheck disable=SC2086
  docker build --provenance=false $BUILD_ARGS -t "marineris:$IT_TAG" .
  # shellcheck disable=SC2086
  docker build --provenance=false $BUILD_ARGS -t "marineris-caddy:$IT_TAG" deploy/caddy
  # shellcheck disable=SC2086
  docker build --provenance=false $BUILD_ARGS -t marineris-it-pebble:dev test/integration/pebble
fi

cleanup() {
  status=$?
  if [ $status -ne 0 ]; then
    rm -rf "$ROOT/test/integration/logs"
    mkdir -p "$ROOT/test/integration/logs"
    for c in marineris marineris-caddy marineris-authelia marineris-valkey marineris-crowdsec marineris-socket-proxy marineris-it-pebble; do
      docker logs "$c" > "$ROOT/test/integration/logs/$c.log" 2>&1 || true
    done
  fi
  [ "$mode" = keep ] || remove_stack
  exit $status
}
trap cleanup EXIT

# --- The stack, new or emptied ---------------------------------------------------
# copy FROM TO: tells whether the file changed. It is written in place: the
# containers see a file, not its name.
copy() {
  ! cmp -s "$1" "$IT_COMPOSE_DIR/$2" || return 1
  mkdir -p "$(dirname "$IT_COMPOSE_DIR/$2")"
  cat "$1" > "$IT_COMPOSE_DIR/$2"
}
renew_crowdsec=0
# The certificates last a week.
if [ -z "$stack" ] || [ ! -f "$ENVFILE" ] || [ -n "$(find "$IT_CERTS/root.pem" -mtime +4 2>&1)" ]; then new=1; fi
if [ $new = 1 ]; then
  echo "== a new stack"
  remove_stack
  mkdir -p "$IT_BASE"
  go run ./test/integration/gencerts "$IT_CERTS"
  # shellcheck disable=SC2016 # $d belongs to the container's shell
  as_root '
    set -e
    for d in "" stacks static authelia authelia-notify authelia-data authelia-sessions secrets; do
      install -d -o 65532 -g 65532 -m 0700 "/base/data/$d"
    done'
else
  echo "== the stack that was kept"
  remove_deployed
  docker rm -f marineris >/dev/null 2>&1 || true
  docker stop marineris-authelia >/dev/null 2>&1 || true
  # The folders are mounted: they stay. So do the secrets, which the other
  # containers know, but those that come with a setting.
  as_root '
    set -e
    cd /base/data
    find . -mindepth 1 -maxdepth 1 -type f -delete
    find . -mindepth 2 ! -path "./secrets/*" ! -path "./authelia-sessions/*" -delete
    rm -f secrets/authelia/smtp secrets/authelia/oidc.yml'
  if [ -f "$IT_BASE/unfinished" ]; then
    echo "== the last run did not pass: Caddy and CrowdSec are new"
    docker rm -f marineris-caddy >/dev/null 2>&1 || true
    renew_crowdsec=1
  fi
fi

cat > "$ENVFILE" <<EOT
MARINERIS_DATA=$DATA
DOCKER_GID=$(stat -c %g /var/run/docker.sock)
MARINERIS_IMAGE=marineris:$IT_TAG
MARINERIS_CADDY_IMAGE=marineris-caddy:$IT_TAG
MARINERIS_ALLOWED_BIND_ROOTS=/srv,/mnt,/media
IT_CERTS=$IT_CERTS
EOT
copy deploy/compose.yml compose.yml || true
copy test/integration/compose.it.yml compose.it.yml || true
if copy deploy/crowdsec/acquis.yaml crowdsec/acquis.yaml; then renew_crowdsec=1; fi
if [ $new = 0 ] && [ $renew_crowdsec = 1 ]; then
  docker rm -f marineris-crowdsec >/dev/null 2>&1 || true
  docker volume rm marineris_crowdsec-db marineris_crowdsec-config >/dev/null
elif [ $new = 0 ] && [ "$IT_CROWDSEC" != 0 ]; then
  # The Detections of the last run would pass for those of this one.
  docker exec marineris-crowdsec cscli alerts delete --all >/dev/null 2>&1 || true
fi

# Who holds the ports Caddy publishes: empty before the stack starts, and the
# culprit when Docker answers "address already in use".
ports() {
  echo "== ports 80 and 443 $1:"
  # Only root sees the names of other users' programs (CI: sudo asks nothing).
  sudo -n ss -Hanptu '( sport = :80 or sport = :443 )' 2>/dev/null || ss -Hantu '( sport = :80 or sport = :443 )' || true
}
[ $new = 0 ] || ports "before the stack starts"
touch "$IT_BASE/unfinished"
compose up -d || { ports "after the failed start"; docker ps -a --format '{{.Names}}: {{.Status}} {{.Ports}}'; exit 1; }

# --- The tests ----------------------------------------------------------------------
if [ $# -gt 0 ]; then
  tests="${in_stack:+TestStack}$others"
  set -- -run "^(${tests#|})\$${in_stack:+/^(${in_stack#|})\$}"
fi
go test -tags integration -count=1 -v -timeout 40m "$@" ./test/integration/
rm -f "$IT_BASE/unfinished"
