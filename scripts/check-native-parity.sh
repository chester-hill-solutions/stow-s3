#!/usr/bin/env bash
# Run after packed consumers. Do not install into or clean the checkout.
set -euo pipefail
cd "$(dirname "$0")/.."
if [[ $# == 1 && $1 == --corpus ]]; then
  RUNNER_TEMP=${RUNNER_TEMP:-${TMPDIR:-/tmp}}
else
  : "${RUNNER_TEMP:?}" "${RELEASE_VERSION:?}" "${TARGET:?}"
  archive="dist/native/stow-$TARGET.tar.gz"
fi
[[ $RUNNER_TEMP == /* ]] || { echo 'RUNNER_TEMP must be absolute' >&2; exit 2; }
if [[ $# == 2 && $1 == --qualify && $2 == /* ]]; then
  archive=$2
  set -- --qualify
elif [[ $# -gt 1 || ( $# == 1 && $1 != --shipment && $1 != --corpus ) ]]; then
  echo "usage: $0 [--corpus | --shipment | --qualify /absolute/path/to/stow-\$TARGET.tar.gz]" >&2
  exit 2
fi
unset NODE_PATH NODE_OPTIONS PYTHONHOME PYTHONPATH VIRTUAL_ENV
export PYTHONNOUSERSITE=1 PYTHONDONTWRITEBYTECODE=1
sdk=packages/stow-s3
[[ ! -e "$sdk/node_modules" && ! -L "$sdk/node_modules" ]] || {
  echo "Parity needs a clean SDK checkout" >&2; exit 1;
}
work=$(mktemp -d "$RUNNER_TEMP/parity.XXXXXXXX")
cleanup() {
  # cp can preserve read-only directories, even on a partial copy.
  find "$work" -type d -exec chmod u+w {} +
  rm -rf -- "$work"
}
trap cleanup EXIT
mkdir -p "$work/$sdk/test" "$work/scripts"
cp scripts/check-native-archive.sh "$work/scripts/"
ln -s "$PWD/conformance" "$work/conformance"
cp -R "$sdk/dist" "$work/$sdk/"
cp "$sdk"/test/{native-archive,shared-corpus*}.ts "$work/$sdk/test/"
# Import the SDK lock with only the corpus roots. Use an empty cache for this install.
node - "$work/$sdk" <<'JS'
const fs = require("node:fs");
const lock = require("./packages/stow-s3/package-lock.json");
const {name, version, dependencies, devDependencies: {tsx}} = lock.packages[""];
const pkg = {name, version, type: "module", private: true, dependencies, devDependencies: {tsx}};
lock.packages[""] = pkg;
for (const [file, data] of [["package.json", pkg], ["package-lock.json", lock]]) {
  fs.writeFileSync(`${process.argv[2]}/${file}`, JSON.stringify(data));
}
JS
(cd "$work/$sdk" && BUN_INSTALL_CACHE_DIR="$work/bun-cache" bun install --frozen-lockfile --ignore-scripts)
if [[ ${1:-} == --corpus ]]; then
  for var in "${!AWS_@}" "${!STOW_@}"; do
    if [[ -n $var ]]; then unset "$var"; fi
  done
  scripts/export-native.sh --check "$work/$sdk"
  bin="$PWD/bin"
  (cd "$work/$sdk" && HOME="$work" TMPDIR="$work" node --import tsx test/native-archive.ts \
    "$bin/stow-s3" "$bin/stow-blood-plain")
  exit
fi
uv venv --no-config --python "$(command -v python3)" "$work/env"
uv pip install --no-config --python "$work/env/bin/python" --require-hashes --only-binary :all: \
  -r conformance/native/parity-requirements.txt
export PATH="$work/env/bin:$PATH"
python -B conformance/native/parity.py "$TARGET" "${RELEASE_VERSION#v}" \
  "$archive" "$RUNNER_TEMP" "$work" "$@"
