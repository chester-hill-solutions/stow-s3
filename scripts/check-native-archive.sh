#!/usr/bin/env bash
# Additive archive checks. Keep release.yml's Go gates until parity is established.
set -euo pipefail
[[ $# == 1 && -f $1 && -x $1 ]] || { echo "usage: $0 /path/to/extracted/stow-s3" >&2; exit 2; }
binary="$(cd "$(dirname "$1")" && pwd -P)/$(basename "$1")"
cd "$(dirname "$0")/.."
for var in "${!AWS_@}" "${!STOW_@}"; do
  if [[ -n $var ]]; then unset "$var"; fi
done
python3 -B conformance/native/registry.py "$binary"
echo 'PASS TestTheRegistryFlagTableMatchesTheBinary'
python3 -B conformance/native/workspace.py "$binary"
echo 'PASS TestWorkspaceContractHoldsInTheCLI'
(cd packages/stow-s3 && STOW_BIN="$binary" node --import tsx test/native-archive.ts "$binary")
