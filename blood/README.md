# Stow in Blood

This directory contains the Blood implementation of Stow: the object-store
backend (also compiled to a C-ABI static library linked into the Go API surface
through `internal/storage/blood`) and the standalone Blood application,
`stow_blood.main`, that implements the S3-compatible HTTP server, CLI, workspace
commands, MCP profiles and the static marketing-site preview server. The Go server and CLI have been removed; Go remains
one of the public API surfaces (`pkg/stow`) alongside TypeScript and Python.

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
| `core/wire.blood` | The JSON request/response protocol and operation dispatcher, including raw base64 key decoding, raw object/range reads and JSON encoding of metadata, objects, parts and uploads. |
| `core/api.blood` | Public Blood embedding API (`stow_blood.Store`). |
| `core/lock.blood` | Advisory exclusive directory lock for filesystem stores. |
| `cabi/abi.blood` | The exported C ABI: `stow_blood_abi_version`, `stow_blood_open`, `stow_blood_call`, `stow_blood_call_body`, `stow_blood_get_object`, `stow_blood_get_object_range`, `stow_blood_close`. |
| `app/s3.blood` | The Blood-native S3 HTTP application: routing, SigV4-authenticated request handling, bucket/object/multipart/delete/copy/list handlers, range reads, XML responses and header/metadata mapping. Uses Blood's `pkg/http` server. |
| `app/sigv4.blood` | AWS Signature Version 4 verification for header auth and presigned query URLs, including canonical request construction, payload hashes, credential scope, time skew and signature comparison. |
| `app/admin_cors.blood` | CORS allowlist/preflight handling and `/_stow/*` admin routes: loopback-or-token authorization, `health`, `status`, `inspect`, Prometheus `metrics`, and local-mode outbox responses. |
| `app/doctor.blood` | `stow-s3 doctor [--json]`: binary path/version, platform, writable temp directory, memory/filesystem backend round-trip, upstream configuration redaction, and loopback bind/health checks. |
| `app/upstream.blood` | Upstream S3 client: environment config resolution and redaction, SigV4 request signing, HeadObject/GetObject/ListObjectsV2 calls and XML list parsing. |
| `app/runthrough.blood` | Read-through cache runtime: separate cache store, cache entries with TTL/limits/eviction, startup cache-index reconciliation, paginated cache-aware listing, revalidation with stale-if-error fallback, offline reads, upstream provenance that survives cache eviction/restart, and durable outbox ordering/retry/reconciliation with write-ahead prepared intents and startup recovery. |
| `app/outbox_proto.blood` | Framed protobuf schema-4 outbox journal codec (Go-compatible) including upstream provenance plus Blood payload sidecar extras, with legacy JSON migration support. |
| `app/prewarm.blood` | `stow-s3 prewarm`: exact-key list parsing (comma/file/comment/dedupe/pattern refusal), online fetch into the cache through the run-through runtime, offline cache reporting, and JSON result summary. |
| `app/mcp.blood` | `stow-s3 mcp` object profile: newline-delimited JSON-RPC 2.0 on stdio or streamable HTTP with the five bounded object tools (`stow_object_read_for_save`, `stow_object_save`, `stow_object_resolve_save`, `stow_object_release_observation`, `stow_object_capabilities`), guarded saves, request-key replay/resolve, observation tokens and the read-only browser resource. |
| `app/mcp_workspace.blood`, `app/mcp_workspace_files.blood`, `app/mcp_workspace_handoff.blood` | `stow-s3 mcp` workspace profile: inspect, checkpoints, file resources/editing with binary MIME/blob content, 64-entry/5-minute observation tokens, bounded paged directory observations, handoff export/adopt, browser resource, reader/session/checkpoint locks, recovery-hold enforcement and request-key receipts. |
| `app/mcp_browser.blood`, `app/browser_asset.blood` | Shared embedded read-only browser UI for the object and workspace MCP profiles: gzip/base64 asset decoding, Go-compatible `_meta.ui` response, workspace overview bootstrap injection, and resource serving for `ui://stow/browser-v1` / `ui://stow/workspace-browser-v1`. `extensions/stow/build.mjs` regenerates the asset files and checks them with `--check`. |
| `app/workspace_backend.blood` | Workspace registry (Go-compatible `<registry>/<id>.json` entries, `.stow` identity manifest/index, team partitions), `prepare`/`list`/`resume`/`destroy` with task manifests, limits, TTL and handoff resume. |
| `app/workspace_checkpoints.blood` | `workspace checkpoint`, `preview`, `restore`, `diff`, `export`, `import`, `handoff`, `adopt`, `prune`/`collect` and `serve` over Go-compatible manifests and archives. |
| `app/workspace_serve.blood`, `app/workspace_serve_s3.blood` | `workspace serve` over `BoundServer` + `Exchange` with signal drain, parent watch and loopback admin routes. Serves the full workspace S3 surface: object CRUD, ranges, copy with metadata replacement, batch delete, conditionals, checksums, multipart staging under `.stow` with completion/abort/listing, quota enforcement with `--max-bytes`/`--max-objects` overrides, authority masks and host-file reconciliation. |
| `app/workspace_archive.blood` | Go-compatible checkpoint manifests (path/size/mode/sha256), sensitive-path exclusions, gzip+tar checkpoint archives, verified preview/import and payload integrity checks. |
| `app/workspace_delta.blood` | Go-compatible delta documents (`base_id`, `target_id`, changes, base64 content) with digest verification, precondition/conflict refusals and checkpoint-producing apply. |
| `app/mcp_http.blood` | Streamable HTTP MCP transport for object and workspace profiles: loopback/consent/token exposure checks, bearer auth, JSON responses and signal shutdown. |
| `app/upstream_watch.blood` | Optional run-through upstream metadata watcher: bounded paged scans per bucket/prefix, persisted listing index with stale-scope pruning, upstream change/delete tracking, bounded async body prefetch, opt-in trust window for skipping per-object HEAD revalidation, and watch counters in admin inspect/metrics. |
| `app/site_serve.blood` | `stow-s3 site serve`: Blood-native static file server for the built marketing site with markdown content negotiation, cache/security headers, directory redirects and path traversal refusal. |
| `app/main.blood` | `stow_blood.main`: CLI dispatch (`serve`, `doctor`, `mcp`, `prewarm`, `workspace`, `site`), flags (`--port`, `--data-dir`, `--backend`, `--memory`, `--tls-cert`, `--tls-key`, `--admin-token`, `--cors-origin`, `--read-only`, `--max-bytes`, `--max-objects`, `--max-request-bytes`, `--max-concurrent-requests`, `--http-shards`, `--upstream-watch*`, `--ready-fd`, `--help`, `--version`), legacy single-dash flag normalization, graceful SIGINT/SIGTERM drain, background outbox retry in run-through mode, opens the Blood store, prints the readiness line and serves the HTTP API. |
| `plain/main.blood` | `stow_plain.main`: entry point for the TLS-less build; same flags and storage, plain HTTP only. |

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
`--http-shards N` overrides it. Each shard owns its own connection admission and
worker pool, so `--max-concurrent-requests` bounds one shard, not the whole
process. `SIGINT`/`SIGTERM` drain all shards; run-through mode retries pending
outbox entries in the background every second, matching the removed Go worker.

