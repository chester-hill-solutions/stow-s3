# Local HTTP 507 build

[Blood #12981](https://github.com/anomalyco/blood/issues/12981) tracks the
missing HTTP/1.1 status line and reason. At quota the server refuses the
write, but botocore can see a closed connection with automatic
`Expect: 100-continue`. This opt-in executable changes the HTTP mapping
and marks its version `0.5.0-rc.6+local.http507`. RC6 remains frozen.

## Build and check

Use a clean committed checkout, a Go-free PATH, Git, Make, Python 3.12,
the approved Blood 0.0.26 executable and its normal native linker tools.
The six locked packages must already be available at `BLOOD_PKG_CACHE`
(default `${XDG_CACHE_HOME:-$HOME/.cache}/blood/v1/pkgs`). The target
reads that cache and builds offline. Missing inputs stop the build.

```sh
export BLOOD="$HOME/.blood/toolchains/v0.0.26/blood"
python3 -B scripts/test_http507.py -v
make build-local-http507
```

Use the absolute path printed beside the SHA-256 on success. Each build
gets a new `output/http507-*/stow-s3-local-http507`. Never select the
latest file by wildcard or reuse an old result after a failed command.
Run twice and compare the printed digests on the same host and toolchain.
Delete the individual output directories when finished. No installation,
archive, release selector or default `bin/stow-s3` is involved.

Set `candidate` to the printed absolute path. From the checkout root,
use a disposable environment with the existing hash-pinned parity wheels
available offline:

```sh
set -eu
: "${candidate:?set candidate to the successful build path}"
"$candidate" version
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
uv venv --offline --no-config --no-python-downloads --python 3.12 "$work/env"
uv pip install --offline --no-config --python "$work/env/bin/python" \
  --require-hashes --only-binary :all: -r conformance/native/parity-requirements.txt
python="$work/env/bin/python"
"$python" -EsB conformance/native/empty_put.py "$candidate"
(cd conformance/native && "$python" -EsB -m unittest -v test_empty_put)
```

For a control, use `make build` in a disposable normal native export and
run the same probe against its absolute `bin/stow-s3` path before and
after using the opt-in target. The pinned original fails on overflow
with `ConnectionClosedError` on both listeners. The candidate must pass
both `plain` and `workspace`: one automatic Expect attempt per empty PUT,
empty readback and replacement, typed `507 InsufficientStorage`, immediate
replacement and readback on the same client, and `NoSuchKey` for overflow.
Client reuse does not establish TCP connection reuse.

## Inputs and removal

The [helper](../../scripts/http507.py) exports `HEAD` with
`export-native.sh`. It checks the compiler version, exact workspace,
app manifest, lock and [patch](../../scripts/http507.patch). The HTTP
package is `pkg/http` at `anomalyco/blood` tag `v0.0.26`, commit
`5e39bf1df33b6f948a10ad29dc8060682bf0233d`, locked BLAKE3
`4132cdf34e913d486bf2e4bfb5faafd99ff349479eca3b72b574b56288dc4b4b`.
The diagnostic patch retains both mappings and their upstream assertions;
one trailing blank context line was dropped. The upstream HTTP suite
requires `verify` outside Stow's lock. The runtime check here is Stow's
unchanged shipment probe.

Blood 0.0.26 resolves dependencies without a source by workspace member
name. Only in the private export, the helper stages the full locked graph,
runs `git apply --check` and `git apply`, replaces Git selection with
local members and removes the export's lock. This keeps transitive edges
local. Before and after patching, it checks SHA-256 over sorted package
paths (relative to `pkg`, UTF-8, NUL terminated) each followed by the raw
SHA-256 of the file. Links, changed inputs, already-fixed packages and
unexpected results fail closed. Compiler home, cache and temporary files
are private. Temporary sources are discarded on exit.

On drift, stop and rerun the original probe on the proposed supported
pin. If it passes unmodified, remove this target, helper, patch, tests and
guide. Otherwise review the upstream change before revising any digest.
Local success does not qualify a release or authorize changing the pin.
