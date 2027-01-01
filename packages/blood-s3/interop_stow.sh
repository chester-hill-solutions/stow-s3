#!/bin/sh
# Client/server smoke test against a built Stow binary.
# Usage: STOW_BIN=/path/to/stow-s3 BLOOD=/path/to/blood packages/blood-s3/interop_stow.sh
set -eu
here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
repo=$(CDPATH= cd -- "$here/../.." && pwd)
stow=${STOW_BIN:-$repo/bin/stow-s3}
blood=${BLOOD:-$HOME/.blood/toolchains/v0.0.26/blood}
if [ ! -x "$stow" ]; then
  echo "missing Stow binary: $stow (run make build or set STOW_BIN)" >&2
  exit 1
fi
if [ ! -x "$blood" ]; then
  echo "missing Blood 0.0.26 compiler: $blood (set BLOOD)" >&2
  exit 1
fi
work=$(mktemp -d "${TMPDIR:-/tmp}/stow-s3-interop.XXXXXX")
server=
cleanup() {
  if [ -n "$server" ]; then kill "$server" 2>/dev/null || true; fi
  rm -rf "$work"
}
trap cleanup EXIT HUP INT TERM
cp -R "$here"/. "$work/"
python3 - "$work/package.blood" <<'PY'
import sys
path = sys.argv[1]
text = open(path).read()
old = "caps: [.Clock, .Fs, .Net, .Process, .Random, .Scheduler]"
new = "caps: [.Clock, .Env, .Fs, .Net, .Process, .Random, .Scheduler, .Stdio]"
if old not in text:
    raise SystemExit("unexpected package caps shape")
open(path, "w").write(text.replace(old, new, 1))
PY
cp "$here/interop_stow.blood.in" "$work/interop_main.blood"
"$stow" --memory --port 0 > "$work/server.log" 2>&1 &
server=$!
for _ in $(seq 1 200); do
  if grep -q '^STOW_READY ' "$work/server.log"; then break; fi
  if ! kill -0 "$server" 2>/dev/null; then cat "$work/server.log" >&2; exit 1; fi
  sleep 0.05
done
line=$(grep '^STOW_READY ' "$work/server.log" | head -1)
if [ -z "$line" ]; then cat "$work/server.log" >&2; exit 1; fi
endpoint=$(printf '%s\n' "$line" | sed -n 's/.*endpoint=\([^ ]*\).*/\1/p')
key=$(printf '%s\n' "$line" | sed -n 's/.*access_key=\([^ ]*\).*/\1/p')
secret=$(printf '%s\n' "$line" | sed -n 's/.*secret_key=\([^ ]*\).*/\1/p')
cd "$work"
BLOOD_OFFLINE=1 "$blood" run s3.main -- "$endpoint" "$key" "$secret"
