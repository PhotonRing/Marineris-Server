#!/bin/sh
# Fails when CodeQL has an open high or critical alert on a ref: fix it, or
# dismiss it on GitHub with the reason. Needs GH_TOKEN (security-events: read).
# Usage: scripts/codeql-alerts.sh refs/pull/1/merge
set -eu
alerts="$(gh api --paginate "repos/${GITHUB_REPOSITORY:?}/code-scanning/alerts?state=open&tool_name=CodeQL&per_page=100&ref=$1" \
  --jq '.[] | select(.rule.security_severity_level == "high" or .rule.security_severity_level == "critical")
    | "\(.rule.security_severity_level) \(.rule.id) \(.most_recent_instance.location.path):\(.most_recent_instance.location.start_line) \(.html_url)"')"
[ -z "$alerts" ] || { echo "::error::open high or critical CodeQL alerts:"; echo "$alerts"; exit 1; }
echo "no open high or critical CodeQL alert on $1"
