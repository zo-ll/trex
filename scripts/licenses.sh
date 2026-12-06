#!/usr/bin/env bash
# Print the license texts of everything in the release binaries. They come from
# the sources that the build uses, so they fit its versions. A text that is
# missing ends the script with an error.
#
# Usage: scripts/licenses.sh <libghostty-vt source>
set -euo pipefail
export GOWORK=off
lgv=$1

add() { # name file...
  local name=$1 f
  shift
  printf '%s\n%s\n%s\n\n' "$(printf '=%.0s' {1..78})" "$name" "$(printf '=%.0s' {1..78})"
  for f; do
    test -s "$f" || { echo "licenses: $name has no $f" >&2; exit 1; }
    cat "$f"
    echo
  done
}

# zigpkg prints the folder of a package that libghostty-vt gets by its hash.
zigpkg() {
  local hash
  hash=$(sed -n 's/^ *\.hash = "\(.*\)",$/\1/p' "$lgv/pkg/$1/build.zig.zon" | head -1)
  echo "$lgv/zig-pkg/${hash:?licenses: no hash of $1}"
}

echo "trex includes the software below. These are its licenses."
echo
add "Go $(go env GOVERSION)" "$(go env GOROOT)/LICENSE"
modules=$(go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' . | sort -u)
test -n "$modules"
while read -r path version dir; do
  files=("$dir"/LICENSE*)
  add "$path $version" "${files[@]}"
done <<< "$modules"
add "libghostty-vt" "$lgv/LICENSE"
add "simdutf (in libghostty-vt)" "$lgv/pkg/simdutf/vendor/LICENSE-MIT"
add "Highway (in libghostty-vt)" "$(zigpkg highway)/LICENSE-BSD3"
add "Wuffs (in libghostty-vt)" "$(zigpkg wuffs)/LICENSE-MIT"
uucode=("$lgv"/zig-pkg/uucode-*/LICENSE.md)
add "uucode (in libghostty-vt)" "${uucode[@]}"
lib=$(zig env | sed -n 's/^ *\.lib_dir = "\(.*\)",$/\1/p')
add "Zig $(zig version) (compiler runtime)" "$(dirname "$lib")/LICENSE"
add "musl" "$lib/libc/musl/COPYRIGHT"
