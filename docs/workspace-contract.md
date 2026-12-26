# Stow Workspace Contract

**v0.3.0 workspace additions:** the [portable workspace contract and usage](guides/portable-workspace-usage.md)
specifies the implemented facade, opt-in v2 snapshots, capture-request reconciliation,
registry policy and MCP surface. Existing v1 file checkpoints remain supported.

**Development addition, 2026-11-11:** the optional
[read-only workspace resource profile](contracts/workspace-resources-contract.md)
adds native reader leases, scoped MCP file pages and an optional browser. The
[native qualification](reviews/2026-11-11-workspace-resources.md) and
[resource-host qualification](reviews/2026-11-11-workspace-resource-hosts.md) do not
amend the published 0.3.7 profile or qualify later saved-view/editing features.


**Status:** workspace core implemented; this contract also records future language surfaces
**Date:** 2026-09-25
**Scope:** the default agent-facing surface defined by
`docs/adr/0007-workspace-is-the-default.md`
**Relationship:** normative for the workspace path; additive to
`docs/contracts/compat-contract.md`, which continues to govern the S3 wire surface. Where
the two describe the same object, they must agree; where they differ, this
document describes the workspace and that one describes the wire.

Implementers and test authors MUST treat this as the acceptance spec. It exists
because ADR 0008 deliberately deferred the key-to-path encoding and the manifest
format, and because the encoding is where a workspace backend either works on
every platform or silently loses data on one.

## Run-through bucket namespace

Run-through does not import a provider's bucket namespace. A bucket must first
exist in Stow's local store; create, head, list, and delete bucket operations
remain local. This is the local shadow for object reads and writes. An upstream
bucket that has not been explicitly shadowed is not visible through Stow.
Upstream object reads may fill an initially absent cache bucket; the cache is
created lazily and is not part of the namespace contract. Live upstream writes
still require the explicit upstream-write authority and durable outbox described
by ADR 0005.

The additive local preparation format and CLI are specified in
[`task-manifest.md`](contracts/task-manifest.md). It describes filesystem isolation only;
it does not claim process or network sandboxing.

---

## 0. The claim being specified

One call returns a bounded workspace that is already the caller's working
directory, and the same bytes are reachable through S3.

That claim has exactly two falsifiable halves, and both are conformance cases
in section 8:

1. A file written through the host's own filesystem tools, with stow never
   involved, is returned by `GetObject` with identical bytes.
2. An object written through `PutObject` exists on disk as a real file with
   identical bytes, at a path a person can open.

A workspace backend that satisfies only half of this is a store, and the
distinction is the whole product.

---

## 1. The workspace object

One workspace, one directory, one bucket, one identity. The directory is
mandatory: a workspace is a place, not a container of opaque bytes.

### 1.1 Go

```go
ws, err := stow.OpenWorkspace(stow.WorkspaceOptions{
    Dir:        dir,              // required; created if absent
    SessionID:  id,               // optional: resume instead of create
    MaxBytes:   64 << 20,
    MaxObjects: 10_000,
    TTL:        6 * time.Hour,
})
```

`MaxBytes` bounds the bytes a session may hold, and the bounded state is committed
object bytes, plus the parts of every multipart upload in flight, plus the buffer
a completion is assembling. The third term is the one to plan around: because the
stores materialize an object to publish it, a completion needs room for the object
*and* for the buffer it is assembled in, so the largest object a session of
`MaxBytes: N` can complete is `N/2`, not `N`. The check runs before the store call,
so a completion that cannot fit is refused with `InsufficientStorage` rather than
attempted. With the `64 << 20` example above, that is a 32 MiB ceiling per
multipart object. Single writes are unaffected.

A refused completion is not a cancellation: the upload keeps its parts and remains
completable, and nothing is released until the completion succeeds. A successful
one transitions exactly once, the parts' reservation becoming the object.

