#!/usr/bin/env bash
# Scan the third-party source files that the runtime compiles. Usage: check-source-licenses.sh NOTICES
set -euo pipefail
notices=$(realpath -- "$1")
root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
archive="$work/scancode.tar.gz"
curl --proto "=https" --fail --silent --show-error --location --output "$archive" \
  https://github.com/aboutcode-org/scancode-toolkit/releases/download/v33.0.0/scancode-toolkit-v33.0.0_py3.12-linux.tar.gz
sha256sum --check --strict <<<"510d27f9cb96bf12142b68bfc262404d0ef3eb0448a86e66422a86cfd56ef8ca  $archive"
mkdir "$work/scancode"
tar -xzf "$archive" -C "$work/scancode" --strip-components=1
(cd "$work/scancode" && ./configure >/dev/null)

# copy_sources NAME PACKAGES: copy the compiled files, embedded files and files for other platforms.
copy_sources() {
  local name=$1 packages=$2 cache
  cache=$(go env GOMODCACHE)
  mkdir -p "$work/source/$name"
  go -C "$root/implementations/go" list -deps -f '{{if and .Module (not .Module.Main)}}{{$d := .Dir}}
    {{- range .GoFiles}}{{$d}}/{{.}}{{"\n"}}{{end}}{{range .IgnoredGoFiles}}{{$d}}/{{.}}{{"\n"}}{{end}}
    {{- range .SFiles}}{{$d}}/{{.}}{{"\n"}}{{end}}{{range .HFiles}}{{$d}}/{{.}}{{"\n"}}{{end}}
    {{- range .IgnoredOtherFiles}}{{$d}}/{{.}}{{"\n"}}{{end}}{{range .EmbedFiles}}{{$d}}/{{.}}{{"\n"}}{{end}}{{end}}' "$packages" |
    sed -n "s|^$cache/||p" | sort -u | tar -C "$cache" -cf - -T - | tar -C "$work/source/$name" -xf -
}
scan() {
  local name=$1
  "$work/scancode/scancode" --quiet --timeout 900 --license --license-references --copyright --json "$work/$name.json" "$work/$name"
}
# A reference to a licence file is not a grant. Grant checks the licence file.
permitted() {
  local name=$1
  jq -e '.license_references | length > 0 and
    all(.[]; .key == "unknown-license-reference" or (.category | IN("Permissive", "Public Domain")))' "$work/$name.json" >/dev/null
}

mkdir "$work/control"
printf '// This file is free software; you can redistribute it and/or modify it under the terms of the\n// GNU Lesser General Public License, version 2.1.\npackage control\n' > "$work/control/control.go"
scan control
if permitted control; then echo 'The scan did not refuse an LGPL notice.' >&2; exit 1; fi

copy_sources command ./cmd/raes
copy_sources module ./...
# Scan each file one time.
(cd "$work/source/command" && find . -type f -print0) | (cd "$work/source/module" && xargs -0 rm -f --)
scan source
permitted source || { jq -r '.license_references[] | "\(.category): \(.key)"' "$work/source.json" >&2; exit 1; }
status=0
while IFS= read -r holder; do
  grep -qiF -- "$holder" "$notices" || { echo "The notices do not name this copyright holder: $holder" >&2; status=1; }
done < <(jq -r '.files[] | select(.path | startswith("source/command/")) | .holders[].holder' "$work/source.json" | sort -u)
exit "$status"
