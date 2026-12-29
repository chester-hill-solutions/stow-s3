# Browser project storage

`BrowserProject` stores documents and assets as atomic multi-file revisions.
A revision records the project's file manifest. Revisions share immutable content chunks.
Payloads load when needed.
Sync uploads content before publishing the project manifest.
Your application controls rendering, document formats and collaboration.

The npm package provides:

- `/project`: content storage, revisions and file-history migration;
- `/worker`: asynchronous object operations and bounded streams;
- `/browser-wasm`: memory and persistent WASM worker loaders.

**Version scope:** The limits below apply to the SDK built from this checkout.
Check your SDK version before relying on them. The published 0.4.4 package
predates these changes, and the [RC5 native download](../releases/v0.5.0-rc.5.md)
does not update your JavaScript client.

## A project with reusable assets

```ts
import {
  BrowserProject, ContentStore, IndexedDbContentAdapter,
} from "@chester-hill-solutions/stow-s3/project";

const persistence = new IndexedDbContentAdapter({
  databaseName: "design-projects",
  quotaBytes: 2 * 1024 ** 3,
});
await persistence.open("my-project");
const content = new ContentStore(persistence, { cacheBytes: 8 * 1024 ** 2 });
const project = await BrowserProject.open(content, {
  projectId: "poster",
  maxVersions: 101,
});

await project.commit([
  { type: "put", key: "document.json", data: new TextEncoder().encode(JSON.stringify({ layers: [] })) },
  { type: "put", key: "assets/photo.bin", data: photoChunks }, // AsyncIterable<Uint8Array>
], { label: "Imported photo" });

// Only this document is processed; the photo remains a content reference.
await project.commit([
  { type: "put", key: "document.json", data: editedDocument },
], { label: "Moved layer" });
await project.undo();
await project.redo();

for await (const chunk of project.stream("assets/photo.bin")) {
  await consume(chunk);
}
await project.close();
content.clearCache();
await persistence.close();
```

The application supplies `photoChunks`, `editedDocument` and `consume`.
This single-use example shows cleanup after successful operations.
In an application, close the project even if an operation fails. If
`project.close()` cannot release a read pin, keep the adapter open and
retry the close before shutting down persistence.
Run the project API in an application worker to keep metadata work off the UI thread.
The WASM worker loader below runs the shared object runtime in a dedicated worker.

Opening, listing and history inspection read metadata without loading payloads.
Commits return status receipts, not saved bytes.
`read()` and `readRange()` allocate returned bytes and default to a 16 MiB limit.
Use `stream()` for larger files. The payload cache defaults to 64 MiB;
set a separate cache limit or disable it.

`replaceRange` replaces bytes at an offset without changing file length.
It reads, hashes and stages only overlapping chunks.
The application implements insertions and format-specific edits.
Use an atomic multi-file commit for related layers, tiles or assets.

## Sizing a commit

`commit()` admits up to **64 MiB of buffered changes and 256 slots** across
active and queued commits. Projects using the same adapter object share
these counters, even through different `ContentStore` wrappers. Ordering
is narrower: the same store object and head share a queue. Separate adapter
objects or independently loaded SDK copies do not share these counters.

Each batch costs one slot per started group of 256 changes, at least one.
Deletes and streamed puts count as changes. A 257-change batch needs two
slots; 65,536 changes occupy all 256. The SDK counts every `Uint8Array`
in `put` and `replaceRange`, including repeated views, before copying any
payload. Passing the same 40 MiB array twice fails with `backpressure` even
on an idle queue. Reducing cache size or increasing disk quota won't help.

A queued abort releases the captured bytes immediately. The slot charge
and rejection can wait until that queue entry runs. Active work holds its
charge until settlement. If cancellation races publication, check project
status before resubmitting.

For a large `put`, supply an async iterable like `photoChunks` above. The
project retains the source until use. Yield bounded chunks and leave each
unchanged until the next pull or the end of iteration. Project input does
not have the Worker's 256 KiB message limit.

### Direct staging and IndexedDB

The following limits apply independently of project admission. Both include
active work, charge one slot even for empty inputs and reject saturation
with `BrowserPersistenceError` code `quota_exceeded`.

