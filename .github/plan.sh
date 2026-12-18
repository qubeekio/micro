#!/usr/bin/env bash
set -euo pipefail

test_required=true
image=true
if [[ $GITHUB_REF_TYPE == tag ]]; then
  image=false
  # Reuse only an actual successful test job for this exact commit on 1.x.
  # A docs-only run, an API outage or an older result requires fresh tests.
  api="repos/$GITHUB_REPOSITORY/actions"
  if run=$(gh api "$api/workflows/ci.yml/runs?event=push&branch=1.x&head_sha=$GITHUB_SHA&status=success&per_page=1" |
    jq -er --arg sha "$GITHUB_SHA" '.workflow_runs[0] | select(.head_sha == $sha and .head_branch == "1.x" and .event == "push" and (.created_at | fromdateiso8601) > now-86400) | .id') &&
    [[ $run =~ ^[0-9]+$ ]] &&
    gh api "$api/runs/$run/jobs" | jq -e 'any(.jobs[]; .name == "test" and .conclusion == "success")' >/dev/null; then
    echo "Reusing tests from run $run"
    test_required=false
  fi
elif [[ ${BASE:-} =~ ^[0-9a-f]{40}$ ]] && git cat-file -e "$BASE^{tree}" 2>/dev/null; then
  # Unknown paths, renames from code and missing base commits run all checks.
  if git diff --quiet --no-renames "$BASE" HEAD -- . ':(exclude,top,glob)*.md' ':(exclude,top).github/assets/'; then
    test_required=false
    image=false
  fi
fi
printf 'test=%s\nimage=%s\n' "$test_required" "$image" >> "$GITHUB_OUTPUT"
