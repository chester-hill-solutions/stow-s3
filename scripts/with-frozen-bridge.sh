#!/bin/bash
# Only mixed checks need the frozen Go oracle. Never install it in the checkout.
set -euo pipefail
cd "$(dirname "$0")/.."
pin=fe9af03627fe56d262c64b3631e30fc400f6355b
git --no-replace-objects cat-file -e "$pin^{commit}" || {
  echo "Missing frozen compatibility fixture $pin; use a full checkout." >&2
  exit 1
}
work=$(mktemp -d "${TMPDIR:-/tmp}/stow-bridge.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
git --no-replace-objects archive "$pin" -- internal pkg \
  ':(exclude,glob)**/*_test.go' ':(exclude,glob)**/testdata/**' |
  tar -xf - -C "$work"
# Use current tests, module pins, tools and C fixtures. Read current working
# files so a local test cannot silently exercise the committed version instead.
git ls-files -z -- go.mod go.sum conformance internal tools |
  tar -cf - --no-recursion --null -T - | tar -xf - -C "$work"
for path in bin blood docs packages scripts config; do
  ln -s "$PWD/$path" "$work/$path"
done
git ls-files -z -- blood > "$work/.native-blood-files"
cd "$work"
"$@"