The application implements path-style S3: `ListBuckets`, `CreateBucket`,
`HeadBucket`, `DeleteBucket`, `PutObject`, `GetObject` (including byte ranges),
`HeadObject`, `DeleteObject`, `DeleteObjects`, `CopyObject`, `ListObjectsV2`
(and basic v1), `CreateMultipartUpload`, `UploadPart`, `ListParts`,
`CompleteMultipartUpload`, `AbortMultipartUpload`, `ListMultipartUploads`,
`x-amz-meta-*` metadata and the `/_stow/health` endpoint. The readiness line is
printed on stdout as `STOW_READY endpoint=… access_key=… secret_key=… mode=local`.
The Blood app verifies SigV4 header signatures and presigned URLs with
`--access-key` (default `STOWBLOODACCESSKEY`), `--secret-key` and `--region`
(default `us-east-1`). With `--ready-fd N` it writes the versioned JSON readiness
record to that descriptor (as the TypeScript/Python launchers expect); otherwise
it prints `STOW_READY endpoint=… access_key=… secret_key=… mode=local` on stdout.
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
when it does not, and a negative value when the handle is not usable. The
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
object metadata uses an ordered array of `[key, value]` pairs. Reads use
`stow_blood_get_object`, which returns one JSON envelope line followed by raw
object bytes. Object keys are sent as raw bytes under
`key_b64`, `source_key_b64`, `dest_key_b64` and `keys_b64`, and Blood decodes and
validates them before any operation (the plain string form remains accepted for
readable tests). Operations are listed in `wire.blood` and cover the complete
`storage.Store`, `storage.MultipartStore`, `storage.ConditionalCopyStore`,
`storage.UsageRevisionStore`, `storage.ObjectUsageStore`,
`storage.PutChecksumStore`, `storage.SaveRequestStore` and paginated `ListParts`
surface.

## Persistence format

The filesystem kind keeps metadata in `state.json` (version 3) and raw bodies
in sibling directories:

```text
<data-dir>/state.json                  metadata, save receipts, upload descriptors
<data-dir>/bodies/<sha256>             raw object bodies
<data-dir>/parts/<upload-id>/<n>.bin   raw multipart part bodies
```

