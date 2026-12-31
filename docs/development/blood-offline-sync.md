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

**Native:** A signed read-through GET of remote A returns its bytes and
ETag `eA`. The cache holds a copy, but the working store still has no local
object. A PUT with that exact `If-Match: eA` therefore returns
`412 PreconditionFailed`. The mirror makes no upstream request. After
offline reopen the cached bytes and `eA` remain available.

The mirror can persist a prepared intent before checking the local
condition. On this refusal it removes the intent. Journal counters can
advance, so the journal can differ even though no local revision was
published and no prepared or pending delivery remains.

A new online PUT is a new save. With B current, `If-Match: eA`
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
Before M38, with A at another authorized target, a native restart sent B to a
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
  In a pre-M38 native probe a competing metadata change kept the ETag. Recovery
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

## M38 · Native recovery and one-time binding

The [branch decision](storage-foundation-plan.md#m38-keep-retries-on-the-original-destination)
supersedes the historical M34 retry and M35 native retargeting results above.
`b94c3aaa` captures the unsafe behavior. The browser tests still characterize
that behavior: a host can remap a file or project even when the SDK retains
the save ID and guard. Keep browser sync paused if the host cannot verify
the original mapping before the first transfer.

### Reading the native result

The native journal at `<cache-dir>/outbox.json` uses `STOWOUT5`, a four-byte
little-endian payload length and protobuf schema 5. Field 7 holds the lowercase
SHA-256 of the compact JSON string array
`["stow-s3-v1", endpoint, region, bucketFilter, addressing, accessKeyId]`.
Use the effective configuration, including the exact endpoint prefix, port
and scheme. Addressing is `path` or `virtual`. Bucket and key still belong
to each intent and observation. The digest includes the access key ID;
the journal stores no raw credentials in the binding. Secret and session
token renewal under the same ID leave the binding intact. Rotating the key
ID or changing the bucket filter, including widening or narrowing it, puts
the whole journal on hold. This applies even to keys still in scope.
All signed upstream requests refuse every 307 and 308, including reads,
listings and same-origin redirects. Configure the final route before first
use. Neither a route digest nor authorization identifies a tenant remapped
under unchanged settings.

**Retired signing ID:** there is no automatic recovery or supported rebind
to a replacement ID. Keep the original pair and backups intact, inspect
offline, and have an authorized operator independently compare the original
destination with the local work. If the original configuration cannot be
used legitimately, leave that queue held. After manual reconciliation,
any chosen new publication must be a separate, deliberately authorized save
from a fresh store with its own cache and verified baseline. Never transplant
the old journal, reuse its conditions or reactivate revoked credentials.

Inspect `/_stow/inspect` on the original data/cache pair. Keep the server
offline while investigating. Inspect the origin independently using trusted
read access. Restrict inspection to trusted operators.

| Signal | Action |
| --- | --- |
| `last_upstream_error: destination_mismatch` | Stop. Verify the original endpoint, namespace, account, region, addressing, bucket filter and signing ID. Restore those settings to resume. Never bind a second time. |
| `last_upstream_error: destination_unbound` | Preserve all files. Review the stopped legacy journal as described below, even if the queue is empty. |
| `terminal: true`, `last_error: recovery_held` | Compare local and remote bytes, type, metadata and checksums. Automatic and authenticated retry cannot resend this entry. The key stays blocked. Preserve both copies before any decision. |
| Pending with a future `next_attempt` | A transient observation can retry with bounded backoff. Inspect again. `attempts` counts processing failures, including reads; it does not count remote mutations. |

For a reviewed hold, keep the original store if still uncertain. If the
operator explicitly retires that intent, use the existing admin-token
protected `POST /_stow/outbox/discard?id=…` on the matching pair. Inspect
all later same-key work first: removing the obstruction can let that work
run when live writes resume. Discard cannot undo a write or confirm its
outcome. A later online save is a separate decision with its own risks.
Never delete a journal or swap in an empty cache to get past a hold.

After the attempted flag is durable, a replacement PUT, copy or multipart
completion can reconcile a matching local version and observed destination
state. DELETE can reconcile observed absence. These observations establish
neither authorship nor noncommit. A mismatch under a content ETag stops
the operation without a second mutation or a new baseline. This includes
a 503 that left A unchanged, even when B has different bytes. A transient
HEAD failure allows another HEAD. A create against confirmed absence keeps
`If-None-Match: *` on retry. Deterministic first-attempt failures, including
412, remain inspectable. The first send still has a metadata race: a
separate HEAD cannot make an ETag cover metadata. An offline edit is never
an instruction to publish on reconnect.

### Stopped-store migration

`stow-s3 bind-outbox --help` (or `-h`) shows usage without opening a store.

1. Stop **all** users of the data and cache directories. Keep the matching
   executable and a verified, untouched backup of both complete directories
   on storage suitable for restoring their original filesystem identities.
   Include the journal, object bodies, store state and recovery files.
   Preserve the original installation until rollback has been qualified.
   The command checks only the independent journal copy byte for byte.
2. As the trusted filesystem owner, verify the original pairing from
   deployment records. Legacy journals contain no historical pair or account
   ID. A contradictory newest active local version or delete prevents binding.
   A provenance-only journal cannot prove its own origin. Stop if you cannot
   establish the original pair and destination, or if evidence is damaged.
3. In a clean local environment set the original `STOW_ENDPOINT`,
   `STOW_REGION`, `STOW_BUCKET` (unset for unrestricted scope),
   `STOW_UPSTREAM_ADDRESSING`, `STOW_ACCESS_KEY_ID` and credentials.
   Avoid inherited S3/AWS fallbacks. Keep live consent off. Use absolute paths.
   Run the review separately, with a regular, independent copy of the journal:

   ```sh
   stow-s3 bind-outbox /original/data /original/cache /backup/cache/outbox.json
   ```

   Check the journal and destination digests and counts on stderr. Compare
   the journal digest against the backup and verify every destination field
   before accepting the 64-character review fingerprint on stdout. The
   fingerprint covers both paths and directory identities, the data snapshot,
   original journal and backup stamps, journal bytes and destination.
   Never pipe review into confirmation.
4. Only after that review, supply the exact fingerprint as the last argument:

   ```sh
   stow-s3 bind-outbox /original/data /original/cache /backup/cache/outbox.json REVIEW_FINGERPRINT
   ```

   Both calls take exclusive locks. They do not open the Store for recovery,
   start a listener, contact the upstream or grant delivery consent. This is
   separate from `migrate`. Confirmation durably replaces just the journal.
   Field 8 initially contains the exact old JSON (schemas 0–3) or framed
   schema-4 bytes. The next journal write encodes the decoded records under
   schema 5. Keep the independent backup. Missing journals and valid empty
   legacy journals without observations need no binding; zero-length files
   are corrupt.
5. Reopen **offline** with the same pair and configuration. Review pending,
   prepared and terminal entries before independently restoring scope,
   authorization and live consent. Binding leaves the original conditions,
   counters, flags and unknowns intact. A versionless active write cannot
   substitute current bytes. When eligible after binding, legacy prepares
   become review holds instead of inferring a commit from current data.
   Normal schema-5 prepares retain the existing publication recovery path.

If the process stops during replacement or the final reply is lost, retain
both copies and inspect offline. If still unbound, repeat review against the
untouched backup. A bound journal refuses another confirmation. On damage
or ambiguity stop and preserve evidence. Earlier readers reject schema 5.
Never downgrade in place. Rollback requires the stopped pre-upgrade pair
and matching executable; preserve and reconcile any newer local or remote
work separately before enabling delivery.

### Qualification and release notes

[Reconnect](../../conformance/native/reconnect.py) and
[ordering](../../conformance/native/outbox_order.py) replace M34's expected
503 replacement resend with a held entry and an unchanged origin.
[Recovery boundaries](../../conformance/native/recovery_boundaries.py)
retain the two-origin and same-ETag competitors, a transient HEAD failure,
a scripted first DELETE 412 and both DELETE reconciliation outcomes.
[Legacy cases](../../conformance/native/outbox_legacy.py) cover explicit
binding, interruptions and preservation. Historical receipts remain
`@blob:m34-recovery` and `@blob:m38-checkpoint`.

Before release, correct the public outbox guide's schema-4 conversion,
retry-after-503, DELETE and conflict claims, the run-through guide's
redirect policy and the general retry wording in the public contract.
Qualify browser mapping and metadata limits separately. This branch
decision does not change published guides or qualify a provider.

## M39 · Publish one selected offline revision

**Create a new remote key from local B while keeping C local.** The native
filesystem listener can hold one selected generation. Save B offline, select
it **online while B is still current**, wait for the durable receipt, then
save C locally. Reopen and request delivery explicitly. Reconnecting, asking
for status, reading the selection and retrying the ordinary outbox never
send the selection. The server cannot recover an unselected B after C wins.

**Protect the cache directory and its backups as object data.** Schema 6
stores the selected contents and metadata in `<cache-dir>/outbox.json`.
Base64 and integrity digests provide no encryption. Restrict access to the
data/cache pair, temporary copies, snapshots and backups. Keep credentials,
ready messages, object contents and signed requests out of logs. Expiry
ends API access to the copy and permission to send. It cannot guarantee
physical erasure. The [protected cache profile](../adr/0016-scoped-access-encrypted-cache.md)
requires separate qualification.

### Before opting in

1. Verify the original data/cache pair, upstream account, final route, key
   namespace and signing identity. An operator must trust the mapping behind
   the endpoint and the origin's enforcement of atomic conditional creation.
   A route fingerprint cannot detect a remapped tenant. Stop on uncertainty.
2. Stop the store and verify a complete backup of the pair and matching
   executable **before the first selection**. Follow the M38 stopped-store
   procedure above for unbound legacy journals. Binding selects nothing.
3. Start a writable filesystem `stow-s3 serve --mode run-through` listener
   with the original configuration. Separate application SigV4 credentials
   from upstream credentials. Use the listener's current application
   credentials on every reopen. The native listener has one application
   authority for all users. Only grant that authority to callers
   trusted for the whole pair. No admin token substitutes for it.
4. Keep live writes disabled while editing. Use `--offline` for disconnected
   saves. To select, reopen online with upstream read permission; no live
   write consent is needed. To send, reopen online with independent consent
   (`STOW_POLICY=mirrorWrites` and `STOW_ALLOW_LIVE_WRITES=true`) and suitable upstream read and create
   permissions. This also enables ordinary propagation: do not save C in
   that session. Use offline or local-only mode for C.

### Signed application requests

A successful local single-object PUT or full local GET/HEAD on the filesystem
run-through listener returns `x-stow-revision`. Treat its 32 lowercase hex
digits as opaque. It is a generation, independent of the content ETag and
S3 versioning. Use the PUT receipt to name that save. A later read identifies
the current generation only. A missing header cannot establish a selection.
A fresh identical save changes the generation. Do not resave B to publish it.

Use path-style `POST /bucket/key` on the same listener. Use canonical URI
encoding and no empty or dot path segments. Supply **exactly** one query
below in the order shown. Substitute a random 32-lowercase-hex `ID`, the
revision `REV` and the 64-lowercase-hex M38 destination digest `DEST`. The
digest uses the effective upstream configuration above, including the bucket
filter and access key ID. Provision the reviewed digest to the application
without giving it upstream secrets.

```text
?stow-publish=select&id=ID&revision=REV&destination=DEST
?stow-publish=status&id=ID
?stow-publish=read&id=ID
?stow-publish=send&id=ID
?stow-publish=cancel&id=ID
```

Sign with SigV4 header authentication for service `s3` and the local signing
region. Sign the host, `x-amz-date` and `x-amz-content-sha256` (SHA-256 of
zero bytes). Send an empty body. Use a fresh signature for every call. No
presigned POST, unsigned payload, duplicate controls, S3 operation markers,
other methods, workspace, local-mode or read-only listener. No SDK change.

Persist the request ID, key, expected revision and destination before
selection. Under the runtime and store publication locks the server checks
the generation again, verifies bytes and reserves the capture durably. A
stale selection, existing same-key outbox intent, occupied slot, unsupported
checksum or over-budget record is refused. While the capture is retained,
ordinary propagated changes to that key are blocked. Local-only edits can
proceed. Unrelated keys retain their own outbox behavior.

`select` and each active `send` require a bounded signed GET at the original
destination. Only a typed 404 with the native `Error` document containing
`NoSuchKey`, a message and the exact resource qualifies. Generic cache
absence, missing bucket, redirects, ambiguous responses, oversized reads
and authorization failures give no permission to write. An occupied key
cannot be selected. Before each PUT the server checks the existing
create-only condition again. A race is decided by `If-None-Match: *` on
the PUT itself. The condition never switches to a replacement or a fresh
validator. An intervening create followed by delete may be invisible.

### Results, uncertainty and retention

HTTP 200 returns a receipt for the named operation; check **both** `state`
and `effect`. `read` instead returns the retained body, type, user metadata,
checksum when recorded and the selected revision. Check these before
accepting the copy. `status` and `read` make no upstream requests.
Retained reads and bounded upstream observations share the server download
budget. HTTP 503 `SlowDown` leaves the capture intact. Retry after the
indicated delay. An upstream PUT returning HTTP 202 leaves delivery
`uncertain` with `effect: unknown`, even though the request was accepted.

| State | What the caller can conclude |
| --- | --- |
| `selected` | B is reserved. A local save of C can now proceed. |
| `uncertain` | A PUT may have taken effect. Repeat only explicit `send` for this ID after `retry_after_ns`, if still authorized. |
| `acknowledged` | The conditional PUT received the native HTTP 200 response. |
| `matched` | After an attempt, a complete read matched B. The writer is unknown. No second PUT was needed. |
| `conflict` | The key was occupied or the condition failed. Preserve both copies. Read B before cancellation or expiry. |
| `held` | A deterministic delivery error stopped further sends. Inspect independently. |
| `cancelled` or `expired` | No future dispatch or retained-copy read. Earlier effects can remain unknown. |

`effect` is `not_attempted`, `unknown`, `matched` or `acknowledged`. The
server durably records possible dispatch **before** issuing a PUT. A crash
between those steps can leave `unknown` even if no packet left the process.
The runtime mutex covers admission, I/O and result publication. Cancellation
that wins prevents dispatch. Otherwise it waits for the admitted operation;
it cannot retract an upstream effect. The pair stays exclusively owned
through dispatch. The deadline bars a new attempt; it cannot stop a request
already in flight. A lost upstream reply requires a complete signed read on
the next eligible send. Only confirmed absence allows another guarded PUT.

`sha256` covers B's bytes. The `representation` digest also lets a caller
compare an independent observation after reclamation. Hash the UTF-8 compact
JSON string array of the body digest, effective content type, checksum
algorithm and base64 value (empty strings when absent), followed by alternating
lowercase `x-amz-meta-…` header names and values in stored metadata-key order.
Use the [native encoding](../../blood/app/publish_record.blood) and compare
the exact fields. An observed match for B says nothing about C.

After a lost caller response or HTTP 500 durability failure, use `status`
first. Repeating an identical `select` returns its retained receipt; different
input under that ID conflicts. Never reuse an ID, even after reclamation.
HTTP 404 on lookup means unknown outcome. HTTP 410 on `read` means released.
A 409 can indicate a stale version, held route, quota or backoff. Check
the reason and receipt. A 502 during verification cannot prove absence.
Resolve authority failures before proceeding. Compare local and remote
copies independently. Starting over requires a deliberate new operation
against verified absence. No automatic merge, replacement or rebase.

- One slot per pair for at most 24 hours from capture, including offline
  downtime. Maximum 1 MiB of bytes and 16,384 bytes of encoded metadata.
  The schema-6 extension is bounded to 1,700,000 bytes. These are logical
  limits; allow space for durable replacement and the ordinary journal.
- Reserve a receipt at selection. Up to 64 records including the active
  one, at most 4,096 encoded bytes each, with 128 bytes reserved for state
  changes at admission. Full capacity refuses a new selection.
- Acknowledgement, match or cancellation releases the slot. Conflict and
  held copies remain readable until cancellation or the original deadline.
  `expires_ns` and `retry_after_ns` are decimal Unix nanoseconds. A trusted
  system clock is required. Reclamation runs on an eligible reopen, publication
  request or ordinary propagation prepare. No background timer runs while
  stopped. Attempt evidence and digests remain for up to seven days after
  release, including when downtime crossed the deadline. No terminal receipt
  contains object bytes, user metadata or credentials.
- First durable selection writes `STOWOUT6` with the existing outbox fields
  and a checksummed publication record in field 9. Schema 6 persists even
  when empty. Ordinary schema-5 stores stay on schema 5 until opt-in.
  M38 readers refuse schema 6. Never downgrade in place. Restore the
  verified pre-upgrade pair with its matching executable and reconcile
  newer local and remote work separately. A changed pair or destination
  cannot be used to transfer the reservation.

### Reproduce the application workflow

From the checkout root, build with `make build`. Use Python 3.12 with the
existing pinned `conformance/native/parity-requirements.txt` environment.
The example includes the M40 inquiries described below. On an M39-only
binary, omit the `status()` calls and assertions about their results.
Save the following as a temporary Python file and run it from the checkout
root. The fixture starts disposable loopback listeners, handles readiness
privately and stops each listener before reopening. The application uses
ordinary signed object calls and a signed HTTP POST. Only the final session
enables synthetic live writes. Keep the temporary file outside the checkout.

```python
import hashlib, json, secrets, sys, tempfile
from http.client import HTTPConnection
from pathlib import Path
from urllib.parse import urlsplit

from botocore.auth import SigV4Auth
from botocore.awsrequest import AWSRequest
from botocore.credentials import Credentials

sys.path.insert(0, "conformance/native")
from native_process import server
from readback import pair_server
from stores import s3_client

binary = Path("bin/stow-s3").resolve()
target = dict(Bucket="bucket", Key="map.bin")
operation = secrets.token_hex(16)  # persist before selection in a real app


def control(ready, action, extra=""):
    return post(ready, f"stow-publish={action}&id={operation}{extra}", action == "read")


def status(ready, revision, destination=None):
    query = f"stow-revision=status&revision={revision}"
    if destination:
        query += f"&id={operation}&destination={destination}"
    return post(ready, query)


def post(ready, query, read=False):
    path = f"/bucket/map.bin?{query}"
    request = AWSRequest(method="POST", url=ready["endpoint"] + path, data=b"",
                         headers={"x-amz-content-sha256": hashlib.sha256(b"").hexdigest()})
    creds = Credentials(ready["access_key"], ready["secret_key"])
    SigV4Auth(creds, "s3", "us-east-1").add_auth(request)
    url = urlsplit(ready["endpoint"])
    assert url.scheme == "http" and url.hostname == "127.0.0.1"
    conn = HTTPConnection(url.hostname, url.port, timeout=10)
    try:
        conn.request("POST", path, body=b"", headers=dict(request.headers))
        with conn.getresponse() as response:
            if response.status != 200:
                raise RuntimeError(f"HTTP {response.status}")
            return response.read() if read else json.load(response)
    finally:
        conn.close()


def verify(client, letter):
    reply = client.get_object(**target)
    assert reply["Body"].read() == letter.encode()
    assert reply["Metadata"] == {"revision": letter}


with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp)
    args = ["serve", "--host=127.0.0.1", "--port=0", "--data-dir", root / "origin"]
    with server(binary, args) as (origin, _), s3_client(origin) as remote:
        remote.create_bucket(Bucket="bucket")
        route = ["stow-s3-v1", origin["endpoint"], "us-east-1", "bucket", "path", origin["access_key"]]
        dest = hashlib.sha256(json.dumps(route, separators=(",", ":")).encode()).hexdigest()
        with pair_server(binary, origin, root, flags=("--offline",)) as (ready, _), s3_client(ready) as local:
            local.create_bucket(Bucket="bucket")
            put = local.put_object(**target, Body=b"B", Metadata={"revision": "B"})
            rev = put["ResponseMetadata"]["HTTPHeaders"]["x-stow-revision"]
        with pair_server(binary, origin, root) as (ready, _):
            selected = control(ready, "select", f"&revision={rev}&destination={dest}")
            assert selected["state"] == "selected" and selected["revision"] == rev
            assert selected["sha256"] == hashlib.sha256(b"B").hexdigest()
        with pair_server(binary, origin, root, flags=("--offline",)) as (ready, _), s3_client(ready) as local:
            put = local.put_object(**target, Body=b"C", Metadata={"revision": "C"})
            current = put["ResponseMetadata"]["HTTPHeaders"]["x-stow-revision"]
            assert control(ready, "read") == b"B"
        with pair_server(binary, origin, root, mirror=True) as (ready, _), s3_client(ready) as local:
            working = status(ready, current)
            assert working["scope"] == "working" and working["delivery"] == "unknown"
            assert working["readability"] == "working" and working["sha256"] == hashlib.sha256(b"C").hexdigest()
            retained = status(ready, rev, dest)
            assert retained["commit"] == "confirmed" and retained["readability"] == "retained"
            assert retained["sha256"] == selected["sha256"] and retained["delivery"] == "not_attempted"
            assert control(ready, "status") == selected
            result = control(ready, "send")
            assert result["state"] == "acknowledged"
            assert status(ready, rev, dest)["delivery"] == "acknowledged"
            assert status(ready, current)["delivery"] == "unknown"
            verify(local, "C")
            verify(remote, "B")
            print("PASS: acknowledged B; working copy C")
```

[Selected publication](../../conformance/native/selected_publication.py) adds
lost replies and competing metadata. [Admission controls](../../conformance/native/publication_controls.py)
cover malformed requests, denial, contention, expiry and restart. These
tests qualify native loopback only. Other providers, browser history,
general version selection, multipart publication and metadata-safe
replacement remain outside this profile.

## M40 · Check one revision from the application

Keep the `x-stow-revision` returned by each local save. To check that
generation, send an empty path-style POST with the [same application
signature and path rules](#signed-application-requests) as M39. Sign the
entire query, host, date and empty payload digest. Use one of these exact
forms in the order shown:

```text
POST /bucket/key?stow-revision=status&revision=REV
POST /bucket/key?stow-revision=status&revision=REV&id=ID&destination=DEST
```

`REV` and the publication `ID` are each 32 lowercase hex digits. `DEST`
is the 64-lowercase-hex M38 destination digest. Supply both `ID` and
`DEST` or neither. The native filesystem run-through listener checks
the configured bucket grant and current application signature online
or offline. No admin token or live-write consent is needed. As with
M39, local mode, workspace and `--read-only` listeners reject this POST.

HTTP 200 returns JSON. For example, after selecting B and replacing it
locally with C, the operation inquiry for B can return:

```json
{
  "scope": "publication",
  "revision": "11111111111111111111111111111111",
  "commit": "confirmed",
  "readability": "retained",
  "delivery": "not_attempted",
  "sha256": "df7e70e5021544f4834bbee64a9e3789febc4be81470df629cad6ddb03320a5c"
}
```

Check `scope` and `revision` before interpreting the three answers:

- **`commit`**: `confirmed` requires that exact generation in the current
  committed snapshot or an exact, still-valid M39 receipt proving it was
  selected. A damaged body can leave commit evidence intact. `unknown`
  does not establish failure.
- **`readability`**: `working` means the current object was verified in
  full. `retained` means the active selection supplied the verified bytes.
  `unavailable` means the requested sources do not offer this generation.
  `unknown` means verification was inconclusive, including unsupported
  sizes, unverified bodies and unsupported multipart validators. Only
  verified bytes include `sha256`. Compare it with a digest saved by the
  application. The result cannot pin a subsequent read.
- **`delivery`**: `acknowledged` records the native PUT 200 for this
  operation. `matched` records an earlier complete observation with unknown
  authorship. `not_attempted` applies only to this operation. `unknown`
  covers possible effects and lack of evidence. None describes current
  remote contents. An empty ordinary queue supplies no delivery evidence.

With `scope: working`, only the working store is checked. Delivery is always
`unknown`. With `scope: publication`, the operation must match the original
pair, route, bucket, key and generation. A verified working copy takes
precedence. A missing or damaged working body can fall back to the verified
selection until its original deadline. Release or expiry of that copy
does not erase a live receipt. The same bytes saved again are a different
generation, even when ETags match.

| Inquiry after saving C | Commit | Readability | Delivery |
| --- | --- | --- | --- |
| C, working scope | confirmed | working | unknown |
| B, working scope | unknown | unavailable | unknown |
| B, publication scope before send | confirmed | retained | not_attempted |
| B, lost success reply | confirmed | retained | unknown |
| B, explicitly reconciled | confirmed | unavailable | matched |
| B, separate acknowledged run | confirmed | unavailable | acknowledged |

A generic HTTP 404 for an operation means its evidence could not be
established. Missing, forgotten, mismatched and damaged evidence cannot
prove a failed send. Ask separately in working scope for local information.
HTTP 503 `SlowDown` means the inquiry could not acquire the locks or byte
allowance. Retry with a fresh signature after the indicated delay.

Verification is limited to 1 MiB of object data and 2 MiB each for the
snapshot and, when requested, journal. Oversized evidence can yield
`unknown`. The inquiry compares the files with the validated listener
state and never refreshes, repairs, prunes, binds, probes the destination
or dispatches work. The ordinary listener's startup recovery and independently
authorized activities still run. No format change is required.

## M41 · Verify selected objects offline

Use this recipe when the application controls the native filesystem
run-through listener and has an independent record of the expected
objects. It uses ordinary path-style SigV4 `GetObject` requests with
application credentials. No admin token, write consent, publication ID
or new status API is needed.

From the checkout root, run `make build`, then use the same pinned Python
3.12 environment as the M39 example:

```sh
python -B conformance/native/selective_cache.py
```

The [executable example](../../conformance/native/selective_cache.py)
creates disposable loopback stores. Its setup writes three synthetic
objects directly to the origin and creates the local bucket. The proxy
then admits only the two selected signed GETs. The example stops each
listener before reopening the same pair. The conformance suite also runs
fault and local-edit controls separately, including a deliberately refused
synthetic DELETE.

### What the caller does

1. Keep a trusted selection outside the cache. Here it contains `bucket`,
   `map.bin` and `legend.bin`, reference bytes, their lengths and SHA-256,
   `application/octet-stream`, the complete `fixture` metadata and the
   base64 SHA-256 checksum. Do not learn the expected values from the
   responses being checked. In production protect the selection and the
   launch configuration from substitution.
2. Use an authorized local bucket and a fresh, dedicated pair of distinct
   `--data-dir` and `--cache-dir` directories for this destination. Record
   both paths and the M38 destination digest before preparation. The
   example fixes region, bucket and path addressing and binds the endpoint
   and upstream signing ID. Compare that record with the intended launch
   before reopening. Refuse a changed route or pair. Never reuse an old
   cache for a new account. Matching names alone cannot detect directories
   replaced behind the application.
3. Start `serve --mode=run-through` with read-through caching, no upstream
   watch, prefetch or live writes, and `--cache-max-objects=2`. Request
   `map.bin`, then `legend.bin`, one full GET each. No listing, prefix
   expansion, range or HEAD is necessary. Stop on a failed preparation.
   M33 operator prewarm is optional; neither warm counts nor successful
   online reads establish offline survival.
4. Stop the listener. Reopen with the same configuration plus `--offline`.
   Use the new listener's application credentials. For **each** selected key
   call `client.get_object(Bucket="bucket", Key=key, ChecksumMode="ENABLED")`.
   Require HTTP 200, consume and close the complete stream, check actual
   length and `ContentLength`, compare bytes and SHA-256 with the trusted
   record, and check `ContentType`, `Metadata` and `ChecksumSHA256`.
   The fixture requires that checksum. For objects without a stored checksum
   still verify the full digest. A local `x-stow-revision` identifies a
   working save: report it separately and preserve it. Never overwrite it
   to force a cache hit.
5. Report results by key. HTTP 404 means the caller cannot open that key
   here; a pending deletion can also cause this. Denial, damaged data,
   incomplete reads and mismatches do not qualify. Keep them distinct
   from verified results. Never retry through an online listener or send
   pending work to make verification pass.

| Object budget | `map.bin` offline | `legend.bin` offline |
| --- | --- | --- |
| 2 | verified | verified |
| 1 | HTTP 404 | verified |
| 2 with expired entries | HTTP 404 | HTTP 404 |

Both preparations fetched exactly `GET /bucket/map.bin` and
`GET /bucket/legend.bin`. Neither requested `notes.bin`. Offline checks
made zero origin requests. This order produced the survivors shown;
always check every key again. Normal cache reads can expire entries.
A verified result gives no pin, local commit, delivery receipt or proof
that the origin is still current.

**Trust boundary.** GET cannot attest to a separately managed listener's
destination or offline mode. In the baseline probe, changing the upstream
signing ID still allowed cached reads. Even an online revalidation HEAD
denied with 403 could return cached bytes to the local reader. Use fresh
stores for preparation and enforce local authorization independently.
If policy requires fresh remote authorization, or the application cannot
establish the listener configuration, refuse this workflow.

## M42 · Synchronize from an embedded Blood application

[Fieldbook](../../examples/fieldbook/main.blood) uses the public Blood
packages directly. It never runs a Stow listener, CLI or sidecar. From
the checkout root with Blood 0.0.26, the pinned package dependencies
already fetched and Python 3 available, run:

```sh
bash examples/fieldbook/check.sh
```

The [build script](../../examples/fieldbook/check.sh) stages `stow_core`,
`stow_app`, the existing lockfile and a separate consumer in a disposable
workspace. The [Python test](../../examples/fieldbook/check.py) owns a
synthetic loopback origin and invokes the application afresh for each
step. The application uses fixed synthetic credentials and accepts only
literal `127.0.0.1` HTTP endpoints. The origin checks the signing ID and
conditional create header; it does not implement provider authentication.

### Where the application boundary is

- **Direct Store:** the trusted host opens its own filesystem store,
  checks usage and creates the local bucket. These calls have no SigV4
  authorization or automatic delivery. Use `Store.shared` to give the
  same state to the request handler.
- **Signed in-process requests:** build a bounded request with
  `sign_upstream_request`, preserving the ordered M39/M40 selector on
  the wire. Parse it with `http.next_request` and `http.Request.from_wire`.
  Pass it to `handle_stow_http` with independent application credentials,
  run-through configuration and a shared `RunthroughRuntime`. No bytes
  go to a local socket. The handler performs the normal signature checks.
  The example accepts fixed operations only and disables trusted loopback
  administration.
- **Network access:** `RunthroughRuntime.open` receives the offline
  decision explicitly. Offline steps also provide an empty `http.Client.Stub`
  instead of a network transport. Online steps use a scoped `ClientFetch`.
  Opening online starts no worker. Consent defaults to false on each open.
  Only an explicit send gets both valid authority and consent for the
  original destination. Never carry consent across invocations.

### Reproduce the evidence

Prepare `map.bin` and `legend.bin` with two signed GETs. Reopen offline,
check the exact bytes and PUT B at `draft`. An online GET of that local
revision produces no upstream request. Select B with a new operation ID
and the original route digest. Selection observes a precise `NoSuchKey`.
Save C offline. Keep both revision IDs. A missing application signature
and missing consent each produce 403. A changed upstream signing ID
produces 409. None changes the journal or contacts the origin.

The harness uses a fixed ID once per disposable pair. Use a unique ID
per operation in a real application. The same signed send gives these
results across three independent runs:

| Origin at send | Upstream requests | B after offline restart | C after offline restart |
| --- | --- | --- | --- |
| Absent, PUT 200 | GET, PUT with `If-None-Match: *` | confirmed, unavailable, acknowledged | confirmed, working, unknown |
| Competing create | GET only | confirmed, retained, not_attempted | confirmed, working, unknown |
| Absent, PUT applied, reply dropped | GET, conditional PUT | confirmed, retained, unknown | confirmed, working, unknown |

The test checks the upstream bytes separately. The application cannot
infer that the dropped PUT succeeded. It preserves `uncertain` and
does not retry. Reopening online to read C sends nothing. M40 checks
both revisions offline and verifies the digests of the readable copies.

### Host responsibilities and limits

- Use a private, dedicated pair. Take `lock_dir` on data then cache before
  either open. Hold both advisory locks through response consumption.
  Release shared runtime and store handles before unlocking in reverse
  order, including failures. The harness holds each lock from another
  process, checks refusal, then verifies C after release and after errors.
- The original M42 operations dispatch one request per invocation.
  Readiness, synchronization reports and recovery can issue several
  requests in sequence under the same locks. Fieldbook constructs small
  bodies, bounds revision input, sets `max_request_bytes` to 64 and checks
  a 65-byte negative case (`400 EntityTooLarge`). Store limits are 4 KiB
  and four objects; cache limits are 4 KiB and two objects. These are
  logical limits, separate from journal space and process memory.
- `handle_stow_http` uses caller-owned replies. Budget for the complete
  buffered cold fetch (8 MiB in this toolchain) before dispatch. Publication
  observations have the existing 1 MiB limit. Fieldbook refuses a response
  body above 4 KiB before copying it to output; the test exercises 4,097
  bytes. That output check happens **after** buffering. A concurrent host
  must separately budget outstanding bodies, headers and copies until
  drained. This example provides no managed-listener admission queue.
- Fieldbook never schedules ordinary mirror writes. It refuses a nonempty
  ordinary outbox. The public runtime opener does not perform the listener's
  full startup sequence for prepared intents, publication cleanup or pair
  validation. Keep the original private pair together. M39 and M40 check
  publication identity on dispatch. Preserve unexpected state for the
  existing recovery workflow; do not transplant journals, reset the pair
  or reconstruct recovery in the caller.

## M43 · Keep one verified copy outside the cache

Fieldbook uses a third private filesystem Store, `ROOT/kept`, alongside
`ROOT/data` and `ROOT/cache`. The application owns this copy. Cache
eviction can remove the original entry without touching it. The retained
generation belongs to the third Store. It conveys no right to publish,
retry a write or replace a working object.

Run `bash examples/fieldbook/check.sh` with the M42 prerequisites. The
[retention checks](../../examples/fieldbook/retention.py) run after the
embedded publication cases. Each command opens and closes its own handles.
The harness creates a private temporary root and removes it at exit.

### Application calls

These are commands on the staged example executable `book`, not new
`stow-s3` commands. `ENDPOINT` and `DEST` are the original synthetic
loopback endpoint and M38 digest from Fieldbook. `ID` is a fresh,
caller-recorded 32-character lowercase hex save request key. Keep it
separate from any publication ID.

| Command | Result |
| --- | --- |
| `book ROOT init` | Initialize the empty, private `ROOT/kept` directory supplied by the caller (mode 0700). |
| `book ROOT ENDPOINT DEST keep-map ID` | Read `bucket/map.bin` offline with normal signed application credentials, verify it and return the retained generation. `keep-legend` selects `legend.bin`. |
| `book ROOT inspect` | Return `empty` or verified object metadata including the key, `version_id`, byte length, type, user metadata and checksum. |
| `book ROOT read KEY VERSION` | Recheck the retained representation and emit its exact bytes for that generation. |
| `book ROOT resolve KEY ID` | After a lost keep reply, return the generation only if the receipt still names the verified current copy. |
| `book ROOT release KEY VERSION` | Verify the current generation and body under the lock, then delete that copy. |

Only capture needs the live pair. It runs offline with the stub transport.
The other calls open just the private Store. Protect the parent directory
and use distinct, dedicated directories. Do not substitute directories or
share this Store with a writer that ignores `lock_dir`. Capture takes the
data and cache locks first, then the private lock. Each private operation
holds that lock from before open through its last Store access. The public
delete is unconditional; cooperative ownership makes the preceding exact
generation check valid through deletion.

### What is protected

The [example catalog](../../examples/fieldbook/kept.blood) fixes the
bucket, keys, lengths, base64 SHA-256 digests, content type and complete
user metadata (`edition=atlas-1`) independently of the cache. These two
small UTF-8 fixtures fit a **one-object, six-byte** logical limit. The
caller checks a full 200 response and refuses local overrides, missing or
mismatched evidence and excessive length. Store checksum verification
compares the bytes with the trusted digest. `quota_target` and
`over_quota` check projected use. The absence guard also prevents a
same-key replacement, for which ordinary quota accounting could credit
the old size. Inspection, reading, resolution and release verify the
owned full body and metadata again.

The control first proves that a previously readable map can disappear
when only one cache object fits. With a private copy, the same offline
cache miss leaves `read` able to return the map. A second selection is
refused while full. Releasing the exact generation makes room for the
legend. Throughout, the fixture compares the live snapshot and journal
byte for byte, reopens C and checks the still-selected publication of B.
No retention operation contacts the origin.

### Failure and rollback

- On `Full`, `SaveConflict`, `Busy` or a verification failure, keep the
  prior copy. Never evict it automatically. Reopen and inspect before
  deciding whether to release it. An unreadable Store is not empty.
- If a keep reply is lost, resolve the original key and ID. Missing or
  inconclusive evidence does not establish failure. A historical receipt
  cannot recreate released bytes. For a lost release reply, inspect again.
  Absence describes current availability only; a different generation
  requires a new decision even if its bytes and ETag match.
- Stop on missing, damaged or inconsistent state. Preserve the directory
  for investigation. Do not initialize over it, copy raw files between
  Stores or continue delivery from recovered bytes. To roll back the
  application, stop using the private directory and preserve it separately.
  The original data/cache pair needs no conversion or journal rewrite.
- The logical limit reserves no physical disk space. Snapshot, staging and
  receipt storage are additional. The existing save-request bounds
  (1,024 entries, 8 MiB total budget, 64 KiB per entry) can refuse a new
  save even after a release. Release frees the object slot, not receipts.
  There is no automatic expiry, cache pin, backup, portable recovery or
  key management. The M39 capture, cache eviction pauses and workspace
  holds have separate lifetimes and purposes.

## M48 · Read a catalog fixture from one explicit source

Use the staged Fieldbook executable and original `ROOT`, `ENDPOINT`
and `DEST` from M43. Choose **one** source per call:

```text
book ROOT ENDPOINT DEST catalog cache map.bin
book ROOT ENDPOINT DEST catalog retained legend.bin
```

Both sources accept `map.bin` or `legend.bin`. Success prints one line,
for example `cache|map` or `retained|legend`. The text after `|` is the
complete UTF-8 fixture; the final newline is framing. Failure returns
nonzero with no result. A caller that needs a particular generation
must still use `read KEY VERSION`. An identical replacement can satisfy
a catalog read while the former version and save receipt remain stale
for `read`, `release` and `resolve`.

**Why the caller chooses.** After eviction the signed offline GET for
`map.bin` returns HTTP 404, `NoSuchKey`, “The specified key does not
exist”, resource `/bucket/map.bin`. A pending delete and a cache miss
both return `ObjectNotFound` in
[`rt_resolve_source`](../../blood/app/cache_read.blood).
[`runthrough_read`](../../blood/app/s3_runtime.blood) maps them to the
same reply. Never use this reply or any other failure to switch sources.

- `cache` issues the ordinary signed offline full GET. Only a 200 with
  the catalog type, complete metadata, checksum and length is eligible.
  The example recomputes SHA-256 over the complete body and rejects
  partial responses and working revisions.
- `retained` explicitly asks for the application's private representation.
  It verifies the current private object against the same catalog under
  the M43 lock. It makes no HTTP request, does not refill the cache and
  says nothing about current working state, freshness or delivery.

Keep the original dedicated directories together. Both choices take
the data and cache locks in that order, verify the route and journal,
refuse local overrides and ordinary outbox entries, and require the
fixture's existing positive observation. This prevents an offline hit
from initializing missing provenance. The observation identifies prior
use of this key; it cannot prove the directories belong together.
`retained` takes the private lock last. The example refuses missing
state, over-budget stores and recovery work. Use M43 separately for
generation-based recovery without the live pair.

Run `bash examples/fieldbook/check.sh` with Blood 0.0.26. The
[checks](../../examples/fieldbook/retention.py) start a new process for
each call, compare the filesystem tree and check for zero origin calls.
They cover cache hits, eviction, retained recovery, release, damage,
wrong selection and destination, contention, pending deletion and a
working override. Draft C and pending publication B survive unchanged.

## M50 · Check the map and legend together

Before disconnecting, use the same staged executable and dedicated
directories as M48. Supply **two** sources in order: `map.bin` first,
`legend.bin` second. Each must be `cache` or `retained`.

```text
book ROOT ENDPOINT DEST readiness cache cache
book ROOT ENDPOINT DEST readiness retained cache
```

For example, after cache pressure the first command can exit 1 with:

```json
{"ready":false,"items":[{"key":"map.bin","source":"cache","outcome":"http_404"},{"key":"legend.bin","source":"cache","outcome":"verified"}]}
```

If you previously kept the map, the second command can exit 0 with:

```json
{"ready":true,"items":[{"key":"map.bin","source":"retained","outcome":"verified"},{"key":"legend.bin","source":"cache","outcome":"verified"}]}
```

Require exit 0 and one complete JSON line with both items `verified`.
Exit 1 means the check ran but at least one item could not be verified.
`http_N` records the actual unsuccessful offline GET status, including
404 or 503. A 404 cannot distinguish eviction, masking or deletion.
`unverified` covers a failed representation check, `unobserved` lacks
positive prior evidence, and `local_override` means a working object
takes precedence. There is no automatic retry or source switch.

On invalid input, contention or a failed shared precondition, both
outcomes are `unchecked` and the command returns a higher nonzero code.
An omitted or unsupported source appears as `missing` or `invalid`.
Treat missing or truncated output as failure. A damaged private store
can prevent the entire check from opening safely.

Fieldbook holds data, cache and, when selected, kept locks in that order
through both checks and the verdict. The report describes that interval
among cooperating owners. It reuses the signed offline GET and private
verification from M48, with separate catalog expectations for each key.
The default retains one object. To retain both, initialize a fresh
[budgeted profile](#m51--keep-both-copies-within-a-budget). An identical replacement
can verify while an old generation remains stale. A successful check
neither reserves future access nor establishes remote freshness, local
commitment, synchronization or delivery.

Run `bash examples/fieldbook/check.sh` on Blood 0.0.26. The
[application checks](../../examples/fieldbook/retention.py) compare the
tree and synthetic origin calls across fresh processes, including a
second cache check after mixed success to detect an unintended refill.

## M51 · Keep both copies within a budget

Use the M43 setup with a **fresh**, dedicated `ROOT/kept` directory
(mode 0700) and both fixtures already observed in the cache. Repeat
`--keep-budget COUNT BYTES` before `ROOT` on every private operation.
The limits are positive decimal integers up to 2 objects and 9 logical
body bytes. The sole private Store bucket, `fieldbook-COUNT-BYTES`,
binds that choice even after the last release. Without the prefix,
M43 still uses `bucket`, one object and six bytes. A different profile
cannot open or reinitialize an existing private Store. Keep existing
directories intact; use a separate setup to change limits.

Choose distinct 32-character lowercase hex request IDs and record each
with its key **before** capture. For example, with the M43 route:

```text
book --keep-budget 2 9 ROOT init
book --keep-budget 2 9 ROOT ENDPOINT DEST keep-map MAP_ID
book --keep-budget 2 9 ROOT ENDPOINT DEST readiness retained retained
```

The map occupies three bytes. At this point readiness exits 1 with
`verified` for the map and `unverified` for the legend. After a stop
or lost reply, reopen with the same limits and resolve the original ID:

```text
book --keep-budget 2 9 ROOT resolve map.bin MAP_ID
book --keep-budget 2 9 ROOT inspect
book --keep-budget 2 9 ROOT ENDPOINT DEST keep-legend LEGEND_ID
book --keep-budget 2 9 ROOT resolve legend.bin LEGEND_ID
book --keep-budget 2 9 ROOT ENDPOINT DEST readiness retained retained
```

Either order works. `resolve` returns the generation only if the
receipt is committed and the current copy still matches. If resolution
fails, inspect before deciding what to do. A missing reply alone never
authorizes a new capture. Complete the pair explicitly while the second
source still verifies offline. If it has been evicted, the partial set
stays incomplete. There is no automatic refill or eviction to make room.

Budgeted `inspect` returns a verified JSON array in key order, bounded
by the selected count. Check each `size` and `version_id`. The pair
uses 2 slots and 9 bytes. `2 8` runs out of bytes; `1 9` runs out of
slots. Both return `Full` on the second capture and preserve the first
copy and receipt. The unprefixed inspection format is unchanged.

After cache pressure or restart, repeat the last readiness command.
Require exit 0 and two `verified` results. To read or release one copy:

```text
book --keep-budget 2 9 ROOT ENDPOINT DEST catalog retained legend.bin
book --keep-budget 2 9 ROOT read map.bin MAP_VERSION
book --keep-budget 2 9 ROOT release map.bin MAP_VERSION
```

Use the generation returned by capture or resolution for `MAP_VERSION`.
Release verifies it under the private lock and leaves the legend alone.
An identical later capture requires a fresh ID and has a new generation;
the old release fails. Repeat readiness after any change.

Budgeted capture holds data and cache locks through the private
operation. It requires the original route, prior evidence, an unmasked
signed offline read and a verified private inventory. Stop on contention,
damage or uncertain state. The M48/M50 source rules still apply. Each
capture commits separately. The budget covers logical object bodies;
it neither reserves disk space nor pins cache entries. Receipt history
and filesystem overhead remain separate. Run `bash examples/fieldbook/check.sh`
on Blood 0.0.26 for the [budget controls](../../examples/fieldbook/budget.py).

## M52 · Inspect synchronization offline

Use the M42 fixture's original `ROOT`, loopback `ENDPOINT` and route
digest `DEST`. Record the generation from each save and the ID used
to select B. Pass C first, then B, then the operation ID:

```sh
book "$ROOT" "$ENDPOINT" "$DEST" sync draft "$C" "$B" 0123456789abcdef0123456789abcdef
```

`draft` is the key in `bucket`. The example uses the literal bodies
`C` and `B`, distinct 32-character lowercase hex generations, and one
fixed operation ID per disposable pair. A new save of the same bytes
has a different generation. Check the returned identities against your
records before using any answer.

For example, after losing a PUT reply, the single JSON line looks like
this (formatted here with illustrative IDs and destination):

```json
{
  "bucket": "bucket",
  "key": "draft",
  "destination": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "id": "0123456789abcdef0123456789abcdef",
  "working": {
    "scope": "working",
    "revision": "cccccccccccccccccccccccccccccccc",
    "commit": "confirmed",
    "readability": "working",
    "delivery": "unknown",
    "sha256": "6b23c0d5f35d1b11f9b683f0b0a617355deb11277d91ae091d399c655b87940d"
  },
  "publication": {
    "scope": "publication",
    "revision": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
    "commit": "confirmed",
    "readability": "retained",
    "delivery": "unknown",
    "sha256": "df7e70e5021544f4834bbee64a9e3789febc4be81470df629cad6ddb03320a5c"
  },
  "state": "uncertain"
}
```

C is verified locally. B's selection preserves its bytes, but the PUT
may have taken effect. Stop here; this command never retries or reconciles.
`state` belongs only to the specified B operation. The two `commit` fields
concern local saves. An empty `sha256` means no verified body was returned.

| Fixture with C current | B commit | B readability | Operation state | B delivery |
| --- | --- | --- | --- | --- |
| Selected, before send | confirmed | retained | selected | not_attempted |
| Competing create observed before PUT | confirmed | retained | conflict | not_attempted |
| PUT reply lost | confirmed | retained | uncertain | unknown |
| Later explicit observation matched | confirmed | unavailable | matched | matched |
| PUT 200 recorded | confirmed | unavailable | acknowledged | acknowledged |
| Capture expired, live receipt, cleanup blocked | confirmed | unavailable | unknown | not_attempted¹ |
| Receipt missing or forgotten | unknown | unknown | unknown | unknown |

¹ The expiry fixture had never attempted the PUT. Only an exact live M40
receipt supports that answer. Neither expiry nor conflict alone establishes
whether a PUT was attempted. `matched` cannot identify the writer.

Exit 0 means both inquiries and the operation state were verified, including
a reported conflict or uncertainty. Exit 1 means incomplete evidence;
use only the independently established fields. Higher codes indicate a
refusal or output failure. Treat absent, malformed or truncated output as
failure. An unknown state supplies no basis to send again.

The [consumer](../../examples/fieldbook/sync.blood) holds the cooperative
data and cache locks across the signed working and publication M40 checks
and the signed M39 status check. It uses application credentials, no live
write consent, a read-only filesystem guard and an empty HTTP stub.
M39 status can attempt to persist expired-record cleanup. The guard denies
that write. An inaccessible status leaves `state` unknown; inconsistent
status content also suppresses the disputed delivery effect. Fieldbook
never decodes the journal for answers. A different pair cannot establish
the original selection. Unexpected ordinary outbox entries block inquiry.

Run `bash examples/fieldbook/check.sh` with the M42 prerequisites.
The [controls](../../examples/fieldbook/sync_check.py) compare the entire
fixture tree and check zero origin requests across each fresh invocation.
Only separate synthetic setup actions contact the loopback origin. After
the dropped reply, an explicitly authorized fixture action observes B
with one GET and no second PUT. The expiry rows were checked separately
with a disposable clock override. Nothing here establishes remote freshness,
delivery of C, ordinary outbox progress, other keys or future availability.

## M53 · Recover a selected draft after a lost reply

Use the staged Fieldbook executable and synthetic loopback setup from
M42. Keep the original data/cache pair together. Before selection, record
the original endpoint, destination digest, key `bucket/draft`, B generation,
operation ID and expected SHA-256 independently. Keep C's generation when
you save C. This example uses these fixture values:

```sh
ID=0123456789abcdef0123456789abcdef
SHA=df7e70e5021544f4834bbee64a9e3789febc4be81470df629cad6ddb03320a5c
```

### 1. Reopen offline and inspect

If the selection reply was lost while B is still current, use
`book "$ROOT" "$ENDPOINT" "$DEST" publication "$B"` first. This M42
command uses the fixed ID above. Require HTTP 200 and exact M40 publication
evidence for B, including its confirmed commit and verified digest.
`working` can be the source at this point. Stop on missing or inconsistent
evidence. Do not repeat selection or invent a replacement ID.

Once C has been saved, use the M52 inquiry in a fresh process:

```sh
book "$ROOT" "$ENDPOINT" "$DEST" sync draft "$C" "$B" "$ID"
```

Check the exit code, all identities and both revisions. Require confirmed,
readable working C. Read the operation state and B's delivery separately:

| What happened | Evidence in the fixture | Decision |
| --- | --- | --- |
| Selection committed; caller lost its reply | `selected`, `not_attempted` | Recover B locally. Decide separately whether to create it upstream. |
| Send committed its acknowledgement; caller lost the output | `acknowledged`, `acknowledged` | Stop. The retained slot was released. |
| Origin applied the PUT but its reply was dropped | `uncertain`, `unknown` | Preserve B. The application cannot tell whether the PUT took effect. |
| Competing create | `conflict`, `not_attempted` or `unknown` | Read B offline and preserve the competitor. Stop sending. |
| Later observation matched | `matched`, `matched` | Stop. The writer is unknown. |

A failed output write (exit 13) tells you nothing about delivery. Reopen
and inspect even if the command printed no receipt. A missing, expired or
unverifiable receipt never authorizes another send.

### 2. Read the retained B bytes offline

With the exact intent above and `publication.readability` equal to
`retained`, run:

```sh
book "$ROOT" "$ENDPOINT" "$DEST" recover-read draft "$C" "$B" "$ID" "$SHA"
```

Accept only exit 0 and the verified raw byte `B` (no added newline).
Capture stdout separately from live files; discard partial output.
The [recovery code](../../examples/fieldbook/recovery.blood) checks M52
again under the data and cache locks, then uses the signed M39 `read`.
It checks the representation, revision header, type, ETag, length, digest
and absence of unexpected user metadata or checksum headers. This works
during conflict without fetching, replacing C or releasing B. A matching
body saved under another generation cannot substitute for either revision.

### 3. Decide whether to authorize a send

**M39 `send` can create an object.** Use `recover-send` only with fresh
authority for this exact operation and permission to create B if the
original destination is verifiably absent. If observation alone is
permitted, stop at the offline checks. Do not use the bare M42 fixture
`send` as a recovery shortcut.

For example, after inspecting `uncertain` and respecting the recorded
`retry_after_ns` when available, the explicit decision is:

```sh
book "$ROOT" "$ENDPOINT" "$DEST" recover-send draft "$C" "$B" "$ID" "$SHA" uncertain --allow-create
```

For an inspected `selected` operation, use `selected` in that position.
The state must still match. The example uses fixed synthetic credentials
and signs a fresh application request. The flag conveys consent; it cannot
restore missing credentials or confer permission. Both recovery actions
recheck the original intent and verified B under cooperative ownership.
Only the explicit send enables live writes, for one M39 call. M39 enforces
the delivery window and backoff.

After a lost upstream success, the fixture's one signed GET matches the
full representation. No second PUT occurs. A verified `NoSuchKey` can
instead lead to a PUT guarded by `If-None-Match: *`. A competing create
can win between GET and PUT. Fieldbook never switches to overwrite.
A preflight error or an ambiguous reply supplies no permission to retry.

After a valid reply, Fieldbook disables consent and checks the receipt
against a fresh offline report. Exit 0 requires `matched` or `acknowledged`.
A nonzero exit can include a conflict or uncertain report, or no usable
output at all. Stop and inspect again. Do not loop or change the route,
operation ID, key or selected generation.

### Stop conditions and rollback

- Stop on lost authority, contention, changed pair or route, damaged
  metadata, stale intent, `held`, conflict or inconsistent evidence.
  Preserve the original stores and any competing object. Restore access
  through the authorized owner; never edit the journal to force progress.
- The 24-hour capture deadline includes offline time. Recover the bytes
  before cancellation or expiry if still authorized. M39 cancellation
  can prevent future dispatch and release the slot. It cannot retract an
  admitted request or establish the outcome of a lost reply. Fieldbook
  never cancels automatically. Receipt history also expires.
- To roll back the decision before sending, withhold consent and keep C
  local. After possible dispatch, there is no local rollback of a remote
  create. Preserve evidence and resolve separately; never delete or
  replace a remote object as compensation.

Run `bash examples/fieldbook/check.sh` on Blood 0.0.26. The
[recovery controls](../../examples/fieldbook/recovery_check.py) lose
application output after durable actions and separately drop an origin
reply. They compare filesystem trees, working C, retained B, origin
contents and exact request sequences across restarts. Separate disposable
clock, credential and response faults exercise refusal without adding
test switches to the executable. These checks do not simulate a crash
inside a durable write or a writer bypassing cooperative locks.

## M54 · Caller-defined offline collections

See the [Fieldbook collection guide](../../examples/fieldbook/README.md) for the
manifest, runnable example, source rules, private budgets and lost-output recovery.
