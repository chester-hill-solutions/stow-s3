# What can an offline caller prove?

Research at `fc2283e5`, subordinate to [Post-RC6 actions](storage-foundation-plan.md#post-rc6-actions).
Stow references describe pinned code. The worked example proposes synthetic
checks, not test results, provider qualification or new API fields.

Keep three answers per version: which bytes opened and when, whether the
local save committed, and what evidence exists for delivery. After a lost
reply, observing the desired state can still leave the writer unknown.

## M33 · Verify the selection after restart

[Git fetches missing objects](https://git-scm.com/docs/partial-clone#_fetching_missing_objects)
on demand, which requires connectivity. IPFS separates
[protection from garbage collection](https://docs.ipfs.tech/concepts/persistence/#garbage-collection)
from [checking recursive pin completeness](https://docs.ipfs.tech/reference/kubo/rpc/#api-v0-pin-verify).
Neither establishes read authority for a mutable key.

Select `map.bin` at revision A (origin ETag `eA`) and `legend.bin`; leave
`notes.bin` unselected. Keep trusted lengths, metadata and digests outside
the cache. Reuse [prewarm](../../blood/app/prewarm.blood) lines 195–218,
close it, reopen offline and compare each full signed GET with that record.
Report each verified version and each miss separately. [Inspection](../guides/run-through.md)
lines 236–250 probes only one byte of a nonempty body.

With a one-object budget at most one selected cache body can qualify.
Separately expire or substitute a body, mark a deletion pending and test a
local override under pressure. [Cache reads](../../blood/app/cache_read.blood)
lines 32–38 and 98–114 check deletion and expiry. Recheck local scope and
grants even for retained bytes. A disconnected host cannot discover a new
remote revocation; deny access if required fresh authority is unavailable.
Stop on network fallback, stale resurrection, known denial bypassed or full
availability reported after a miss. A durable pin would require reserved
capacity, refusal when full, expiry and release. Report availability at read time.

## M34 · Separate stale conditions from lost replies

Edit A to B offline. [Native routing](../../blood/app/outbox_intent.blood)
lines 40–46 keeps B local through reconnect. Verify zero sends. In a fresh
store make B as an authorized online save against `eA`.
[Delivery](../../blood/app/outbox_delivery.blood) lines 55–109 and 115–168
persists an attempt before I/O, checks local version, blocks unknown
provenance and removes successful entries. [The adapter](../../blood/app/upstream.blood)
lines 258–271 sends the conditions. Reopen twice per independent branch:

| Interruption | Proposed evidence and stop rule |
| --- | --- |
| Scripted `503` before effect; device two replaces A with C | B committed locally, intent pending. Retry with `If-Match: eA`; expect `412` and terminal conflict. Read local B and remote C. Stop on a refreshed condition, overwrite or lost copy. |
| B took effect; reply dropped | Compare recorded version, ETag, effective content type, metadata and requested checksum. Vary metadata alone to falsify a match. Stop if a later local revision is sent or equality is presented as proof of authorship. |
| Delete A versus edit C | Guard deletion with `eA` where supported. Preserve the deletion decision and remote C. After an attempted delete, native HEAD absence can satisfy the desired state without identifying the deleter. Stop on unconditional deletion or resurrection. |

AWS documents [conditional writes](https://docs.aws.amazon.com/AmazonS3/latest/userguide/conditional-writes.html#conditional-error-response)
and [current-version conditional deletes](https://docs.aws.amazon.com/AmazonS3/latest/userguide/conditional-deletes.html#conditional-deletes-etags).
Use `If-None-Match: *` for confirmed absence and exact `If-Match` for
observed presence. A `409` race differs from a `412` failed condition;
neither grants consent to rebase. R2 documents [atomic PUT and multipart completion](https://developers.cloudflare.com/r2/api/s3/api/#behaviors--limitations).
Repeat the condition at completion. Its [conditional operations table](https://developers.cloudflare.com/r2/api/s3/conditional-operations/#supported-operations)
omits DELETE; leave that profile unqualified. R2's [ambiguous write procedure](https://developers.cloudflare.com/r2/api/s3/conditional-operations/#reconcile-an-ambiguous-write)
assumes create-only: an early HEAD miss is inconclusive, and a stable unique
metadata ID can distinguish identical writers. This assumes cooperative
writers and preserved metadata. Conditional resends remain possible.

## M35 · Let the caller choose a revision

[CouchDB conflict leaves](https://docs.couchdb.org/en/stable/replication/conflicts.html#revision-tree)
keep concurrent revisions addressable. [Syncthing conflict copies](https://docs.syncthing.net/users/syncing.html#conflicting-changes)
can preserve an edit when deletion wins; [optional versioning](https://docs.syncthing.net/users/versioning.html#file-versioning)
excludes the device's own edits. Show where B and C survive in their
respective stores. Offer keep-local or inspect C before deciding. Avoid
automatic binary merging and promises of permanent history.

**Proposal only:** if B needs later publication, reuse conditional delivery
for one explicitly chosen immutable B, destination and trusted baseline.
Recheck scope, consent and authority on retry. Bind the operation identity
across restart and bound retention. If the user changes B back to A, never
substitute that newer revision. Even remote A → C → A can reuse `eA`;
an ETag guard alone cannot prove uninterrupted history. Stop if B cannot
be recovered or the target changes.

## M36 · Ask from the application's privilege level

[Firestore metadata](https://firebase.google.com/docs/reference/js/firestore_.snapshotmetadata#snapshotmetadatafromcache)
separates cached origin and pending writes; [metadata-only events](https://firebase.google.com/docs/firestore/query-data/listen#events-metadata-changes)
require opt-in. [Couchbase Lite IDLE](https://docs.couchbase.com/couchbase-lite/current/java/replication.html#lbl-repl-status)
describes continuous replication catching up. Neither signal alone proves
delivery of B after restart.

- **Native:** [Store](../../blood/core/api.blood) lines 13–29 and 119–153
  offers memory and filesystem storage. Use the configured adapter for
  delivery. [Diagnostics](../../blood/app/admin_cors.blood) lines 218–259
  and 345–371 expose policy and current entries; an empty queue fits both
  local-only and delivered B. Keep [retry and discard](../guides/outbox.md)
  lines 87–97 behind admin authority.
- **Browser:** [project status](../../packages/stow-s3/src/project-storage.ts)
  lines 40–46 compares current and synced revisions independently of a
  recorded attempt. [Explicit sync](../../packages/stow-s3/src/project-sync.ts)
  lines 26–62 and 95–104 persists the attempt and checks save ID, revision,
  digest, type and manifest bytes. A browser attempt grants no native send authority.

For the same dropped reply, compare a named caller's answers before shutdown
and after reopening without admin access. Record inaccessible or vanished
evidence as unknown. Stop if a callback, idle state or empty queue becomes
a durable receipt.

**Open questions:** Does the caller need proof of the writer or only verified
destination state? How long may offline grants and retained edits outlive
connectivity? Can existing calls suffice without privileged inspection or a
new publication action?