`state.json` stores only metadata (`PersistObject.data` and `PersistPart.data`
are empty), so mutations stay small and object reads load the body lazily via
`bodies/` or `read_at` for byte ranges. Version 2 snapshots with inline base64
bodies are still read and are rewritten as version 3 on the next mutation.
Writes are atomic replacements through `std.sys.Fs.write_atomic`. Newer
versions are rejected at load time with `CorruptState`.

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

## Blood application feature coverage

Ported to the Blood application: `serve`, `doctor`, `site serve`, optional run-through upstream metadata watcher (`--upstream-watch`), CORS configuration,
`--admin-token`, `prewarm` (online fetch into cache and offline reporting),
`STOW_MODE`, `STOW_OFFLINE`, `STOW_CACHE_DIR`/`STOW_CACHE_MAX_BYTES`/`STOW_CACHE_MAX_OBJECTS`/`STOW_CACHE_TTL` environment defaults, `--mode run-through` read-through GET/HEAD, cache-aware listing, `--allow-live-writes`
with a durable JSON outbox, `/_stow/outbox/retry` and `/_stow/outbox/discard`,
`--mode run-through` read-through GET/HEAD with cache reuse, revalidation,
stale-if-error fallback, `--offline`, cache limits/TTL, local-mutation
invalidation and cache counters/cached-key listing in admin status/inspect/metrics, the upstream S3 client and read-through cache runtime,
`--read-only`, `--host`, `--base-host` virtual-hosted routing, `--allow-insecure-remote` (requires explicit credentials and admin token), `STOW_LOCAL_ACCESS_KEY_ID`/`STOW_LOCAL_SECRET_ACCESS_KEY`, `--parent-pid` (plain and TLS server watch), TLS host binding, storage quotas (`--max-bytes`, `--max-objects`),
request limits (`--max-request-bytes`, `--max-concurrent-requests`), multi-reactor HTTP sharding (`--http-shards`), the local
`/_stow/*` admin routes (`health`, `status`, `inspect`, `metrics`), the MCP
object and workspace profiles over stdio and streamable HTTP (`--object-dir`,
`--bucket`, `--registry-dir`, `--workspace-id`, `--workspace-files`,
`--workspace-edit`, `--browser`, `--export-root`, `--adopt-root`), and all 17
`workspace` verbs. `workspace serve` accepts `--max-bytes`/`--max-objects` overrides (narrowing the persisted quota) and exposes the same workspace S3 surface as the old Go facade, including copy, multipart, batch delete, conditionals, checksums, authority masks and `/_stow/*` diagnostics. The workspace registry, `.stow` identity, checkpoint manifests, tar.gz archives, handoff references/bundles and delta documents are Go-compatible in both directions, and the CLI contract in `conformance/workspace/cases.json` passes against the Blood binary. MCP object and workspace profiles enforce the concurrent-call admission limits and busy responses, including parallel HTTP transport calls and workspace resource/file-tool/page bounds.

Persisted workspace authority masks and policy versions survive resume and gate workspace serving; direct CLI capture policy records are enforced. Go `WorkspaceOptions.Policy` and authority callback sources remain part of the Go embedding API surface.

The Blood binary is the only application build. The Go packages remain one public
API surface alongside TypeScript and Python; Go-format interop (registry,
checkpoints, archives, outbox, cache state and provenance) is compatible in both
directions with the Go API surface.

## Upstream Blood compiler limits and local workarounds

One request remains open upstream in `anomalyco/blood` and is worked around in
Stow until a toolchain release includes it:

- #2281 (`std.hash.crc64nvme`): `core/checksum.blood` carries the local CRC-64/NVME
  implementation used by S3 checksum headers and validation.

#2282 (`std.sync.RwLock<T>`) is open upstream, but Stow does not block on it:
the S3 server uses a `WorkerPool` for request offload and keeps
`Shared<Mutex<StoreState>>`. A local RwLock read-path prototype was A/B-tested
with the single reactor and with the worker pool and gave no throughput gain
(see `docs/benchmarks/2026-12-25-store-state-contention/README.md`).

#2280 (`http` HEAD `Content-Length`) is addressed in Blood 0.0.22 by
`Body.SizedEmpty(u64)`, which lets `app/s3.blood` declare a HEAD representation
length without allocating a placeholder body. The pinned Blood toolchain is
0.0.22.

## Why any code is not Blood

Every storage-backend behaviour is in Blood. What remains outside it is the
minimum needed to expose the library to Stow's existing Go API and test harness:

- `internal/storage/blood/blood.go` is the C ABI shim. It declares the cgo
  functions, serializes calls onto the single-writer Blood hot box, encodes Go
  values as JSON, decodes Blood's answers, and maps Blood error codes to the
  exported Go sentinels from `internal/storage`. It makes no storage decisions:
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
