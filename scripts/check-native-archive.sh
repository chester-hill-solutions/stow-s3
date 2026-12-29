#!/usr/bin/env bash
# Parallel evidence only: keep release.yml's Go checks until parity is approved.
set -euo pipefail
if [[ $# != 3 ]]; then
  echo "usage: $0 /path/to/candidate /path/to/0.4.4 /path/to/0.5.0-rc.4" >&2
  exit 2
fi
executables=()
for path in "$@"; do
  [[ -f $path && -x $path ]] || { echo "missing executable: $path" >&2; exit 2; }
  executables+=("$(cd "$(dirname "$path")" && pwd -P)/$(basename "$path")")
done
binary=${executables[0]}
cd "$(dirname "$0")/.."
for var in "${!AWS_@}" "${!STOW_@}"; do
  if [[ -n $var ]]; then unset "$var"; fi
done
scratch=$(mktemp -d "${TMPDIR:-/tmp}/stow-archive.XXXXXXXX")
trap 'rm -rf "$scratch"' EXIT
export HOME="$scratch" XDG_CONFIG_HOME="$scratch/.config" APPDATA="$scratch/AppData"
{
  python3 -B conformance/native/registry.py "$binary"
  echo 'PASS TestTheRegistryFlagTableMatchesTheBinary'
  python3 -B conformance/native/workspace.py "$binary"
  echo 'PASS TestWorkspaceContractHoldsInTheCLI'
  (cd packages/stow-s3 && STOW_BIN="$binary" node --import tsx test/native-archive.ts "$binary")
  python3 -B conformance/native/checks.py "$binary"
  python3 -B conformance/native/historical.py "${executables[@]}"
} | tee "$scratch/receipts"
python3 -B conformance/native/receipts.py < "$scratch/receipts"
