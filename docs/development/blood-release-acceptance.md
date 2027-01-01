# Blood release acceptance

Use these checks for the [working-storage plan](storage-foundation-plan.md#blood-release-sequence).
That plan owns assignments, order and status. This reference defines the evidence each team must return.

**Release rule:** one authorized operation must produce one explainable outcome.
Check the reply against the bytes, receipts, usage and state after reopen.
A faster response cannot compensate for a lost write, an omitted key or an exceeded limit.

[Decisions](#compatibility-decisions) · [Seven blockers](#release-blockers) ·
[Unconfirmed findings](#findings-to-reproduce) · [Structural review](#structural-review) ·
[Allocation](#allocation-and-ownership) · [Performance](#performance-experiments) · [Railway](#railway-measurements) ·
[Release and rollback](#candidate-qualification)

## Baselines and evidence

| Reference | Use |
| --- | --- |
| [Published Blood RC5](https://github.com/chester-hill-solutions/stow-s3/tree/0427e5b92ee30e4ada7981c24493f0781ea072bd) | Reproduce standalone defects at `0427e5b9`. File and line references below use this tree unless marked otherwise. |
| [Published Go v0.4.4](https://github.com/chester-hill-solutions/stow-s3/tree/1b7fc5ac47d52fffe317f71688653758452faa89) | Stable executable, migration source and rollback control. Keep the historical source revision `6914b1cb` separate. |
| RC5 source with Go 1.25.6 | Test `pkg/stow`, the linked C ABI, direct stores and public callers separately. A Go embedding result does not measure the old Go server. |
| [PR #214](https://github.com/chester-hill-solutions/stow-s3/pull/214) | At review on 2026-12-27, `main` was `05e24804`; head `5b3556b9` included Explorer after the tag. All 15 checks passed. Ordinary approval was outstanding. |

Use the private investigation packages under `output/`. Verify the ZIP digest before using a local copy.
The reports, fixture names and failure conditions below also specify the work for a checkout without those packages.

| Package | SHA-256 |
| --- | --- |
| `rc5-seams-2026-12-27.zip` | `b3986fc288d2f707c7a57fc6dc53aa785ecb4ef4f3b518857a887710ff75b228` |
| `rc5-speed-2026-12-26.zip` | `fa3f844686af206c1be60b5742c4605cbf72fbb8fff99284542a5f7e6a281f8c` |

The first package contains 271 Railway captures, including 19 unsuccessful jobs.
Keep the three submissions without original remote manifests (`joined-flow`, `incoming`, `rx-turns`)
outside the totals. `EXCEPTIONS.md` identifies the complete replacements.
Use `INTERFACES.md` and `tables/release-matrix.csv` to select the matching public call.
Follow `source` and `line` into `tables/release-rounds.csv` for the underlying pairs.
Consult `PROTOTYPES.md` before using a fixture. None of the 69 patches has release approval.
Run `uv run --no-project --offline python -B scripts/replay.py` from the extracted package for offline verification.
Expect 458 reproduced outputs by default. Follow `METHOD.md` for all 462 with the pinned source and compiler.
The second package covers sustained load separately.

For each change, preserve the smallest failing example in the owning test suite.
Run the positive control and the failure against the recorded base, then both against the fix.
Record inputs, expected and actual state, build identity and the first failure.
An independent reviewer repeats the decisive test. Keep changes individually reversible.

## Compatibility decisions

Record the choice, affected readers, supported versions, refusal behavior and rollback before implementing each disputed behavior.
The approved policies for this checkout are recorded below. Other recommendations still need a maintainer decision.

- Refuse destructive reset and implicit adoption. Keep legacy migration copy-only and managed reset synthetic-only.
- Refuse unsupported DELETE and completion conditions before mutation. Fail incomplete live listings with 502.
- Warn of local commit on mirror failure, including terminal rejection. Keep the durable recovery entry.
- Permit prewarm overage during a batch. Publish all planned evictions together on outer release or reopen, or refuse safely.

| Decision and owner | Recommendation | If unresolved |
| --- | --- | --- |
| Disk identity and downgrade · Storage | Prove ownership in the store that published the file. Require explicit verified conversion when copies lose identity. Test old writers against stopped copies with outstanding work. | Preserve uncertain files and recovery records. Block the affected mutation or conversion. Never silently upgrade or discard retirement state. |
| Missing multipart marker · Multipart | Approved: preserve IDs and require a restart with `400 InvalidArgument` if the key and ID no longer establish the position. | Reject silent lexical fallback. See the [multipart contract](../contracts/compat-contract.md). |
| Shared host writes · WASM | First qualify an exclusive owner enforced at the backing store across bridges. Support simultaneous writers only where the store can check current usage, predicates and publication atomically. | Refuse a writable configuration whose ownership cannot be enforced. Describe any narrowed support before release. A JavaScript queue cannot exclude another bridge. |
| Native TLS · HTTP | Reconcile [ADR 0021](../adr/0021-remote-exposure-requires-consent.md) with the [launcher guide](../running-and-probing.md#serving-beyond-loopback) and `blood/app/main.blood:808–941`. The ADR assigns TLS to the host; Blood exposes TLS flags. | Keep loopback as the default. For every remote bind retain explicit consent, operator credentials and an admin token. Require a documented transport scope before stable promotion. The pinned package warns that TLS and cryptography are unaudited and pre-alpha. |
| Verified HEAD · Clients and Storage | Review [ADR 0024](../adr/0024-multipart-checksums-are-object-state.md) before adding a checksum type to ordinary responses. Define which immutable versions can prove a full-object checksum. | Retain the verified GET fallback. This optimization can wait. |

## Release blockers

All seven groups require passing evidence for every affected delivery surface.
A team can prepare fixtures while a decision is pending. A green prototype alone closes no group.

### Storage and recovery

**W03/W16 · Storage.** RC5 retained 32 deleted or emptied 1 MiB bodies under a 2 MiB logical limit.
Four stores also retained 198 MiB of interrupted stages. These failures need separate recovery rules.

1. In `blood/core/store.blood:458–490,610–652`, capture the previous owner before replacing or removing metadata.
   Extend `blood/core/filesystem.blood:147–319,426–580`. Keep the prior committed version recoverable through the metadata decision.
2. Persist explicit retirements with the publication. Prefer any current live owner.
   Remove only a verified, retired canonical file under exclusive ownership.
   Protect against replacement between validation and removal. Preserve unknown files, links, directories and recreated keys.
3. Complete committed stages first on reopen. Treat abandoned temporary siblings separately.
   Require proof of the creating attempt. A filename, a scan for unreferenced files or a fresh identity observed on open is insufficient.
4. Bound pending records and physical bytes before admission. Refuse excess work before mutation.
   Sync the directory before retiring the record. On an uncertain fence, retain recovery evidence and block further writes until reconciliation.
   Preserve [layout checks and durability](../adr/0020-binary-object-records.md).

**Prove it.** Extend `blood_storage_quota_test.go` and `blood_migration_faults_test.go` in `conformance/bloodapp/`.
Exercise single, batch and repeated deletes, nonempty-to-empty overwrite, zero-length and migrated parts.
Interrupt before and after metadata publication, rename, unlink and directory sync. Inject full disk and denied access.
Use `scripts/hardstop.mjs`: four stores per build, a 1 KiB sentinel and a 2 KiB target.
Interrupt a 16 MiB replacement four times per store at a staging event. Reopen twice after each kill.
Require exact prior or committed bytes, all acknowledged writes, zero recoverable owned residue after successful recovery and zero unrelated deletions.
Block cleanup repeatedly, hit the declared limit, remove the obstruction and drain the backlog.
Check copied, migrated, substituted and older-reader stores. An unsafe downgrade must refuse without modifying evidence.

**Evidence:** `STORAGE.md`, `revised-reclaim`, `revised-recovery`, `hard-stop`, `retired-limit`.
Reject `clean`, `joined`, `sealed` and `layout` as release designs. Do not add `PartEntry.published`.

### Go embedding

**W02/W03/W16 · Go embedding.** A short result buffer can execute a mutation again.
Eight conditional requests reported failure after committing. The next write exceeded the in-memory limit in 12/12 cases.

1. Extend `blood/cabi/abi.blood:55–121` and `internal/storage/blood/blood.go:219–259,426–451` together.
   Negotiate `stow_blood_open_retaining` and `stow_blood_take_result` as optional ABI 1 entry points.
   Cover JSON, body, GET and range paths. Keep the existing legacy calling convention.
2. Reserve bounded result capacity per handle and across handles before effects.
   Serialize dispatch and retrieval per handle. A short take must write nothing and retain the same reply.
   Define consumption, abandonment, supersession, cancellation, allocation failure and close. Release each reservation once.
3. Capture a trap and its diagnostic in the same C call on the same OS thread.
   Test static linking as well as runtime negotiation. If the linked library lacks support, select a proven safe path or refuse before mutation.
4. In `internal/runtime/usage_state.go:32–38` and `workspace_usage.go:21–55`, distinguish a proven no-op from an uncertain effect.
   Reconcile both backends before admitting another mutation. Never redispatch a write to recover its response.

**Prove it.** Use `internal/storage/blood/blood_test.go`, direct C calls and `pkg/stow`.
Try 4,096 and 8,192 bytes of metadata, `If-None-Match: *`, ordinary PUT and small controls.
Require one revision advance per accepted write, one correct result, matching metadata and usage, and refusal of a second key under seven-byte and one-object limits.
Test old caller/new library, new caller/old library, exact and undersized takes, two handles, concurrent close, traps and unprivileged filesystem failures.
Build an existing consumer unchanged on Linux and macOS. Exercise `OpenFilesystem` with cgo enabled,
with cgo disabled and with a capacity namespace. Check the [selected backend and layout](../guides/filesystem-store.md)
before reopening. A different build must never silently create a second store over the first.

**Evidence:** `BINDINGS.md`, `scripts/abi-check.py`, `scripts/afterwrite.go`, `scripts/response_test.go`.
Use the negotiated `compact` pair as design evidence. Unconditional retention breaks legacy callers.

### Workspace admission and editing

**W03/W04/W20 · Workspace.** Six processes raced for one available slot. RC5 exceeded capacity in 24/24 races and misapplied 33/99 policy decisions.

1. Extend `blood/app/workspace_backend.blood:543–676` and the checkpoint publishers.
   Reuse the standing policy format and accounting in `pkg/stow/registry_policy.go:24–81`.
   Keep authorization separate from capacity. Preserve early refusal and clean provisional roots.
2. Under the registry publication lock, reread effective limits and retained usage, admit and register.
   Prepare may wait without another lock. Restore and existing lock holders must acquire without waiting.
   Apply the same rules to capture, import, delta application and restore. Authorize an exact replay before charging new capacity.
3. Replay all 24 races and 99 decisions. Require one winner per available slot, correct counts and no abandoned roots.
   Keep serial and uncapped controls free of spurious busy errors. Cover team isolation, invalid policy, corrupt retained records and replay at capacity.
4. RC5 silently accepted 15 repository-bearing manifests. Reuse the [post-tag refusal](https://github.com/chester-hill-solutions/stow-s3/blob/5b3556b9ac978fa08dcd5458a6fb14fc0b072c92/blood/app/workspace_backend.blood#L548-L558)
   at manifest decoding. Verify all 15 refuse before creating state, while empty and file-only manifests succeed.
   Keep the [Git capability distinction](../contracts/task-manifest.md#git-inputs) until detached, shallow, pinned local checkouts are independently qualified.

**W02/W26 · Editor and MCP.** Follow the [editing contract](../contracts/workspace-editing-contract.md)
and [journal rules](../adr/0022-a-file-save-journal-is-a-state.md).
Move publication out of `blood/app/mcp_workspace_files.blood:258–330`.
Extend the existing `workspace_file_save_barrier.blood:255–291` and use Go's `internal/storage/workspace/path_save_*` as interoperability fixtures.

1. Require the owning, `host_quiesced` editor. Verify current authority and roots before revealing a receipt.
   Bind the workspace, journal, path, request meaning, basis or replacement, bytes and permissions.
   Replay the exact original outcome before checking a consumed basis. Reject changed meaning without rewriting the receipt.
2. Validate current file identity, quota and mode. Reserve journal space and a fresh generation.
   Persist the prepared intent, then the publishing state. Sync the replacement and record published evidence before updating the index.
   Persist the terminal receipt before releasing pending space. Keep an unproved effect `unknown`, even if the bytes match.
   Resolve from durable evidence without rewriting the payload.
3. Reopen settled journals normally. Block foreign, malformed, aliased and pending journals.
   Use explicit recovery for pending saves. Release observations on close while preserving durable evidence.
4. Test same path and key across workspaces, lost replies, a blocked terminal receipt, and every interrupted transition.
   Require four generations for A/A/B/A, preservation of `0640`, rejection of 129 bytes under a 128-byte cap and a fresh session after 64 observations.
   Test the 1,025th terminal record, 8 MiB charged journal including pending space, and 64 KiB per record.
   Verify exact replay at capacity. Never evict a receipt to admit a write.

**Evidence:** `WORKSPACES.md`; `scripts/registries.mjs`, `scripts/policy.mjs`, `scripts/manifest.mjs`, `scripts/filesave.mjs`, `scripts/guarded.mjs`, `scripts/bounded.mjs`.
Extend `blood_workspace_locks_test.go`, `blood_mcp_workspace_files_test.go` and the HTTP editor tests.
Check CLI resume, serve, capture, recovery and destroy against the same journal.

### Checkpoint readers

**W23/W25 · Editor and MCP.** All three idle RC5 sessions refused expired reads but kept both leases until stdio closed.

1. In `blood/app/mcp_workspace.blood:465–535`, acquire the workspace lease before lookup, then the checkpoint lease before reading its manifest.
   Use one owner for setup failures, close, cancellation and the absolute deadline. Wake idle sessions without another request.
   Stop admission at expiry. Drain active filesystem calls safely and release both leases exactly once.
   Never reacquire the registry or capture gate while holding a reader lease. Capture must still succeed.
2. In `mcp_workspace_checkpoint_resources.blood:236–261,435–497,530–584`, pin the root and use descriptor-relative, no-follow opens.
   Verify the whole file with a 64 KiB block, retaining only the requested window of at most 64 KiB.
   Keep the 64 MiB verification cap and any narrower caller bounds. Recheck identity, mode, manifest, length and the earlier deadline before delivery.
3. Repeat three real five-minute idle sessions with stdio open. An independent process must acquire both exclusive leases before further input.
   Cover HTTP, close during a read, process exit, reacquisition, expiry during work and concurrent prune, destroy and capture.
   Require zero partial bytes on failure. Preserve durable holds. Check small files, cross-block ranges, EOF, replacement during read and corruption outside the range.

**Evidence:** [reader contract](../contracts/checkpoint-resources-contract.md), `WORKSPACES.md`, `scripts/expiryview.mjs`, `scripts/savedview.mjs`.
Extend `TestBloodWorkspaceReaderAndCheckpointLocksBlockDestroy`. `savedblock` addressed memory only.

### Watched listings

**W04/W16 · Cache.** Overlapping prefixes lost keys in 36/48 walks. Six more walks needed an empty final page.

1. In `blood/app/upstream_watch.blood:172–200` and `runthrough.blood:557–593`, seek into sorted complete scopes.
   Resolve local versions, tombstones and cache overlays before counting unique keys and common prefixes.
   Specify precedence for conflicting revisions and incomplete refreshes. Never install stale data over a local change.
2. Apply the page limit once. Count a grouped prefix once and derive the continuation from the last emitted item.
   Preserve bucket scope, freshness checks and offline behavior. Bound memory independently of the complete catalogue.
3. Extend `upstream_watch_tests.blood` and `blood_watch_test.go`.
   Require 96/96 exact live and offline traversals, correct `KeyCount`, advancing tokens and no spurious last page.
   Add refresh interruption, conflicting versions, deletion, concurrent overlay and delimiter cases. Require zero offline origin calls.
4. Test body prefetch separately. Hold the response for version A and queue
   a different key behind it. For an uncached key, test three foreground
   responses separately: GET `404`, HEAD `404` and HEAD reporting a version
   above the cache budget. For the fourth case, seed cached B and issue GET
   so that the upstream HEAD revalidates B. Release A, wait for the queued
   fetch and restart offline. Require three misses and B respectively.
   Check the journal for the two absences and the two newer validators.
   Verify that unrelated keys and later valid fills still work. Reject a
   partial or duplicate scan without replacing the last complete index.

**Prefetch ordering.** The published RC5 and private Y8 macOS executables
both returned A in these four cases. This checkout invalidates the matching
prefetch as soon as a foreground read passes bucket admission. The network
request can still finish. A failed read, trusted hit, hit with revalidation
disabled or fallback to a retained version can lose a useful fill. An
unchanged scan need not retry it. Repeat the four cases on the release build.
For operating limits, see the [watcher guide](../guides/run-through.md#optional-upstream-metadata-watcher).

**Missing timestamps.** Both [ListObjects](https://docs.aws.amazon.com/AmazonS3/latest/API/API_ListObjects.html)
and [ListObjectsV2](https://docs.aws.amazon.com/AmazonS3/latest/API/API_ListObjectsV2.html)
return [object metadata](https://docs.aws.amazon.com/AmazonS3/latest/API/API_Object.html)
with an optional `LastModified`. Exercise live, watched and reopened listings,
with and without a delimiter. Include an undated row, a dated row with
fractional seconds and a local object. Check the raw XML and an SDK client.
Require an absent field for the undated row and preserve every supplied valid
date. RC5 and Y8 sent an empty element in all 12 cases. The pinned AWS SDK
for Go v2 rejected those `200` responses. Keep local-only listings as controls.
This checkout omits the XML field when the timestamp is unknown, including
cache-only rows restored from a v3 store. Its insertion time still controls
expiration. Verify all 12 cases and four local controls. Neither a missing
date nor the stored insertion time justifies inventing a source timestamp.
Handling a malformed, nonempty upstream date remains a separate decision.

**Watcher scheduling.** Hold a page at a signed loopback origin and check
both reused and fresh connections. The watcher runs on HTTP shard zero.
A request assigned to that shard can wait for the held page. Avoid requiring
that request to release the page. Test a failed continuation and a dropped
first-page reply separately. For an eligible peer disconnect before any
response byte or interim header, allow one transport retry of the same GET
with the same token. If the page operation ultimately fails, discard the
pending scan. The next scan of that scope starts without a continuation
token. Verify the last complete index after restart.

**Saved index.** Reopen with watching enabled and disabled. Reject unreadable
files, partial scopes, duplicate decoded fields, null prefixes, duplicate
keys and a 100,001st key before changing any live scope or cached body.
Accept the 100,000-key boundary. Keep saved precedence, sort each scope,
and restore no trust. Validate incoming pages against the same key rules.
Remove a newer parent, a newer child and the middle of three overlapping
scopes. Repeat after reopen. Carry the newest rows and deletions into the
remaining scopes without leaking across buckets. If a deleted key could
reappear from the cache or a projected scope would overflow, require a
refusal and byte-identical saved index. A later persistence error can leave
the new projection in memory and the prior index on disk. Inspect
`watch_last_error` and follow [index recovery](../guides/run-through.md#index-recovery).

**Earlier listing evidence:** `CACHE.md`, `scripts/watchpages.mjs`. The `watch` experiment covered scopes agreeing on shared entries.

### Multipart listing

**W06/W16 · Multipart.** Both published servers failed all 16 unchanged traversals.
`blood/core/store.blood:1067–1126` and `internal/storage/util.go:236–284` order by key, initiation and ID but resume by ID.

1. Extend `conformance/multipart_test.go` with one ordered reference list and a scripted walk.
   Share it across Blood, Go embedding and `blood/app/workspace_multipart.blood:154–168`.
   Verify Go quota reconstruction, which consumes the same markers.
2. Project only matching descriptors. Keep this change separate from the approved cursor rule.
   Align the selector, `s3.blood:486,1052–1063` and response markers. Preserve existing IDs through reopen and migration.
3. Create eight uploads for one key, reopen, then add eight. Page by 1, 2, 3 and 8.
   Require 16/16 exact unchanged traversals, no duplicates or loops, and empty results after aborting all uploads.
   Test equal times, arbitrary legacy IDs and a removed marker. A key-only marker must exclude that key.
   With prefix `a/` and delimiter `/`, return `a/z/` once as a common prefix in place of `a/z/item`. Count it as one slot.
   Check the approved mutation behavior independently of unchanged traversal. Do not promise snapshot isolation.

**Evidence:** `MULTIPART.md`, `scripts/natural.mjs`, `scripts/removed.mjs`, `scripts/paging.mjs`.
`page` fixed the live example and lost continuity after most aborts. Preserve part and completion verification throughout.

### WASM and Workers

**W03/W16/W20 · WASM and Clients.** A seven-byte replacement and another seven-byte object could coexist under a ten-byte limit.
Two independent bridges exceeded capacity in 48/72 interleavings across four builds.

1. Pin one validated catalogue revision for `blood/wasm/host_store.blood:62–148` during open.
   Validate references, discard the view and attach the live host. Exercise mid-open revision changes and both stable controls.
2. In `packages/stow-s3/src/wasm-runtime.ts:306–380`, reject new work on close and drain accepted operations.
   Distinguish a consumed handle from a refused close. Release consumed entries even on host errors.
   Define cancellation and shutdown for a stalled host. Preserve caller-owned hosts and usable rejected handles.
3. In `blood/wasm/runtime.blood:680–687,833–916` and `host_store.blood:580–666`, invalidate memory sessions and observations on reset.
   Recheck the current destination, predicates, actual bytes and reservations at commit.
   Pause a seven-byte replacement of A, delete A, put seven bytes under B and resume A under a ten-byte cap.
   Reject the excess write and reconcile GET, listing and usage. Abort short host writes and bound cleanup retries.
   Preserve snapshot readers across ordinary replacements.
4. Repeat the paused-writer interleaving across two independent runtimes, hosts and a shared backing store.
   Require enforcement at that store, matching usage and successful reopen at the original cap.
   Test browser tabs separately. Reuse the existing [IndexedDB namespace lock](../../packages/stow-s3/src/content-ownership.ts)
   where it applies. Per-handle fixes in `recheck` and `stream` leave the shared case open.
5. Copy bounded stream chunks before Worker transfer in `async-streams.ts:37–53` and `worker-host.ts:135–140`.
   Preserve explicit whole-buffer transfer. Verify Node buffers, views, iterables, cancellation and retry.

**Prove it.** Require zero mixed catalogue views, zero stale tokens, no retained entries after 256 consumed closes,
zero abandoned stages after 64 short commits, and 42/42 Worker ownership cases.
Cover JSON and binary APIs, direct and Worker calls, host failure, reset refusal and publication with a lost reply.
Extend `wasm/runtime.test.mjs`, `node-wasm-host.test.ts`, `content-object-host.test.ts` and `worker-host.test.ts`.

**Evidence:** `BINDINGS.md`, `scripts/snapshot.mjs`, `scripts/lifetime.mjs`, `scripts/refreshhandles.mjs`, `scripts/multihost.mjs`, `scripts/workerbytes.mjs`.
Keep [ADR 0023](../adr/0023-a-persistence-adapter-is-five-operations.md) intact. A conditional write alone cannot enforce a cross-key quota.

## Findings to reproduce

Treat these source observations as hypotheses. Capture the current behavior first.
If a case publishes the wrong identity, bypasses a limit or exposes unauthorized bytes, add it to the affected release blocker.

| Owner and path | Test and expected result |
| --- | --- |
| Workspace · `blood/app/workspace_archive.blood:658–689,941–965`, `workspace_checkpoints.blood:812–846`, `mcp_workspace_handoff.blood` | Swap the archive after verification, supply wrong workspace/checkpoint IDs, interrupt export and retry after a lost reply. Validate one stable input and expected identity before publication. Return the committed digest and length from export. Require no partial bundle or new checkpoint on refusal. Keep path, permission, sensitivity and byte limits. |
| Workspace · `workspace_backend.blood:681–742`, `workspace_checkpoints.blood:919–966` | Exercise `list`, `collect`, `prune` and `destroy` with held, expired, moved and unreadable entries. Share record decoding. Keep listing read-only. Recheck leases, ownership and recovery holds at removal. |
| Editor and MCP · `blood/app/mcp.blood:837–881` | Read an object preview just below, at and above the limit. Count storage body reads. Reject oversized data before loading it. Recheck actual length and selected version; only the edit tool may mint an observation. |
| Clients · `packages/stow-s3/src/workspace.ts:75–84`, `packages/stow-s3-py/src/stow_s3/__init__.py:62–72` | Compare intended exports with installed named imports, subpaths and Python `__all__`, including `list_workspaces`. Preserve the documented split. Share child launch and error limits for stdout and document output. Check timeouts, failed starts and double close. |

### Explorer review

Review `05e24804..0427e5b9` and `0427e5b9..5b3556b9` separately. The second range adds `stow-s3 ui`.
Require ordinary PR approval and repeat the affected checks on the actual integration commit.
Reuse `extensions/stow/explorer/UAT.md` and the [journey results](../reviews/2026-12-26-user-journeys.md#acceptance-results).
Confirm export failure preserves the source, receiver continuation works without sender access, and the team directory resolves correctly.
Test live versus saved links, partial pages, invitation changes, revocation, ordered saves and cleanup with a held workspace.
Treat [#167](https://github.com/chester-hill-solutions/stow-s3/issues/167) as field feedback. Keep the directory-input and unsupported-query fixes as regressions.

`extensions/stow/host/native.mjs:21–68,97` starts a child per call.
`host/server.mjs:109–144` serializes POSTs. Measure this host directly before changing it.
First test bounded independent reads per workspace. Preserve ordering for grants and mutations.
Require correlation, restart, revocation, cancellation and shutdown tests before pooling MCP sessions.
A persistent RC5 stdio read took 0.287 ms versus 4.048 ms for a new child. Neither timed Explorer rendering.

## Structural review

Release engineering owns the checks. Each team removes duplication in its own code while fixing the behavior.
Use [code standards](../CODE_STANDARDS.md), `STRUCTURE.md` and the source maps for the exact base.

1. Extend `config/scan-roots.json` and `scripts/check-file-size.mjs:14–33` to cover Blood and TSX.
   Exclude compiler stores and generated build directories. Set `STOW_BASELINE_REF` to the PR merge base.
   Test 500/501 lines, new and renamed files, growth, shrinkage, generated files, missing refs and multi-commit PRs.
   Reproduce the 22 fixture checks and 24 independent checks in the `sizegate` evidence.
   Require no new oversized files and no growth above inherited ceilings. Keep existing coverage floors and fresh `-count=1` samples.
2. The RC5 inventory has 72 Blood files, 18 over 500 lines and four over 1,000.
   Split by responsibility as these owners change. Keep one implementation of each rule.
   For Explorer, resolve the additional growth in `blood/app/main.blood` and `workspace_backend.blood`.
   Verify the generated asset's digest and decoded size separately.
3. Inspect the ignored rollback error in `core/filesystem.blood:187` first.
   Review the 460 clone advisories against actual buffer lifetimes. Measure the bounded watch queue before replacing it.
   Recheck module cycles, changed function complexity, line counts and the six repeated code runs.
   Share resource formatting and sorted result construction. Keep authorization, cleanup policy and persisted schemas distinct.

| RC5 file | Current lines | Responsibility to isolate |
| --- | ---: | --- |
| `blood/app/s3.blood` | 1,465 | Select a response once from validators, metadata and range. Leave signing and mutation publication with their owners. |
| `blood/app/main.blood` | 1,295 | Separate parsing and help from reactor ownership and shutdown. |
| `blood/core/store.blood` | 1,162 | Separate multipart assembly and list projection from general object mutation. |
| `blood/app/mcp.blood` | 1,028 | Separate envelopes and tool schemas from authorized object operations. |

Decode common WASM operations once. Share range, predicate and accounting rules between backends.
Keep host callbacks, memory ownership and cleanup separate. Start with `host_dispatch` and `dispatch_memory` (complexity 134 and 105).
Reject a split that only moves conditionals or adds forwarding wrappers. Require a smaller owning path, unchanged wire fixtures and no new cycles.

**Approval rule.** Include a before/after trace of one request and one failure across the changed boundary.
Name the component that owns bytes, admission, publication and cleanup at each transition.
Reviewers should request changes for duplicate policy, unchecked conversions, ambiguous lifecycle flags,
new special cases in shared dispatch or recoverable errors discarded during cleanup.
Record what was searched, what was reused or removed and why any new code was necessary.

### Allocation and ownership

Track who owns each buffer, when quota is charged and which event returns it.
For refusals and cancellation, verify the bytes read and copied before the reply,
the outcome after reopen, and whether another caller can acquire the same capacity.

| Boundary | Evidence required |
| --- | --- |
| S3 request and reply | Exercise partial uploads, failed authentication, malformed keys, conditional refusal, successful replacement and a slow reader. Reconcile permit transfer on dispatch and return on abandonment. Account separately for queued HTTP replies after handler return. |
| Stored bytes | Keep local HEAD metadata-only. Check the backing file even for a conditional GET that returns no body. Verify ownership for cached HEAD. Charge new stages, the largest predecessor and uncertain scratch. Interrupt publication, rollback and retirement. Preserve unrelated files and require the next acknowledged mutation to survive restart. |
| Cache and outbox | Compare a confirmed miss with an unobserved key. Force cached-object eviction, restart and an intervening upstream create. Preserve the first writer's object and terminal conflict after an observed miss. Account for the journal separately from cached objects. |
| Workspace and MCP | For a range, verify the checkpoint manifest and the entire selected file. Return only the requested bytes. Check expiry, both leases and cancellation at handoff. Test new receipt admissions per object store or workspace journal: 1,024 entries, 8 MiB including pending and terminal reservations, 64 KiB per encoded receipt. Resolve a lost reply by request identity. Preserve `unknown` if the evidence is inconclusive. |
| WASM and Workers | Verify exact allocation and free lengths, failed second allocations, nested calls, byte offsets, detached inputs and UTF-8 metadata. Reject oversized reads before copying a body or reading host windows. Cancel between windows, release pins and recover declined grants and failed writer cleanup on the originating handle. |
| Direct browser APIs | Account for borrowed buffers through settlement, owned snapshots in queues, paused streams and staging for simultaneous overwrites. Document where callers must pace work. Test both successful disposal and a refused close followed by retry. |

Use separate Railway runs for allocator counters and latency. Subtract one-operation
from many-operation process totals only for cumulative counters, then divide by the
difference in operation counts. Report copy events, tracked live-buffer peak, exit
retention, WASM pages, transfers, logical quota and process RSS separately.

For HEAD, 1 KiB ranges and conditional GET, investigate incremental allocation above
1% of the unreturned size increase from 1 to 16 MiB. Also flag another returned
range, a full additional body versus RC5 or two tracked exit increases above
64 KiB in the same build, store and case. Any leaked reservation,
unauthorized operation or lost acknowledged write fails regardless of its size.

#### Checking the changes after Y8

These checks apply to the current source. Keep the original Y8 failures
and measurements. Rebuild both native executables before repeating them.
Record the [Go and application results](storage-foundation-plan.md#changes-after-y8)
separately. The default Go and race runs skip tests that require a standalone
binary. Supply the selected executable and historical migration controls for
the application run, and account for the two idle-reader tests separately.

**HTTP and TLS.** In a one-slot server, pause a signed GET after its headers
and require a second connection to get `503 SlowDown` with `Retry-After: 1`.
Finish or abandon the response and prove that the next request succeeds.
Repeat across shards, with a stalled upload, and with a disconnected client
whose worker is still running. Track each connection generation in its own
reactor. A poll deregistration can be temporary. Return the slot only after
the worker and writer finish, or transfer it to the next pipelined request.

For downloads the allowance is `min(request slots, 16) × 8 MiB`. Exercise
both free slots with no byte credit and free bytes with no slot. Verify
local and retained ranges, bodyless conditions, the cold upstream limit,
whole workspace files and exclusive admission of a larger object. On TLS,
force the next reply to overlap queued ciphertext. Each reply needs its own
charge until the earlier write completes, even if writable interest never
changes. Recheck these assumptions on every HTTP or TLS package change.
Keep this [logical limit](../running-and-probing.md) separate from protocol
copies, upload memory, metadata, caller-owned transports and process RSS.

On SIGTERM, observe EOF on a previously idle keep-alive connection and no
new HTTP response while a worker is blocked. The listening socket can still
accept a TCP handshake into the backlog. Release the worker and check the
original response and exit. Withhold the signal as a negative control.
Verify the assigned port and IPv4 address in both readiness channels.
For a wildcard bind, require a loopback readiness endpoint and wildcard
status. Simulate a failed or zero port lookup: close all descriptors from
the failed attempt before retrying one shard, then refuse startup if the
retry fails. Keep remote consent, provisioned credentials and admin checks.

**Plain build.** Use the full executable to populate a cache. Reopen with
`stow-blood-plain` and check offline GET and prewarm. Require zero outbound
calls even to a loopback HTTP origin. Check `502` on cold GET and HEAD,
failed online prewarm and refusal of TLS flags. With a known baseline,
verify a failed mirror attempt leaves the local version and pending journal
entry intact after restart. The plain executable uses the stateless
`NoUpstream` provider: it retains no request headers or payloads, returns
ordered refusals, keeps journal retries pending and leaves the origin
unchanged. Keep recording HTTP stubs in Go tests, not in the executable.

**SDK queues.** Charge visible byte spans, including repeated views, before
copying. Include zero-byte operations, getter-backed fields and inherited
properties. Verify refusal without pulling a producer, cancellation before
dispatch, release after settlement, and failed cleanup followed by a retry.
Pin the selected project revision while reading. Reopen after collection
and compare the bytes. Exercise the [browser write limits](../../packages/stow-s3/README.md#pending-browser-writes-in-this-checkout),
[project limits](../guides/browser-project-storage.md#direct-staging-and-indexeddb)
and [direct host contracts](../guides/browser-worker-runtime.md) separately.
Check ordinary, oversized and invalid staging grants, also across module
instances. A writer decorator must forward the optional byte limit to
`opened`. Replacing equal-size data reserves the declared payload even
when logical usage stays flat. Bound Worker diagnostics on both sides to
128 UTF-8 bytes for codes and 4,096 for messages.

**Readiness and WASM staging.** In TypeScript and Python, enforce the
existing 256 KiB readiness message boundary across UTF-8 chunk splits and
complete records, preserving workspace controls and legacy compatibility.
Feed exact-boundary, over-limit and multi-record inputs without losing the
first record. In WASM, return staging charges only on confirmed retirement.
Keep reservations charged for partially persisted or uncertain host work and
for competing logical quotas. Check close, abort, refused commit, cleanup
failure and retry in Node, Python and caller-owned hosts.

**Session lifetime.** Test child startup refusal, cancellation before reset,
an unanswered initial request, replaced directories, files left behind,
callback and close failures together, and uncertain shutdown. An unnamed
session may remove its own empty directory after confirming the process is
gone and the parent and root still match their pinned identities. Preserve
caller directories. Require cleanup errors in TypeScript and check Python
warnings. Keep the temporary parent trusted: comparison and removal are
separate operations. This protection gives no deletion authority to
`.stow-owner`. Explicit reset requires an absent path.

#### How to interpret the private checks

For the unpublished Y8 build, `quality/ownership-y.json` in the private evidence
links 13 boundaries to 43 source locations and 48 distinct test references.
Read it alongside the byte counters and the [current disposition](storage-foundation-plan.md#integrated-checks-on-2026-12-28).
The following cases guard against treating one limit as a bound on the whole process:

- **HTTP.** At the defaults, 16 admitted requests can carry 8 MiB each.
  Account separately for request storage, an owned PUT, reply framing and bytes
  queued after the handler returns. Compare a signed 1,025-byte key (`400`),
  a valid key with a failed condition (`412`) and an overwrite (`200`). Verify
  the submitted digest, the seed digest and the final object independently.
- **Browser.** Replacing an existing object with one of the same size reserves
  no logical growth. Each of 16 Node trials held 16 × 4 KiB of replacement
  payload while usage showed one 4 KiB object. Eight host-backed trials
  also verified 16 adapter stages each. The next write failed before the
  producer was pulled. All 256 slots were reclaimed. Check usage, stale
  commits, abort, reacquisition and all slots on reopen. Keep these
  [caller obligations](../guides/browser-worker-runtime.md#sizing-requests-and-replies)
  separate from a storage quota. Direct queues need their own pacing.
- **Cancellation.** With the built-in Worker bridge, require zero host body
  windows on response-limit refusal. Cancel after the first 256 KiB read;
  require zero payload bytes copied into WASM, returned to JavaScript or posted
  to the caller. Count headers and diagnostics separately. Verify the writer,
  stages, read pins and pending callbacks at teardown. Persistent storage errors
  can require explicit recovery even after the writer is released.
- **Reproducibility.** Record compiler version, package bytes, build flags,
  store history, linked objects and both executable digests. For an identity
  mismatch retain both builds. Qualify the selected bytes separately. Preserve
  the first failed gate and identify any recovery run and diagnostic overlays.

#### Private allocation results, December 28

Railway recorded 1,280 native profiles in the main comparison with published
RC5. The profiler used a single connection with a 32 MiB request limit.
In both stores, increasing the object from 1 to 16 MiB produced no
positive median growth for HEAD, 1 KiB middle ranges or `304` responses.
The largest difference between a high 16 MiB observation and a low 1 MiB
observation was 1,282.5 bytes. The following values are median cumulative
bytes allocated per operation at 16 MiB.

| Native operation | Y8 memory | Y8 filesystem | RC5 memory | RC5 filesystem |
| --- | ---: | ---: | ---: | ---: |
| HEAD | 21,496 | 21,496 | 21,960 | 21,960 |
| GET, 1 KiB range | 29,456 | 30,184 | 16,807,528 | 16,807,928 |
| GET, `304` | 24,216 | 24,431 | 16,802,352 | 16,802,752 |

Full GET still allocated about five times the body size. PUT and PUT refused
with `412` both allocated about three times the body size. None of the 1,560
native profiles with live tracking across the four phases reported a tracked
buffer at exit. Process high-water marks and retained slabs remain separate
measurements. Filesystem COPY allocated 6,220 more bytes at the paired
median for 16 MiB. Filesystem PUT increased by 168–196 bytes across sizes.

With a single handler slot on macOS, both stores served a second signed GET
while the first client paused after 4,096 bytes. An unfinished PUT held the
same slot: a competing GET got `503 SlowDown` until upload EOF. Both GETs
returned the complete object after the clients finished reading. Unread
client bytes can sit in several buffers. Their count cannot establish how
many bytes the server retained.

A second comparison used the earlier private build X. Rejecting a signed
1,025-byte key saved at least 99.99% of one body across sizes, stores, order
splits and single-pair omissions. One incomplete profiler snapshot invalidated
the first 384-profile batch. Only the complete second batch contributes.

In the main Worker checks, all 72 oversized reads stopped before a host body
read or payload copy. Nine cancellations each read one 256 KiB host window.
None copied the payload into WASM or delivered payload bytes to the caller.
In separate Chrome recovery checks, a new exclusive owner cleared stale pins
in three cases. Three cases needed explicit discard of abandoned writes
before collection. All eight retained the committed bytes.

#### Queue checks before integration

These checks found two different ownership problems in Y8. Verify them
again on any proposed release. The private patches were tested separately.

- **Raw object host.** Open uploads A and B, then write one chunk to A.
  In one turn, enqueue commit or abort for A and then four writes: B0,
  A1, B1 and A2, in that order. Block B0 in storage. After the terminal
  call for A settles, count the queued snapshots before unblocking B0.
  On success Y8 held two A snapshots and one B snapshot. The separate
  fix held only B’s. Check replies in submission order: A1 and A2 must
  return `invalid_request`. B must keep its exact submitted bytes.
  Inject a refusal of publication or stage release in the raw host:
  both builds must retain two A snapshots and one B snapshot, finish
  all four writes and permit retry on A. This applies to those raw
  refusals. WASM consumes its writer before publishing a completed
  stream. The packaged producer awaits each write.
- **Browser editor example.** Hold the first read and change the offline
  setting. Editing must wait for the initial file. Save A, B and A, then
  refuse the last save. The editor must still show the unsaved A, with
  Undo and Sync disabled. Y8 allowed Undo. Check [save pacing](../guides/browser-file-history.md#pacing-saves)
  under a stalled write, then verify every admitted stage, including
  undo and redo after reopen. A pause policy must keep unsaved input
  visible and give the user a way to preserve it if storage stalls.
  Test a native input method when the last slot fills: changing the field
  to read-only mid-composition can save an incomplete word. Include a
  leading U+FEFF in the save, reload and undo checks. A later success
  must distinguish any earlier refusal from the current draft's status.

## Performance experiments

Use one change per comparison after its functional checks pass. Record the mechanism and the user-visible outcome.
The figures below are reference observations from specific runs. They are neither forecasts nor service-level commitments.

### Independent changes

| Owner and prerequisite | Change to test | Decisive measurement and controls |
| --- | --- | --- |
| HTTP and Cache · stable version selection | Reuse `core/filesystem.blood:119` and `app/s3.blood:896–935`. Select no body, a bounded range or the full representation. Pin the version through delivery. | A 1 KiB range on 16 MiB should read roughly the range, as in the 1,032-character diagnostic. Count logical reads separately from disk I/O. Test local and cached 200/206/304/412/416, HEAD, missing files, changed versions and cancellation. Time verified full GET separately (RC5 49.246 ms; Go 29.279 ms). |
| HTTP · static preview | In `site_serve.blood:155–197`, derive HEAD length from the opened descriptor. | Require no body read for 8 MiB HEAD. Compare GET, missing files, redirects, content negotiation, `Vary`, caching and permission errors. |
| Storage and HTTP · publication and signing guards | Reuse SHA-256 only for the exact authenticated immutable PUT bytes. Preserve independent verification for unavailable or changed inputs. | Compare eight-caller 1 MiB filesystem SDK and prepared calls separately. The SDK diagnostic moved from 213.98 to 274.41 MiB/s. Test signed, unsigned, wrong digest, conditional competition, failure and recovery. |
| Workspace · correct admission and read identity | Select matching names before reading workspace payloads. Test bounded concurrent file sync and verified parent reuse in separate changes. | Require no unrelated 4 MiB body read for an absent prefix. Detect same-size edits with restored timestamps. Compare one, intermediate and 256 files at fixed 2 MiB, read back every file, retain all durability fences. |
| Multipart · correct listing and recovery | Project descriptors without copying part bodies. Separately borrow immutable resident bytes and reserve bounded assembly capacity. | Measure first, absent and last pages with 48 MiB staged. Test completion and COPY separately with 5/5/2 MiB parts, empty and imported parts, tampered checksums, failed completion, retry and reopen. |
| WASM and Clients · correct lifetime and ownership | Select binary v2 when supported, retain JSON v1, copy bounded windows, reuse `loadNodeWasmHost()` across distinct stores. | Count one catalogue load per open at 32 buckets. Measure startup, 1 MiB GET/PUT, 4 MiB direct and Worker streams, range reads, cancellation and memory. Verify independent store isolation. |
| Editor and MCP · leases and journal fixed | Keep a one-block path for small files. Evaluate an editor-local validated receipt index invalidated on recovery or identity change. | Verify every byte of a 64 MiB checkpoint with bounded live buffers. Compare prefix, suffix, small files and concurrent readers. Track peak RSS and save latency through 1,024 records. Never compare skipped checks as a gain. |

### Transport and upstream

1. **Shutdown.** Reuse `http.ServerHandle.shutdown()` for each owned reactor in `blood/app/main.blood:720–807`.
   Preserve idle polling intervals. Stop new admission, drain accepted work and release listeners once.
   Test SIGINT, SIGTERM during staging, parent exit, idle and active servers, one and multiple shards, workspace serving and Node/Python close.
   Compare full session time and shutdown separately. The memory lifecycle control moved from 509.57 to 110.56 ms.
2. **Protocol limits.** Preserve application-visible `400 EntityTooLarge` XML and the late-chunk plain `413` plus close.
   Test both sides of `100 Continue`, fragmented input, keep-alive and no stored bytes on rejection.
   Track [Blood #6664](https://github.com/anomalyco/blood/issues/6664) against `blood_concurrency_test.go:225–259`.
   Retain the documented exception until an approved upstream revision passes those cases. Never widen the byte limit.
   On each supported transport, verify missing consent or any required credential refuses a remote bind before opening a listener.
3. **TLS ownership.** Isolate the upstream `peerdata` design: one movable open peer owns its connection state.
   Reject the field-order dependency in `peerlast`. Inspect the seven stream-retain sites and confirm runtime allocation separately.
   Repeat 1–4 MiB PUTs after small and large GETs on one verified connection.
   The matched 4 MiB TLS case moved from 301.884 to 22.247 ms. Check small SDK calls, plain HTTP, cancellation and deadlines.
   Verify peer identity, alerts, buffer clearing, partial writes, slow readers and close during an active transfer.
   The plain 4 MiB repeat split 12/24. Keep `fillturn` experimental.
4. **Prewarm.** Test a read bounded by 64 KiB and remaining declared length only after fixed-length admission.
   Repeat Node and Python origins with 4 KiB and 1 MiB objects, capped and uncapped controls.
   Test short or chunked replies, redirects, signed requests, stale connections, timeouts and cancellation.
   Keep connection reuse separate. Receiver-window limits and retransmits were observed; the underlying cause remains open.
5. **Upstream response size.** On a cold cache, test fixed-length and chunked
   bodies at 8 MiB and one byte over. Set the request limit to 32 MiB.
   Verify a four-byte range and a matching `If-None-Match` at both sizes.
   At the boundary expect `206` and `304`; above it both fail with `502`.
   Check HEAD with 1 KiB and 64 MiB cache budgets. For the oversized body
   the smaller budget admits a metadata-only `200`; the larger one leads to
   a failed GET and `502`. Verify offline misses and journal state. When
   revalidation detects a change and the replacement GET exceeds the 8 MiB
   response limit, require an offline miss and preservation of the prior
   validator. A confirmed upstream `404` records absence instead.

Use the pinned [HTTP package](https://github.com/anomalyco/blood/blob/5e39bf1df33b6f948a10ad29dc8060682bf0233d/pkg/http/package.blood#L1-L3)
as the control. Its maintainers advise against production TLS use. Keep production readiness outside the loopback claim.
Prepare upstream reproductions separately. Do not edit installed packages, fork the library or change project pins under a performance PR.

### Changes requiring a design review

| Owner | Prerequisite and experiment | Stop condition |
| --- | --- | --- |
| Storage | After recovery, reserve temporary bytes before outside-lock work. Recheck predicates, quotas and version under the publication lock. Compare one-store quarantine against independent-store controls. Only then consider bounded group commit with a maximum wait and per-request replay. | Stop on uncharged scratch, unfairness, lost outcomes, weaker syncs or uncertain restart. `outside` reached 28 MiB under a 4 MiB logical cap. The 82.66% critical-section measurement is a diagnostic, not a capacity estimate. |
| Storage | Measure a hot 128-byte overwrite, existing DELETE and absent DELETE with 0 and 512 unrelated keys in another bucket, with and without quotas. RC5 metadata grew from 598 to 171,036 bytes. Compare encoded bytes, logical writes, lock time and recovery time. | Consider a smaller publication unit only if the cost persists after simpler fixes. Require a format decision, old-reader refusal tests, bounded recovery and copy-only rollback before changing layout. |
| Cache | After correct watch merging, coordinate one fill per matching identity and bound unrelated fills. Release the global lock for network waits. Recheck authorization, policy, generation, TTL, local writes, tombstones and quota before install. | In the held-origin test, require unrelated hits and misses to finish before release in 8/8 trials and same-key requests to share a fetch. Reject stale resurrection, leaked reservations or stuck waiters after leader failure, cancellation or shutdown. Compare four cold 8 MiB GETs (RC5 437.42 ms; Go 138.41 ms). |
| HTTP | After shutdown and read selection, test body ownership across partial writes. Key pending bytes to the full connection generation. Separately compare balanced sockets with default placement and one shard. Retain two workers per multi-shard reactor and one admission bound. | Reject disorder, stale completions, queue growth, starvation or failed backpressure. Repeat signed SDK completion as well as first body. Never select a universal shard count from the memory-only win. |
| Clients and Storage | After checksum approval, bind verified SHA-256 to the current immutable version. Emit `FULL_OBJECT` only with trustworthy evidence. Keep `project-sync.ts:65–94` size checks, conditional creation, verified GET fallback and manifest-last publication. | Repeat 4- and 32-chunk edits and 64 reconstructions. Count requests, server reads and transferred bytes separately. Reject stale, substituted, partial or unverified claims. `verifiedhead` avoided 1,632 GETs and 330 MiB but hashed full objects under the common lock. |
| Cache and mirror | Trace copy, signing and durable outbox costs on synthetic first PUT, replacement and DELETE at widths one and four. Preserve local-only bucket creation, explicit consent, conditions, retry ownership and final confirmation. | Reject duplicate effects, reordered conflicting writes or incorrect local recovery. Keep real providers out of the experiment. |

## Railway measurements

Only Railway supplies performance results. Use local execution for correctness, orchestration and offline analysis.
Release engineering runs one timed job at a time. Other teams can prepare fixtures, review changes and reduce exported results in parallel.

1. Use the explicit [benchmark project and environment](railway-performance.md).
   Reproduce the Linux x86-64 loopback profile in `us-east4-eqdc4a`: client and server share four vCPUs, 4 GiB and ephemeral disk.
   Strip provider credentials. Use synthetic inputs and loopback doubles. Keep separate-service and persistent-volume results separate.
2. Record commit, source diff, toolchain, lock, binary, image, fixture and configuration hashes, placement, throttling and job times.
   Pin Blood 0.0.26 on every target and verify all six locked packages (including HTTP’s transitive `html` dependency).
   Match Linux `BLOOD_CPU=generic`, `BLOOD_NO_RELR=1`, `--release --opt z --lto full`. Add no project dependencies.
3. Compare the exact released binaries for historical context. For attribution, compare a clean, correct source control with one change.
   Keep diagnostic instrumentation out of release measurements. Match client, arrival process, signing, shard count, payloads, data and warm-up.
   Run a reference before and after each batch. Restart an interrupted pair on one placement.
4. **Screening rule for this study:** predeclare the primary outcome and guard workloads. Use at least eight balanced pairs for focused experiments.
   Report per-round ratios, medians, ranges, each run order and every leave-one-round-out result.
   Require the improvement to survive both orders and every omission. Otherwise repeat independently or report it as inconclusive.
   Flag a median slowdown over 5% or p95/p99 increase over 10% for a fresh matched run with sufficient samples.
   Require at least 20 observations per arm in every block for p95 and 100 for p99.
   Repeat with identical binaries in both arms to expose variation. Report it separately.
   Defer an optional change on confirmed regression. Escalate costs of necessary correctness repairs with the guarantees they restore.
5. Record verified throughput, queue wait, p50/p95/p99, errors, drops, lock occupancy, logical I/O, retained disk, RSS and allocations as applicable.
   Separate first byte, complete response and verified result. Cumulative `heap_bytes()` is not RSS.
   Reconcile arrivals with in-window completions, drain, failures and drops. Never pool dependent metrics into a language ranking.
6. Keep failed jobs, stderr, original manifests and runner events. Validate hashes and offline replay before teardown.
   Exclude incomplete transfers and unmatched rounds. The earlier seven runner removals and two SDK resets remain unexplained.
   On recurrence, capture client phase, server exit, resource limits and platform events. Preserve the failure separately from its replacement.

### Sustained qualification

Use the [existing configuration](../benchmarks/performance-qualification.json) and [measurement guide](performance-testing.md#sustained-qualification).
Budget about 6½ hours per complete run plus setup and drain. Use 1 MiB, four workers, a 128-entry queue and 30 seconds of warm-up.
Run five five-minute windows for PUT, GET and quarantine on both stores, continuously and at 100 arrivals/s.
Add a 30-minute 100/s quarantine soak per store: 62 windows total. Repeat the separate 60/s filesystem follow-up.

RC5 dropped 20.41% of scheduled filesystem quarantine arrivals in the short windows and 20.46% in the soak.
The memory soak dropped 0.80%. The 60/s filesystem follow-up dropped 584 of 90,000.
Require zero failures, zero drops, verified content, stable queues and disk headroom to claim a sustainable rate.
Report overload honestly. A failed rate target blocks that claim; it does not justify dropping durability checks.

## Candidate qualification

These instructions cover a successor on `post-rc6/zero-go`. The RC5
investigation above and the frozen RC6 archives have separate identities.
Stow 0.5.1 shipped from `b24e2408`. See the [publication record](npm-publishing.md#published-051)
and the [artifact and provider evidence](../history/releases/npm-0.5.1.json).
The authorization below was specific to that release and has been used.
For each candidate, record its source
commit and tree, target, compiler, archive SHA-256 and extracted executable
SHA-256. A version string alone cannot identify the bytes under test.

1. **Cross-interface tests.** Freeze the reviewed commit. Use Blood 0.0.26
   and the [native gates](../../conformance/CONFORMANCE.md#native-conformance):
   run `make build`, `make lint`, `make test`, `make test-conformance` and
   `make test-restart` independently. Keep `make test-blood` for the private
   ABI fixtures and process checks. Include plain HTTP, memory, filesystem
   and embedded runtime. On Linux [native CI](../../scripts/check-native-ci.sh)
   also requires ThreadSanitizer, real reader expiry and all 244 signed
   combinations. To repeat just the corpus, build both applications and run
   `scripts/check-native-parity.sh --corpus` without SDK `node_modules`.
   The [checkout runner](../../conformance/native/suite.py) rejects retired
   external binary selectors. Use the archive runner below for packaged bytes.
   Record the resolved binary path and digest. Application builds from
   `make build` carry the [HTTP 507 patch](blood-http507.md); do not
   substitute an unpatched binary. Treat a skipped required suite or a run
   against another installed binary as missing evidence.
   Retest 512 conditional competitors, 32 forced restarts, signal drain, migration, multipart continuation, policy and outbox recovery.
   Run standards, generated-output, API, docs, coverage, version and artifact checks. Require no unexplained skips or stale test results.
2. **Consumers.** Check all nine commands (`serve`, `doctor`, `bind-outbox`,
   `migrate`, `mcp`, `prewarm`, `workspace`, `site`, `ui`) and 17 workspace
   verbs against the executable. Use disposable local stores for `bind-outbox`.
   Include version and doctor, static preview, admin health/status/inspect/metrics, signed clients, and object/workspace MCP over supported transports.
   Test all nine JS exports, Python and MCP Apps. Run the shared workspace
   contract through the native executable and both client wrappers. Check
   [client checkpoint recovery](../../conformance/CONFORMANCE.md#client-checkpoint-controls)
   with the original request options after dropping a successful reply.
   Repeat handoff after removing the disposable sender. Distinguish checkout
   results from those obtained with installed clients.
   For MCP Apps, check rendering and attachment in a supported host separately from protocol replies.
   Verify Chromium persistence and reopen.
   The 1 GiB IndexedDB project with 100 edits qualifies JavaScript storage only. Test WASM and external hosts independently.
   A repeated range read can come from cache after collection. In a separate persistence check, close the browser, reopen the same profile with the cache disabled,
   and compare retained documents and shared asset bytes with the originals. Include a deliberately unreferenced chunk to confirm that collection ran.
3. **Rehearsal.** Confirm the [release policy](../../scripts/release-policy.json)
   limits publication to the approved version. A branch rehearsal cannot publish.
   Check the local plan with `RELEASE_VERSION` set to the package version and
   `node scripts/release-plan.mjs`. Only after separate authorization, run the
   [release workflow](../../.github/workflows/release.yml) on a branch with the explicit matching version.
   Confirm both provider jobs use the packaged executable in dry mode.
   Check that the live evidence job and every publication step were skipped.
   Verify checksums, versions, clean consumers and the exact archives for Linux and macOS on x64 and ARM64.
   Test real packaged entry points outside the checkout. Keep `v0.4.4`, RC4, RC5, npm, PyPI and the live website unchanged.
   On each host use the [archive gate](../../conformance/CONFORMANCE.md#release-qualification)
   with the extracted candidate and both checksum-pinned readers. Account
   for all 30 selectors, including any documented Darwin filename waiver.
   Require `scripts/check-native-parity.sh --shipment` to pass on the same
   executable. Separately run `scripts/check-native-parity.sh --qualify`
   with the absolute archive path for [native safety and reader expiry](../../conformance/native/qualification.py).
   Check versioned batch refusal on all four storage paths and
   run the [empty PUT probe](../../conformance/native/empty_put.py) with
   stock boto3 on both listeners. Require eight typed 507 results across
   the four targets. Confirm the refused key stayed absent and the same
   client immediately replaced and read back an existing object. The
   executable must be built by the standard carried [HTTP 507 patch](blood-http507.md)
   path; a locally substituted diagnostic binary is not release evidence.
4. **Upgrade and rollback.** Stop every reader and writer. Preserve the original, executable and untouched backup.
   Run `stow-s3 migrate --from COPY --to NEW` on a separate stopped 0.4.4 copy. Require siblings and a nonexistent destination.
   Verify the [migration limits and refusals](../guides/filesystem-store.md#move-a-044-store-to-blood): 512 MiB per record or part including framing,
   1 MiB per upload manifest, 1,024 open uploads and 2,048 bytes of user metadata including names.
   Refuse mixed layouts, capacity bindings, guarded saves, retained receipts and recovery holds.
   Use the [historical reader checks](../../conformance/native/historical.py)
   and [stopped-store fixture](../../conformance/native/stores.py) to
   compare source snapshots before and after. Retain the sibling-destination
   check from the RC5 investigation package. Interrupt publication and race a competing destination.
   If a destination exists after failure, preserve it for inspection. Use a fresh name for another attempt.
   Before accepting writes, reopen read-only and compare metadata, checksums, bytes, composite ETags and active uploads.
   Verify multipart bodies independently where original part boundaries are unavailable.
   Compare pending part ETags with their receipts before completing on a disposable destination.
   Follow [RC4 checkpoint recovery](../workspace-contract.md#recover-an-rc4-checkpoint) in a separate registry and root.
   Rehearse rollback with 0.4.4 on a fresh backup copy. Later writes will be absent and deletions can reappear.
   Preserve the candidate store for reconciliation. Never downgrade in place.
5. **Decision.** Return the exact commit and artifact digests, required checks, failures, compatibility decisions, rollback record and supported claims.
   Apply [W20 release requirements](storage-foundation-plan.md#release-and-product-acceptance).
   Real-provider writes need separate explicit authorization for each scope. Missing provider evidence leaves the corresponding gate open unless explicitly excepted.
   A downloads-only rehearsal grants no publication authority. Any later GitHub-only RC needs a new, non-`v` prerelease tag and separate approval.
   Stop only task-owned runners after verified export. Remove temporary stores and safely integrated worktrees; release file claims and retain the evidence.

### Stable distribution and branch checks

1. Freeze one reviewed source commit. Confirm the [rehearsal](#candidate-qualification)
   and the intended tag point to that exact commit. Rebuild and recheck
   changed build tooling. A later documentation commit has a different SHA
   even when the program is identical.
2. Preserve `v0.5.0` at `4fd1bab4`. Its provider setup failed before publication.
   The owner approved one push attempt for `v0.5.1` after a
   successful `release.yml` rehearsal on `post-rc6/zero-go`. The rehearsal
   exercises the packaged Linux amd64 executable without live access.
   For the tag run, restrict `cloudflare-r2` and `custom` to the exact
   **tag** before installing temporary settings. Remove them and restore
   both environments after the run. No other tag or rerun is approved.
   The [receipt check](../../scripts/check-live-receipts.mjs) requires AWS S3,
   Cloudflare R2 and custom S3. For this release, stable `0.5.1`
   omits AWS S3, which remains unverified. It requires exactly two verified
   receipts, R2 and Railway, with `release_version=0.5.1`, full commit SHA,
   run ID, attempt, `binary_sha256` of the packaged Linux amd64 executable
   and `mirror-write-readback-conflict-retry-cleanup` scope.
   Earlier local results and receipts from another attempt cannot qualify.

   The release caller must pass the four named secrets to [Live conformance](../../.github/workflows/live.yml).
   Its provider jobs select the tag-restricted environments. Keep the
   values out of repository and organization settings.
   Set environment secrets `STOW_LIVE_ENDPOINT`, `STOW_LIVE_ACCESS_KEY_ID`,
   `STOW_LIVE_SECRET_ACCESS_KEY` and, if required, `STOW_LIVE_SESSION_TOKEN`.
   Set variables `STOW_LIVE_BUCKET` to the approved bucket and
   `STOW_LIVE_BUCKET_PREFIX` to `conformance/live`. Both use region `auto`.

   | Environment | HTTPS origin | Addressing | Receipt `endpoint_class` |
   |---|---|---|---|
   | `cloudflare-r2` | `https://<32 lowercase hex account ID>.r2.cloudflarestorage.com` | path | `cloudflare-r2` |
   | `custom` | `https://t3.storageapi.dev` | virtual-hosted | `railway` |

   The driver checks the configured origin and addressing before writing.
   The [Railway fixture record](../history/experiments/real-agent-pilot.md#6a-store-and-forward-through-railway-object-storage)
   identifies this host. Confirm the bucket and credentials in Railway;
   the hostname alone cannot establish project ownership.

   Only the release workflow may start this live qualification. Do not
   dispatch a separate live run. A dry rehearsal contacts neither provider.
   Require both jobs and the `evidence` job to pass. Keep the two
   `live-receipt-*` artifacts and confirm the run's head SHA. The driver
   verifies conditional cleanup and prefix absence before recording success.
   On failure, inspect any unresolved keys before considering a rerun.
   Remove temporary credentials and restore environment restrictions even
   on failure. A rerun needs fresh consent. Require the release job to
   verify both receipts against its Linux amd64 executable before publication.
3. For npm, verify the five [publisher records](../../scripts/npm-publish-readiness.json)
   against the [trusted publisher settings](npm-publishing.md#future-oidc-requirements)
   before enabling publication. Run `node scripts/check-npm-publish-readiness.mjs`
   and `node scripts/check-publish-visibility.mjs`. Confirm each platform
   tarball before the core package, then test exact anonymous installs.
   PyPI is separately gated: verify a trusted publisher for `stow-s3`
   from `chester-hill-solutions/stow-s3`, workflow `release.yml`, with
   the job's actual environment. Keep `STOW_PUBLISH_PYPI` unset until
   approved. Verify four wheels and exact anonymous installation.
4. Keep `main` at `fe9af036` during the freeze. Before the approved
   transition, check ancestry again, protect the last Go snapshot and
   stable `v0.4.4`, confirm zero Go inputs and require current reviews
   and checks on the proposed merge. Verify the resulting default-branch
   checks before changing public install guidance. Preserve the old
   executable and stopped backups for rollback.

### Native launcher readiness (M49)

At `26c8b1db` on Blood 0.0.26, forcing pool creation to return `None`
produced credentials followed by exit 1 on all six paths: plain, TLS
and workspace, each on stdout and `--ready-fd`. Binding alone cannot
establish that a shard can start.

`serve` (including the plain executable) and `workspace serve` now
prepare the actual bound group, including single-listener fallback.
Each listener gets its own worker pool. TLS keeps the initial preflight
and also loads one independently owned identity per shard. A queued
shutdown cancels the handoff. Only after preparation may the launcher
write its one record. Reactors and the retry task start after that write.
A connection can queue in the kernel backlog during preparation.
Readiness does not guarantee ongoing health or a completed first request.

Keep the ordinary legacy stdout line and descriptor `protocolVersion: 1`
JSON distinct from workspace `version: 1` JSON on either channel. The
workspace retains its own session lock and parent supervision. MCP HTTP,
Explorer and site listeners have separate lifecycles. No readiness
payload may be copied to stderr on a write error. Returned write errors
unwind prepared resources; a closed pipe can terminate the process with
SIGPIPE before unwinding. A partial OS write cannot be retracted.

After `make build`, use the pinned native parity Python environment and
set `BLOOD` to the absolute 0.0.26 compiler path. Run
`python -EsB conformance/native/startup.py bin/stow-s3` with the locked
packages cached. The [control](../../conformance/native/startup.py)
injects faults only in a temporary source copy. Require first and later
pool refusals, a later invalid TLS key, shutdown before handoff, matching
disposal calls, broken outputs, bounded exits and port reuse. Verify
framing, signed reads and signal shutdown on the unmodified executable.
Keep the existing bind fallback and parent-watch controls in the native
suite. Disposal counts cover application calls, not allocator internals.

### Native cache and routing checks

Test retention separately from the prewarm transport experiment. For
each case compare the cache index, canonical files and identities,
journal validators, diagnostics and signed offline GETs after reopen.

- Give `prewarm` and `serve` conflicting environment and directory flags.
  Check the [selection rules](../guides/run-through.md#prewarm-exact-keys).
  Verify serial, first-seen key order and the final report under byte,
  count and combined limits. Include empty objects, an oversized key,
  local shadowing, pending deletion and a later success after a miss.
- Hold the sixth 2 KiB fetch with a 4 KiB budget. Check the five committed
  entries before release, then interrupt and reopen offline. Test a clean
  sweep separately. Change TTL on reopen and remove or replace a body.
  A positive `readable` flag or offline report alone cannot qualify a read.
- Force two evictions and obstruct the second with an identical copy on a
  different inode. Test foreground fill and final prewarm release separately.
  For a foreground fill, require an unchanged snapshot and validator on
  refusal. On prewarm release, require zero partial removals. Verify refusal
  on unsafe reopen, then restore the exact original inode and verify recovery.
  Check a changed HEAD
  followed by a failed GET and by failed eviction. Compare the actual
  offline body with the journal even when the foreground call failed.
- For `/_stow/inspect`, select by bucket and prefix, then oldest access,
  key and original index. Check the default 500, maximum 10,000, zero and
  invalid limits. Use 10,001 matches and equal keys in different buckets.
  Bound selection to two pages of row indexes. Keep the global count,
  outbox and inventory independent of that page. Status and metrics must
  avoid probing files. Check public metadata snapshots separately.
- Shorten, lengthen, replace, deny access to and remove a retained file.
  Compare selected probes and offline prewarm with GET, including a valid
  empty body. Check identity, length and a one-byte read for nonempty files.
  Preserve hit counts, access times and write baselines. A positive probe
  cannot guarantee a full read or the existence of the local bucket.
  Corrupt the journal, inspect with and without rows, then restore it. Keep
  the last confirmed details, mark selected bodies unreadable and report
  `outbox refresh failed; showing last known entries` only in the failed
  snapshot. Check that the next successful refresh recovers the original
  diagnostic or reports the newly confirmed state.
- Contrast local mode, offline cache access and run-through with
  `--read-only`. Check reported capabilities against actual upstream
  traffic, local reads and write refusals. For both object LIST versions,
  fail the first and a later upstream page and inject incomplete XML.
  Require `502 BadGateway` on failure and compare the full set after recovery.
- For a mirrored PUT inject `403`, `412`, `429` and `503`. Compare the
  local reply, both copies and terminal versus pending entries before and
  after restart. Require a `500` with a local commit warning. Check
  automatic delivery before invoking manual retry.

### Client and mutation checks

- On disposable roots check both TypeScript reset options and the direct
  helper. Include an existing empty directory, unrelated files after
  ordinary startup, pre-cancelled startup and an active store. Check
  sentinel bytes and lock identity. Keep destructive tests isolated.
- On memory, filesystem and workspace stores test stale and matching
  destination conditions on DELETE and multipart completion. Include
  create-only completion against an existing key. Check bytes and part
  availability after refusal. Require `501 NotImplemented` after
  authentication and before mutation, including guarded batch deletion.
- Complete two parts with an incorrect full-object CRC64NVME, then retry
  the same upload with the correct value. Check prior bytes, staged parts,
  completion XML and headers, GET and HEAD, including filesystem reopen.
  Distinguish the checksum value from its type on single PUT and multipart reads.
- Repeat mixed empty, small and 9 MiB transfers with AWS CLI 2.27.1 sync
  and recursive copy. Inspect every object and pending upload on failure
  and after reopen. Check connection reuse after an empty Expect PUT,
  retries, parsed ETags and part sizes at the exact request limit.
  Compare separate CLI processes, a fresh client and signed HTTP requests.
  A private change closing after an empty Expect PUT passed mixed CLI
  transfers but lost the second response in a split-write TLS pipeline.
  Reject blanket closure. Request a reconnect only from AWS CLI 2.27.1
  after an empty, nonchunked Expect PUT. Verify two ordered replies for split and
  coalesced HTTP and TLS pipelines, including a nearby client version.
- Check the published `finish.sh` example against each intended CLI.
  Pause writers and verify the checkpoint identifier, export, preview
  and restored file bytes. Record each step separately; a checkpoint
  alone does not establish that an archive was produced.
