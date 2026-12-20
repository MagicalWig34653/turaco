#!/bin/sh
# Waits until the CI workflow run of a commit has finished and exits 0 only if it succeeded .
# Used by .github/workflows/containers.yml: the image tags are set only after CI is green. Needs gh (GH_TOKEN) and `actions: read`.
# Usage: scripts/wait-for-ci.sh <full-commit-sha> [max-minutes]      (default 90)
set -u
SHA="${1:?usage: wait-for-ci.sh <full-sha> [max-minutes]}"
MAX="${2:-90}"
i=0
while :; do
  row="$(gh run list --workflow ci.yml --commit "$SHA" --limit 1 --json status,conclusion --jq '.[0] | "\(.status) \(.conclusion)"' 2>/dev/null)"
  case "$row" in
    "completed success") echo "CI green for $SHA"; exit 0 ;;
    completed*) echo "CI not green for $SHA ($row): no tag is set"; exit 1 ;;
  esac
  i=$((i + 1))
  [ $i -gt $((MAX * 2)) ] && { echo "CI for $SHA did not finish in ${MAX} min ($row): no tag is set"; exit 1; }
  sleep 30
done
