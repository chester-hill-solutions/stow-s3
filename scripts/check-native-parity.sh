#!/usr/bin/env bash
# Run after the packed consumers. Use their three binaries, without a source build.
set -euo pipefail
cd "$(dirname "$0")/.."
: "${RUNNER_TEMP:?}" "${RELEASE_VERSION:?}" "${TARGET:?}"
sdk=packages/stow-s3
[[ ! -e "$sdk/node_modules" && ! -L "$sdk/node_modules" ]] || {
  echo "Parity needs a clean SDK checkout" >&2; exit 1;
}
work=$(mktemp -d "$RUNNER_TEMP/parity.XXXXXXXX")
trap 'rm -rf "$work"' EXIT
# Resolve the existing corpus runtime dependencies from the SDK lock; omit carriers.
node - "$work" <<'JS'
const fs = require("node:fs");
const lock = require("./packages/stow-s3/package-lock.json").packages;
const names = [...Object.keys(lock[""].dependencies), "tsx"];
const dependencies = Object.fromEntries(names.map(name => [name, lock[`node_modules/${name}`].version]));
fs.writeFileSync(`${process.argv[2]}/package.json`, JSON.stringify({private: true, dependencies}));
JS
(cd "$work" && bun install --ignore-scripts)
mv "$work/node_modules" "$sdk/node_modules"
trap 'rm -rf "$work" "$sdk/node_modules"' EXIT
uv run --no-project --python "$(command -v python3)" --with boto3==1.45.8 python -B conformance/native/parity.py \
  "$TARGET" "${RELEASE_VERSION#v}" "dist/native/stow-$TARGET.tar.gz" "$RUNNER_TEMP"
