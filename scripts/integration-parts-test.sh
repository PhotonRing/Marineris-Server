#!/bin/bash
# Tests scripts/integration-parts.sh: what is retried, and what is not.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# A suite that prints $tmp/1 the first time and $tmp/2 the second one, and fails
# when that holds a failure.
cat > "$tmp/run" <<'EOT'
#!/bin/sh
here=$(dirname "$0")
echo "$*" >> "$here/asked"
cat "$here/$(wc -l < "$here/asked")"
! grep -q FAIL "$here/$(wc -l < "$here/asked")"
EOT
chmod +x "$tmp/run"

check() { # check NAME RETRIES STATUS ASKED: with $tmp/1 and $tmp/2
  : > "$tmp/asked"
  status=0
  RETRIES=$2 INTEGRATION_RUN="$tmp/run" scripts/integration-parts.sh webhooks sessions TestAlone > "$tmp/out" || status=$?
  asked=$(tail -n +2 "$tmp/asked")
  if [ "$status" != "$3" ] || [ "$asked" != "$4" ]; then
    echo "$1: status $status (want $3), retried \"$asked\" (want \"$4\")"; cat "$tmp/out"; exit 1
  fi
}

echo 'ok' > "$tmp/1"; echo 'ok' > "$tmp/2"
check "all pass" 1 0 ""
printf -- '--- FAIL: TestStack (9.1s)\n    --- FAIL: TestStack/webhooks (2.0s)\n    --- PASS: TestStack/sessions (1.0s)\n--- FAIL: TestAlone (1.0s)\n' > "$tmp/1"
check "two fail once" 1 0 "webhooks TestAlone"
grep -q '^::warning .*webhooks TestAlone$' "$tmp/out" || { echo "what is unstable is not told"; exit 1; }
check "no retry asked for" 0 1 ""
printf -- '    --- FAIL: TestStack/webhooks (2.0s)\n' > "$tmp/2"
check "one fails twice" 1 1 "webhooks TestAlone"
printf -- '--- FAIL: TestStack (9.1s)\n' > "$tmp/1"
check "something was left behind" 1 1 ""
echo "integration-parts.sh: as expected"
