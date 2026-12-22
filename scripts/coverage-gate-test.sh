#!/bin/sh
# Tests scripts/coverage-gate.sh: it once reported failing tests as passed.
set -eu
cd "$(dirname "$0")"
bad=0
expect() { # expect pass|fail "what" "go test output"
  if printf '%b' "$3" | ./coverage-gate.sh >/dev/null; then got=pass; else got=fail; fi
  [ "$got" = "$1" ] || { echo "coverage gate: $2: expected $1, got $got" >&2; bad=1; }
}
p=github.com/photonring/marineris-server/internal
expect pass "tests pass" "ok  \t$p/validate\t0.1s\tcoverage: 95.0% of statements\n"
expect fail "coverage too low" "ok  \t$p/validate\t0.1s\tcoverage: 89.9% of statements\n"
expect fail "a test fails" "--- FAIL: TestX (0.00s)\nFAIL\nFAIL\t$p/api\t1.0s\nok  \t$p/auth\t0.1s\tcoverage: 90.0% of statements\n"
expect fail "a package does not build" "FAIL\t$p/api [build failed]\nok  \t$p/auth\t0.1s\tcoverage: 90.0% of statements\n"
expect fail "no result" ""
exit $bad
