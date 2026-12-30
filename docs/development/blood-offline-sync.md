# What can an offline caller prove?

Research at `fc2283e5`, subordinate to [Post-RC6 actions](storage-foundation-plan.md#post-rc6-actions).
M33 and M34 below describe the original test proposals. M35 records the
decision and loopback results. Live providers remain unqualified.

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

**Decision:** Keep native offline saves local and browser sync explicit.
Neither interface can guarantee “publish only B to this destination” while
editing continues. That guarantee needs a separate opt-in capability.
M35 changes no routing, defaults, formats or public interfaces.

### What survives a restart

Start with A at the destination. Save B offline. C is a later local edit;
X is a competing remote edit. The [native](../../conformance/native/publication_workflow.py),
[project](../../packages/stow-s3/scripts/browser-tests/project.spec.mjs) and
[file history](../../packages/stow-s3/scripts/browser-tests/sync.spec.mjs)
tests at `8fa364ea` used ordinary calls and independently observed synthetic
destinations.

| Question | Native run-through | Browser project and file history |
| --- | --- | --- |
| Can I open B? | A full signed GET returned B after each of two reopens. | Reading after reopen returned B with the saved revision selected. |
| Did B commit locally? | The offline PUT returned 200. A later save of identical bytes had the same ETag. A read alone cannot identify a save whose reply was lost. | The save returned a revision ID. The caller could check that ID and the contents after reopen. |
| Did B arrive? | Reconnecting with consent sent nothing for offline B. A local GET cannot distinguish local-only B from delivered B. | `pending` was true before sync. After a lost reply and edit C, `hasUncertainWrite` remained true across reopen. Status alone cannot say whether B arrived. |

Browser file status includes the last remote ETag. Project status exposes
neither attempt ID nor baseline. Native `/_stow/inspect` is an operator view;
a trusted loopback listener can allow read-only access. [Retry and discard](../guides/outbox.md)
always require an admin token.
Completed native entries disappear. A “local mutation completed” error confirms
local commit only. Checking the destination requires independent read
authority. A match establishes observed state; it cannot prove who wrote
it or rule out intervening changes.

### Workflows available today

**Native:** A new online PUT is a new save. With B current, `If-Match: eA`
failed locally; `If-Match: eB` passed. The mirror used its own recorded `eA`
upstream. Only the test inspected private version IDs to distinguish the
two local saves of B. After C replaced B, `eB` failed locally. In a separate
probe where only the caller had observed A, a fresh save took the current
upstream validator for X and replaced X. A denied baseline read left the
local save committed without an upstream PUT. Never replay a PUT to resolve
uncertainty about an earlier save.

**Browser:** With one editor, a fixed authorized destination, retained B
and C, and a known unresolved attempt for B:

1. Pause edits and other sync calls. Keep both revision IDs. Select B
   (`checkout(b)` for a project, `undo(key)` for the adjacent file version).
   Stop if its ID or contents differ.
2. Call `project.sync()` or `history.sync(key)`. Check that B is current
   and both `pending` and `hasUncertainWrite` are false. Verify the
   destination independently if needed. On conflict or uncertainty,
   preserve both versions and stop.
3. Restore C (`checkout(c)` or `redo(key)`) without syncing. Verify C is
   current and pending. The destination still held B in these tests.

After the lost manifest reply, reselecting B took one manifest read and
no resend. Leaving C selected let **one** project `sync()` reconcile B
and publish C. File history retried a lost request with the original save
ID and condition, and reconciled a lost reply without another PUT.
Selection and sync are separate calls. A conflicting or missing manifest
left B pending and the destination manifest untouched, but a chunk of B
was already uploaded. Check authority and consent before the first chunk.

### Recovery limits

Keep endpoint, account, bucket and namespace fixed while recovery is possible.
With the same A at another authorized target, a native restart sent B to a
second endpoint. Changing the browser host's prefix mapping let explicit
sync send the same save ID elsewhere. Reopening native storage offline or
with live writes disabled preserved a pending attempt without contacting
the origin. While paused, inspect the journal and compare both copies,
including type, metadata and checksum. Preserve the store and journal and
keep delivery disabled if the result is uncertain or divergent. Keep browser
sync paused until the original target is verified.

The following claims need qualification before publication:

- The [compatibility contract](../contracts/compat-contract.md) and
  [outbox guide](../guides/outbox.md) promise a terminal conflict when
  upstream changes. That holds only for changes the write condition detects.
  [ADR 0010](../adr/0010-an-enforcement-site-or-not-a-permission.md)
  describes the limits of content ETags.
  In a native probe a competing metadata change kept the ETag. Recovery
  detected the mismatch, then its original condition still allowed a resend
  to overwrite that metadata. A prior HEAD cannot close this race. Avoid
  concurrent metadata writers where the validator covers only bytes.
- [Project sync](../guides/browser-project-storage.md) can publish later
  edits in the same recovery call. Acknowledging B leaves C pending only
  until the next publish step, which may run before `sync()` returns.

### Requirements for strict publication

- Only a deliberate request may select a retained immutable revision.
  Atomically verify the selection and reserve its bytes, digest and metadata
  within a byte budget and expiry. Refuse stale, missing or over-budget
  selections before sending. Later edits never change the selection.
- Persist a recoverable operation ID bound to that revision, the exact
  destination (account, endpoint, bucket, namespace and key) and the
  original trusted validator or confirmed absence.
  Refuse an unknown baseline or a condition too weak for the protected
  changes. Never refresh it on retry. An ETag can repeat after A → X → A.
  Make the ID available to the authorized caller across restart. Report
  local commit, current readability and delivery separately. Distinguish a
  destination match from a write acknowledged for that operation.
- Recheck target, scope, current authorization and [independent write consent](../adr/0005-live-write-requires-explicit-consent.md)
  before each send. Stop on any mismatch. Reuse each host's conditional
  delivery and recovery path; keep credentials and storage separate.
- Cancellation before dispatch prevents sending. After dispatch, cancellation,
  expiry or a lost reply can leave the effect unknown. Retain bounded
  evidence for reconciliation. Retry only the same operation while valid.
  On cancellation or expiry stop sends, release reservations safely and
  never infer failure from expired evidence. Return an unknown outcome
  when the record has expired.
- On conflict preserve the local edit and remote copy. Let the caller
  keep the edit local or inspect the destination and explicitly start a
  new operation. No automatic merge or promotion of historical edits on
  reconnect or upgrade. Review compatibility, retention and migration
  before adding a route, SDK operation or persistent state.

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
connectivity? What evidence should remain available after an operation
expires?
