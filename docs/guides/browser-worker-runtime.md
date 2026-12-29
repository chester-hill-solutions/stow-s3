# Binary and worker runtime

The v2 bridge sends JSON metadata and optional `Uint8Array` bytes separately.
Its response is `{ metadata: string, data?: Uint8Array }`. The metadata keeps
v1 results and errors. Binary calls skip base64 encoding, but bytes still cross
the WASM memory boundary. The v1 JSON/base64 bridge remains available.

**Version scope:** The limits below apply to the SDK built from this checkout.
Check your SDK version before relying on them. The published 0.4.4 package
predates these changes, and the [RC5 native download](../releases/v0.5.0-rc.5.md)
does not update your JavaScript client.

`EmbeddedStow` automatically chooses binary calls when the host provides
`callBinary`. Its methods remain synchronous. `AsyncEmbeddedStow` uses the same
response validation over an asynchronous binary host.

```ts
import { AsyncEmbeddedStow } from "@chester-hill-solutions/stow-s3/worker";
import { loadBrowserWasmHost } from "@chester-hill-solutions/stow-s3/browser-wasm";

const host = loadBrowserWasmHost({
  maxInFlight: 4,
  maxInFlightBytes: 64 * 1024 * 1024,
  maxResponseBytes: 64 * 1024 * 1024,
});
try {
  const runtime = await AsyncEmbeddedStow.open(host);
  try {
    await runtime.createBucket("assets");
    const bytes = new Uint8Array([0, 128, 255]);
    await runtime.putObject("assets", "example.bin", bytes);
    const object = await runtime.getObject("assets", "example.bin");
  } finally {
    await runtime.close();
  }
} finally {
  host.close();
}
```

This single-use example terminates the worker even if the runtime refuses
to close. To retry a refused close, keep the host alive until the runtime
closes or you deliberately choose termination and recovery.

The default worker hosts a memory runtime. `loadBrowserWasmBridge()` instead
loads Blood WASM in the current realm, allowing a custom worker module to instantiate
its own storage adapter. `loadBrowserWasmHost({ workerUrl })` connects to such a
module. `serveEmbeddedWorker(endpoint, ready)` accepts a Promise for an async
binary host. Admission limits apply during initialization. Dispatch waits
for the host to be ready. Blood and the persistence adapter govern the
order of operations. Storage functions
must run in that worker; functions cannot be passed through `postMessage`.

The client snapshots only the visible input bytes after admission by default.
To give the worker ownership instead, pass the transfer option as the
**fifth** argument:
`await runtime.putObject(bucket, key, bytes, {}, { transfer: true })`.
On dispatch, the entire `ArrayBuffer` detaches, including any other views
onto it. The input must span an ordinary `ArrayBuffer`. Partial views and
shared buffers fail with `invalid_transfer`. Keep a queued transfer attached
and unchanged until dispatch. Cancelling before dispatch leaves it attached.
The server copies reply subviews and shared buffers into independent
buffers before transfer. A custom host should return disposable reply
buffers: sending a full buffer can detach it.

## Sizing requests and replies

Each endpoint defaults to four ordinary calls (`maxInFlight`) and 64 MiB
**across their requests** (`maxInFlightBytes`). Count the UTF-8 bytes of the
JSON metadata plus the visible bytes of each input. `maxResponseBytes`
defaults to 64 MiB **per binary reply**, including metadata. An object of
exactly 64 MiB needs a range or stream at these defaults.

**Diagnostics have a separate allowance.** Before posting and again on
receipt, the SDK limits a failure message to 4,096 UTF-8 bytes, stopping at
a character boundary. A missing, empty or oversized transport code becomes
`worker_error`. Codes over 128 UTF-8 bytes are never truncated. Handle errors by code; the message may be incomplete.

