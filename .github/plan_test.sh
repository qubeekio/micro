#!/usr/bin/env bash
set -euo pipefail
# Build synthetic comparison trees without modifying the checkout or its index.
export GIT_INDEX_FILE="$(mktemp -d)/index"
export GITHUB_REF_TYPE=branch GITHUB_OUTPUT=/dev/stdout
check() {
  local expected=$1 actual
  actual=$(BASE=$2 bash .github/plan.sh)
  [[ $actual == "$expected" ]] || { echo "Unexpected plan: $actual" >&2; exit 1; }
}
full=$'test=true\nimage=true'
git read-tree HEAD
git update-index --force-remove README.md
check $'test=false\nimage=false' "$(git write-tree)"
git update-index --force-remove go.mod
check "$full" "$(git write-tree)"
check "$full" 0000000000000000000000000000000000000000
