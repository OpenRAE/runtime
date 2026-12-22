#!/usr/bin/env bash
# Emit the common selection only after all four inventories agree.
set -euo pipefail
if [[ $# != "3" ]]; then
  echo 'Use check-module-inventory.sh ROOT VERIFICATION.json OSV.json.' >&2
  exit 2
fi
root=$(cd "$1" && pwd)
verification=$2
osv=$3
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
refuse() { echo 'Module inventory differs or contains an unsafe entry.' >&2; exit 1; }
normalize() {
  local inventory=$1
  jq -e '
    type == "array" and length > 0 and
    all(.[]; type == "object" and (keys == ["dir","path"]) and
      (.dir | type == "string" and test("^[A-Za-z0-9_-]+(/[A-Za-z0-9_-]+)*$")) and
      (.path | type == "string" and test("^[A-Za-z0-9._~/-]+$") and (contains("..") | not))) and
    (length == (map(.dir) | unique | length)) and
    (length == (map(.path) | unique | length))
  ' "$inventory" >/dev/null || refuse
  jq -S 'sort_by(.dir)' "$inventory"
}
jq -e '.modules' "$root/implementations/architecture.json" > "$work/model"
normalize "$work/model" > "$work/expected"
normalize "$verification" > "$work/verification"
normalize "$osv" > "$work/osv"
cmp -s "$work/expected" "$work/verification" || refuse
cmp -s "$work/expected" "$work/osv" || refuse
: > "$work/tracked"
# -s preserves the index file mode; -z preserves hostile path bytes.
git -C "$root" ls-files --stage -z > "$work/index"
while IFS= read -r -d '' entry; do
  path=${entry#*$'\t'}
  [[ $path == "go.mod" || $path == */go.mod ]] || continue
  [[ $entry == "100644 "* || $entry == "100755 "* ]] || refuse
  [[ ${entry%%$'\t'*} == *' 0' ]] || refuse
  dir=${path%/go.mod}
  [[ $path != "go.mod" && $dir =~ ^[A-Za-z0-9_-]+(/[A-Za-z0-9_-]+)*$ ]] || refuse
  current=$root
  IFS=/ read -ra parts <<< "$path"
  for part in "${parts[@]}"; do
    current="$current/$part"
    [[ ! -L $current ]] || refuse
  done
  [[ -f $current ]] || refuse
  module=$(go mod edit -json "$current" | jq -er '.Module.Path')
  jq -cn --arg dir "$dir" --arg path "$module" '{dir:$dir,path:$path}' >> "$work/tracked"
done < "$work/index"
jq -s . "$work/tracked" > "$work/actual"
normalize "$work/actual" > "$work/normalized"
cmp -s "$work/expected" "$work/normalized" || refuse
cat "$work/expected"
