#!/usr/bin/env bash
set -Eeuo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
BRIDGE_DIR="$ROOT/internal/storage/blood"
FIXTURE_DIR="$BRIDGE_DIR/testdata"
TMP=$(mktemp -d "${TMPDIR:-/tmp}/stow-native-abi.XXXXXX")
cleanup() { rm -rf "$TMP"; }
trap cleanup EXIT

fail() {
  printf 'check-native-abi: %s\n' "$*" >&2
  exit 1
}

for tool in git cc ar patch tar; do
  command -v "$tool" >/dev/null 2>&1 || fail "required tool not found: $tool"
done
for file in bridge.h testdata/retaining.c testdata/revisions.c testdata/compatibility.c testdata/legacy.h testdata/trap.patch; do
  [[ -f "$BRIDGE_DIR/$file" ]] || fail "required fixture is missing: internal/storage/blood/$file"
done

BLOOD_REQUEST=${BLOOD:-blood}
if [[ "$BLOOD_REQUEST" == */* ]]; then
  [[ -x "$BLOOD_REQUEST" && ! -d "$BLOOD_REQUEST" ]] || fail "BLOOD is not an executable file: $BLOOD_REQUEST"
  BLOOD_BIN=$(cd "$(dirname "$BLOOD_REQUEST")" && pwd -P)/$(basename "$BLOOD_REQUEST")
else
  BLOOD_BIN=$(command -v "$BLOOD_REQUEST") || fail "Blood compiler not found: $BLOOD_REQUEST (set BLOOD to its path)"
fi

LEGACY_ARCHIVE=
if [[ -n ${STOW_BLOOD_LEGACY_ARCHIVE:-} ]]; then
  LEGACY_ARCHIVE=$STOW_BLOOD_LEGACY_ARCHIVE
  if [[ "$LEGACY_ARCHIVE" != /* ]]; then
    LEGACY_ARCHIVE=$(cd "$(dirname "$LEGACY_ARCHIVE")" && pwd -P)/$(basename "$LEGACY_ARCHIVE")
  fi
  [[ -f "$LEGACY_ARCHIVE" ]] || fail "STOW_BLOOD_LEGACY_ARCHIVE is not a regular file: $LEGACY_ARCHIVE"
  ar t "$LEGACY_ARCHIVE" >/dev/null || fail "STOW_BLOOD_LEGACY_ARCHIVE is not a readable archive: $LEGACY_ARCHIVE"
fi

copy_tracked_blood_source() {
  local source=$1
  mkdir -p "$source"
  (cd "$ROOT" && git ls-files -z -- blood | tar -cf - --null -T -) | tar -xf - -C "$source"
  [[ -f "$source/blood/package.lock" ]] || fail "tracked Blood package.lock is missing"
  [[ -f "$source/blood/cabi/abi.blood" ]] || fail "tracked Blood C ABI source is missing"
}

build_archive() {
  local source=$1 output=$2
  mkdir -p "$source/blood/target"
  (
    cd "$source/blood"
    "$BLOOD_BIN" build stow_cabi --emit staticlib \
      --emit-header target/stow_blood.h -o target/libstow_blood.a
  )
  [[ -f "$source/blood/target/stow_blood.h" && -f "$source/blood/target/libstow_blood.a" ]] ||
    fail "Blood did not produce the requested static archive and header"
  cp -p "$source/blood/target/libstow_blood.a" "$output"
}

run_fixture() {
  local name=$1 source=$2 headers=$3 archive=$4 needs_data=$5
  shift 5
  local executable="$TMP/bin/$name"
  mkdir -p "$(dirname "$executable")"
  printf '== %s\n' "$name"
  local -a args=("-I$BRIDGE_DIR" "-I$headers" "$@" "$FIXTURE_DIR/$source" "$archive" -o "$executable")
  if [[ $(uname -s) == Linux ]]; then
    args+=(-lpthread -ldl -lm)
  fi
  cc "${args[@]}"
  if [[ "$needs_data" == yes ]]; then
    mkdir -p "$TMP/data/$name"
    "$executable" "$TMP/data/$name"
  else
    "$executable"
  fi
}

printf '== Preparing private copy of tracked Blood sources\n'
NORMAL_SOURCE="$TMP/normal-source"
copy_tracked_blood_source "$NORMAL_SOURCE"
NORMAL_ARCHIVE="$TMP/libstow_blood-normal.a"
printf '== Building NORMAL private archive\n'
build_archive "$NORMAL_SOURCE" "$NORMAL_ARCHIVE"

run_fixture retaining-O0 retaining.c "$NORMAL_SOURCE/blood/target" "$NORMAL_ARCHIVE" no -O0
run_fixture retaining-O2 retaining.c "$NORMAL_SOURCE/blood/target" "$NORMAL_ARCHIVE" no -O2

run_fixture revisions-O2 revisions.c "$NORMAL_SOURCE/blood/target" "$NORMAL_ARCHIVE" yes -O2

LEGACY_HEADERS="$TMP/legacy-headers"
mkdir -p "$LEGACY_HEADERS"
cp -p "$FIXTURE_DIR/legacy.h" "$LEGACY_HEADERS/stow_blood.h"
run_fixture compatibility-legacy-caller-O0 compatibility.c "$LEGACY_HEADERS" "$NORMAL_ARCHIVE" no -O0
run_fixture compatibility-current-open-only-O2 compatibility.c "$LEGACY_HEADERS" "$NORMAL_ARCHIVE" no -O2 -DCURRENT_CALLER -DOPEN_ONLY

if [[ -n "$LEGACY_ARCHIVE" ]]; then
  run_fixture compatibility-real-legacy-generated-header-O2 compatibility.c "$NORMAL_SOURCE/blood/target" "$LEGACY_ARCHIVE" no -O2 -DCURRENT_CALLER
  run_fixture compatibility-real-legacy-frozen-header-O2 compatibility.c "$LEGACY_HEADERS" "$LEGACY_ARCHIVE" no -O2 -DCURRENT_CALLER
fi

for mode in LEGACY_ONLY CLEANUP_TRAP; do
  for optimization in -O0 -O2; do
    label=$(printf '%s' "$mode" | tr '[:upper:]' '[:lower:]')-${optimization#-}
    object="$TMP/$label.o"
    archive="$TMP/$label.a"
    printf '== Building synthetic legacy archive %s\n' "$label"
    cc "$optimization" "-I$LEGACY_HEADERS" -DLEGACY_LIBRARY "-D$mode" \
      -c "$FIXTURE_DIR/compatibility.c" -o "$object"
    ar rcs "$archive" "$object"
    run_fixture "compatibility-current-$label-frozen-header" compatibility.c "$LEGACY_HEADERS" "$archive" no \
      "$optimization" -DCURRENT_CALLER "-D$mode"
    run_fixture "compatibility-current-$label-generated-header" compatibility.c "$NORMAL_SOURCE/blood/target" "$archive" no \
      "$optimization" -DCURRENT_CALLER "-D$mode"
  done
done

TRAP_SOURCE="$TMP/trap-source"
printf '== Preparing private trap fixture source\n'
cp -R "$NORMAL_SOURCE" "$TRAP_SOURCE"
rm -r "$TRAP_SOURCE/blood/target"
patch -s -p1 -d "$TRAP_SOURCE" < "$FIXTURE_DIR/trap.patch"
TRAP_ARCHIVE="$TMP/libstow_blood-trap.a"
printf '== Building separately patched private trap archive\n'
build_archive "$TRAP_SOURCE" "$TRAP_ARCHIVE"
run_fixture retaining-trap-O0 retaining.c "$TRAP_SOURCE/blood/target" "$TRAP_ARCHIVE" yes -O0 -DSTOW_TRAP_FIXTURE
run_fixture retaining-trap-O2 retaining.c "$TRAP_SOURCE/blood/target" "$TRAP_ARCHIVE" yes -O2 -DSTOW_TRAP_FIXTURE

printf '== Native ABI fixtures passed\n'
