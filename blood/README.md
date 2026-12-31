# Stow in Blood

This directory contains the Blood implementation of Stow: the object-store
backend, C ABI and standalone application,
`stow_blood.main`, that implements the S3-compatible HTTP server, CLI, workspace
commands, MCP profiles and the static marketing-site preview server. The
standalone executable builds entirely from Blood.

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
| `app/outbox_proto.blood` | Versioned outbox journal codec, provenance, ownership checks, coordinated reloads and legacy decoding. |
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
| `app/plain.blood` | `stow_plain.main`: local HTTP and offline cache access. The executable has no TLS or outbound HTTP client. |

## Build and test

From the repository root:

```sh
make build lint test
make test-blood
make test-conformance
```

The C fixtures in `internal/storage/blood` exercise the static library
directly. The historical Go adapter described below was retired after RC6.

The [carried HTTP 507 patch](../docs/development/blood-http507.md) is
part of every ordinary Blood application build. `make build`, the plain
and dev application targets, and `make blood-check`, `make blood-lint`
and `make blood-test` stage a private workspace and apply the pinned
patch with Blood 0.0.26. The helper needs the populated locked package
cache and a Go-free PATH; it leaves the shared compiler installation and
package cache unchanged. `make blood-build` and `make build-wasm` build
the core package alone and do not use HTTP.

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
overflows return S3 `EntityTooLarge`. Blood 0.0.26 handles one case inside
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
using `BoundServer.run_tls`; without them it serves plain HTTP on loopback.
See [native conformance](../conformance/CONFORMANCE.md) for the signed checks.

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
at the end of the object. The historical Go adapter rejects a missing separator, absent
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
Older archives lack that guarantee. The historical Go binding refuses an archive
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
all heap allocations abandoned during trap unwinding. The historical Go adapter handles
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