The Worker checks the original size of a binary reply before shortening
an embedded error. An oversized result with data fails with `payload_limit`.
A small, data-free v2 error can instead cross as a bounded `stow-error`,
even if `maxResponseBytes` is too small for the JSON. This exception requires
string code and message fields and at most 32,768 UTF-16 code units of input
metadata. An oversized consumed-close reply still reports `payload_limit`;
the matching handle travels separately so the client can retire it.

All three limits must be positive safe integers. The browser loader configures
the client. The built-in worker keeps its server defaults. Configure both
ends of a custom worker. Each endpoint has its own budget.

The client checks capacity before copying or transferring bytes. A full
client rejects with `backpressure`; a full server reports `worker_error`.
A binary reply over the lower of the two limits usually fails with
`payload_limit`. If the worker acquired a stream and rollback fails, you
may see the cleanup error instead. The built-in Blood worker checks
metadata and length before copying a GET or range body. A persistent
read may open a pin first.
Only registered Blood handlers receive the early limit and cancellation
signal. A custom bridge may build a full reply before the worker checks it.

Aborting rejects the worker call promptly. A sent call keeps its slot until
the terminal reply, including any rollback if a stream opened during
cancellation. Stream methods may wait for cleanup. A host read can stop
between windows. An active storage operation may finish, and a started
write may commit. Check the stored result before retrying.

The client allows 32 pending cleanup calls, including the one in flight.
The server admits one at a time. This separate allowance covers stream
abort, reader close, observation release and runtime close with up to 4 KiB
of metadata and no payload. A full cleanup queue can reject a release.
Close individual runtimes first. Closing the browser host rejects pending
calls and terminates the worker.

`cancellableAcquisitions` means the worker attempts to undo a grant the
client declined or could not receive. Cleanup can fail. For a new runtime
or a save observation, the worker tries once. An unseen handle may then
need bridge shutdown. For a stream grant, the worker retries a failed
release once immediately. If that fails, a later stream open on the same
handle retries the pending release.

## Persistent worker ownership

The streaming IndexedDB worker requires Web Locks. Opening a namespace without
them fails with `persistence_unsupported`. A competing tab or worker receives
`already_open`. Close the first runtime before reopening the same namespace.
The [whole-object persistence profile](browser-persistence.md) has different
fallback rules.

