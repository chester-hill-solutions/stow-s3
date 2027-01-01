# @chester-hill-solutions/stow-s3

TypeScript APIs for native S3 sessions, workspaces and embedded browser storage.

**Version scope:** This README documents the v0.5.1 stable package and the
matching native carrier. The package and carrier are versioned together;
installing a native server separately does not change an already installed SDK.

## Install

Install the v0.5.1 public npm package:

```sh
npm install @chester-hill-solutions/stow-s3@0.5.1
```

The package installs a matching native carrier with MCP workspace resources,
managed saves, and checkpoint reads.

Node.js 20 or newer is required. Linux (glibc 2.34+) and macOS 15+ on x64 or ARM64 receive their native carrier automatically.
The native server and embedded WebAssembly runtime use Blood. The npm package needs no compiler or `STOW_BIN` override.
Embedded and browser APIs use the included WASM assets.
Remove any old scope override to `npm.pkg.github.com`; this package is published on npmjs.

Standalone binaries and checksums are available on [GitHub Releases](https://github.com/chester-hill-solutions/stow-s3/releases/tag/v0.5.1).
Use WSL on Windows.

For local development, build a source checkout:

```sh
git clone https://github.com/chester-hill-solutions/stow-s3
cd stow-s3
git checkout v0.5.1
make blood-pkg-fetch
make build build-wasm
bun install --cwd packages/stow-s3 --ignore-scripts --omit=optional
bun run --cwd packages/stow-s3 build
export STOW_BIN="$PWD/bin/stow-s3"
```

Use `STOW_BIN` to select the source-built native binary during development.
<!-- repo-only:start -->
See the [npm publication record](../../docs/development/npm-publishing.md) for release verification.
<!-- repo-only:end -->

## Usage

```ts
import { Stow } from "@chester-hill-solutions/stow-s3";

const bucket = await Stow.start({
  dataDir: ".dev-bucket",
  buckets: ["uploads"],
  port: 0,
  backend: "filesystem",
});

process.env.S3_ENDPOINT = bucket.endpoint;
process.env.S3_ACCESS_KEY_ID = bucket.accessKeyId;
process.env.S3_SECRET_ACCESS_KEY = bucket.secretAccessKey;

await bucket.stop();
```

`Stow.start()` owns its child process. Call `stop()` when finished.
Use `backend: "memory"` for temporary storage.
To connect to an existing endpoint, call `Stow.connect({ endpoint, accessKeyId, secretAccessKey, region })`.
Use its `client`, then call `disconnect()` to destroy the SDK client.
Embedded WASM APIs use separate entry points.

Both connection helpers also accept an optional `sessionToken` or credential `provider` for temporary AWS credentials. Run-through starts can set `cacheMaxBytes`, `cacheMaxObjects`, and `cacheTtlSeconds`; the CLI also reads `STOW_CACHE_MAX_BYTES`, `STOW_CACHE_MAX_OBJECTS`, and `STOW_CACHE_TTL`. Live mirror writes require the filesystem backend and a durable coordinated outbox; file-backed workers use expiring claims to coordinate separate processes, while the package never treats an in-memory outbox as durable.

### Embedded host profile

`EmbeddedStow` is a host-neutral typed wrapper for the memory-only WASM bridge. The host loads the `js/wasm` artifact and provides a synchronous `call(request)` method; the wrapper handles object bytes, metadata, capabilities, quotas, reset, and close:

```ts
import { EmbeddedStow } from "@chester-hill-solutions/stow-s3/embedded";

const embedded = EmbeddedStow.open(wasmHost, { maxBytes: 10_000_000 });
embedded.createBucket("assets");
embedded.putObject("assets", "hello.txt", new TextEncoder().encode("hello"));
const object = embedded.getObject("assets", "hello.txt");
embedded.putObject("assets", "hello.txt", new TextEncoder().encode("edited"), {
  ifMatch: object.etag,
});
embedded.close();
```

Conditional writes can use `ifMatch: object.etag` to refuse a stale content save or
`ifNoneMatch: "*"` to create only when absent. A refused condition throws
`EmbeddedStowError` with code `precondition_failed` and preserves the stored object.
Omitted/empty conditions keep unconditional behavior. These are content-ETag checks,
not checks of metadata, complete revision history or the inputs used to produce data.
The bridge advertises `capabilities().conditionalWrites`; conditional requests to an
older host without this capability refuse with `conditional_write_unsupported`.

The Node package includes the tested WASM asset and a ready-made host loader:

```ts
import { EmbeddedStow } from "@chester-hill-solutions/stow-s3/embedded";
import { loadNodeWasmHost } from "@chester-hill-solutions/stow-s3/node-wasm";

const host = await loadNodeWasmHost();
const embedded = EmbeddedStow.open(host, { maxBytes: 10_000_000 });
// use embedded...
embedded.close();
await host.close();
```

Listings are cursor-based as well:

```ts
let page = embedded.listObjects("assets", { limit: 100 });
const objects = [];
for (;;) {
  objects.push(...page.objects);
  if (!page.truncated) break;
  page = embedded.listObjects("assets", { limit: 100, cursor: page.nextCursor });
}
```

Run `make test-wasm` or `make test-node` to rebuild the packaged asset. Custom hosts may still provide their own synchronous `call(request)` implementation.

### Scoped sessions

By default, `withStow` starts a memory-backed loopback S3 server with a
generated bucket and credentials. It runs cleanup even if the callback throws.

```ts
import { GetObjectCommand, PutObjectCommand } from "@aws-sdk/client-s3";
import { withStow } from "@chester-hill-solutions/stow-s3";

const body = JSON.stringify({ ready: true });
const json = await withStow(async (session) => {
  await session.s3.send(
    new PutObjectCommand({ Bucket: session.bucket, Key: "input.json", Body: body }),
  );
  const input = await session.s3.send(
    new GetObjectCommand({ Bucket: session.bucket, Key: "input.json" }),
  );
  if (!input.Body) throw new Error("Missing input body");
  return input.Body.transformToString();
});
```

- Source checkouts use `STOW_BIN`. A platform package can supply the binary in a published distribution.
<!-- repo-only:start -->
  See the [release checkpoint](../../docs/history/releases/release-verification-2026-10-14.md) before using registry installation.
<!-- repo-only:end -->
- `STOW_*`, `S3_*`, and `AWS_*` are stripped from the child environment, so
  ambient cloud configuration cannot turn a local session into a run-through one.
- Defaults are 16 MiB and 1,000 objects. Override with `maxBytes` and `maxObjects`.
- `dataDir` keeps the session's storage in a directory you name instead of a
  temporary one. A supplied directory selects the filesystem backend, so objects
  persist there and survive `close()`; a session with no `dataDir` is
  memory-backed and disposable.

<!-- repo-only:start -->
See the [session measurements](../../docs/benchmarks/session-baseline.md) for the default budget.
<!-- repo-only:end -->

- `capabilities()` reports what the server is actually enforcing, parsed from the
  versioned readiness message. A limit of `0` means the server reported no limit.
- `handoff()` returns a fresh five-key environment mapping for a child process. It
  never mutates the parent environment and includes nothing else.
- `openStow()` returns the session directly. Always `await session.close()`
  in `finally`. Closing is terminal; repeated calls return the same promise.
- `withStow()` closes after the callback settles. A callback failure is
  rethrown if cleanup succeeds. If the callback succeeds but cleanup fails,
  `withStow()` rejects with the cleanup error. If both fail, inspect
  `AggregateError.errors` for the callback and cleanup failures, in that order.
  The callback failure is also the aggregate's `cause`.

**Temporary storage in this checkout.** The SDK reads `dataDir` once.
Supplying a directory gives the session no authority to remove it, even on
failed startup. With no `dataDir`, the SDK creates an absolute temporary
directory and holds open descriptors for it and its parent. Cleanup needs
confirmed child shutdown or no child, unchanged directory identities and
an empty directory. It uses a single nonrecursive removal. Keep your own
files elsewhere.

If the platform cannot open directories without following symlinks, an
unnamed session fails to open. If pinning fails after creation, the
directory changes, a file remains or shutdown is
uncertain, inspect the error and any retained path. Verify ownership and
that the server has stopped before manual cleanup. The identity check and
removal are separate filesystem operations; use a trusted temporary parent
where other processes cannot swap directories during cleanup.

`timeoutMs` covers startup through bucket confirmation. An abort `signal`
cancels startup, including the initial bucket request and its confirmation.
It does not stop a running callback. For the
lower-level `Stow.start()`, an already-aborted signal rejects with
`cancelled` before checking the directory.

The TypeScript `resetOwnedData` option, deprecated `cleanSlate` alias and
direct `resetOwnedData()` helper in this checkout require an absent path.
They refuse existing stores, empty directories and links without deleting
anything. Choose a fresh path under a trusted parent. The check does not
reserve the name.

Older clients can recursively delete marked directories before the server
starts, even while another process holds the store lock. Upgrading only the
binary cannot protect those callers. Avoid reset flags with older clients.

### Ready-to-work agent workspaces

The `./workspace` entry point wraps the native `stow-s3 workspace` CLI. Prepare
from a task manifest, then launch the agent with the returned
`working_directory` as its cwd:

```ts
import { prepareWorkspace, checkpointWorkspace } from "@chester-hill-solutions/stow-s3/workspace";

const task = await prepareWorkspace("task.json");
// Start your agent process with cwd: String(task.working_directory).
const snapshot = await checkpointWorkspace({ id: String(task.workspace_id) });
```

Import `listWorkspaces` from the `./workspace` subpath. The wrapper also exports
resume, same-machine handoff, diff, restore, portable checkpoint export and
import helpers. Workspace commands limit stdout, stderr and the handoff
response document to 16 MiB each. An oversized response can arrive after the
CLI has changed state. Check the registry before retrying. These calls require
the package's platform binary or `STOW_BIN` when developing from a checkout.
See [`docs/contracts/task-manifest.md`](../../docs/contracts/task-manifest.md) for the schema,
archive rules, and the filesystem-isolation boundary. This is a persistent
workspace API; it is separate from the disposable S3 session APIs above.

### Browser persistence profile

The additive [`@chester-hill-solutions/stow-s3/browser`](../../docs/guides/browser-persistence.md) entry
point coordinates durable commits around the embedded memory profile. The
`openBrowserEmbeddedStow` wrapper replays the committed generation during async
open, serializes operations FIFO, and commits each mutation before its promise
resolves. `IndexedDbPersistenceAdapter` uses a manifest, bucket store, and
object store with direct `Uint8Array` values; it also enforces exclusive
namespace ownership:

```ts
import {
  IndexedDbPersistenceAdapter,
  openBrowserEmbeddedStow,
} from "@chester-hill-solutions/stow-s3/browser";

const persistence = new IndexedDbPersistenceAdapter({
  databaseName: "my-app-stow",
});
const embedded = await openBrowserEmbeddedStow(wasmHost, {
  namespace: "app-profile",
  persistence,
  maxBytes: 10_000_000,
});
try {
  await embedded.createBucket("assets"); // First use of a new namespace.
  await embedded.putObject("assets", "hello.txt", new TextEncoder().encode("hello"));
} finally {
  await embedded.close();
}
```

`reset()` clears the persisted generation and live memory state while retaining
ownership. `close()` is terminal, idempotent, drains accepted operations, and
retains data; it does not close the caller-supplied host. Unsupported formats,
stale generations, denied ownership, quota overflow, and closed profiles use
stable persistence error codes rather than falling back to memory-only state.

### Pending browser writes in this checkout

Budget for active and queued snapshots separately from stored data. A
zero-byte write still occupies a slot. Each batch uses one slot per group
of up to 256 entries, with a minimum of one. A repeated view counts each
time it appears. The SDK checks the combined payload before copying it.
Pass plain objects or objects with getters for the documented write fields.
The SDK reads each field once per entry, including inherited fields. Keep
input bytes stable until the call returns; getters should avoid changing
other entries during capture.

| API | Scope | Pending limit | Refusal code |
| --- | --- | --- | --- |
| `BrowserEmbeddedStow.putObject()` and `writeBatch()` | One open browser store | Runtime `maxBytes` (64 MiB default), 256 slots | `quota_exceeded` |
| `IndexedDbPersistenceAdapter.commit()` | One adapter instance | 64 MiB, 256 slots | `quota_exceeded` |
| `IndexedDbAdapter.put()` and `conditionalPut()` | One adapter instance | 64 MiB, 256 writes | `backpressure` |
| `BrowserFileHistory.save()` and `saveReceipt()` | All histories on one browser store object | 64 MiB, 256 saves | `backpressure` |

These checks apply independently. For example, increasing `maxBytes` does
not enlarge the IndexedDB commit allowance. A batch of 257 deletes uses
two slots even though it carries no object bytes. Wait for pending writes
to settle before retrying a full queue. For `quota_exceeded`, also check
the size of the operation and available storage. A single oversized batch
will still fail on an empty queue. Splitting it loses atomicity.

`BrowserFileHistory` layers retained file stages and explicit remote sync over
this profile. Undo/redo and pending sync receipts survive reopen; remote writes
use an expected ETag or expected absence, and conflicts retain local edits.
`S3ObjectSyncRemote` is available from the separate `./browser-s3` entry point.
See [the API and limits](../../docs/guides/browser-file-history.md), or run
`make browser-editor` from the repository root for the offline editor demo.

CLI equivalent:

```sh
stow serve --data-dir .dev-bucket --port 9000
```

## Binary resolution

1. Executable from the installed platform package
2. `STOW_BIN` environment variable
3. `bin/stow-s3` in a Stow source checkout
4. `stow-s3` on `PATH`

For a relocated source tree, omit the platform package and set `STOW_BIN`.
Sessions pass through an explicit `GOGC` and no longer supply a default.
The deprecated `SESSION_GOGC` constant in the startup module keeps its
original value of `"50"` for compatibility.

<!-- repo-only:start -->
## Development

```sh
cd packages/stow-s3
npm install
npm run build
npm test
```

The package test suite includes lifecycle and shared-corpus coverage. Run `make blood-pkg-fetch` before `make build`, then run `npm test` when working from the monorepo.
<!-- repo-only:end -->
## Large browser projects and persistent workers

`/project` exports `BrowserProject`, `ContentStore` and `IndexedDbContentAdapter`.
It supports shared chunks, atomic revisions, bounded range reads and conditional manifest sync.
`/worker` exports `AsyncEmbeddedStow`.
`/browser-wasm` provides `loadBrowserPersistentWasmHost` for durable host storage.
The persistent worker requires Web Locks and admits one open adapter per IndexedDB
database and namespace. Direct Node and browser WASM bridges require a host
that enforces one writer per catalogue head across all bridges. Simultaneous
writable handles to the same head are unsupported.

Project commits share a 64 MiB, 256-slot allowance across stores using the
same adapter object. Stream large inputs instead of queuing whole files.
Worker calls copy the admitted view by default; direct asynchronous WASM
calls borrow it until settlement. Leave borrowed bytes unchanged and attached.
Worker failures carry at most 128 UTF-8 bytes of code and 4,096 of message.
A reply that exceeds the delivery limit can fail with `payload_limit` after
a write commits. Check the stored result before retrying.

Simultaneous stream replacements reserve
their full declared sizes against the handle's byte grant, even if stored
usage will be unchanged.

Use the [project guide](../../docs/guides/browser-project-storage.md) or [worker guide](../../docs/guides/browser-worker-runtime.md) to get started.

<!-- repo-only:start -->
See the [1 GiB test record](../../docs/benchmarks/browser-project-2026-10-12.json).
<!-- repo-only:end -->
