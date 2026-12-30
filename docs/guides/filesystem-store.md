# The filesystem store

Keep each filesystem backend in its own data directory. Identify the format
before opening a store. Both formats use `.stow-owner` and `.stow.lock`.

| Reader | Layout |
|---|---|
| Released 0.4.4 and `internal/storage/fs` | `buckets/` directory with `bucket.json` and object records, plus `.multipart/` |
| Blood, including RC4 | `state.json` with bucket metadata, save receipts and upload descriptors. Version 3 stores raw bytes under `bodies/` and `parts/`. |

The Go embedding API can use either backend. On macOS and Linux the current
default with cgo uses Blood. Without cgo or with a capacity namespace it
uses the Go filesystem backend. Check the layout before changing build options.
Workspaces have a [separate contract](../workspace-contract.md).

For historical Go consumers only: when updating a cgo build, rebuild the Blood static archive and relink the
Go application together. The adapter checks for retained replies at open.
An older archive can report ABI version 1 and still lack
`stow_blood_open_retaining` or `stow_blood_take_result`. If either symbol
is unavailable, opening the Blood backend fails before a write. On macOS,
linker options that hide all exported symbols also prevent this check.
Keep the original directory intact and fix the linked build before reopening.

> [!WARNING]
> Use [published RC4](../releases/v0.5.0-rc.4.md) only with fresh, disposable
> stores. It cannot migrate a 0.4.4 store. Released 0.4.4 can create an empty
> namespace inside an RC4 directory. A successful startup proves nothing
> about the presence of your objects.

## Move a 0.4.4 store to Blood

Use [RC5](../releases/v0.5.0-rc.5.md) or a later build that lists `migrate`
in `stow-s3 --help`. Neither 0.4.4 nor RC4 includes this command. Use a
local filesystem on Linux or macOS.

1. Stop every writer and reader, including embedded clients and MCP sessions.
   Record the bucket list, object counts, metadata, ETags, checksums and pending uploads.
2. Preserve the complete 0.4.4 directory as an offline backup. Keep its matching
   executable. Verify recovery against a separate copy before proceeding.
3. Make a working copy in a trusted, private directory. Preserve hidden files,
   modes and timestamps. Allow space for another full copy. In this example,
   `store-044` is the stopped source. Neither `copy-044` nor `store-blood` may exist.

   ```sh
   umask 077
   cp -a store-044 copy-044
   stow-s3 migrate --from copy-044 --to store-blood
   ```

4. Check the reported counts. Start the same build on loopback in local mode.
   Use your usual access controls and quotas. Keep writes paused during verification.

   ```sh
   stow-s3 serve --mode local --host 127.0.0.1 --port 0 --data-dir store-blood --read-only
   ```

5. Verify listings, HEAD metadata, conditionals, ranges and complete object bytes.
   Check the upload IDs, part numbers, sizes and ETags. Stop and reopen the
   destination and repeat the checks. Enable writers only after verification.

The command takes the existing 0.4.4 lock without creating files in the source.
It rechecks file and directory identities, sizes, modes and timestamps before
publication. The lock is advisory. Keep the working copy private and idle.
It reads version 1 JSON and version 2 `STOWOBJ2` records, including sharded
and digest-addressed keys. It preserves bucket creation times, object version
IDs, timestamps, metadata, ETags, checksums and incomplete multipart uploads.
It reads one record or part at a time. Each source record or part must fit in
512 MiB, including its framing. Upload manifests must fit in 1 MiB.
The destination supports up to 1,024 open uploads.

The reader verifies ordinary ETags and recorded whole-object checksums.
Completed multipart objects lack the original part boundaries. The command
preserves their composite ETags and reports how many it could not recompute.
Verify those bodies independently. A pending 0.4.4 part has no separate stored
digest. Compare its recomputed ETag with your upload receipt before completion.

### Refusals and interruptions

Use a standalone, unbound local store. Keep run-through caches, outboxes,
workspaces and registries separate. The command refuses unknown entries,
links, invalid records and duplicate keys. User metadata must fit the S3
limit of 2,048 bytes, including header names.

Keep stores with capacity bindings, guarded save records, save receipts or
recovery holds on their original backend. This command cannot transfer
those guarantees. Resolve pending operations using the original application
and 0.4.4 on a separate recovery copy. Preserve all journals until their
outcomes are known. Never delete markers to bypass a refusal.

The destination must be an absent sibling of the working copy. Stow writes
and verifies the bodies in a private `.stow-migrate-*` directory. It reopens
the snapshot before publishing the entire directory with a single exclusive
rename. A competing destination blocks publication.

- If interrupted before publication, keep the backup and retry from the stopped
  copy. Stow ignores abandoned staging directories. Remove only a staging
  directory you have identified as your own after recovery.
- If the destination exists, including after a directory identity or sync error,
  preserve it and verify its contents. Use a different name for another attempt.