Staged parts live under the reserved internal directory. Each part's size,
ETag, timestamp and payload are published together by one atomic replacement;
listing and reopen accounting use those same retained bytes. The upload owner
document holds initiation options and is not rewritten for part changes.
An upload directory with missing, unreadable or invalid owner metadata is unknown
state, rather than an absent upload. Lookup and enumeration return an error;
runtime reopen and reconciliation must refuse to omit its retained parts. Repair
owner metadata before resuming. Failed initiation attempts to clean up its new
staging directory without removing any previously acknowledged upload.
Part records have 47 bytes of private header overhead, excluded from logical
payload quotas. Old raw staged parts are refused without migration; finish or
abort old uploads before changing builds. Completed objects remain real files.

| Member | Guarantee |
|---|---|
| `ws.Dir() string` | The absolute workspace directory. Stable for the workspace's life. |
| `ws.Bucket() string` | The bucket over those bytes. Created before `OpenWorkspace` returns. |
| `ws.ID() string` | The durable session ID. Survives the process. |
| `ws.Path(key) (string, bool)` | Where a key lives, for a host that wants the path without an S3 round trip. `false` when the key is absent. |
| `ws.Facade() (*Facade, error)` | The opt-in loopback S3 endpoint, bound to this same instance. Idempotent. |
| `ws.Close() error` | Releases the client and any endpoint. **Does not delete data.** |
| `ws.Destroy(ctx) error` | Deletes an owned workspace only when the handle permits `EnvironmentDestroy`, including after Close. Adopted directories still refuse. |

### 1.2 TypeScript

```ts
const ws = await openWorkspace({ dir, sessionId, maxBytes, maxObjects, ttlMs });
```

`ws.dir`, `ws.bucket`, `ws.id`, `ws.path(key)`, `await ws.facade()`,
`await ws.close()`, `await ws.destroy()`, and a top-level
`resumeWorkspace(id)`.

### 1.3 Python

```python
from stow_s3 import open_workspace

ws = open_workspace(dir=..., session_id=..., max_bytes=..., ttl=...)
```

Same members. `close()` is non-destructive, which is the one place a Python
caller's existing muscle memory is wrong, and it is called out in the
changelog rather than discovered.

### 1.4 What every language agrees on

- `open` and `resume` are the same function; `sessionId` selects.
- `close` is idempotent and terminal for the *handle*. Later operations reject
  with `workspace_closed`.
- An authorized native `Destroy` is idempotent on an already-destroyed workspace.
  Restricted handles refuse before closing or deleting anything, including after Close.
  Host-backed wrapper deletion uses the explicit administrative CLI boundary below.
- Neither call is implicit. There is no path by which closing a handle deletes
  bytes, and no path by which a workspace reaches an upstream.

### 1.5 Delivery status

This document specifies the finished surface. It is ahead of the code, and
saying which member lands in which phase is more useful than a promise:

| Member | Status | Phase |
|---|---|---|
| `Dir`, `Bucket`, `ID`, `Path`, `Close` | **Shipped** in Go | W1 |
| The object surface, via the embedded runtime | **Shipped** in Go | W1 |
| `Destroy` | **Shipped** in Go, with the adoption guard it required | W3 |
| `open` / `resume` selected by one argument | **Shipped** in Go, via the registry | W4 |
| `Touch`, a registry on disk, and TTL collection | **Shipped** in Go, refusing live and adopted workspaces | W4 |
| A checkpoint of a workspace another process is using | **Shipped** in Go, without claiming the session | — |
| Team partitions of the registry | **Shipped** in Go, as directories rather than labels | — |
| `Facade` | Implemented in Go: same-runtime loopback facade | W5 (historical phase) |
| TypeScript and Python workspace lifecycle objects | Not yet. `workspace` CLI wrappers are shipped, but they return JSON command results rather than in-process `openWorkspace` handles | Future API phase |
| A workspace on a host with no filesystem | **Not possible, and not planned.** This contract describes a real directory; a host without one cannot provide it | — |

### Recover an RC4 checkpoint

