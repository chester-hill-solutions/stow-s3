# Blood 0.0.28 qualification at Stow 968338c7

**Defer the pin change.** Keep Blood 0.0.26 and the [local HTTP 507
build](blood-http507.md). Version edits alone cannot resolve the workspace.
After resolution, the native client and server require TLS integration
changes. One existing storage test also loses its ability to count opens.

## Inputs

- Stow `968338c748ceec155074bf5eae9c6921f9b2ab1b`, tree
  `a2f28f3c352ce640ad7b59c1e6f1511e875b32ca`.
- [Blood v0.0.28](https://github.com/anomalyco/blood/releases/tag/v0.0.28)
  resolved to `c3b7430d145ebedb7248e0b92a86780d14c8c211`. Each native
  archive was checked against the release's `SHA256SUMS.txt` before use.
  The macOS arm64 archive SHA-256 is
  `67037f4b13d6e8eacfd9f320dac2a02f9f6fe393263bed06d02ba281db2d9ee1`;
  Linux x86-64 is
  `6722f48ec0407017595c0539682077132385607710f1657e3766884a6483365b`.
- Use `scripts/export-native.sh` from the detached source, a private
  home, cache and temporary directory, a Go-free PATH and an absolute
  `BLOOD` pointing at the extracted compiler. Linux uses the same six
  checksum-pinned LLVM 18 packages as M43. Keep the existing hash-pinned
  Python requirements available offline. All service traffic is synthetic
  loopback. No AWS-LC or upstream MCP dependency was selected.

## Reproduce the blockers

1. In the disposable export change only `blood/workspace.blood`'s
   toolchain and the three Git tags in `blood/app/package.blood` from
   0.0.26 to 0.0.28. Move the old lock aside. In `blood`, run
   `"$BLOOD" pkg lock`. It stops at `workspace.blood:7:9` with
   `Grant needs a field 'source'`.
2. In the two existing grants insert
   `source: .Git { url: "https://github.com/anomalyco/blood.git", path: "pkg/schedule" }`
   for `schedule` and the same source with path `pkg/tls/io` for `tls.io`.
   Keep the original capabilities. Lock again. The six packages are
   `html`, `http`, `schedule`, `tar`, `tls` and `tls.io`, all at the tag
   commit. Lock SHA-256:
   `75ac88bf3a6fe896513eefeed6dbb2bbaa1e28e79c7280d9e69f6738844d39af`.
   Set `BLOOD_OFFLINE=1` for the remaining checks.
3. From the export root run `make build`, `make lint`, `make test` and
   `make test-conformance` separately. `app/main.blood:312` provides
   `http.ClientFetch` without the newly required `tls.Tls`. The same
   problem appears in Fieldbook at `consumer/main.blood:154`. The server
   layer at `app/http_server.blood:97` also needs `tls.Tls`. Supplying
   that service exposes a second mismatch at line 131: `run_tls` expects
   `tls.Server`, while Stow passes `tls.TlsServer`. The unmodified app
   cannot produce a binary for the SDK or signed conformance probes.
4. Run `make blood-build` and `scripts/check-native-abi.sh --built`
   independently. For `bash examples/cookbook/pantry/check.sh` and
   `bash examples/fieldbook/check.sh`, update the disposable runner
   version checks and their workspace or package pins to 0.0.28. Keep
   the Python controls unchanged.
5. The failing test at `blood/app/mcp_tests.blood:291` expects a single
   body open and reports `-1`. Its helper closes each marker and uses
   `after - before - 1`. In a separate Darwin `MemFs` test, an explicit
   open and close of a separate body file between two marker calls left
   both descriptor numbers equal. This invalidates the counter. The result establishes
   neither extra reads nor correct read bounds. Replace the observation
   mechanism and require both in-limit and oversized cases before adoption.

## Results on both hosts

Darwin arm64 used Blood `#43475fb3` via Flypast. Linux x86-64 used
`#de7e0ab5` and pinned LLVM 18 in testbox job `job-gth58iv0`. Both
reported store vintage `#b6a0044a`. The detached Linux snapshot verified
the Stow tree before exporting. Both disposable TLS diagnostic trees
were `2a1c713c7f34cb7c95d431c91d3389fb05e25a5b`.

| Profile | Observed result on each platform |
| --- | --- |
| Version edits only | Blocked at lock generation. |
| Source-qualified grants, unchanged Stow code | Build, lint, Fieldbook and conformance blocked by TLS. Blood tests: 291/292. No SDK result for this profile. |
| Independent controls with those grants | 85 core tests, 95 native unit controls, 14 ABI fixtures and Pantry passed. |
| Disposable TLS integration, upstream HTTP | Build and lint completed with lint advice. Signed conformance, offline restart, cache pressure and Fieldbook retention passed. The same marker test failed (291/292). Both SDK listeners raised `ConnectionClosedError` on overflow. |
| Same integration with guarded M44 patch | All three helper tests, three SDK guard tests and exact shipment receipts passed. Both listeners returned typed `507 InsufficientStorage`, allowed immediate same-client replacement and readback, and left the refused key absent. |

The SDK used automatic `Expect: 100-continue` with the unchanged
`empty_put.py` (SHA-256 `09db67e6f2e925f4d50c5b1c962077db1f90f52ba07ba662cdac85544a9e70f7`).
The first Linux patch attempt before TLS integration printed a spurious
success line because its shell continued after the compiler failed.
Discard that line. Only the final run with an identified candidate,
both listener receipts and the independent receipt check counts.

| Diagnostic executable | SHA-256 |
| --- | --- |
| Darwin, upstream HTTP | `6d91224aaba358a2459166b0087a8719ededcc2ca03232fc8e7fe466255620d8` |
| Darwin, patched HTTP | `baf16f9b41e774c7dd83e8573c07f7473c93ffa149789c9bcef34fbc538b8c16` |
| Linux, upstream HTTP | `144a78fa172c9159dae6cab727fda8e22fbc985db1e9dad83b87a5729ee903ef` |
| Linux, patched HTTP | `fdb7856c9ce149f7a46aab0f2e36cc556858ee95b5743f652dbcbbc255f043b0` |

No profile passed every gate. Full signed conformance ran on the TLS
diagnostic with upstream HTTP; the patched build received focused SDK
checks only. Other architectures, distribution, production TLS safety
and complete API equivalence remain unqualified. Before changing pins,
review the provider and handle lifecycle, restore reliable body-open
evidence and rerun all gates on the intended candidate. Keep RC6 frozen.

## Scope of the disposable TLS and HTTP checks

The smallest buildable integration tried the existing `tls.Unaudited`
layer at `http.ClientFetch` and around server validation and serving.
`TlsShards` and the private loader declared `tls.Tls`; the loader used
`tls.Tls.open_server` and returned a `tls.Server`. Validation and pool
failure closed the handle through `tls.Tls.close_server`. Fieldbook's
diagnostic manifest referenced the already locked `tls` directly for its
own provider. This is an explicit provider choice. Upstream describes
this pure-Blood TLS implementation as unaudited and unsuitable for
production. No public API change or provider choice was committed.

Unchanged M44 rejected both the newer compiler and the changed workspace.
The diagnostic changed only its expected compiler version and five
digests in a disposable copy of the helper. It used the same
[patch](../../scripts/http507.patch), exact preimage, `git apply --check`,
postimage and output checks. The lock's names, paths, dependency edges and
capabilities matched the original six-package graph. The locked HTTP hash
is `blake3:f5ffc6d8b65db77945d09d02f06f6831aa0c194062d2b468979c3ae94b0bf827`.

| Diagnostic input | SHA-256 |
| --- | --- |
| Workspace with source-qualified grants | `db5e140916e3ca8bfb6db7caff34ac976af864966650e1531f6a7652fece8ea1` |
| App manifest | `ca33dfafffe370532dadb1ace89ded5080714ace74f2f00c39584ed9bf7d0b63` |
| Package tree before patch | `0fe6199d73eb2bdf4aa1fbe70d3bf8e8c3f193329efaa4276a420d894778bc47` |
| Package tree after patch | `6700cf12ac2128f897415196de8c84b574e8d9435576f411d31e72653e2d9dcb` |
| M44 patch (unchanged) | `21b54682e3f34558bf9462f87a0eb2a28f2af222c08be21b4b1dd537b0661b0c` |

The fifth updated guard is the lock digest above. Applying the patch
without TLS edits still stops at the missing provider. A comparison of
SDK outcomes must hold the TLS edits constant and run the unchanged
`conformance/native/empty_put.py` against each binary.

## M46 follow-up: direct MCP preview opens

At `4f2527e7` the [preview test](../../blood/app/mcp_tests.blood)
seeds all three objects before dispatch. A [test-only filesystem
layer](../../blood/app/mcp_preview_tests.blood) checks every `Fs.open`
path during `resources/read` and counts successful opens of the selected
body. The three- and four-byte previews each opened it once; five bytes
exceeded the four-byte limit and opened nothing. The test checks the
exact replies, empty observations and absence of an observation token.

On Darwin arm64 and Linux x86-64, Blood 0.0.26 and 0.0.28 each passed
292/292 tests. The 0.0.28 exports used only the manifest and lock changes
above. In each run, disposable extra `get_object` calls before the body-size check
produced `2 != 1` at both allowed sizes and `1 != 0` for the oversized
object. Opening `abcd` while previewing `abc` failed the path assertion.
After restoration, `blood test --offline -k "mcp preview opens"` passed
from `blood/`. This resolves the test failure. The TLS and release
decisions remain unchanged.
