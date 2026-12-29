#!/bin/sh
# Starts a throw-away Marineris for the e2e tests. Docker, Caddy and CrowdSec
# point to closed ports on purpose: the UI must cope with them being unreachable.
set -eu
BIN="${MARINERIS_BIN:-../../bin/marineris}"
DATA="$(pwd)/.data"
rm -rf "$DATA"
mkdir -p "$DATA"
export MARINERIS_DATA_DIR="$DATA"
export MARINERIS_EDGE_ADDR="127.0.0.1:${E2E_EDGE_PORT:-18180}"
export MARINERIS_LOCAL_ADDR="127.0.0.1:${E2E_LOCAL_PORT:-18181}"
export MARINERIS_DOCKER_HOST=tcp://127.0.0.1:1
export MARINERIS_CADDY_ADMIN=http://127.0.0.1:2
export MARINERIS_CADDY_PROBE_ADDR=127.0.0.1:3
export MARINERIS_CADDY_TLS_ADDR=127.0.0.1:4
export MARINERIS_CROWDSEC_URL=http://127.0.0.1:5
# Without it, compose.yml passes for an old one. The tests stay on the loopback
# interface, which is never refused.
export MARINERIS_CROWDSEC_SIDE=marineris-crowdsec-side.invalid
# The components that do not answer have their Alerts at the second round.
export MARINERIS_ALERT_GRACE=1s
exec "$BIN" serve