Back up the stopped workspace and registry together. Use a copy for recovery.
These steps apply to workspace checkpoints. For an object store, use the
[filesystem migration guide](guides/filesystem-store.md#move-a-044-store-to-blood).

Published RC4 can leave checkpoint payloads and manifests at `0644`. Direct
0.4.4 restore can fail with `invalid mode`. Current Blood builds use `0700`
directories, `0400` for private workspace files and `0600` for portable
object payloads, manifests and receipts. The manifest records the original
workspace permissions, such as `0640`. These modes apply to CLI and MCP
captures, archive imports and delta application. Blood can read an existing
RC4 checkpoint without rewriting it.

Current Blood builds stage each checkpoint in a private `.stow-checkpoint-*`
directory under `checkpoints/`. They verify the payloads before publishing
the directory under the checkpoint ID. A competing writer cannot replace
an existing checkpoint. Keep the registry private and avoid manual changes
while a writer is active. If Stow cannot confirm the published directory's
identity or sync it, verify the checkpoint before retrying. After a crash, stop all
writers and identify any abandoned staging directory before removing it.

1. Restore the checkpoint with a Blood build into a new root. Verify the
   files and modes. Keep sensitive files excluded.

   ```sh
   stow-s3 workspace restore --registry-dir "$REGISTRY" \
     --checkpoint-id "$CHECKPOINT" --root "$NEW_ROOT"
   ```

2. To recover a portable checkpoint with 0.4.4, use Blood to write a
   handoff and archive. Use new paths in a private directory.

   ```sh
   stow-s3 workspace handoff --id "$WORKSPACE" --registry-dir "$REGISTRY" \
     --checkpoint-id "$CHECKPOINT" --archive "$ARCHIVE" --output "$HANDOFF"
   shasum -a 256 "$ARCHIVE"
   ```

3. Send the SHA-256 digest through a trusted channel. Preserve the archive
   path in the handoff. Use the 0.4.4 executable with a separate registry
   and another new root:

   ```sh
   "$STOW_044" workspace adopt --registry-dir "$EMPTY_REGISTRY" \
     --root "$LEGACY_ROOT" --handoff "$HANDOFF" --expect-sha256 "$DIGEST"
   ```

Use `--team` for a team registry. Verify contents, permissions and excluded
paths such as `.env` before resuming work. A handoff transfers the selected
checkpoint. Later edits and unrelated registry entries stay in the source.

### Where the workspace is not the answer

A workspace is the agent surface, and it is built on a real directory: every
object is a real file at a key-derived path, which is the whole point of ADR 0008.
A host with no filesystem therefore cannot provide one, and this contract does not
describe a variant that can.

On such a host the deployment is the embedded profile with a persistence adapter.
The browser profile's `IndexedDbPersistenceAdapter` is the reference
implementation: generation-checked commits inside a readwrite transaction, quota
validation, and a lock manager. That is a durable object store with no filesystem
at all, and it is tested.

Two consequences a caller must be able to tell apart, because the capability
report does not distinguish them on its own:

- **`persistent: false` is structural here, not a setting.** It means the backend
  and host have nowhere to persist, which is the same `false` a caller would get
  from forgetting to ask. `backend` is the field to branch on — `memory`,
  `filesystem`, `workspace`, or the browser profile's `indexeddb`.
- **An isolate is ephemeral.** A Worker or any other isolate can be reclaimed
  between requests, so durability there comes from the platform's storage rather
  than the process, and a workspace that must outlive the process (ADR 0009) is not
  available. The relay is excluded for the same reason (§9).

A caller that cannot tell "unavailable on this host" from "not enabled here" will
misreport what it has, so this boundary is stated in the contract and in the README
rather than left to be inferred from a boolean.


The current task manifest, CLI commands, archive limits, sensitive-path rules,
and cleanup behavior are documented in [`task-manifest.md`](contracts/task-manifest.md).
Workspace manifests can set separate cumulative checkpoint payload-byte and
checkpoint-count limits. Exceeding either refuses the new checkpoint without
removing an existing one; zero leaves that cap unlimited.
Portable archive paths and prepared input paths reject platform-reserved names.
`workspace preview --archive` verifies archive contents and reports included
and sensitive-looking paths before an import; it does not extract files.
Native handle destruction consults its resolved authority. The CLI's explicit
`workspace destroy` is instead ambient host registry administration, like collection
and checkpoint deletion: it does not inherit or widen a previously issued actor
handle. The host controls access to those commands and registry paths. Resource ACLs
for administrative/background operations remain unimplemented in the protected profile.
Constructor rollback may remove a newly created unfinished workspace before returning
it; this does not grant destruction to a successfully returned restricted handle.

Destroying a workspace removes its associated checkpoints. TTL collection also
removes those checkpoints after it has safely reclaimed an eligible
Stow-owned workspace; adopted or live workspaces and their checkpoints remain.

A member that does not exist yet is a compile error for a caller who reads this
document, which is the correct failure. None of them is a stub that returns
nothing and looks like success.

---

## 2. Opening a directory

`Dir` may name a directory that does not exist, one that stow created before,
or one a human already has files in. All three are supported, and the third is
the reason adoption matters.

| On open, the directory is… | Behavior |
|---|---|
| absent | Created, with a fresh workspace installed in it |
| present, holds a `.stow/` marker written by stow | Resumed in place. The existing manifest, bucket, and identity are adopted. |
| present, no marker | Adopted as a fresh workspace. Pre-existing files become readable as objects immediately. |
| present, `.stow/` present but the manifest is unreadable | **Refused.** `workspace_manifest_corrupt`. Stow does not guess and does not overwrite. |
| a path stow refuses to own | **Refused** under ADR 0006: no root, no home, no ancestor of either, and the filesystem root of any mounted volume. |

The third row is what makes `openWorkspace({ dir: process.cwd() })` a legal and
useful thing to write. Turning the directory an agent is already working in
into the workspace is the default case, not a special case.

Adoption is a first-class operation, not an import step. There is no separate
"scan and register" phase, because a workspace whose files need registering
before they can be read is not a working directory.

---

## 3. Key-to-path encoding

This is the section ADR 0008 section 2 deferred. It is the part that has to be
right on Windows, so it is specified rather than left to implementation.

### 3.1 Two forms, chosen per key

A key is stored at its **natural path** when the whole key can be that path
safely, and at an **escaped path** when it cannot. Both forms are visible on
disk; neither is hidden.

- **Natural:** `<dir>/<key>`, with `/` as the separator. `output/report.pdf`
  lives at `<dir>/output/report.pdf`.
- **Escaped:** `<dir>/.stow/keys/<digest>`, where `digest` is the lowercase
  hex SHA-256 of the key's UTF-8 bytes. The key itself is recorded in the
  manifest.

`.stow` is reserved. A key whose first segment is `.stow` is always escaped,
so the internal subtree is self-describing: a directory or file named `.stow`
at the root is stow's, and no user key can be spelled that way.


Workspace DELETE that removes the file but cannot persist the object index
returns `ErrMutationCommitted` with the original index error. Batch deletion
includes that key in its confirmed-deleted results and stops at that error,
preserving earlier progress and leaving later keys untouched. Runtime accounting
reflects confirmed deletions immediately. Index repair and successful persistence
are still required; a committed marker does not promise crash-safe recovery.

### 3.2 A key is natural only when all of these hold

1. Every segment is non-empty and is neither `.` nor `..`.
2. No segment contains NUL, `/` (beyond the separators), or a character the
   target filesystem cannot hold. On Windows that additionally excludes
   `< > : " \ | ? *`, a trailing dot or space, and the reserved device names
   `CON`, `PRN`, `AUX`, `NUL`, `COM1`–`COM9`, `LPT1`–`LPT9` in any case, with or
   without an extension.
3. The resulting path is within the platform's limit. A conservative
   240-byte cap is applied to the whole relative path, because Windows
   `MAX_PATH` is 260 by default and long-path support cannot be assumed.
4. No segment ends in the escape marker. The marker is `~`; a segment
   containing `~` is escaped. This keeps the two forms unambiguous by
   inspection, which is the rule the shard-prefix fix established for the
   record store: when a layout encodes structure in names, the names must be
   self-describing.
5. **No other key, and no adopted file, already occupies a
   case-insensitively equal path.** See 3.4.

A key failing any condition is escaped. It is never truncated, never rewritten
into something that collides, and never rejected: every key the S3 contract
accepts is storable, which is what makes the escaped form mandatory rather
than an optimization.

### 3.3 Resolution

`Path(key)` and `GetObject` resolve identically: compute the key's natural
candidate, accept it if 3.2 holds and something is there, otherwise use
`.stow/keys/<digest>`.

Listing enumerates the tree, skips `.stow`, and maps each relative path back to
its key. Escaped keys come from the manifest. A file present on disk with no
manifest entry is a key equal to its relative path — that is the adoption rule,
and it is why listing needs no separate import.

### 3.4 Case-insensitive filesystems

`Report.pdf` and `report.pdf` are two distinct S3 keys and one file on a
case-insensitive filesystem. Serving both from one path is data loss, and it is
silent.

The workspace backend therefore indexes every key it knows, plus every file it
finds in the directory, by case-folded relative path. A key is natural only if
its case-folded path is unique across that index. When two keys collide, the
first to be written keeps the natural path and every later one is escaped.

This is why the index is built on open rather than maintained lazily: an
adopted file whose name differs only in case from a key stow wrote must be
detected before either is served.

### 3.5 Deletion

A natural key unlinks its file. An escaped key removes `.stow/keys/<digest>`
and its manifest entry. Deleting an object never removes a directory that
still holds something, and never removes a file stow did not create without the
caller having asked for that key by name.

---

## 4. The manifest

Two versioned documents under `<dir>/.stow/`, at layout version 3.

`manifest.json` carries the workspace's identity:

```json
{
  "version": 3,
  "workspace_id": "ws_9f2c...",
  "bucket": "stow-workspace-9f2c...",
  "created": "2026-09-25T18:04:11Z",
  "last_used": "2026-09-25T18:31:02Z",
  "ttl_seconds": 21600,
  "owned": true
}
```

`index.json` carries what stow knows about each key it has seen, nested by bucket
rather than flat. It is the only document on the hot write path, and it is
rewritten whenever an object is adopted, updated or forgotten — which is why it
is not the identity document:

```json
{
  "version": 3,
  "buckets": {
    "stow-workspace-9f2c...": {
      "output/report.pdf": {
        "form": "natural",
        "size": 182344,
        "etag": "9b2c...",
        "content_type": "application/pdf",
        "modified": "2026-09-25T18:30:58Z"
      },
      "weird/../key": {
        "form": "escaped",
        "digest": "3f0a...",
        "size": 12
      }
    }
  }
}
```

An entry may also carry `multipart`, `content_etag`, `version_id`, `metadata`,
`checksum_algorithm` and `checksum_value`. An escaped key's bytes live at
`.stow/keys/<sha256(bucket)>/<sha256(key)>` rather than at a path derived from
the key.

Rules:

- **Versioned.** A `version` this build does not implement is refused, never
  migrated on read. The outbox already established that pattern for durable
  files, and a manifest that silently downgrades is a manifest that loses
  entries.
- **Atomically written.** Temporary file in `.stow/`, then rename. Neither
  document is ever observed half-written.
- **Not the source of truth for existence.** The filesystem is. A manifest
  entry pointing at a missing file serves as absent; a file with no entry
  exists. The manifest carries metadata and identity, and losing it degrades
  metadata, never data.
- **A corrupt manifest refuses the open** rather than being rebuilt empty. An
  empty manifest would make every key resolve to absent while every file
  remained on disk, which reads as total data loss to the caller and is the
  worst available failure.

### 4.1 Staleness

A manifest entry records size and modification time. Reads and write preconditions
also hash the current bytes, so a same-size edit within one timestamp tick or an
edit preserving the timestamp changes the ETag. Changed content gets a new
content identity and drops stale declared checksums and metadata; unchanged
content retains its recorded identity and declarations. This costs a file read
when resolving metadata. The index is
updated opportunistically.

This is accepted rather than engineered away, per ADR 0008 section 5: an
agent may overwrite a file stow wrote, and refusing to serve a file stow
cannot prove it wrote would make the workspace useless for the work it exists
for.

---

## 5. Errors

Extends the code set in ADR 0004 section 5. S3 errors from the SDK pass through
unchanged.

| Code | Condition |
|---|---|
| `workspace_closed` | Operation on a handle after `close()` |
| `workspace_not_found` | Resume by an unknown or collected session ID |
| `workspace_manifest_corrupt` | The manifest exists and cannot be parsed or its version is unsupported |
| `workspace_not_owned` | The path is one stow refuses to own (ADR 0006) |
| `workspace_in_use` | Destroy or collect against a workspace a live session holds |
| `key_not_representable` | Reserved for a future encoding limit. The current encoding is total, so this must never fire; if it does, the encoding has a bug and the error is the assertion |

`workspace_in_use` is a correctness error, not policy. It is what stops a
collector from deleting a live agent's working directory.

---

## 6. Capabilities

Reported, never assumed, in the same spirit as ADR 0004:

```ts
ws.capabilities();
// { backend: "workspace", persistent: true, s3Facade: true, adoptForeignFiles:
//   true, caseInsensitiveHost: true, maxBytes, maxObjects, maxRequestBytes,
//   ttlSeconds, resumable: true, s3Session: false }
```

`caseInsensitiveHost` is reported because it changes observable behavior
(section 3.4) and a host that cares must be able to know. `s3Session` is false
on a workspace by construction: a workspace is not the S3 session profile, and a
capability set that blurred the two would let a caller assume a guarantee the
workspace does not make.

---

## 7. The facade

`Facade()` starts a loopback S3 endpoint bound to the **same** runtime instance:
same store, same quotas, same accounting. It is not a second store and there is
no synchronization between two, because there is only one.

- Idempotent: two calls return the same endpoint.
- The endpoint is loopback with generated credentials, and the credentials
  never appear in a log or on stdout.
- `close()` stops the endpoint. Authorized destruction deletes owned data.
- A facade's port is never exposed to anything but loopback, and a workspace
  never propagates a write upstream. A workspace that reached an upstream would
  be a live write with no opt-in, which ADR 0005 and ADR 0009 both forbid.

---

## 8. Conformance cases added to the corpus

These run against the workspace backend through the shared corpus. Keep drivers
aligned with the checked [step vocabulary](contracts/workspace-contract-steps.md) and extend
shared cases before changing behavior. The [canonical plan](plan.md) schedules
remaining conformance work; the old DX plan is historical rationale.

| ID | Case |
|---|---|
| WS-01 | A file created by the host's filesystem API, stow never involved, is returned by `GetObject` with identical bytes |
| WS-02 | An object created by `PutObject` exists on disk as a real file with identical bytes |
| WS-03 | A file stow did not write, with no manifest entry, is listed and readable |
| WS-04 | A 1024-byte key round-trips through the escaped form |
| WS-05 | A key containing `..`, a leading `/`, and a `~` round-trips and lands on the escaped form |
| WS-06 | Two keys differing only in case are two distinct objects, on a case-insensitive host |
| WS-07 | `DeleteObject` unlinks the file for a natural key and removes the manifest entry for an escaped one |
| WS-08 | Opening a directory with pre-existing files exposes them without an import step |
| WS-09 | A corrupt manifest refuses the open and deletes nothing |
| WS-10 | A manifest written by a newer version is refused, not downgraded |
| WS-11 | `close()` leaves every file in place; authorized owned destruction leaves nothing; a restricted native handle preserves all bytes |
| WS-12 | A workspace over a full disk or an over-quota write fails without corrupting the manifest |
| WS-13 | Windows reserved device names, trailing dots, and trailing spaces all take the escaped form |
| WS-14 | The quota a host sets is the quota enforced, including a `MaxRequestBytes` the host raised |

WS-01 and WS-02 are the acceptance gate for the entire product direction. They
are the first two cases written and the first two run.

---

## 9. Not in this contract

- **Relay or tunnel for human download.** Out of scope per ADR 0009 section 6.
  A workspace is reachable from the machine that created it, which is the
  operator's own machine.
- **Promote to an upstream bucket.** The contract is ADR 0009 section 4; the
  implementation is blocked on a subsystem that has never propagated anything.
- **A shared daemon or a network registry.** The registry is a file in
  `.stow/`.
- **FUSE or an in-process mount.** A workspace is a real directory already. The
  S3 facade is the integration point; a kernel filesystem would be a second
  one.
- **Multi-writer coordination.** stow does not lock the directory. Two agents
  writing concurrently is allowed and last-writer-wins per key, which is the
  same guarantee the record store gives. A capture beside a writer is a third
  case and is not a merge: the tree is scanned again after the copy and a tree
  that changed is refused.
- **The session lock is exclusive, and reading a workspace does not take it.**
  `checkpoint` and `handoff` resolve the workspace from the registry and read its
  directory, so an agent can be working while its work is snapshotted; `resume` is
  the operation that takes the workspace over and the one that must claim. The
  cost of that split is that a capture is refused rather than retried when the
  tree is moving, which is the answer a checkpoint of changing work has to give.
- **A team is a partition, not an identity.** `Team` files a workspace under
  `<registry>/teams/<name>`, so two teams sharing a machine cannot see or sweep
  each other's entries or checkpoints. It carries no identity, no credentials, and
  no authorization: on a machine where every caller is the same user, the
  partition is organization, not security. It exists because a shared CI runner
  runs two jobs and one job's TTL must not decide the other's bytes, not because
  the two are strangers.
- **Session liveness is not available on every host.** A workspace is reclaimed
  only when stow can *establish* that no live session holds it, and it establishes
  that with an advisory file lock. Where the platform has no such lock — Windows
  today — `SessionLockSupported()` is false, TTL collection refuses with
  `ErrLockUnsupported`, and a workspace on that host is **never collectable**.
  This is a stated limitation rather than a bug worked around: reclaiming a
  workspace a live agent is using destroys the artifact it is producing, so
  refusing is the only safe answer. The current native release matrix is macOS
  and Linux on arm64/x64. Reliable capture and rooted regular-file reads fail
  closed on unsupported platforms; Windows workspace runtime support is not
  certified by this candidate. Portable naming rules still reject Windows-unsafe
  names so archives do not encode an avoidable portability hazard.
- **Failing closed means refusing, and refusing is not the same as claiming the
  object is absent.** `internal/rooted` reports `ErrUnsupported` on a host with
  no `O_NOFOLLOW`, and both the read path and the listing surface that error
  rather than translating it to "not found" or to an empty listing. The
  distinction is the whole answer available to a caller: an empty listing and a
  workspace whose objects cannot be opened look identical otherwise, and the
  second is how a caller concludes its work has been deleted.
- **Only a confirmed absence is an absent object.** A path that could not be
  examined — one the host will not let the store read, stat or list — leaves the
  object's state unknown, and the store reports it as unknown rather than as
  absent. A create-only write over such a path is refused, so the bytes that are
  still there are not replaced. A path that names a symbolic link or another
  non-regular file holds no object, and that remains an absence. The read path,
  the path resolution and the listing surface apply the same rule, so a listing
  never omits an object merely because the store could not read it.
- **The Windows CI lane tests what Windows supports.** The
  `Filesystem tests (windows-latest)` job runs `internal/storage/fs` in full and
  `internal/storage/workspace` not at all: that package's `TestMain` skips,
  naming the missing capability, when the host has neither a safe regular-file
  open nor an advisory lock. It is written against those capability predicates
  rather than a `GOOS` check, so a host that gains either runs the package
  unchanged, and the job passes `-v` so the skip is visible in the log rather
  than a silently untested package. A green Windows lane is not evidence the
  workspace backend works there; it is evidence the lane stopped claiming so.