| Operation | Ordinary allowance | One operation on an idle queue |
| --- | --- | --- |
| `ContentStore.stage()` across stores sharing an adapter object | 64 MiB, 256 slots | Up to the larger of 64 MiB and `chunkBytes` |
| `IndexedDbContentAdapter.stageChunk()` per adapter instance | 64 MiB, 256 slots | A larger chunk can fit up to `quotaBytes`; every chunk must fit that quota |

`stage()` snapshots a supplied byte array after admission. For an iterable
it reserves one rechunking buffer (`chunkBytes`, default 1 MiB) before
pulling. The producer's own buffers and total stream length are outside
that byte count. The adapter checks physical storage separately.

A failed direct stage with an automatically assigned ID attempts to release
its chunks. If you supply `stageId`, you own cleanup even on failure.
Release abandoned stages before collection. A failed project commit
attempts its own release; inspect both errors if cleanup also fails.

## Shared Blood runtime in a persistent worker

```ts
import { AsyncEmbeddedStow } from "@chester-hill-solutions/stow-s3/worker";
import { loadBrowserPersistentWasmHost } from "@chester-hill-solutions/stow-s3/browser-wasm";

const host = loadBrowserPersistentWasmHost({ maxInFlightBytes: 1024 ** 2 });
try {
  const runtime = await AsyncEmbeddedStow.openPersistent(host, {
    namespace: "tool-assets",
    databaseName: "tool-storage",
    maxBytes: 1024 ** 3,
    physicalQuotaBytes: 2 * 1024 ** 3,
    cacheBytes: 8 * 1024 ** 2,
  });
  try {
    // Create the bucket once, on a fresh store.
    await runtime.createBucket("assets");
    await runtime.putObjectStream("assets", "photo", photoChunks, { size: photoSize });
    const reader = await runtime.getObjectStream("assets", "photo");
    try {
      for await (const chunk of reader.chunks) await consume(chunk);
    } finally {
      await reader.close();
    }
  } finally {
    await runtime.close();
  }
} finally {
  host.close();
}
```

This single-use example terminates the worker in `finally`, including
when runtime close is refused. To retry a refused close, keep the host
alive until the runtime closes or you deliberately choose termination
and recovery.

This profile reports `backend: "host"`.
Blood checks the open handle, stream token, logical quotas and write conditions.
Enforce your application's access policy separately.
Opening loads object metadata, without copying all payloads into a second memory store.
Reads pin immutable content until the reader finishes.
Streamed writes reserve logical growth and stage chunks in host storage.
Each handle also reserves the full declared sizes of simultaneous uploads,
including replacements. In this example two 600 MiB writers exceed the
1 GiB grant even with 2 GiB of physical quota. The second open fails with
`quota_exceeded` before pulling its source. Wait for a confirmed commit
or abort before counting that capacity as available again.
Declare the exact stream size. Short or oversized streams cannot publish.

Stream messages carry up to 256 KiB of payload plus metadata. Chunks do
not shrink to fit smaller worker limits. Ordinary calls preserve input
buffers. Explicitly transferred `ArrayBuffer`s detach on dispatch.

