# Retiring Go after RC6

Base: `fe9af03627fe56d262c64b3631e30fc400f6355b`. Keep that revision and its
historical readers available. The engineering manager owns the transition on
`post-rc6/zero-go`. The release owner controls RC6 and the eventual retirement
decision. No replacement check can displace an existing gate until both have
been compared and the owner clears the change.

## Delivery order

1. **Clients.** Use the source package layout and Blood build markers for local
   discovery. Verify the platform package or wheel wins over an override,
   followed by `STOW_BIN`, the checkout and `PATH`. Preserve `SESSION_GOGC`
   for imports; stop setting the variable. Remove only redundant toolchain
   setup from the four isolated client jobs.
2. **Native archives.** Run the same explicit extracted executable through
   independent checks alongside the current release selectors. Reuse the
   workspace and object corpus JSON. Check CLI output channels, registry flags,
   signed requests, multipart operations, errors and conditional behavior.
   Cover all six admission selectors, including the original two upload rounds,
   one-slot plain/TLS/workspace listeners, drain, disconnect, sharding and
   download accounting. Record iteration and first response on failure. Never
   retry a PUT to turn a refusal into a pass.
3. **Storage compatibility.** Preserve all 21 required migration selectors,
   future migration and historical-reader discovery, four native targets,
   pinned reader checksums, interrupted publication, downgrade refusal and
   rollback. Retain the narrow macOS filename exception. Keep immutable
   historical executables as inputs, even when originally compiled with Go.
   Require positive evidence for every case; exercise missing, skipped and
   failing cases against each replacement runner.
4. **Embedding guarantees.** Run the existing C fixtures directly with regular,
   private trap and legacy libraries. Preserve quota and usage reconciliation,
   conditional revisions, uncertain writes, durable receipt replay, ownership
   and cross-layout refusal with tests against the existing Blood engine.
   Keep CLI, MCP, JS/WASM and Python contract tests independent.
5. **Consumer decision.** Verify the pin below with the consumer owner. Prove
   native migration or explicitly agree on the supported lifetime of the pin.
   Inventory any remaining users of custom adapters, policy callbacks, capacity
   namespaces, Git inputs and recovery holds. Record what will be discontinued.
6. **Tooling and cutover.** Replace the remaining Go-dependent version, ownership,
   API docs, quality, coverage, state-machine, provider test and packaging tools.
   Preserve meaningful failure conditions in the surviving code. Inventory the
   nested modules, examples and ancillary jobs before removing their Go inputs.
   Demonstrate a clean build, conformance and four-platform package rehearsal
   without a Go toolchain. Obtain clearance before deleting `pkg/stow`, its
   implementations, test gates, modules or toolchain pins.

## Consumer bridge

The known development checkout replacement points at a moving tree. For an
interim pin, export the full base commit into a new private, versioned directory
outside this repository. Verify the archive source, build `make blood-build`
there with Blood 0.0.26 for the consuming host, and keep the header and archive
together. The consumer owner can point its local module replacement at that
directory instead of the moving checkout. Keep the current cgo setting and data
layout. A module version alone does not supply the generated library.

Check the resolved `pkg/stow` directory and linked module replacement before
launching anything. An offline macOS arm64 build of the unchanged
`examples/storage-dogfood` consumer against this export succeeded with Go
1.25.6 and cgo enabled. This establishes the pin mechanism only. The separate
FUSE project has not been changed or qualified by this work.

For migration, compare the native object MCP read-for-save, save and resolve
operations with the consumer's actual contract. Verify observed absence, stale
and changed-back writes, token lifetime, lost replies, quota exhaustion,
error mapping and revision visibility across reopen. MCP has a fixed bucket,
bounded payloads, expiring observations and mandatory request keys for saves.
The C ABI is a lower-level storage interface. Neither route has demonstrated
the full filesystem caller contract. An S3 ETag alone cannot replace a guarded
observation. WASM does not advertise durable save requests or recovery holds.
Do not switch a live data directory to another backend to work around a missing
binding. Preserve a stopped copy and exercise migration on disposable data.

## Local evidence and reproduction

