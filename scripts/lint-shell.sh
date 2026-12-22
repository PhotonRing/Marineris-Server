#!/bin/sh
# Runs shellcheck on every tracked shell script (CI and scripts/check.sh), and
# checks that git records those of scripts/ as executable: with
# core.fileMode=false it ignores chmod, and only the CI fails.
# Uses the shellcheck of mise.toml when none is installed.
set -eu
cd "$(dirname "$0")/.."
# mise refuses the mise.toml of a new clone or worktree until it is trusted:
# running this script is enough to trust it for this run.
export MISE_TRUSTED_CONFIG_PATHS="$PWD"
modes=$(git ls-files -s 'scripts/*.sh' | grep -v '^100755' || true)
[ -z "$modes" ] || { echo "not executable in git: run git update-index --chmod=+x on:" >&2; echo "$modes" >&2; exit 1; }
if command -v shellcheck >/dev/null 2>&1; then
  git ls-files -z '*.sh' | xargs -0 shellcheck
elif command -v mise >/dev/null 2>&1; then
  git ls-files -z '*.sh' | xargs -0 mise exec -- shellcheck
else
  echo "shellcheck not found: run mise install, or install it" >&2
  exit 1
fi
