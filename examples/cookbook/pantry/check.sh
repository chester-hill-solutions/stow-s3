#!/usr/bin/env bash
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../../.." && pwd)
stage=$(mktemp -d "${TMPDIR:-/tmp}/pantry.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
compiler=$(command -v "${BLOOD:-blood}")
"$compiler" --version | grep '^blood 0\.0\.26 '
mkdir "$stage"/{core,pantry}
cp "$root"/blood/core/*.blood "$stage/core/"
cp "$here"/{package,main,meal}.blood "$stage/pantry/"
cp "$here/workspace.blood" "$stage/"
cd "$stage"
if [[ $# == 1 ]]; then
  [[ $1 == /* && ! -e $1 && ! -L $1 ]] || { echo "Provide an unused absolute output path" >&2; exit 2; }
  "$compiler" build pantry.main -o "$1"
  exit
fi
[[ $# == 0 ]] || exit 2
"$compiler" check
"$compiler" lint
"$compiler" test core
"$compiler" build pantry.main -o "$stage/book"
python3 -B "$here/interruption.py" "$compiler" "$stage/book"
# Insert a deterministic interruption point only in the disposable copy.
sed '/let saved = book.put_object/a\
    let known = book.resolve_save_request(BOOK, key, opts.request_key)?\
    if !known.found || known.outcome != "committed" || !known.has_meta || known.meta.version_id != saved.version_id { return .Err(error("ReceiptMismatch")) }\
    std.sys.Stdio.eprintln("committed barrier")\
    let wait = std.bytes.Bytes.new()\
    let _ = std.sys.Stdio.read_in(mut wait) ?? return .Err(error("Interrupted"))
' "$here/main.blood" | sed 's/needs { std.sys.Fs, std.sys.Clock, std.sys.Random }/needs { std.sys.Fs, std.sys.Clock, std.sys.Random, std.sys.Stdio }/' > pantry/main.blood
"$compiler" build pantry.main -o "$stage/interrupted"
python3 -B "$here/check.py" "$stage/book" "$stage/interrupted"
python3 -B "$here/meal_check.py" "$stage/book"