- If `state.json` and a `buckets/` directory coexist, stop both readers.
  Preserve the entire directory. Recover the two histories from isolated
  backups. Neither namespace contains a record of writes to the other.

### Roll back

Stop the Blood process. Retain its directory separately. Start the **0.4.4
executable on a fresh copy of the pre-upgrade backup**. Verify bucket and
object contents before routing clients there. The backup contains **zero
changes since the copy**. Later PUTs, replacements, deletes, bucket changes,
uploaded parts and completions stay on the Blood side. A deleted object can
reappear, and a completed upload can be pending again. Reconcile those writes
separately before resuming service. Stow provides no reverse conversion.

Current Blood builds write a regular file named `buckets` when creating a store
or successfully opening an older Blood snapshot. It blocks 0.4.4 from creating
a `buckets/` directory. Keep this file. Untouched RC4 directories lack it.
The current Go filesystem backend also refuses `state.json` before initialization.

## Copied Blood stores and ownership

Stop all native and embedded writers before moving or copying data. Use
one writer version at a time. Preserve the directory lock, publication
journal, snapshot, bodies, staged parts, receipts and pending operations
together. Never remove a lock to open a second writer.

A byte-for-byte copy can have different file identities. A verified read
does not grant permission to replace, retire or delete the file. Stow
refuses operations that need missing ownership evidence. A pending recovery
can also prevent open. Preserve the copy and the original, including any
unexpected files. Restore the exact original files on the stopped source
when available. Do not edit a snapshot, manufacture a marker or rebind a
receipt to adopt the copy. There is no supported in-place adoption or
managed reset. Keep managed reset experiments on synthetic data only.

Use the offline migration above only for a supported 0.4.4 source copy.
A Blood directory cannot be converted by that command. Reconcile unknown
outcomes and retained work before moving to any replacement.

## The 0.4.4 and Go filesystem data directory

`internal/storage/fs` implements `storage.Store` and owns the entire directory.
[ADR 0020](../adr/0020-binary-object-records.md) defines its record format.

| Path | What it holds |
|---|---|
| `buckets/<bucket>/bucket.json` | Bucket metadata. |
| `buckets/<bucket>/objects/...` | One file per object. |
| `.multipart/` | In-flight multipart uploads. |
| `.save-requests/` | The durable save-request journal. |
| `.save-pending.json`, `.save-identity.json` | Journal state and the store's save identity. |
| `.recovery-holds.json` | Outstanding recovery holds. |
| `.capacity-binding.json` | The capacity-namespace binding, when the store is bound to one. |
| `.stow.lock` | The exclusive lock. |
| `.stow-owner` | The ownership marker. |

`buckets/` and `.multipart/` are created when the store opens. A directory that carries someone
else's ownership marker is refused rather than adopted.

## Object records

An object's bytes are preceded by a record header:

```
"STOWOBJ2"  8 bytes   magic
<uint32>    4 bytes   little-endian header length
<protobuf>  N bytes   metadata header
<payload>   rest      the raw object bytes
```

The reader accepts exactly record version 2 and refuses any other version. That is deliberate: a
format change without a reader for the old records makes an existing data directory **unreadable**
rather than partially readable, which is the diagnosable failure rather than a silent one. Records
written before the binary format carry no magic and are read through the legacy path.

The generated protobuf types live in the `recordpb` subpackage and are checked in. The regeneration gate
checks that generated Go matches the current schema. It does not prove wire compatibility
when both are changed; preserving field numbers remains a separate format obligation.

## Ownership and concurrency

**One process owns a data directory at a time.** The store takes an exclusive lock at construction
and returns `errors.ErrUnsupported` on platforms where it cannot, so construction fails rather than
proceeding unguarded.

**Use a dedicated directory.** The Go backend can write `.stow-owner` into a
pre-existing directory. The marker alone cannot tell you who created the
directory or whether it contains unrelated data. Check the contents before
any reset or removal. The legacy startup routine also removes files with
names that start with `.tmp-` throughout the tree.

The Go backend can start without writing the marker. The TypeScript reset
helper refuses existing paths regardless of the marker.
`scripts/check-version.mjs` checks that Go and
`packages/stow-s3/src/ownership.ts` agree on its name.

## Durability capabilities are platform-gated

`SupportsGuardedWrites` is true only on darwin and linux, and `SupportsDurableSaveRequests` and
`SupportsRecoveryHolds` both defer to it. On another platform those capabilities are silently
absent, so a caller must ask the store rather than assume them from the type.

## Construction

Only `fs.NewFilesystemStore` and `fs.NewFilesystemStoreWithNamespace` construct a store.
`internal/runtime` discovers the package's optional capabilities by type assertion and is forbidden
from importing it, so the package's behaviour is part of the runtime's contract without appearing
in any type the runtime can name.
