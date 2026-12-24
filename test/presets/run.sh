#!/bin/sh
# Tries the presets with the real apps, one app after the other, then removes
# everything. Prints one line per trial; details and screenshots in out/.
#   run.sh             # build, start, try, remove
#   run.sh gitea ...   # these trials only (the names are at the end)
#   KEEP=1 run.sh      # leave the stack and the apps running afterwards
# In a Docker of its own (test/isolated/run.sh), unless DIRECT=1.
set -eu
if [ -z "${CI:-}${ISOLATED:-}${DIRECT:-}" ]; then
  cd "$(dirname "$0")/../.."
  ISOLATED_OUT=test/presets/out exec test/isolated/run.sh test/presets/run.sh "$@"
fi
cd "$(dirname "$0")"
mkdir -p out/logs
(cd ../e2e && node ../../scripts/npm-ci-if-needed.mjs)
rm -f out/state.json
[ "${KEEP:-0}" = 1 ] || trap './stack.sh down >out/logs/down.log 2>&1 || echo "not everything was removed: see out/logs/down.log" >&2' EXIT
./stack.sh up >out/logs/up.log 2>&1 || { tail -5 out/logs/up.log; exit 1; }
node setup.mjs >out/logs/setup.log 2>&1 || { tail -20 out/logs/setup.log; exit 1; }
failed=0
only=$*
try() {
  name=$1
  shift
  case " $only " in "  " | *" $name "*) ;; *) return 0 ;; esac
  if node "$@" >"out/logs/$name.log" 2>&1; then
    echo "$name: passed"
  else
    failed=1
    echo "$name: FAILED (out/logs/$name.log)"
    grep '^FAIL' "out/logs/$name.log" || tail -5 "out/logs/$name.log"
  fi
}
try grafana grafana.mjs grafana
try grafana-roles grafana.mjs marineris
try paperless paperless.mjs
try paperless-existing paperless-existing.mjs
try forgejo gitforge.mjs forgejo admins
try gitea gitforge.mjs gitea admins
try vaultwarden vaultwarden.mjs
exit $failed
