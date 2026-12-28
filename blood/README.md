# Stow in Blood

This directory contains the Blood implementation of Stow: the object-store
backend (also compiled to a C-ABI static library linked into the Go API surface
through `internal/storage/blood`) and the standalone Blood application,
`stow_blood.main`, that implements the S3-compatible HTTP server, CLI, workspace
commands, MCP profiles and the static marketing-site preview server. The
standalone executable builds entirely from Blood. Go remains a public API
through `pkg/stow`, alongside the TypeScript and Python clients.

Blood is fetched and installed from
<https://github.com/anomalyco/blood>; the project follows the instructions in
that repository's `skills/blood/SKILL.md`.

## What lives in Blood

Everything below is implemented in Blood, under `namespace stow_blood`:

| File | Responsibility |
|---|---|
| `core/core.blood` | Store data model (`StoreState`, buckets, objects, multipart uploads, save requests, metadata), validation, timestamps, ETags and metadata cloning. |
| `core/checksum.blood` | S3 checksum computation and verification: CRC32, CRC32C, CRC64NVME, SHA1 and SHA256, plus the `PutOptions` and multipart checksum rules. |
| `core/fingerprint.blood` | Go-compatible JSON quoting and object fingerprints for guarded writes. |
| `core/sniff.blood` | Go-compatible `net/http.DetectContentType` byte sniffing for workspace file resource MIME types. |
| `app/workspace_portable.blood` | Portable v2 workspace checkpoint logical object capture and restore: multi-bucket object inventory, escaped keys, metadata/checksum fidelity, payload files and Go-compatible index/provenance restoration. |
| `app/workspace_file_save_barrier.blood` | Fail-closed Go-compatible `.stow/file-saves` journal barrier checks for captures, editing, destroy, collect and prune, including receipt record seals, phase proofs, metadata matches and byte budgets. |
| `app/workspace_policy.blood` | Persisted policy revision decoding, integrity checking and direct-capture authorization (`--policy`). |
| `core/save_requests.blood` | Durable save-request meaning digests, replay and resolution (`RequestKey` semantics). |
| `core/store.blood` | The in-memory object store: bucket CRUD, object put/get/head/range/delete/batch-delete, conditional writes, conditional copy, ListObjectsV2 pagination and delimiters, multipart lifecycle, completion ETags, upload listing, usage scan and guarded-put precheck. `SecureMap` indexes resolve buckets, objects and uploads without linear scans. |
| `core/filesystem.blood` | Durable persistence: `state.json` (version 3) holds metadata, save receipts and upload descriptors, while object and part bodies live as raw byte files under `<data-dir>/bodies` and `<data-dir>/parts`, loaded lazily on read and served by range with `read_at`. Version 2 snapshots with inline base64 bodies still load and migrate on the next write. |
| `core/wire.blood`, `core/wire_response.blood` | The JSON request/response protocol and operation dispatcher, including raw base64 key decoding, raw object/range reads and JSON encoding of metadata, objects, parts and uploads. |
| `core/api.blood` | Public Blood embedding API (`stow_blood.Store`). |
| `core/lock.blood` | Advisory exclusive directory lock for filesystem stores. |
| `app/migrate.blood`, `app/migrate_record.blood` | [Offline 0.4.4 migration](../docs/guides/filesystem-store.md#move-a-044-store-to-blood), including legacy object records and pending uploads. Linux `renameat2` and macOS `renameatx_np` publish the new directory without replacing an existing entry. |
| `cabi/abi.blood` | ABI 1 store handles, control and binary calls, range reads, retained replies and trap cleanup. See [Wire protocol](#wire-protocol). |
| `app/admission.blood` | Admission before body buffering, request-size checks and permit release on disconnect. |
| `app/storage_quota.blood` | Shared byte, object and multipart reservation accounting for both S3 backends. |
| `app/s3.blood` | The Blood-native S3 HTTP application: routing, SigV4-authenticated request handling, bucket/object/multipart/delete/copy/list handlers, range reads, XML responses and header/metadata mapping. Uses Blood's `pkg/http` server. |
| `app/s3_xml.blood` | Shared request decoding for batch delete and multipart completion. Checks the document structure and keeps keys, part numbers and ETags within their records. |
| `app/sigv4.blood` | AWS Signature Version 4 verification for header auth and presigned query URLs, including canonical request construction, payload hashes, credential scope, time skew and signature comparison. |
| `app/admin_cors.blood` | CORS allowlist/preflight handling and `/_stow/*` admin routes: loopback-or-token authorization, `health`, `status`, `inspect`, Prometheus `metrics`, and local-mode outbox responses. |
| `app/doctor.blood` | `stow-s3 doctor [--json]`: binary path/version, platform, writable temp directory, memory/filesystem backend round-trip, upstream configuration redaction, and loopback bind/health checks. |
| `app/upstream.blood`, `app/upstream_signing.blood` | Upstream S3 client: endpoint validation and redaction, redirect policy, SigV4 signing, reads, listings, conditional PUT and DELETE. |
| `app/runthrough.blood` | Runtime setup, status and merged listings. |
| `app/cache_index.blood`, `app/cache_read.blood` | Rebuild and evict the durable index, revalidate retained objects and check local ownership before serving bytes or metadata. |
| `app/outbox_intent.blood`, `app/outbox_delivery.blood` | Record upstream baselines and prepared writes, recover local publication, claim work and reconcile retries in per-key order. |
| `app/outbox_proto.blood` | Framed protobuf schema-4 outbox journal codec (Go-compatible) with durable provenance, ownership checks, coordinated reloads and legacy JSON migration. |
| `app/prewarm.blood` | `stow-s3 prewarm`: exact-key list parsing (comma/file/comment/dedupe/pattern refusal), online fetch into the cache through the run-through runtime, offline cache reporting, and JSON result summary. |
| `app/mcp.blood` | `stow-s3 mcp` object profile: newline-delimited JSON-RPC 2.0 on stdio or streamable HTTP with the five bounded object tools (`stow_object_read_for_save`, `stow_object_save`, `stow_object_resolve_save`, `stow_object_release_observation`, `stow_object_capabilities`), guarded saves, request-key replay/resolve, observation tokens and the read-only browser resource. |
| `app/mcp_workspace.blood`, `app/mcp_workspace_files.blood`, `app/mcp_workspace_pages.blood`, `app/mcp_workspace_handoff.blood` | `stow-s3 mcp` workspace profile: inspect, checkpoints, file resources/editing with binary MIME/blob content, 64-entry/5-minute observation tokens, bounded paged directory observations, handoff export/adopt, browser resource, reader/session/checkpoint locks, recovery-hold enforcement and request-key receipts. |
| `app/mcp_browser.blood`, `app/browser_asset.blood` | Shared embedded read-only browser UI for the object and workspace MCP profiles: gzip/base64 asset decoding, Go-compatible `_meta.ui` response, workspace overview bootstrap injection, and resource serving for `ui://stow/browser-v1` / `ui://stow/workspace-browser-v1`. `extensions/stow/build.mjs` regenerates the asset files and checks them with `--check`. |
| `app/workspace_backend.blood`, `app/workspace_seed.blood` | Workspace registry (Go-compatible `<registry>/<id>.json` entries, `.stow` identity manifest/index, team partitions), `prepare`/`list`/`resume`/`destroy` with task manifests, limits, TTL and handoff resume. |
| `app/workspace_checkpoints.blood`, `app/workspace_checkpoint_transfer.blood` | `workspace checkpoint`, `preview`, `restore`, `diff`, `export`, `import`, `handoff`, `adopt`, `prune`/`collect` and `serve` over Go-compatible manifests and archives. |
| `app/workspace_paths.blood`, `app/workspace_index.blood`, `app/workspace_multipart.blood` | Confined reads, logical keys, v3 metadata and the multipart staging format shared with Go. |
| `app/workspace_serve.blood`, `app/workspace_serve_s3.blood` | `workspace serve` over the same sharded `BoundServer` + `Exchange` + `WorkerPool` stack as `serve`, with signal drain, parent watch and loopback admin routes. Serves the full workspace S3 surface: object CRUD, ranges, copy with metadata replacement, batch delete, conditionals, checksums, multipart staging under `.stow` with completion/abort/listing, quota enforcement with `--max-bytes`/`--max-objects` overrides, authority masks and host-file reconciliation. |
| `app/workspace_archive.blood`, `app/workspace_manifest.blood` | Go-compatible checkpoint manifests (path/size/mode/sha256), sensitive-path exclusions, gzip+tar checkpoint archives, verified preview/import and payload integrity checks. |
| `app/workspace_delta.blood` | Go-compatible delta documents (`base_id`, `target_id`, changes, base64 content) with digest verification, precondition/conflict refusals and checkpoint-producing apply. |
| `app/mcp_http.blood` | Streamable HTTP MCP transport for object and workspace profiles: loopback/consent/token exposure checks, bearer auth, JSON responses and signal shutdown. |
| `app/upstream_watch.blood` | Optional run-through upstream metadata watcher: bounded paged scans per bucket/prefix, persisted listing index with stale-scope pruning, upstream change/delete tracking, bounded async body prefetch, opt-in trust window for skipping per-object HEAD revalidation, and watch counters in admin inspect/metrics. |
| `app/site_serve.blood` | `stow-s3 site serve`: Blood-native static file server for the built marketing site with markdown content negotiation, cache/security headers, directory redirects and path traversal refusal. |
| `app/main.blood` | `stow_blood.main`: CLI dispatch (`serve`, `doctor`, `mcp`, `prewarm`, `workspace`, `site`), flags (`--port`, `--data-dir`, `--backend`, `--memory`, `--tls-cert`, `--tls-key`, `--admin-token`, `--cors-origin`, `--read-only`, `--max-bytes`, `--max-objects`, `--max-request-bytes`, `--max-concurrent-requests`, `--http-shards`, `--upstream-watch*`, `--ready-fd`, `--help`, `--version`), legacy single-dash flag normalization, graceful SIGINT/SIGTERM drain, background outbox retry in run-through mode, opens the Blood store, prints the readiness line and serves the HTTP API. |
| `plain/main.blood` | `stow_plain.main`: local HTTP and offline cache access. The executable has no TLS or outbound HTTP client. |

The Go side (`internal/storage/blood`) only translates between Go's
`storage.Store` interface and the JSON wire protocol and maps Blood error codes
to `internal/storage` sentinels. Every backend decision — validation, checksum
resolution, guarded writes, save-request replay, persistence, listing and
multipart assembly — happens in Blood.

`make build` produces this Blood application at `bin/stow-s3` (also
`bin/stow-blood`) with no Go in the binary. The Go API surface's embedded runtime
and C-ABI adapter remain for `pkg/stow`; they are library code, not a server or
CLI implementation.

## Build and test

```sh
export PATH="$HOME/.blood/bin:$PATH"

# Blood checks and tests
cd blood && blood check && blood lint && blood test

# Build the static library used by cgo (stow_core + stow_cabi only, no HTTP/TLS)
cd blood && blood build stow_cabi --emit staticlib -o target/libstow_blood.a

# Go API-surface tests against the Blood backend (from the repository root)
go test ./internal/storage/blood ./internal/storage ./internal/runtime ./internal/embedded ./internal/s3api ./pkg/stow -count=1

# S3 conformance against the Blood backend
STOW_CONFORMANCE_BACKEND=blood-memory go test ./conformance -count=1
STOW_CONFORMANCE_BACKEND=blood go test ./conformance -count=1
STOW_CONFORMANCE_BACKEND=runtime STOW_CONFORMANCE_RUNTIME_BACKEND=blood go test ./conformance -count=1

# Run the S3 conformance suite against the standalone Blood app binary
STOW_CONFORMANCE_EXTERNAL=blood go test ./conformance -count=1

# Black-box Blood application tests (MCP, workspace, cache, outbox, parent watch)
STOW_BLOOD_APP=$PWD/bin/stow-blood go test ./conformance/bloodapp -count=1
```

The root `Makefile` wraps these as `make blood-check`, `make blood-lint`,
`make blood-test`, `make blood-build` and `make test-blood`.

### Standalone Blood application

```sh
make build              # builds bin/stow-s3 and bin/stow-blood from Blood only
make blood-app-plain    # builds bin/stow-blood-plain without TLS (smaller binary)
./bin/stow-s3 --port 9000 --data-dir .stow --backend filesystem
./bin/stow-s3 --port 9000 --memory
./bin/stow-s3 --port 9443 --memory --tls-cert cert.pem --tls-key key.pem
```

The server uses Blood's `pkg/http` `BoundServer` + `Exchange` seam with a
`WorkerPool` per reactor and `BodyPlan.Worker` routes, offloading S3 request
handling from the reactor while keeping `GET /_stow/health` and `OPTIONS` on
it. On POSIX, multiple reactor shards share one listening socket (descriptor
duplicated per shard; `SO_REUSEPORT` on macOS does not distribute loopback
connections); the default chooses up to four shards from the task width and
`--http-shards N` overrides it. Each shard owns its own worker pool, while
`--max-concurrent-requests` is a process-wide admission cap shared across shards:
the default is 16. Excess requests receive `503 SlowDown` with `Retry-After: 1`
before buffering or authentication. Closing an incomplete upload releases
the permit. `SIGINT` and `SIGTERM` drain all shards. Run-through mode checks
for due outbox entries at startup and every second.

For a native single-part `PutObject`, the worker authenticates the request,
then computes the ETag digest and any requested S3 checksum before taking the
store mutex. `PreparedPut` owns the bytes and options that produced those
digests. Quota checks, write conditions, publication and persistence share
one critical section. See the [concurrent PUT measurements](../docs/benchmarks/2026-12-26-blood-put/README.md).

The default request-body limit is 8 MiB. Declared lengths and buffered
overflows return S3 `EntityTooLarge`. Blood 0.0.22 handles one case inside
its HTTP parser: an oversized chunk declaration received after the headers
can trigger a plain `413` and connection close. Buffering remains bounded
at the configured limit plus one detection byte. The limit applies only to
requests.

The application implements path-style S3: `ListBuckets`, `CreateBucket`,
`HeadBucket`, `DeleteBucket`, `PutObject`, `GetObject` (including byte ranges),
`HeadObject`, `DeleteObject`, `DeleteObjects`, `CopyObject`, `ListObjectsV2`
(and basic v1), `CreateMultipartUpload`, `UploadPart`, `ListParts`,
`CompleteMultipartUpload`, `AbortMultipartUpload`, `ListMultipartUploads`,
`x-amz-meta-*` metadata and the `/_stow/health` endpoint. Batch deletes and
multipart completions validate the complete request before changing objects.
Malformed XML returns `400 MalformedXML`. Missing or ambiguous upload IDs
cannot turn an upload request into a PUT or DELETE of the published object.

The app verifies SigV4 header signatures and presigned URLs. It generates
local credentials unless supplied by flags or environment variables. The
default region is `us-east-1`. With `--ready-fd N` it writes the versioned
JSON readiness record to that descriptor for the TypeScript and Python
launchers. Otherwise it prints
`STOW_READY endpoint=… access_key=… secret_key=… mode=local` on stdout.
With `--tls-cert FILE --tls-key FILE` it serves TLS 1.3 through Blood's `pkg/tls`
using `BoundServer.run_tls`; without them it serves plain HTTP on loopback. The
complete shared S3 conformance suite passes against this binary with
`STOW_CONFORMANCE_EXTERNAL=blood`.

On non-cgo or non-Unix targets the Go adapter compiles to a stub. On native
builds the Blood backend is the default for the Go API surface as well.

## Wire protocol

`stow_blood_call(handle, request_ptr, request_len, out_ptr, out_len)` takes one
UTF-8 JSON request with an `op` field and writes one UTF-8 JSON response. It
returns the response length when the buffer fits, the required buffer length
when it does not, and a negative status on failure. The
response envelope is:

```json
{"ok": true, "data": { ... }}
```

or

```json
{"ok": false, "error": "BucketNotFound", "message": "bucket not found"}
```

Binary bodies travel either as raw bytes beside the control JSON through
`stow_blood_call_body` (with `body_raw: true`) or as standard base64 under `body`;
object metadata uses an ordered array of `[key, value]` pairs.

On success, `stow_blood_get_object` and `stow_blood_get_object_range` return a
JSON envelope, one LF byte and exactly `data.body_len` raw bytes. The envelope
must include both `data.meta.size` (the full object size) and `data.body_len`,
including explicit zeros. A range returns at most the requested length, clipped
at the end of the object. The Go adapter rejects a missing separator, absent
lengths, extra or missing bytes and a body that disagrees with the selected
length. An error envelope needs no separator or body.

Object keys are sent as raw bytes under
`key_b64`, `source_key_b64`, `dest_key_b64` and `keys_b64`, and Blood decodes and
validates them before any operation (the plain string form remains accepted for
readable tests). Operations are listed in `wire.blood` and cover the complete
`storage.Store`, `storage.MultipartStore`, `storage.ConditionalCopyStore`,
`storage.UsageRevisionStore`, `storage.ObjectUsageStore`,
`storage.PutChecksumStore`, `storage.SaveRequestStore` and paginated `ListParts`
surface.

### Retained replies and traps

Use `stow_blood_open_retaining` for mutation replies. Serialize calls on the
handle. Use `stow_blood_reply_capacity` when available to plan the buffer.
If the call returns a positive length larger than the buffer, retrieve the
same result with `stow_blood_take_result`. Another short take preserves it.
A successful take, another dispatch or close releases it. Never resend a
dispatched mutation to recover its response.

Legacy opens do not retain replies. On the current archive, a legacy mutation
with an insufficient buffer returns a conservative capacity **before**
dispatch. The caller may submit it again with that capacity. Use the actual
length from the successful call; the result can be shorter than the bound.
Older archives lack that guarantee. The current Go binding refuses an archive
without the retained-reply entry points before opening the store.

The normal archive retains at most one reply per handle, up to 256 MiB.
Sixteen process-wide slots bound retained payloads to 4 GiB. A dispatch
reserves a slot before effects, even when the caller's buffer may fit.
These limits exclude temporary allocations and caller-owned buffers.

On the current archive, `-4` (reservation unavailable) and `-6` (capacity
refused) precede dispatch. A `-5` delivery failure can follow a committed
mutation. Reconcile state before deciding how to proceed. Only repeatable
reads can return a negated oversized length for a fresh read.

Direct C callers must check for a Blood trap immediately, copy its diagnostic
and call `stow_blood_discard_trapped` on the same thread before any other
operation. Pass zero for an open trap. A zero result leaves the handle
intact; a positive result retires it. Stop using the handle if cleanup fails.
Retirement releases reservations and the directory lock. It cannot recover
all heap allocations abandoned during trap unwinding. The Go adapter handles
this sequence in `internal/storage/blood/bridge.h`.

## Persistence format

The filesystem kind keeps metadata in `state.json` (version 3) and raw bodies
in sibling directories:

```text
<data-dir>/state.json                  metadata, save receipts, upload descriptors
<data-dir>/bodies/<sha256>             raw object bodies
<data-dir>/parts/<upload-id>/<n>.bin   raw multipart part bodies
<data-dir>/parts/.stow-publication     linked journal during a body publication
<data-dir>/.stow-stages/               reserved files and one retiring predecessor
```

Version 2 snapshots keep inline base64 bodies until the next mutation.
If an otherwise valid snapshot has an empty store ID, opening it under
the publication lock durably fills that field before admitting writes.
An unresolved save blocks mutation, and an existing publication with no
matching store identity requires recovery. Versions above 3 are rejected.

Each body mutation reserves exclusive files in `.stow-stages/`, then links
one journal into `parts/` before filling them. Older readers refuse that
entry. The journal bounds each publication to 10,002 file descriptors and
8 MiB of metadata. The 16 GiB staging budget covers incoming bytes, the
largest predecessor and any ambiguous files still occupying staging space.

A durable `state.json` replacement commits the decision. Installation checks
the recorded file identities, moves one predecessor at a time through
`retiring`, and links each new body without overwriting another owner.
Directory syncs precede journal removal. An uncertain result requires a
locked reopen. Recovery checks the journal, snapshot and affected files
before completing a commit or discarding a proven uncommitted stage.
Preserve the directory if recovery refuses it. A matching filename alone
never authorizes deletion.

Reads pin the selected file and check its type, size and snapshot. Where a
copy has lost the original file identity, a recorded SHA-256 can establish
its contents by checking the whole file. That check grants no authority to
retire the file. Replacing or deleting an unverified predecessor can fail
even when the object is readable.

## Blood embedding API

The public Blood API is `stow_blood.Store` in `api.blood`:

```blood
provide { std.sys.Host } {
    let store = stow_blood.Store.open_memory()
    _ = store.create_bucket("bucket")?
    _ = store.put_object("bucket", "key", std.bytes.of_str("value"), stow_blood.PutOptions.default())?
    let got = store.get_object("bucket", "key")?
}
```

For a durable store use `Store.open_filesystem(dir)`; every mutating `Store`
method persists automatically. For the HTTP surface, pass `store.shared()` and
`Credentials` to the public `stow_blood.StowApp` layer.

## Run-through and prewarm

For online use, build `stow-s3` with `make build`. The separate
`stow-blood-plain` executable accepts the same upstream flags but cannot
contact an upstream, even over HTTP. Use `--offline` with a previously
populated cache on that executable.

`serve` defaults to local storage. `--mode run-through` enables read-through
GET/HEAD and merged listings. Local objects take precedence. A page reads a
bounded upstream window; a continuation can resume after a local-only key.
`--offline` uses retained entries without contacting the provider. Online
revalidation compares the upstream validators and can serve an unexpired
cached object if the provider is unavailable. `--upstream-watch` can maintain
a listing index and prefetch changed keys. Prefetch preserves the last
validator observed by a caller.

`serve` and `prewarm` share cache limits, TTL and revalidation settings from
the environment. Each takes an exclusive lock on every filesystem store it
opens. Give each concurrent server its own data and cache directories. An object
larger than the byte limit bypasses the cache; HEAD and prewarm can determine
this from upstream metadata alone. See the [run-through guide](../docs/guides/run-through.md).

Live writes require the filesystem backend and explicit consent. For an
authorized PUT, copy, multipart completion or deletion, Stow prepares an
intent in `<cache-dir>/outbox.json`, commits locally and binds the intent to
the resulting version. The journal uses the Go schema-4 framed protobuf
format and reads legacy JSON. Retries read the authoritative local bytes,
check the version and use the recorded upstream condition. Parts and aborts
stay local. An interrupted send is reconciled against remote validators.
A conditional conflict is terminal. If a response says to verify the outcome
before retrying, inspect the local object and `/_stow/inspect` first. The
[durable outbox guide](../docs/guides/outbox.md) describes manual retry and discard.

## Workspaces and MCP

`workspace serve` shares the HTTP admission and signal handling used by
`serve`. Multiple reads can run together. Mutations serialize the quota and
precondition checks, object or part update, and index publication across
shards. The primary bucket and secondary buckets share the workspace budget.
`--max-bytes` and `--max-objects` can narrow persisted limits. Staged bytes
count toward `max_bytes`; uploads for one missing key share its reserved
object slot. Each upload uses one of the `max_multipart_uploads` slots
(default 1,024) until completion or abort.

The Go and Blood APIs share the v3 `.stow/index.json`, escaped-key layout
and `.stow/multipart/<upload-id>/upload.json`. Each part is one atomic
`STOWPART1` descriptor and payload. Reopening checks ownership and lengths
before accepting requests. Unknown staging data or an exceeded quota blocks
startup and leaves the uploads available for repair.

The workspace CLI and MCP share checkpoint capture, verification, diff and
restore logic. Reads resolve paths relative to an open directory and reject
symbolic links, replaced roots and changed payloads. Keep host writers idle
during capture. `workspace restore` requires `--checkpoint-id` and a new
`--root` under an existing directory. It cannot overwrite a live workspace.
Portable restore and adoption return the recorded working directory under
the new root, including when that directory is empty.
The registry, checkpoints, archives, handoff bundles and
deltas interoperate with the Go API. Persisted policy versions and authority
masks gate workspace operations. Go `WorkspaceOptions.Policy` and authority
callbacks remain available to embedders.

The MCP object and workspace profiles support stdio and streamable HTTP.
They enforce concurrent-call limits and workspace resource, file and page
bounds. See `conformance/workspace/cases.json` for the workspace CLI contract.

## Upstream Blood compiler limits and local workarounds

#2281 (`std.hash.crc64nvme`): `core/checksum.blood` carries the local CRC-64/NVME
implementation used by S3 checksum headers and validation.

#2282 (`std.sync.RwLock<T>`) is open upstream, but Stow does not block on it:
the S3 server uses a `WorkerPool` for request offload and keeps
`Shared<Mutex<StoreState>>`. A local RwLock read-path prototype was A/B-tested
with the single reactor and with the worker pool and gave no throughput gain
(see `docs/benchmarks/2026-12-25-store-state-contention/README.md`).

#2280 (`http` HEAD `Content-Length`) is addressed in Blood 0.0.22 by
`Body.SizedEmpty(u64)`, which lets `app/s3.blood` declare a HEAD representation
length without allocating a placeholder body.

Release builds use Blood 0.0.22 except for Intel macOS. The 0.0.22 compiler
reads the wrong `stat` layout on that target and rejects valid data directories
([Blood #2386](https://github.com/anomalyco/blood/issues/2386)). Cross-compile
on Apple Silicon with Blood 0.0.23 and `BLOOD_TARGET=x86_64-apple-darwin`.
The application pins `http`, `tls` and `tar` explicitly so both compilers
use the same five packages from `package.lock`. Linux builds use
`BLOOD_CPU=generic` to avoid requiring optional processor features and
`BLOOD_NO_RELR=1` to keep the glibc minimum at 2.34. The wheel builder
checks the binary's required symbols and loader features with `readelf`.

## Why any code is not Blood

Every storage-backend behaviour is in Blood. What remains outside it is the
minimum needed to expose the library to Stow's existing Go API and test harness:

- `internal/storage/blood/blood.go` is the C ABI shim. It declares the cgo
  functions, serializes calls onto the single-writer Blood hot box, encodes Go
  values as JSON, decodes Blood's answers, and maps Blood error codes to the
  exported Go sentinels from `internal/storage`. On open, the adapter uses
  `stow_blood_open_with_error` to return Blood's recovery guidance in a
  caller-owned buffer. It captures any thread-local trap before returning
  to Go. The original `stow_blood_open` still returns zero on failure.
  The adapter makes no storage decisions:
  bucket/key validation, checksums, preconditions, guarded-write fingerprints,
  save-request meaning, multipart assembly, listing and persistence are all in
  Blood.
- `pkg/stow` is the public Go API surface, with `internal/runtime`, `internal/s3api`,
  `internal/storage` and their workspace/checkpoint helpers providing its in-process
  embedded runtime and S3 facade. The npm and Python clients call the Blood binary
  directly. These are consumers and API surfaces, not the standalone server.
- `blood/wasm` is the Blood WASM runtime used by the Node and browser hosts.
  It exports the JSON v1 and binary v2 request protocol and the host-backed
  storage bridge through `stow_open`, `stow_dispatch` and `stow_open_host`.
  The JavaScript loaders in `packages/stow-s3/src/wasm-runtime.ts` instantiate it
  with Web-standard imports and JSPI for asynchronous host calls. No Go code is
  compiled to WASM.

The filesystem kind persists one versioned snapshot atomically
(`state.json`), so a crash never exposes a partial object or save entry; the
trade-off is that every mutation rewrites the snapshot.
