#!/usr/bin/env bash
# Export committed sources only. Check again after staging build dependencies.
set -euo pipefail
check_tree() {
  local found
  found=$(cd "$1" && find . \( -name '*.go' -o -name go.mod -o -name go.sum -o \
    -name go.work -o -name go.work.sum -o -name .go-version -o -path '*/benchmark/variants' \) -print -quit)
  [[ -z "$found" ]] || { echo "Unexpected Go input: $found" >&2; exit 1; }
}

if [[ $# == 2 && $1 == --check ]]; then
  for tool in go gofmt gccgo; do
    if command -v "$tool" >/dev/null; then echo "$tool available on PATH" >&2; exit 1; fi
  done
  check_tree "$2"
elif [[ $# == 1 && $1 == /* ]]; then
  cd "$(dirname "$0")/.."
  mkdir "$1"
  git archive HEAD -- . ':(exclude)benchmark/variants' ':(glob,exclude)**/*.go' ':(glob,exclude)**/.go-version' \
    ':(glob,exclude)**/go.mod' ':(glob,exclude)**/go.sum' \
    ':(glob,exclude)**/go.work' ':(glob,exclude)**/go.work.sum' | tar -xf - -C "$1"
  git ls-tree -rz --name-only HEAD -- blood > "$1/.native-blood-files"
  check_tree "$1"
else
  echo "usage: $0 /new/export/path | --check directory" >&2
  exit 2
fi
