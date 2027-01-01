#!/bin/bash
# Ubuntu may install Go alongside ordinary system tools. Admit names, never directories.
set -euo pipefail
cd "$(dirname "$0")/.."
work=$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/native-ci.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
mkdir "$work/tools" "$work/tmp"
fail() { echo "native-ci: $*" >&2; exit 1; }
for tool in node bun uv clang ld.lld \
  bash sh env make git patch tar gzip openssl cc gcc as ld ar ranlib nm objdump strip \
  basename cat chmod cmp cp dirname find grep head ln mkdir mktemp mv realpath rm \
  sed sha256sum tail tee uname; do
  path=$(type -P "$tool") || fail "missing required executable: $tool"
  # LLD selects the ELF driver by argv[0]. Never invoke its resolved 'lld' path.
  ln -s "$path" "$work/tools/$tool"
done
if [[ -n ${pythonLocation:-} ]]; then
  python="$pythonLocation/bin/python3.12"
  libs=(LD_LIBRARY_PATH="$pythonLocation/lib")
else
  python=$(type -P python3.12) || fail "missing Python 3.12"
  libs=()
fi
[[ -x $python ]] || fail "missing Python 3.12: $python"
ln -s "$python" "$work/tools/python3.12"
ln -s python3.12 "$work/tools/python3"
pin=$(sed -n 's/^ *toolchain: "\([^"]*\)"$/\1/p' blood/workspace.blood)
[[ -n $pin ]] || fail "missing workspace toolchain pin"
blood=${BLOOD:-$HOME/.blood/toolchains/v$pin/blood}
[[ -x $blood ]] || fail "missing Blood $pin: $blood"
blood=$(realpath -e "$blood")

# Drop exported shell functions, BASH_ENV, language overrides and credentials.
env -i HOME="$HOME" PATH="$work/tools" BLOOD="$blood" "${libs[@]}" \
  XDG_CACHE_HOME="${XDG_CACHE_HOME:-$HOME/.cache}" \
  RUNNER_TEMP="$work" TMPDIR="$work/tmp" /bin/bash -eu -o pipefail -s -- "$pin" <<'BUILD'
scripts/export-native.sh --checkout
ld.lld --version
clang --version
python3 -IB -c 'import sys
print(sys.version)
if sys.version_info[:2] != (3, 12): sys.exit("expected Python 3.12")'
version=$("$BLOOD" --version)
echo "$version"
[[ $version == "blood $1" || $version == "blood $1 ("*")" ]] || { echo "expected Blood $1" >&2; exit 1; }
scripts/export-native.sh --check "$XDG_CACHE_HOME/blood/v1/pkgs"
uv venv --no-config --no-python-downloads --python "$(command -v python3)" "$RUNNER_TEMP/env"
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
