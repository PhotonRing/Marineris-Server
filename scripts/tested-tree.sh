#!/bin/sh
# Tells the release whether the pull request already tested exactly this code:
# prints "true" when the commit was merged from a pull request whose head has
# the same files, and whose CI ran every job (none skipped but the weekly
# ones, those on the real stack included) and passed less than a day ago.
# Prints "false" otherwise, or when
# GitHub does not answer: the release then runs the full test suite.
# Needs GH_TOKEN (contents, pull-requests and actions: read).
# Usage: scripts/tested-tree.sh COMMIT
set -eu
repo="repos/${GITHUB_REPOSITORY:?}"
no() { echo "full test suite needed: $1" >&2; echo false; exit 0; }

head="$(gh api "$repo/commits/$1/pulls" --jq "[.[] | select(.merge_commit_sha == \"$1\")][0].head.sha // empty")" || no "no answer about the pull request"
[ -n "$head" ] || no "$1 was not merged from a pull request"

merged_tree="$(gh api "$repo/git/commits/$1" --jq .tree.sha)" || no "no answer about $1"
head_tree="$(gh api "$repo/git/commits/$head" --jq .tree.sha)" || no "no answer about $head"
[ "$merged_tree" = "$head_tree" ] || no "the merged files differ from those of the pull request ($head)"

run="$(gh api "$repo/actions/workflows/ci.yml/runs?event=pull_request&head_sha=$head&per_page=20" \
  --jq '[.workflow_runs[] | select(.conclusion == "success" and (now - (.updated_at | fromdate)) < 86400)][0].id // empty')" || no "no answer about the CI"
[ -n "$run" ] || no "no CI run of $head passed in the last day"

# A pull request skips the jobs its changes cannot affect.
other="$(gh api --paginate "$repo/actions/runs/$run/jobs?per_page=100" \
  --jq '.jobs[] | select(.conclusion != "success" and (.conclusion == "skipped" and (.name | test("^Weekly:|real stack")) | not)) | .name')" || no "no answer about the jobs of run $run"
[ -z "$other" ] || no "run $run did not pass these jobs: $(echo "$other" | tr '\n' ',')"

echo "already tested: run $run of $head" >&2
echo true