See [the persistent worker example](browser-project-storage.md#shared-blood-runtime-in-a-persistent-worker)
for opening IndexedDB, creating the first bucket, streaming and shutdown.

Streams carry up to 256 KiB of payload per message, plus metadata. Chunks
do not shrink to fit smaller worker limits. Declare the exact byte count up
front. Supply bounded chunks and keep each unchanged until consumed. The
SDK awaits each write and leaves the source buffer usable. It tries to abort
a stage on source failure or cancellation. A lost commit reply can still
mean the write succeeded.

Budget for the full write in WASM. Blood retains the payload to compute the
ETag at commit, even with IndexedDB storage. Two checks apply:

- The logical object quota accounts for growth. Replacing a 4 MiB object
  with another 4 MiB object adds no logical bytes.
- The SDK's memory and host-backed WASM bridges also reserve the **full
  declared size** of every open stream writer on that handle. Their sum
  must fit `runtime.capabilities().maxBytes`. With an 8 MiB grant, two such
  replacements use the entire staging allowance. A third fails with
  `quota_exceeded` before the SDK pulls its source, even if `usage()` is low.

Read the grant after opening. Requesting `maxBytes: 0` selects the bundled
runtime's 64 MiB default. A missing, zero or unsafe grant in an open receipt
also gives the bridge a 64 MiB staging fallback. A larger valid grant raises
the ceiling, so choose one you can afford alongside copies, readers and cache.
Handles have independent reservations, even on one bridge.

The bundled module reports writer retirement through `stow_dispatch_v1`.
The bridge releases only that writer's reservation. A raw memory commit
shorter than its declaration stays charged until explicit abort or reset.
Unconfirmed persistent stages keep their separate host charge. Older modules
use the compatibility path. Cancellation alone proves neither release nor
rollback. Check the outcome before retrying a write.

A memory reader holds a copy of the selected object. A host reader holds a
pin and requests windows as the consumer advances.

Readers and writers share up to 16 WASM stream slots per runtime. A
persistent host can set a lower `maxStreams` limit. When a writer abort
is refused with `backpressure`, the SDK defers it until a later stream
open on the same handle. Other abort failures can surface alongside the
original error. WASM separately retries host cleanup for consumed streams.
These retries never repeat a write. Repeated refusals can keep slots or
stages occupied indefinitely. Stop submitting work and resolve the queue
or storage failure if this persists.

Replacing an object leaves an open reader’s bytes intact. Iteration closes
the reader on completion, error or early exit. A paused reader keeps its
slot and any pin. Close it explicitly if you stop pulling or never start.
If `reader.close()` fails, retry it explicitly. The runtime checks the open
handle and stream token. Enforce application access policy separately.

The persistent worker supports storage maintenance when `capabilities().hostMaintenance === true`.
Memory and custom hosts return `unsupported_backend` unless they implement that capability.
Restrict these namespace administration operations to trusted callers.

```ts
const recovery = await runtime.inspectRecovery();
// Show recovery.stages and recovery.protections without loading object payloads.
await runtime.discardAbandonedStage(abandonedStageId);
const usage = await runtime.collectGarbage();
```

Forced worker termination can leave unpublished staged chunks protected on disk.
After reopening the namespace, inspect recovery metadata and explicitly choose
an abandoned stage to discard. Discarding an active write's stage fails with
`stage_active`. Releasing an abandoned stage does not publish a partial object.
Collection then removes unreachable records and chunks, preserving published
heads, retained revisions, active streams, and durable protections. It clears
the worker's content cache and returns physical storage accounting. Inspection
and collection read metadata; they do not materialize object payloads. Closing
the runtime disables maintenance along with its object operations.

`getObject` remains a complete-object convenience operation and is subject to
the response limit. `getObjectRange(bucket, key, { offset, length })` reads at
most 256 KiB per call. It returns the object's metadata with the requested bytes;
`size` describes the entire object. A range bounds read memory, but separate range calls can read different versions during concurrent replacement. Callers must coordinate their selected revision.

## Custom hosts and shutdown

The Node host exposes `callBinaryAsync` and `openHost`. Host-backed handles must
use asynchronous dispatch because persistence may await JavaScript promises;
synchronous dispatch rejects those handles.
Asynchronous host calls require WebAssembly JSPI (`WebAssembly.Suspending`
and `WebAssembly.promising`). Check the target runtime for both APIs.
Memory runtimes still dispatch synchronously without JSPI.

**Direct asynchronous calls.** `callBinaryAsync` borrows a fixed view until
its promise settles. Keep the bytes unchanged and the buffer attached and
the same size. A small view can retain a much larger backing buffer. Make
an independent copy if you need to reuse the original sooner.

`callBinaryAsync` and `openHost` share a serial queue per WASM bridge across
handles. It admits 256 ordinary calls and 64 MiB of active and queued
requests, counting UTF-8 metadata plus visible input bytes. Even calls
without data use a slot. The same small cleanup operations described above
have 32 separate slots (128 KiB total). On saturation, inspect the raw
reply's `error.code` in the JSON metadata for `backpressure`.

An idle ordinary queue can admit one larger v2 `putObject` or `saveObject`
for a live handle if the body fits its grant and metadata fits 1 MiB. For
example, a 65 MiB put can enter an idle bridge with a 128 MiB grant.
This exception does not raise Worker limits, apply to stream chunks or
guarantee that storage will accept the write.

**Direct content writes.** `ContentObjectHost.call` snapshots a live token's
`writePut` input at submission. The maximum is 256 KiB per chunk;
oversized chunks return `invalid_request`. Hosts, `ContentStore` wrappers
and writer sessions using the same adapter object in one SDK instance share
4 MiB and 256 active or queued write snapshots. Sixteen full chunks exhaust
the byte allowance. Empty writes still use a slot. A full queue returns
`backpressure` before copying. Check `ok` in each reply before advancing
the offset.

The endpoint separately charges staged writes across its tokens, by chunk,
against 64 MiB by default or the writer's negotiated limit. Exceeding it
returns `quota_exceeded`. A failed chunk can already have pinned data, so
its charge can survive even when the logical offset did not advance. Abort
the upload and confirm cleanup before reusing that capacity.

Direct Node and browser bridges take `openHost(metadata, store)`, where
`metadata` is JSON with `version: 2`, `op: "open"` and optional `options`.
The persistent Worker translates its own `openHost` operation to this request.
The bridge acquires ownership before WASM reads the catalogue. Neither
`persistent` nor `conditionalWrites` advertises simultaneous writer support.

For a writable host, implement `acquireWriter()` on the bridge passed to
`openHost`. The backing store must exclude other writers to the same content
head, including direct calls and other bridge instances. Pin one catalogue
revision for the entire open. The returned writer can supply a dedicated
`session` endpoint and an `opened(maxBytes?)` callback to switch to live
reads. A zero-argument implementation still works. If you wrap a writer,
forward the argument with `opened: limit => writer.opened?.(limit)`.
Dropping it leaves a dedicated content endpoint at its 64 MiB default,
which can differ from the runtime grant.
Keep stages and read pins private to that session. Implement `drain()` to
clean them up on bridge shutdown and `release()` to relinquish ownership,
including after a failed open. A missing ownership mechanism fails with
`persistence_unsupported`. A per-key conditional put cannot enforce a quota
shared across keys.

With `ContentObjectHost`, implement the adapter's synchronous
`acquireWriter(head)` to return a fresh symbol token and a synchronous
`release()`. In the transaction that advances the head, compare the current
generation and the live token with `expectedGeneration` and `writer`.
Accept an omitted token only while the head has no owner. Reject stale tokens
even after release. The default head is `embedded-object-catalog`; separate
heads have independent logical quotas. IndexedDB additionally locks the
whole database/namespace pair across cooperating contexts, including tabs.
The in-memory adapter used in tests shares ownership only inside its fixture.
Custom bridges must enforce exclusion themselves: the JS bridge can validate
the grant's shape, but cannot verify another process honours it. Raw storage
writes outside the adapter are outside this guarantee.

**If you acquire a `ContentObjectHost` writer yourself**, use the returned
`session` for its calls. Call `opened(maxBytes)` once after a successful open
with the granted byte limit to switch from the pinned catalogue to live reads. The WASM bridge handles this
lifecycle for writers it acquires.

To shut down a writer you own:

1. Stop submitting calls. Await and check the replies for work that must
   succeed. Calling `drain()` retires queued calls immediately.
2. Await `writer.drain()`. It waits for active work on that session and
   cleans up its unfinished uploads and read pins. If cleanup fails, keep
   the lease, resolve the storage error and retry `drain()`. An adapter
   callback must never await a drain that is waiting for that same callback.
3. After a successful drain, call `writer.release()` to hand back the lease.
   Releasing early can leave an active call holding a pin or stage.

Closing the parent host prevents new grants. A writer already granted has
its own lifetime. Keep the adapter available until pending acquisitions
and cleanup settle. `hasWriter` reports an installed session; it can be
false while an acquisition still holds the adapter token.

Close individual runtimes first. A refused close leaves the handle and its
lease in place. Once the runtime consumes a close, the handle is gone even
if host cleanup reports an error. On the direct WASM bridge, await
`close()` to stop admission and drain accepted calls without closing the
caller-owned store. `exit()` initiates that drain and returns immediately.

If storage refuses cleanup, a stage or read pin can survive even after
the writer lease is released. Treat the close error as a recovery signal.
A successful IndexedDB namespace reopen clears handle pins. Inspect the
remaining stages and discard only those you know are abandoned before
collecting garbage.

A caller timeout does not cancel storage or release the writer. If an
adapter stalls, it must settle or cancel its own I/O before another writer
can safely take over.
