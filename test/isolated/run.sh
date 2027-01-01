#!/bin/sh
# Runs a test script on the real stack in a Docker of its own, instead of this
# computer's: the containers that come and go there do not change the network
# here (a browser drops its connections when it does), nor take the names,
# ports and volumes of an installation. The scripts of test/ start it
# themselves, except in the CI, where every job has a machine of its own.
#
#   test/isolated/run.sh SCRIPT [ARG...]   # path of the script from the root
#   test/isolated/run.sh --stop            # stop that Docker, keep its images
#   test/isolated/run.sh --remove          # delete it, and those beside it: images, caches, stack
#
# DIRECT=1 before a test script uses this computer's Docker.
# TEST_CPUS=8 changes how many processors it sees: 4 otherwise, as on the CI's
# runners. A limit on their time instead would still show it all of them.
# TEST_DOCKER=29 gives it Docker 29: 28 otherwise, as on the CI's runners.
# TEST_BOX=2 (3, 4...) uses another one beside it, on the next processors, to run
# several scripts at the same time (scripts/check-real-stack.sh).
# ISOLATED_ALSO: git-ignored folders to copy there too. ISOLATED_OUT: folders to
# copy back afterwards.
#
# It gets a copy of the checkout, so it serves every worktree, one at a time. It
# is a privileged container: only run code you trust in it.
set -eu
cd "$(dirname "$0")/../.."
box=tests-of-marineris
number=${TEST_BOX:-1}
[ "$number" = 1 ] || box=$box-$number

case "${1:-}" in
  '') echo "usage: test/isolated/run.sh SCRIPT [ARG...] | --stop | --remove" >&2; exit 2 ;;
esac

# The system frees the lock when this script is over.
lock="$HOME/.cache/$box.lock"
mkdir -p "$HOME/.cache"
exec 9<>"$lock"
if ! flock -n 9; then
  echo "Waiting for the tests' Docker, held by $(cat "$lock")"
  flock 9
fi
echo "process $$ ($PWD) since $(date '+%F %T'): $*" > "$lock"

case "$1" in
  --stop) docker stop "$box" >/dev/null 2>&1 || true; exit 0 ;;
  --remove)
    docker rm -f "$box" >/dev/null 2>&1 || true
    docker volume rm -f "$box-docker" "$box-docker-28" "$box-cache" "$box-home" >/dev/null
    docker rmi "$box" >/dev/null 2>&1 || true
    if [ "$number" = 1 ]; then
      for other in $(docker volume ls -q | sed -n "s/^$box-\([0-9]*\)-cache$/\1/p"); do TEST_BOX=$other test/isolated/run.sh --remove; done
    fi
    exit 0 ;;
esac

inside() { docker exec -i "$box" "$@"; }
ready() {
  i=0
  until inside docker info >/dev/null 2>&1; do
    i=$((i + 1))
    [ "$i" -lt 60 ] || { echo "The tests' Docker does not start:" >&2; docker logs --tail 20 "$box" >&2; exit 1; }
    sleep 1
  done
}

# One version cannot read what a newer one wrote.
data=$box-docker
[ "${TEST_DOCKER:-28}" = 29 ] || data=$box-docker-28
# Without the provenance, the same files give the same image, and the container stays.
engine=${TEST_DOCKER:-28}
docker build -q --provenance=false --build-arg "DOCKER=$engine" -t "$box" -f test/isolated/Dockerfile . >/dev/null
if [ "$(docker inspect -f '{{.Image}}' "$box" 2>/dev/null)" != "$(docker image inspect -f '{{.Id}}' "$box")" ]; then
  docker rm -f "$box" >/dev/null 2>&1 || true
  docker run -d --name "$box" --hostname "$box" --privileged \
    -v "$data:/var/lib/docker" -v "$box-cache:/cache" -v "$box-home:/home/tests" "$box" >/dev/null
fi
cpus=${TEST_CPUS:-4}
[ "$cpus" -le "$(nproc)" ] || cpus=$(nproc)
first=$(((number - 1) * cpus))
[ $((first + cpus)) -le "$(nproc)" ] || first=0
docker update --cpuset-cpus "$first-$((first + cpus - 1))" "$box" >/dev/null
docker start "$box" >/dev/null
# What a run that was killed here still does there would disturb this one.
inside flock -n /run/command.lock true || docker restart -t 5 "$box" >/dev/null
trap 'docker restart -t 5 "$box" >/dev/null 2>&1; exit 130' INT TERM HUP
ready

# The checkout as it is, uncommitted changes included, without what git ignores.
inside sh -c 'find /work -mindepth 1 -name node_modules -prune -o \( -type f -o -type l \) -exec rm -f {} +'
# shellcheck disable=SC2016,SC2086 # expanded by the inner shell; several folders
{
  git ls-files -z --cached --others --exclude-standard
  [ -z "${ISOLATED_ALSO:-}" ] || find $ISOLATED_ALSO -type f -print0
} | xargs -0 sh -c 'for f; do if [ -e "$f" ] || [ -L "$f" ]; then printf "%s\0" "$f"; fi; done' sh |
  tar -c --null -T - | inside tar -x --no-same-owner

status=0
inside flock /run/command.lock env ISOLATED=1 \
  SKIP_BUILD="${SKIP_BUILD:-0}" BUILD_ARGS="${BUILD_ARGS:-}" KEEP="${KEEP:-0}" RETRIES="${RETRIES:-0}" ${IT_CROWDSEC:+IT_CROWDSEC="$IT_CROWDSEC"} \
  "$@" || status=$?

for out in ${ISOLATED_OUT:-}; do
  if inside test -d "$out"; then
    mkdir -p "$out"
    inside tar -c "$out" | tar -x --no-same-owner
  fi
done
exit $status