These are parallel checks. The default release, API, state-machine and Go
coverage checks remain mandatory. Use an isolated checkout with the existing
TypeScript test dependencies, Node 24, Python with the project's boto3 extra,
and Blood 0.0.26. Set `candidate`, `previous`, and `rc4` to absolute paths to
the extracted candidate, 0.4.4 and 0.5.0-rc.4 executables. Authenticate reader
archives against the release workflow pins before extraction. A version
string check in the runner cannot establish provenance.

```sh
scripts/check-native-archive.sh "$candidate" "$previous" "$rc4"
python3 -B -m unittest discover -s conformance/native
python3 -B conformance/native/guarded.py "$candidate"
python3 -B conformance/native/readback.py "$candidate"
STOW_BLOOD_LEGACY_ARCHIVE="$rc5_archive" scripts/check-native-abi.sh
node scripts/generate-api-reference.mjs --native-only --check
node scripts/check-state-machines.mjs --typescript-only
```

`rc5_archive` is the matching host's RC5 static library. Set `BLOOD` to the
compiler path when it differs from the default. The ABI script builds private
normal and trap archives. Omitting the legacy input skips real legacy linkage.
The independent documentation check carries forward the existing Go inventory
entry. The SDK state-machine check allows no findings and cannot write a baseline.

On macOS arm64 the Go and standalone archive runners reported the same 29
passing names and the same single exception: the filesystem rejected the
invalid UTF-8 filename during fixture creation. The 0.4.4, RC4 and RC5 inputs
were **local source builds**. This comparison covers selector results on one
host. It does not establish assertion-by-assertion equivalence, the provenance
of published archives, or results on other hosts. Keep the first failure of
any admission run, including mode, iteration, response status and body.

### What a consumer can rely on so far

| Need | Demonstrated on disposable data | Remaining gap |
| --- | --- | --- |
| `ReadForSave` and `SaveObject` | MCP observed absence, rejected stale and changed-back writes with equal ETags, and rejected released and previous-process tokens. | Tokens are short-lived, scoped to a process and key. The host must handle expiry and obtain a new observation. |
| Uncertain results | A save reply was left unread; a new process resolved the original request key and read the new bytes. Replaying a prior request preserved its metadata. | Exercise crash boundaries, pending recovery and full receipt retention before claiming parity. Do not retry an unknown result as a fresh save. |
| Quotas and errors | Byte and object limits returned `quota_exceeded` with `not_committed`; stale observations returned `conflict`. Changed input under a reused request key returned `request_conflict` with `unknown`. Read-only denial returned `denied` with `unknown`. | Map both code and outcome into the consumer's typed errors. Verify shared capacity, usage reconciliation and policy callbacks separately. |
| Revisions | C `usage_revision` advanced once per successful PUT at all three metadata sizes; refused conditional writes and replay left it unchanged. Usage scans and durable receipts survived filesystem reopen. | A usage counter is distinct from a per-object generation. The MCP object schema exposes ETag and modification time but no durable revision or usage scan. No supported combined consumer binding has been verified. |

Keep the frozen pin for the external filesystem consumer pending owner review.
The C and MCP tests use separate stores. Opening a live store concurrently
through both interfaces is outside this evidence.

### Provider safety

The loopback test has no provider inputs. A cold native mirror with only a
local `If-None-Match: *` accepted a PUT over an existing upstream key in a
disposable experiment. The Go harness explicitly seeds the outbox with an
absent baseline. The native check requires a confirmed upstream `NoSuchKey`
through a fresh online mirror before writing. With that observation, a racing
writer's upstream bytes survived; the mirror committed locally and returned
`500 InternalError` as documented in the [run-through guide](../guides/run-through.md).
The test also checks cold GET and HEAD and the local origin's refusal of
conditional DELETE. Keep the existing provider harness: successful conditional
cleanup, HEAD and listing verification, provider selection and attestation
still require equivalent coverage. Never fall back to an unconditional delete.

### Outstanding clearance gates

- Compare the individual assertions and negative controls for all release
  checks, including Linux invalid filenames. Verify published readers and all
  four archive and installed-package targets under release-owner control.
- Retain the Go coverage floor and quality checks until the surviving native
  code has appropriate regression checks. Blood 0.0.26 `test --help` lists
  no statement coverage mode. Passing scenario counts cannot establish the
  current covered-statement floor.
- Complete the adapter and consumer inventory, recovery and quota checks,
  supported migration or pin lifetime, provider harness and remaining packaging
  changes. Require explicit approval before retiring any API or gate.