For [embedded synchronization](../docs/development/blood-offline-sync.md#m42--synchronize-from-an-embedded-blood-application),
[Fieldbook](../examples/fieldbook/main.blood) opens a store and cache
together and passes signed requests to `handle_stow_http` in process.
Run `bash examples/fieldbook/check.sh` from the repository root with
Blood 0.0.26, the locked packages cached and Python 3 available. The
example accepts fixed or caller-defined catalogs and uses a synthetic loopback origin. It needs
no local Stow listener.

| Application question | Fieldbook operation |
| --- | --- |
| Can I open the map and legend offline right now? | [Check both sources](../docs/development/blood-offline-sync.md#m50--check-the-map-and-legend-together) with `readiness`. Require both entries to verify. |
| What survives cache eviction? | [Keep private copies](../docs/development/blood-offline-sync.md#m51--keep-both-copies-within-a-budget) in a separate Store. The default allows one object and six logical bytes. A fresh `--keep-budget 2 9` profile accommodates both fixtures. |
| Was this draft delivered? | [Inspect offline](../docs/development/blood-offline-sync.md#m52--inspect-synchronization-offline) with `sync`. Compare the working revision and the exact publication separately. |
| What if a reply was lost? | [Recover the selected bytes](../docs/development/blood-offline-sync.md#m53--recover-a-selected-draft-after-a-lost-reply) with `recover-read`. A separately authorized `recover-send` can create the object if absent. |

Keep the returned generation ID for exact reads and release. All owners
must cooperate with the directory locks. Captures commit individually.
The logical budget excludes receipts and filesystem overhead. A verified
private copy grants no publication rights.

### Typed offline operations (Blood 0.0.26)

The [core-only example](../examples/fieldbook/local.blood) is built and run
by Fieldbook's check in its own workspace with just `stow_core`, Clock, Fs
and Random. It checks a headerless Markdown edition after reopening and
rejects an identical replacement. No HTTP client, listener or publication
authority is needed.

**Direct Store.** Obtain an `OfflineObject` from an independent trusted
catalog: bucket, key, positive length, content type, complete user metadata,
standard padded base64 SHA-256 and `StoredChecksum`. Choose `.Absent` only
when both stored checksum fields must be empty. `.Sha256` requires both
the algorithm and matching value. Both modes recompute the full digest.
Use the exact 32-character lowercase hex generation in `OfflineEdition`.
The [core operations](core/offline.blood) validate typed inputs without
relying on a particular CLI. The supported subset is up to 1 MiB per
body, up to 16 unique lower-case metadata names (letters, digits, dot,
underscore or hyphen, max 64 bytes, no `x-amz-` prefix), and nonempty
trimmed printable ASCII values and content types up to 256 bytes.

- `store.read_edition(edition)` returns an owned buffer. No partial body
  is a success. `store.offline_readiness(editions)` validates the entire
  list first (1–64 distinct bucket/key pairs, at most 8 MiB total),
  then verifies each in order, discarding one body before reading the
  next. Check `ready` and the parallel `verified` flags. An error or
  false result cannot establish availability.
- Use a dedicated private Store for `retain(object, bytes, request_id,
  budget)`. Supply a `.Sha256` expectation for the private bucket and
  a positive `RetentionBudget` for the whole Store. The caller owns the
  input bytes; Store takes its own copy. A save is create-only. Persist
  the ID and intended meaning first. `resolve_retained(object, request_id)`
  checks the receipt and the live edition; replay `retain` with the original
  inputs to check the full save meaning. An unknown response cannot authorize
  replacement. `release_retained(edition)` rechecks the exact generation
  and body before deletion. The caller must enforce private Store identity,
  access, profile and sibling policy. No API pins a generation or reserves
  physical disk space.

**Signed application.** [The response adapters](app/offline_reply.blood)
accept only the actual path-style requests and their matching direct
`handle_stow_http` results. The handler authenticates the requests. The
adapters check selectors and evidence; they cannot authenticate arbitrary
response bytes or establish which runtime an unpaired reply came from.
`verified_cache_get` requires the signed full GET, wire SHA-256, type and
complete user metadata. It returns a caller-owned copy. The application
checks source, overrides, provenance, destination and outbox policy.

For [sync evidence](app/sync_evidence.blood), supply `SyncIntent` with
the exact selected edition, working revision and lowercase hex working
SHA-256, operation ID and destination digest. `observe_revisions` checks
both signed M40 exchanges. Add the matching M39 status with `with_status`.
Inspect `report()` for partial evidence and require `complete()` for a
verified combined result. A valid conflict or uncertain observation still
requires a decision. `recover_bytes` separately checks the signed retained
read and returns an owned copy. Only the caller can authorize and dispatch
a fresh create-only send. Use `confirms_send` on a **fresh post-send**
observation, then check for `matched` or `acknowledged`. Agreement alone
can also describe failure. No helper selects, sends, retries or grants consent.

Acquire cooperative ownership **before opening** a filesystem Store and
hold through the entire operation, including release. Fieldbook locks data,
cache, then private Store when used. Keep each exchange on the same pair,
with the caller's read-only filesystem guard and offline client during
inspection. A report describes one observation; never reuse it as authority
after unlocking. See [the collection guide](../examples/fieldbook/README.md)
for the stricter application limits and [the recovery caller](../examples/fieldbook/recovery.blood)
for explicit consent and restoration of offline policy.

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
the resulting version. Parts and aborts stay local. Under the
[M38 decision](../docs/development/storage-foundation-plan.md#m38-keep-retries-on-the-original-destination),
the native journal binds pending work and upstream observations to the
configured destination. A legacy journal can need offline binding even
when its queue is empty. Stop writers and preserve both data and cache
directories before upgrading. Never downgrade in place.

On a lost reply, recovery checks the local version and observes the
original destination. For a replacement it compares ETag, effective
content type, metadata and any requested checksum. For a delete it checks
for absence. If the requested state cannot be confirmed, a content ETag
alone cannot safely authorize a second replacement or deletion. Inspect
the local object, `/_stow/inspect` and the original destination before
intervening. The [outbox guide](../docs/guides/outbox.md) describes
operator permissions.

### Publishing one local revision

[M39](../docs/development/storage-foundation-plan.md#m39-publish-one-selected-offline-revision)
adds opt-in create-only publication to the native run-through listener.
Save offline, then select the current generation **online** so the server
can verify remote absence. Wait for durable selection or resolve a missing
reply by the original request ID. Keep later edits local. Send the retained
revision explicitly. A conflicting remote object remains untouched.

Selection can put a complete copy of the object and its metadata in
`<cache-dir>/outbox.json`. Protect the cache directory and its backups
as carefully as the working store. Keep your own copy if you need the
revision beyond the 24-hour selection window. Expiry stops new sends
and reads of the selection. Files and backups can still contain the data.

First selection moves the journal to schema 6. Keep a stopped backup of
the data and cache directories with their executable before opting in.
The previous executable cannot reopen that journal. Schema 6 also requires
the original directory identities. Copying both directories to a new
location cannot restore a run-through session, even after delivery.
Keep independent copies of later edits you need for recovery. See the
[signed workflow](../docs/development/blood-offline-sync.md#before-opting-in).

### Checking a revision offline

Keep the `x-stow-revision` from the local save. A signed
[revision status check](../docs/development/storage-foundation-plan.md#m40-check-one-revision-from-the-application)
with that identifier checks the working copy. Include the publication ID
and destination digest to check a retained copy and its receipt as well.

For example, after publishing B and continuing to edit C, the receipt can
confirm B's delivery even though only C is still readable. Checking C shows
whether C committed and can be opened locally. Its delivery remains unknown
without its own evidence. Status never attempts delivery or reserves bytes
for a later read.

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

The workspace pins Blood 0.0.26 for all targets, including Intel macOS
(cross-compile on Apple Silicon with `BLOOD_TARGET=x86_64-apple-darwin`).
The application pins `http`, `tls` and `tar`; `package.lock` also fixes
`schedule`, `tls.io` and HTTP's transitive `html` dependency. Both executable
entry points live in the application package so each can provide its own
host services. Linux builds use
`BLOOD_CPU=generic` to avoid requiring optional processor features and
`BLOOD_NO_RELR=1` to keep the glibc minimum at 2.34. The wheel builder
checks the binary's required symbols and loader features with `readelf`.

## Client interfaces

- The TypeScript and Python clients run the standalone Blood binary.
- `blood/wasm` is the Blood WASM runtime used by the Node and browser hosts.
  It exports the JSON v1 and binary v2 request protocol and the host-backed
  storage bridge through `stow_open`, `stow_dispatch` and `stow_open_host`.
  The JavaScript loaders in `packages/stow-s3/src/wasm-runtime.ts` instantiate it
  with Web-standard imports and JSPI for asynchronous host calls. No Go code is
  compiled to WASM.

The filesystem kind persists one versioned snapshot atomically
(`state.json`), so a crash never exposes a partial object or save entry; the
trade-off is that every mutation rewrites the snapshot.
