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

## M47: TLS migration qualification

**Keep 0.0.26 pinned.** The disposable 0.0.28 adaptation using
`tls.Unaudited` matched 0.0.26 on the loopback checks below.
Both upstream `pkg/tls` READMEs call the pure Blood provider
early pre-alpha, unaudited and unsuitable for production. This comparison
covers functional compatibility only. Adoption and release remain separate.

### Reproduce the comparison

Start at `b7bd7ff0561d6352ab6b3810c2c9849ca09bdee8`, tree
`245d9c1a63d4fda782c8477a0b0b159a4065a31d`. Run `scripts/export-native.sh`
twice to fresh destinations. Use the isolation and archive checks in
[Inputs](#inputs). The pinned lock selects Blood
`5e39bf1df33b6f948a10ad29dc8060682bf0233d`; the candidate selects
`c3b7430d145ebedb7248e0b92a86780d14c8c211`. The full native export trees
before builds (`git init`, `git add -f .`, `git write-tree`) are:

- 0.0.26: `79f882ee7fcecfce94ad44bdf02751c5839d99fb`.
- 0.0.28: `7255ab9a15a12ceead81027f65c79ac72a2753e3`.

Flypast ran on Darwin arm64 (`#26b18274` and `#43475fb3`); testbox
`job-ird3uu2f` ran on Linux x86-64 (`#9278c48e` and `#de7e0ab5`).
Both hosts produced the same export trees. The pinned Darwin compiler
SHA-256 was `24396022cdd65d8bbf61c8f4d4e3e091847107a4add767a15f679929cf5aef7b`;
the pinned Linux archive SHA-256 was
`48d8559540831112ae35d5699db990eec5176566eee8e3ac29505fd34e62c1e6`.
The 0.0.26 lock SHA-256 was
`8b43814d2eac1aa468d63501e1d800d150beb9664348bf01566ad042a6b827fc`.

Leave the first export unchanged. In the second, repeat the two
[source-qualified grants and lock](#reproduce-the-blockers) and the
[M45 helper digest changes](#scope-of-the-disposable-tls-and-http-checks).
Change 0.0.26 to 0.0.28 in Pantry's workspace, Fieldbook's package and
both example runners' version checks. Copy the app's `tls` dependency
as the first entry in Fieldbook's `deps`. This makes the already locked
package directly visible. The remaining changes are:

1. Insert `tls.Unaudited` immediately before `http.DnsLookup` in the
   app and online Fieldbook providers. Retain `ClientFetch` settings.
2. In `http_server.blood`, replace `tls.TlsServer.from_config` with
   `tls.Tls.open_server`, change `tls.TlsServer` types to `tls.Server`
   and add `tls.Tls` to the loader and `TlsShards` requirements.
   Preserve configuration errors; map other open failures to
   `TLS provider unavailable`.
3. In `serve_native`, wrap validation through `serve_shards` in one
   `provide { tls.Unaudited }` scope. Replace validation and pool-failure
   closes with `tls.Tls.close_server(move validated)` and
   `tls.Tls.close_server(move tls_server)` respectively. Retain the move
   into `run_tls` on success.

### Ownership from source

In `pkg/tls/service.blood` the provider that issues a server handle
owns its slot. `accept` borrows the handle and returns an independent
connection. `unaudited.blood` removes the matching slot and releases
the shared configuration on close. A different scope can abandon a
foreign handle without releasing its slot. Keep each handle in its
issuing scope, including across shard tasks.

Both versions validate and close before binding, then reload per shard.
A failed reload closes the bound listener. Pool failure closes both
server and listener. After handoff, `pkg/http/server/server.blood`'s
`bound_server_tls_loop` defers listener and transport cleanup before
entering the session. `tls_transport.blood` drops peers and closes the
server (`server.close()` on 0.0.26, provider close on 0.0.28). Stow
closes and joins the pool. Client failure and shutdown paths in
`pkg/tls/io/stream.blood` own the wire and, on 0.0.28, consume connection
handles through `close` or `close_notify`.

### Loopback observations

The local qualification board holds the exact export diff
(`m47-adaptation`, SHA-256
`dd79cb11e899a29e3105b67607dfb538f8e98addf25baaceaa1ab730f359b555`).
Applying it to the pinned index reproduced the candidate tree above.
For the test copies, use the `instrument`, `probes`, `pool` and `fault`
blocks in `m47-linux-recipe` (SHA-256
`e3be7a7ba5c952b0f4b7e5909f4764bfc348d52fe6f2e93bbeaf12f3dff3c685`).
With `p` the private parent of `v26`, `v28`, `probe26`, `probe28` and
the pinned Python `env`, the loopback invocation is:

```sh
board blob get m47-tls-py --out "$p/tls.py"
echo "d598cac27395a04fd2113270357216443e6a4605ed86e2a723c4174a5beac153  $p/tls.py" | shasum -a 256 -c -
"$p/env/bin/python" -EsB -u "$p/tls.py" "$p"
```

The board artifacts are local reproduction aids. The repository
contains the procedure and hashes only.

Generate fresh one-day P-256 test roots and leaves with OpenSSL inside
each isolated run. Use a trusted `localhost` leaf, a trusted
`wrong.invalid` leaf and a `localhost` leaf from the other issuer.
Keep all sockets on loopback. Both platforms gave the following results
in diagnostic copies separate from the export trees and SDK controls:

- In a test copy of each client, supply `std.sys.TlsRoots.system_roots`
  from the local root PEM via `.Pem`. Fieldbook's example normally
  accepts only HTTP loopback; change its fixture prefix to
  `https://localhost:`. This exercises real `ClientFetch` with controlled
  trust. This leaves system root discovery untested. The unchanged
  Fieldbook example still rejects HTTPS.
- A Python TLS 1.3 origin saw two Stow run-through GETs and one
  Fieldbook fill. Each request carried the expected signing prefix.
  All three returned exactly `map` (200). Fieldbook read it offline.
  With either bad leaf the clients attempted TLS, returned 502 and
  sent no HTTP request. Fieldbook's offline read then returned 404.
  The origin checks the header prefix; signed conformance runs separately.
- Serve memory storage with two HTTPS shards. An incomplete flag pair,
  missing certificate or mismatched key failed before readiness. A
  Python peer rejected the other trust root and the IP address against
  the DNS-only leaf. The server refused unknown SNI separately.
  The default boto3 checksum path elicited the existing streaming
  SigV4 refusal. With `request_checksum_calculation="when_required"`
  and payload signing, a fixed-length PUT succeeded. Four signed GETs
  in separate sessions returned exactly `00 74 65 73 74 ff 62 79 74 65 73`.
  SIGINT returned zero and a new socket could bind and listen on the port.
- In a 0.0.28 test-only forwarding layer, record successful opens and
  returned closes around the real server provider. The trace was
  open/close for validation, two shard opens, then two closes. Forcing
  the single shard's pool result to `None` produced two open/close pairs
  and exit 1. **Stow announced readiness before the worker failed.**
  The signal confirms listener binding only. Counts show calls; they
  do not measure slot reclamation or prove handle identity. No provider
  outage, shard reload failure or mid-session reactor error was forced.

### Build and SDK evidence

In each clean export, use the matching `BLOOD`, `BLOOD_OFFLINE=1` and
separate invocations of `make build`, `make lint`, `make test` and
`make test-conformance`. Run the Pantry and Fieldbook `check.sh`
scripts separately. Both versions on each platform passed build, lint
(with advice), 292/292 Blood tests, 95 native controls, signed
conformance, 14 ABI fixtures, Pantry (85 core tests) and Fieldbook
retention. On Darwin, rebuilding both `make build` binaries gave
matching hashes and the server loopback results above without the
diagnostic layers. Occupying the port before launch also caused both
probe binaries to exit before readiness; the candidate recorded just
the validation open and close.

Run the unchanged `empty_put.py` identified above with the pinned
Python requirements against `bin/stow-s3`, then the output of
`make build-local-http507` in the same export. Both stock versions
raised `ConnectionClosedError` on overflow for plain and workspace
listeners and left the refused key absent. Both guarded builds returned
typed 507 on each listener, passed immediate replacement and readback,
and left the refused key absent. The three helper tests, three SDK
controls and independent `parity.shipment_check` passed. These are
separate HTTP checks. Full conformance used upstream HTTP.

| Platform and Blood | Upstream HTTP SHA-256 | Guarded HTTP SHA-256 |
| --- | --- | --- |
| Darwin arm64 0.0.26 | `aee59c59249d6df1ec78ebfaa608ff6b9a417e0587ef7e6867f6fcec1463bdd7` | `99c7af63b09adf9b476e9117246cf99f8c60f6e528cb4b6178c708d32a0016ca` |
| Darwin arm64 0.0.28 | `6d91224aaba358a2459166b0087a8719ededcc2ca03232fc8e7fe466255620d8` | `baf16f9b41e774c7dd83e8573c07f7473c93ffa149789c9bcef34fbc538b8c16` |
| Linux x86-64 0.0.26 | `9d299d57c2274d34adf97b5567fccb19a300e3eb133642d241881c894fda9223` | `5d2b9214b1b35f306e493a837183118d864575134242c0efb867dc096378ccb1` |
| Linux x86-64 0.0.28 | `144a78fa172c9159dae6cab727fda8e22fbc985db1e9dad83b87a5729ee903ef` | `fdb7856c9ce149f7a46aab0f2e36cc556858ee95b5743f652dbcbbc255f043b0` |
