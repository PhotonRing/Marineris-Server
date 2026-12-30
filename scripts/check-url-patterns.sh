#!/bin/sh
# Refuses an address looked for by pattern in the browser tests, such as
# toContainText(/https:\/\/a\.example\.com.*never/): CodeQL takes it for a check of
# an address that lacks its anchor, and fails the CI ten minutes later. Look for the
# address as text, and for the rest in a line of its own.
set -eu
cd "$(dirname "$0")/.."
found=$(git grep -nE '(toContainText\(|hasText: *)/([^^].*)?https?\??:' -- 'test/e2e/*.js' || true)
[ -z "$found" ] || { echo "an address looked for by pattern: use text, toContainText('https://...')" >&2; echo "$found" >&2; exit 1; }
