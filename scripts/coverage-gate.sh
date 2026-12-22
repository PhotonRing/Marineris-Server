#!/bin/sh
# Fails when a test fails (a pipe hides the exit status of go test from sh) or
# when a security-critical package drops below its minimum coverage. No result
# at all fails too. Tested by scripts/coverage-gate-test.sh.
# Usage: go test -cover ./internal/... | scripts/coverage-gate.sh
set -eu
fail=0
seen=0
while read -r line; do
  echo "$line"
  case "$line" in ok*) seen=1 ;; esac
  case "$line" in FAIL*|"--- FAIL"*) fail=1 ;; esac
  pkg=$(echo "$line" | awk '{print $2}')
  pct=$(echo "$line" | sed -n 's/.*coverage: \([0-9.]*\)% of statements.*/\1/p')
  [ -n "$pct" ] || continue
  min=0
  case "$pkg" in
    */internal/validate) min=90 ;;
    */internal/setup|*/internal/netguard) min=80 ;;
    */internal/dnsprofiles|*/internal/certs) min=80 ;;
    */internal/caddy|*/internal/authelia) min=70 ;;
    */internal/api|*/internal/secrets|*/internal/configmgr) min=65 ;;
    */internal/auth|*/internal/stacks) min=60 ;;
  esac
  # awk is everywhere; bc is not (on CI runners its absence made every
  # comparison fail open).
  if awk -v p="$pct" -v m="$min" 'BEGIN { exit !(p < m) }'; then
    echo "::error::$pkg coverage $pct% is below the required $min%"
    fail=1
  fi
done
[ "$seen" = 1 ] || { echo "::error::no test result to check"; fail=1; }
exit $fail
