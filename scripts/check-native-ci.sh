#!/bin/bash
# Linux CI: only the selected executables enter PATH from hosted tool directories.
set -euo pipefail
cd "$(dirname "$0")/.."
work=$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/native-ci.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
mkdir "$work/tools" "$work/tmp"
for tool in node bun uv python3 clang ld.lld; do
  path=$(type -P "$tool")
  ln -s "$(realpath "$path")" "$work/tools/$tool"
done
ln -s "$work/tools/python3" "$work/tools/python3.12"
blood=$(realpath "${BLOOD:-$(type -P blood)}")

# Drop exported shell functions, BASH_ENV, language overrides and credentials.
env -i HOME="$HOME" PATH="$work/tools:/usr/bin:/bin" BLOOD="$blood" \
  XDG_CACHE_HOME="${XDG_CACHE_HOME:-$HOME/.cache}" \
  RUNNER_TEMP="$work" TMPDIR="$work/tmp" /bin/bash -eu -o pipefail <<'BUILD'
scripts/export-native.sh --checkout
scripts/export-native.sh --check "$XDG_CACHE_HOME/blood/v1/pkgs"
uv venv --no-config --python "$(command -v python3)" "$RUNNER_TEMP/env"
uv pip install --no-config --python "$RUNNER_TEMP/env/bin/python" --require-hashes \
  --only-binary :all: -r conformance/native/parity-requirements.txt
scripts/export-native.sh --check "$RUNNER_TEMP"
make test-live-provider build lint test test-conformance
scripts/check-native-abi.sh --built | tee "$RUNNER_TEMP/abi.log"
sha256sum "$(pwd -P)/blood/target/"{libstow_blood.a,stow_blood.h} | cmp - <(head -2 "$RUNNER_TEMP/abi.log")
test "$(grep -c '^PASS ' "$RUNNER_TEMP/abi.log")" = 14
test "$(tail -1 "$RUNNER_TEMP/abi.log")" = "== Native ABI fixtures passed: --built 14"
scripts/export-native.sh --checkout
"$RUNNER_TEMP/env/bin/python" -B conformance/native/ci.py
BUILD
