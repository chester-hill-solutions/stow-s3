#!/usr/bin/env bash
set -Eeuo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
BRIDGE="$ROOT/internal/storage/blood"
TMP=$(mktemp -d "${TMPDIR:-/tmp}/stow-native-abi.XXXXXX")
trap 'rm -rf "$TMP"' EXIT
fail() { echo "check-native-abi: $*" >&2; exit 1; }

# --built leaves revisions.c to the native lifecycle gate, which also uses
# its executable for the plain-store exchange. Go selects one suite at a time.
suite=${1---private}
case "$suite" in
  --private) expected=15 ;;
  --built) expected=14 ;;
  --retaining) expected=2 ;;
  --compatibility) expected=10 ;;
  *) fail "unknown suite: $suite" ;;
esac
[[ $# -le 1 ]] || fail "unexpected arguments"
legacy=${STOW_BLOOD_LEGACY_ARCHIVE:-}
target="$ROOT/blood/target"
mkdir "$TMP/frozen"
# Quoted includes search the source's own directory first. Isolate both
# fixtures and bridge.h from any stray stow_blood.h in the checkout.
cp "$BRIDGE/bridge.h" "$BRIDGE/testdata/"{compatibility,retaining,revisions}.c "$TMP/"
cp "$BRIDGE/testdata/legacy.h" "$TMP/frozen/stow_blood.h"

build() {
  local source=$1
  mkdir "$source"
  # The filtered export records its committed paths before dropping Git.
  (cd "$ROOT"
   if [[ -e .git ]]; then git ls-files -z -- blood; else cat .native-blood-files; fi |
     tar -cf - --no-recursion --null -T -) | tar -xf - -C "$source"
  (
    cd "$source/blood"
    [[ -f package.lock && -f cabi/abi.blood && -f cabi/budget.c ]] || fail "missing ABI inputs"
    [[ -z $(find . -type l -print -quit) ]] || fail "unexpected link in private sources"
    mkdir target
    if [[ $source == "$TMP/trap" ]]; then
      patch -s -p2 < "$BRIDGE/testdata/trap.patch"
    fi
    "$compiler" build stow_cabi --emit staticlib --emit-header target/stow_blood.h -o target/libstow_blood.a
  )
}

if [[ $suite == --private || $suite == --built ]]; then
  compiler=$(command -v "${BLOOD:-blood}") || fail "Blood compiler not found"
  [[ $compiler == /* ]] || compiler="$PWD/$compiler"
fi
if [[ $suite == --private ]]; then
  build "$TMP/normal"
  target="$TMP/normal/blood/target"
fi
archive="$target/libstow_blood.a"
generated="$target/stow_blood.h"
frozen="$TMP/frozen/stow_blood.h"
grep -q 'stow_blood_open_retaining(' "$generated" || fail "missing current declarations"
if grep -q 'stow_blood_open_retaining(' "$frozen"; then fail "expected frozen ABI 1 header"; fi
inputs=("$archive" "$generated" "$frozen" "$TMP/bridge.h")
if [[ -n $legacy && $suite != --retaining ]]; then
  ar t "$legacy" >/dev/null || fail "invalid legacy archive"
  inputs+=("$legacy")
  expected=$((expected + 2))
fi
for file in "${inputs[@]}"; do
  [[ -f $file && -s $file && ! -L $file ]] || fail "invalid input: $file"
done
hash=(sha256sum)
if ! command -v sha256sum >/dev/null; then hash=(shasum -a 256); fi
"${hash[@]}" "${inputs[@]}" > "$TMP/inputs"
[[ -s "$TMP/inputs" ]] || fail "missing input hashes"
cat "$TMP/inputs"

count=0
run() {
  local name=$1 fixture=$2 headers=$3 library=$4 result
  shift 4
  local -a args=("-I$TMP" "-I$headers" "$@" "$TMP/$fixture.c" "$library" -o "$TMP/$name")
  if [[ $(uname -s) == Linux ]]; then args+=(-lpthread -ldl -lm); fi
  [[ ! -e "$TMP/$name" ]] || fail "duplicate fixture: $name"
  cc "${args[@]}"
  mkdir "$TMP/$name.data"
  result=$("$TMP/$name" "$TMP/$name.data")
  [[ $result == "$fixture OK" ]] || fail "missing receipt: $name"
  echo "PASS $name"
  count=$((count + 1))
}

retaining() {
  local dir=$1 label=$2 opt
  shift 2
  for opt in -O0 -O2; do
    run "$label$opt" retaining "$dir" "$dir/libstow_blood.a" "$opt" "$@"
  done
}

if [[ $suite == --retaining && ${STOW_ABI_TRAP_FIXTURE:-} == 1 ]]; then
  retaining "$target" retaining-trap -DSTOW_TRAP_FIXTURE
elif [[ $suite != --compatibility ]]; then
  retaining "$target" retaining
fi
if [[ $suite == --private ]]; then
  run revisions-O2 revisions "$target" "$archive" -O2
fi

if [[ $suite != --retaining ]]; then
  run compatibility-legacy-caller-O0 compatibility "$TMP/frozen" "$archive" -O0
  run compatibility-current-open-only-O2 compatibility "$TMP/frozen" "$archive" -O2 -DCURRENT_CALLER -DOPEN_ONLY
  if [[ -n $legacy ]]; then
    run compatibility-real-legacy-generated-header-O2 compatibility "$target" "$legacy" -O2 -DCURRENT_CALLER
    run compatibility-real-legacy-frozen-header-O2 compatibility "$TMP/frozen" "$legacy" -O2 -DCURRENT_CALLER
  fi
  for mode in LEGACY_ONLY CLEANUP_TRAP; do
    for opt in -O0 -O2; do
      label="$mode$opt"
      cc "$opt" "-I$TMP/frozen" -DLEGACY_LIBRARY "-D$mode" -c "$TMP/compatibility.c" -o "$TMP/$label.o"
      ar rcs "$TMP/$label.a" "$TMP/$label.o"
      run "$label-frozen" compatibility "$TMP/frozen" "$TMP/$label.a" "$opt" -DCURRENT_CALLER "-D$mode"
      run "$label-generated" compatibility "$target" "$TMP/$label.a" "$opt" -DCURRENT_CALLER "-D$mode"
    done
  done
fi

if [[ $suite == --private || $suite == --built ]]; then
  build "$TMP/trap"
  retaining "$TMP/trap/blood/target" retaining-trap -DSTOW_TRAP_FIXTURE
fi
"${hash[@]}" "${inputs[@]}" | cmp - "$TMP/inputs"
[[ $count == "$expected" ]] || fail "expected $expected fixtures, ran $count"
echo "== Native ABI fixtures passed: $suite $count"
