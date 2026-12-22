#!/bin/sh
# Runs shellcheck on every tracked shell script (CI and scripts/check.sh).
# Uses the shellcheck of mise.toml when none is installed.
set -eu
cd "$(dirname "$0")/.."
if command -v shellcheck >/dev/null 2>&1; then
  git ls-files -z '*.sh' | xargs -0 shellcheck
elif command -v mise >/dev/null 2>&1; then
  git ls-files -z '*.sh' | MISE_TRUSTED_CONFIG_PATHS="$PWD" xargs -0 mise exec -- shellcheck
else
  echo "shellcheck not found: run mise install, or install it" >&2
  exit 1
fi
