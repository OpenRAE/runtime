#!/usr/bin/env bash
# Resolve the test comparison, with the approved first-promotion import baseline.
set -euo pipefail
base=${1:-}
initial_main=7510dac1c77e4e1ccbb7faec28ffe7954c3c4730
extraction=1aee4a442f94bc8db707bec835aed1789d673452

if ! [[ "$base" =~ ^[0-9a-f]{40}$ ]] || ! git cat-file -e "${base}^{commit}" 2>/dev/null; then
  base=$(git rev-parse HEAD^)
fi
base=$(git merge-base "$base" HEAD)
if [[ "$base" == "$initial_main" ]]; then
  git merge-base --is-ancestor "$extraction" HEAD
  git cat-file -e "$extraction:implementations/go/go.mod"
  base=$extraction
  echo "First runtime promotion: compare changes with the recorded import at $base." >&2
fi
printf '%s\n' "$base"
