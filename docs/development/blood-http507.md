# Carried HTTP 507 patch

[Blood #12981](https://github.com/anomalyco/blood/issues/12981) tracks the
empty HTTP/1.1 507 reason phrase. The status line is valid HTTP; stock
botocore misparses a final response to automatic `Expect: 100-continue`
as a closed connection. At quota Stow has already refused the empty PUT.
The [botocore parser issue](https://github.com/boto/botocore/issues/3811)
and [PR #3812](https://github.com/boto/botocore/pull/3812) remain open.

Stow carries the two 507 mappings as a patch against the locked Blood
0.0.26 HTTP source. Every standard Blood application build applies it in a
disposable staging workspace. The `make build`, `make blood-app`,
`make blood-app-plain`, `make blood-app-dev`, `make blood-check`,
`make blood-lint`, `make blood-test` and `make blood-build-cdylib`
targets use the helper, as do the command-surface, API-reference, site-claim
and native startup and race builds. `make blood-build` (C ABI) and
`make build-wasm` build the core package alone and have no HTTP dependency.
There is no separate local executable or synthetic version suffix.

## Build and check

Use a clean committed checkout, a Go-free PATH, Git, Make, Python 3.12,
the approved Blood 0.0.26 executable and its normal native linker tools.
The six locked packages must already be available at `BLOOD_PKG_CACHE`
(default `${XDG_CACHE_HOME:-$HOME/.cache}/blood/v1/pkgs`). Missing inputs
stop the build with the missing lock cache path. Run `make blood-pkg-fetch`
explicitly before builds to populate that cache with `blood pkg fetch`;
builds, tests and `make standards` never make implicit network calls.
The default launcher uses the installed 0.0.26 toolchain under
`$HOME/.blood/toolchains` when available. The helper selects the executable
before isolating `HOME` and checks its version with automatic switching off.
For a custom installation set `BLOOD` to the compiler executable.
`BLOOD_CPU`, `BLOOD_NO_RELR` and `BLOOD_TARGET` pass through.
The helper clears compiler cache, daemon and provisioning overrides.

```sh
make blood-pkg-fetch
python3 -B scripts/test_http507.py -v
make build
```

The helper copies the working `blood` source tree to a private temporary
workspace, copies the locked packages from the cache, verifies their
preimage digest, applies the patch and verifies its postimage digest. It
then makes the staged package graph local and removes upstream test
manifests and test files from that private workspace so Stow's checks run
only Stow members. The shared package cache and checkout are not modified.
The final staged package digest is checked again. Compiler home, cache and
temporary files are private. Compiler output is copied to the requested
destination only after a successful build. The helper validates every
output first and rolls back earlier replacements on a later rename error.
This does not guarantee an atomic multi-file update across a power loss.

After `make build`, verify the ordinary executable with stock boto3 using
a disposable environment with the existing hash-pinned parity wheels
available offline:

```sh
set -eu
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
uv venv --offline --no-config --no-python-downloads --python 3.12 "$work/env"
uv pip install --offline --no-config --python "$work/env/bin/python" \
  --require-hashes --only-binary :all: -r conformance/native/parity-requirements.txt
python="$work/env/bin/python"
"$python" -EsB conformance/native/empty_put.py "$PWD/bin/stow-s3"
(cd conformance/native && "$python" -EsB -m unittest -v test_empty_put)
```

The executable must pass both `plain` and `workspace`: one automatic
Expect attempt per empty PUT, empty readback and replacement, typed
`507 InsufficientStorage`, immediate replacement and readback on the same
client, and `NoSuchKey` for overflow. Client reuse does not establish TCP
connection reuse. The release archive gate runs the same probe through
`scripts/check-native-parity.sh --shipment` and requires the ordinary
shipped executable, without a locally substituted binary.

## Inputs and removal

The [helper](../../scripts/http507.py) verifies the exact workspace,
application manifest, lock and [patch](../../scripts/http507.patch). The
HTTP package is `pkg/http` at `anomalyco/blood` tag `v0.0.26`, commit
`5e39bf1df33b6f948a10ad29dc8060682bf0233d`, locked BLAKE3
`4132cdf34e913d486bf2e4bfb5faafd99ff349479eca3b72b574b56288dc4b4b`.
The diagnostic patch retains both mappings and their upstream assertions;
one trailing blank context line was dropped. The upstream HTTP suite
requires `verify` outside Stow's lock; the runtime check here is Stow's
unchanged shipment probe.

Blood 0.0.26 resolves dependencies without a source by workspace member
name. Only in the private staging workspace, the helper stages the full locked graph,
runs `git apply --check` and `git apply`, replaces Git selection with
local members and removes the export's lock. Before and after patching, it
checks SHA-256 over sorted package paths each followed by the raw SHA-256
of the file. Links, changed inputs, already-fixed packages and unexpected
results fail closed.

On drift, stop and rerun the original probe on the proposed supported
pin. If it passes unmodified, remove this helper, patch, tests and guide.
Otherwise review the upstream change before revising any digest. The
shipped archive is qualified only by the release [candidate
checks](blood-release-acceptance.md#candidate-qualification). Stable
`v0.4.4`, RC5, frozen RC6 and the live website remain unchanged.
