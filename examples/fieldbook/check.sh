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
cp "$here"/{main,kept,sync,recovery,collection,package}.blood "$stage/consumer/"
if [[ $# == 2 && $1 == --build ]]; then
  out=$2
  [[ $out == /* ]] || out="$PWD/$out"
  cd "$stage"
  "$compiler" build fieldbook.main --offline -o "$out"
  exit
fi
[[ $# == 0 ]] || exit 2
cd "$stage"
"$compiler" build fieldbook.main --offline -o "$stage/book"
# Only the separate synthetic origin driver can request a caller-keyed fill.
sed 's/let fixture = false/let fixture = true/' "$here/main.blood" >consumer/main.blood
"$compiler" build fieldbook.main --offline -o "$stage/fill"
python3 -I -B "$here/check.py" "$stage/book" "$stage/fill"
# Prove the public Store surface without linking the app or granting Net.
(
  mkdir "$stage/local-demo" "$stage/local-demo/consumer"
  cp -R "$stage/core" "$stage/local-demo/core"
  cp "$here/local.blood" "$stage/local-demo/consumer/"
  cd "$stage/local-demo"
  cat >workspace.blood <<'BLOOD'
Workspace { toolchain: "0.0.26", members: ["core", "consumer"] }
BLOOD
  cat >consumer/package.blood <<'BLOOD'
Package {
    name: "edition_demo"
    entry: "edition_demo.main"
    caps: [.Clock, .Fs, .Random]
    deps: [Dep { name: "stow_core", caps: [.Clock, .Fs, .Random] }]
}
BLOOD
  "$compiler" check consumer/local.blood
  "$compiler" lint consumer/local.blood
  "$compiler" build edition_demo.main --offline -o "$stage/local-book"
  "$stage/local-book"
  echo "PASS core-only Markdown edition, independent digest and stale replacement"
)
