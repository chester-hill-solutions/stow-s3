#!/usr/bin/env bash
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
compiler=$(command -v "${BLOOD:-blood}")
"$compiler" --version | grep '^blood 0\.0\.26 '
stage=$(mktemp -d "${TMPDIR:-/tmp}/fieldbook.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
mkdir "$stage"/{core,app,consumer}
cp "$root"/blood/core/*.blood "$stage/core/"
cp "$root"/blood/app/*.blood "$stage/app/"
cp "$root/blood/package.lock" "$stage/"
sed 's/"cabi", "wasm"/"consumer"/' "$root/blood/workspace.blood" > "$stage/workspace.blood"
cp "$here"/{main,kept,sync,recovery,package}.blood "$stage/consumer/"
cd "$stage"
"$compiler" build fieldbook.main --offline -o "$stage/book"
python3 -I -B "$here/check.py" "$stage/book"