Complete-object methods allocate their result. Streamed writes still hold
the full payload in WASM for the ETag. Limit concurrent writes and allow
for copies across the WASM boundary. Cancellation can skip queued work or
abort staged streams. A started mutation may commit before the caller
receives an error. See [worker limits and cleanup](browser-worker-runtime.md#sizing-requests-and-replies).
Host-store reset is unsupported. Individual objects can be deleted.

## Local commits, retention and recovery

A save stages new content and references unchanged chunks. It publishes
the file manifest and history state atomically.
A failed save preserves the previous head.
Undo/redo selects retained revisions. Saving after undo removes the redo branch.

`maxVersions` limits retained revision count.
Namespace quotas include unique content, revision descriptors and head/pin records.
Browser database overhead and disk quotas are separate limits.
Cache limits exclude caller buffers, full-file results, Blood runtime memory and metadata records.
Immutable records are limited to 1 MiB, including references.

`collect()` removes content without references from heads, retained revisions, active reads, stages or durable protections.
It stores reachability marks in IndexedDB and processes one revision descriptor at a time.
Marking and removal share a transaction. Quota or abort failures preserve prior records and usage.
Collection does not load all payloads or history into memory.

Both `read()` and `readRange()` pin the selected revision until the bytes
have been copied, even when another project wrapper prunes its history.
Streams keep the pin until completion, early exit, abort or project close.
Concurrent closes share the same result. Retry `project.close()` if
releasing a pin fails. If IndexedDB initialization and lock release both
fail, the opening error is the cause of an `AggregateError`; closing the
adapter reports the release failure.
The next exclusive opener clears protections from dead handles; durable protections remain.
Inspect recovery with `listStages()` and `listProtections()`.
Release abandoned stage IDs explicitly before collection. Stow does not resume or publish them automatically.

The persistent worker provides `inspectRecovery()`, `discardAbandonedStage(stageId)` and `collectGarbage()`.
It rejects attempts to discard an active upload's stage.
After forced termination, reopen, inspect stages, release selected abandoned stages, then collect.
See [worker recovery](browser-worker-runtime.md).

This profile requires Web Locks. Opening fails if they are unavailable.
Unknown persistence formats also fail.

## Explicit project sync

Pass `ObjectSyncRemote` and `remoteBucket` to `BrowserProject.open`.
`S3ObjectSyncRemote` implements the S3 transport.
`sync()` uploads missing content to `stow-projects/<project-id>/chunks/<sha256>`.
It then writes `manifest.json`, conditional on the confirmed ETag or expected absence.

To reuse a remote chunk without downloading it, Stow checks its provider-verified full-object SHA-256 checksum and length.
Without that checksum, Stow downloads and hashes it.
User metadata alone cannot prove content identity.
S3 uploads request a provider-verified SHA-256 checksum.

Before network requests, Stow persists the attempt and revision.
It resolves lost replies using the receipt, exact manifest bytes and metadata.
Editing can continue during upload. Confirming an older revision leaves later edits pending.
Conflicts preserve local history.

Your application manages remote chunk collection; Stow does not automatically delete cloud data.
Keep the project's remote endpoint and account configuration stable.
Project manifests use a separate remote format. Single-file S3 sync still uploads complete files.
The application handles collaborative merge.

## Migration from browser file history

`migrateFileHistory(source, key, project)` copies one file's retained stages into a dedicated project.
It preserves bytes, content type, metadata, labels and selected cursor.
Persisted migration tokens make interrupted retries idempotent.
The destination must retain all source stages.
Migration rejects a changed source or an unrelated target.

Migration preserves the source and its cursor.
Resolve an uncertain source sync through the original file-history API before migrating.
Reading the legacy stages temporarily incurs that profile's full-replay memory cost.

<!-- repo-only:start -->
## Qualification

[The recorded Chromium workload](../benchmarks/browser-project-2026-10-12.json) stages 1 GiB of deterministic incompressible assets, retains an initial revision plus 100 document edits, reopens and reads a small asset range:

- 100 document edits stage 1,192 additional payload bytes.
- Retained content and revision descriptors account for 1,093,367,162 bytes, about 1.8% above the original asset size.
- After closing and reopening the project and adapter, opening and listing read zero payload chunks.
- A four-byte range reads one 1 MiB chunk; the cache holds 1 MiB under an 8 MiB configured limit.
- Reopening took about 6.8 ms on the measured host; timings are environment observations, not API promises.
- The supported main-thread long-task observer recorded zero long tasks during the storage workload. This excludes an application's rendering work.

The persistent Chromium profile stored approximately 1.01 GiB in IndexedDB. An ephemeral Chromium context hit the browser's own quota with this incompressible dataset. The benchmark exercises the JavaScript project facade without instantiating WASM. Its Chrome heap sample is coarse JavaScript-only evidence and excludes native allocations; it is not a total-memory measurement. Separate real-worker tests verify the persistent Blood runtime and bounded streams.

Run the normal browser suite with `npm run test:browser`. Run the opt-in large workload with `STOW_LARGE_PROJECT=1 npm run test:browser` (temporary persistent Chromium profile). The large workload is intentionally excluded from ordinary CI timing gates. See [the execution record](../design/browser-project-plan.md) and [worker details](browser-worker-runtime.md).
<!-- repo-only:end -->
