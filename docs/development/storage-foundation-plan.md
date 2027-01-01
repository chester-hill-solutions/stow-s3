# Consolidated working-storage plan

**Sole canonical scope, status, ordering and dispatch queue — updated 2027-01-01.**
W01–W28 and the legacy S0–S4 mappings remain stable.
The [planning index](planning-index.md) records document dispositions, not another backlog.
Older plans retain design rationale, anchors and dated receipts; their checklists,
assignments and “next” instructions no longer schedule work.

**Stable candidate: 0.5.1.** The owner approved a fresh rehearsal and one
tagged release attempt. Preserve the `v0.5.0` tag at `4fd1bab4`.
[Run 53190424407](https://github.com/chester-hill-solutions/stow-s3/actions/runs/53190424407)
stopped before live operations and publication. GitHub Releases and npm
still serve stable 0.4.4. [M67](#m67-qualify-r2-and-railway-for-050)
records the failure and the recovery requirements. Website and `main`
promotion await release verification. PyPI remains excluded.
Blood stays at 0.0.26. M58 is parked. W21 remains open.

Follow the [post-RC6 actions](#post-rc6-actions) on `post-rc6/zero-go`.
They set the order for this branch. The earlier RC5 repair assignments and
Y8 measurements below are historical context. W21 remains the adoption track.

**W20 history.** [Blood RC5](../releases/v0.5.0-rc.5.md) remains
a GitHub-only prerelease. Keep RC6 frozen at `fe9af036`. The
[release decision](https://github.com/chester-hill-solutions/stow-s3/issues/239#issuecomment-8205341147)
requires a supported Blood HTTP 507 fix and fresh artifact qualification.
M65 carries the pinned HTTP 507 patch in ordinary application builds; a
successor must use that build, pass the unchanged stock boto3 probe, include
the [versioned batch delete fix](#m59-refuse-unsupported-versioned-deletes), and pass the signed deletion
checks against the candidate binaries.
Use `fe9af036` as the final Go compatibility snapshot. End public Go
embedding on this branch. No consumer migration, replacement SDK or new
release is required to retire Go here. Preserve existing releases and
every guarantee of the shipping Blood application.

**Release baseline:** [v0.4.4](../releases/v0.4.4.md) is the current native and Go
release. It fixes IndexedDB pagination and byte identity and applies S3 source
preconditions to adapter copies. [v0.4.3](../releases/v0.4.3.md) introduced the
persistence adapter and CRC64NVME multipart completion. The
[versioned release record](https://github.com/chester-hill-solutions/stow-s3/releases/tag/v0.4.4)
provides checksums for Linux and macOS archives on x64 and ARM64.
The public npm registry serves **0.4.4**. The documented install pins follow the
last anonymous install verified by `check-install-claims` and its receipt.
Python is source-only. Automated npm/OIDC and PyPI publication remain disabled.
Native release CI is not second-physical-host, model-host, protected-deployment
or repeat-use acceptance.

**Post-release native qualification — 2026-11-14:** W04.A now qualifies the native
CLI's direct `workspace checkpoint --policy` profile. Source [`c18892504f9ac1385a571242cef007bbeb98e9e3`](https://github.com/chester-hill-solutions/stow-s3/commit/c18892504f9ac1385a571242cef007bbeb98e9e3)
repairs a reproduced flag-dispatch bypass and adds revision/failure regressions.
The correction is included in v0.4.1; v0.4.0 does not reject policy-plus-receipt
modes and is not supplied this guarantee retroactively. See W04 and the
[direct-capture contract](../storage-admission-contract.md#threading-a-principal-into-the-out-of-session-capture).

## 1. Plan validation summary

**Verdict: Adjust.** An application should be able to select the objects it
needs, verify them before disconnecting, save locally, and tell whether a
specific change reached its destination. Prove each step on one filesystem
store with one synthetic S3 upstream. Keep working data, replaceable cached
copies and pending deliveries distinct through restart and storage pressure.
Keep release, cross-host evidence and adoption as separate decisions.

Stow owns portable working storage for agents, tools, applications and tests:
preparation, files/objects, capture, inspection, transfer, storage notifications and
lifecycle. Callers own execution, models, read tracking, writer quiescence, readiness
and reactions. Cache is one deployment profile. ADRs [0014](../adr/0014-storage-product-caller-owned-execution.md),
[0015](../adr/0015-durable-workspace-notifications.md) and
[0016](../adr/0016-scoped-access-encrypted-cache.md) govern that boundary.

The engineering manager owns routine technical choices, integration and verification.
At each handover, check open PRs and merge eligible changes within the
current branch permissions. Require approval and passing checks on the
current head. Verify the default branch after merging. Remove inactive,
integrated branches as work lands. Preserve active worktrees and unique
commits. Record blockers for any PR left open. The RC6 freeze and local
post-RC6 work remain separate from routine PR handling.
Escalate changes to compatibility, custody, supported profiles or release commitments.
This plan grants no deployment, provider-write or publication authority.

## 2. What the plan already covers well

At `6c18b3ba`, [M29–M31](post-rc6-zero-go.md#m29-filesystem-snapshot-finalization)
limit finalization to staged rows, use per-bucket totals for ordinary native
quota checks without multipart reservations, and cap the publication plan at
10,002 body records. The cap excludes other allocations. Both platforms passed
277 native tests, 15 private ABI fixtures and 16 signed protocol checks each.
The isolated M30 Linux build passed after an unexplained compiler crash.
Retain the failure and exact build inputs. No new throughput result follows.

### Reconciled baseline: preserve, do not rebuild

Retain the offline migration reader, checkpoint writer, concurrent PUT preparation
and local bucket authority under `mirrorWrites`. Keep the
[RC5 migration and rollback restrictions](../releases/v0.5.0-rc.5.md#moving-a-044-store).
Prior release checks remain evidence for their original builds and scenarios.

| Capability | Implemented / qualified baseline | Remaining qualification or extension |
| --- | --- | --- |
| Storage and workspace | Shared directory/S3 runtime, bounded transport, conditional writes, portable-v2 capture/diff/archive/restore, Git provenance and recipient-local reconstruction. [Baseline](../history/implementation/implementation-2026-09-29.md). | Named workload/provider and physical second-host evidence; no enhanced deltas or self-contained Git bases. Direct stores support full-object CRC64NVME multipart completion. Composite checksums and run-through completion claims remain unsupported. |
| Guarded saves | Native object managed saves and bounded request receipts; workspace file observation/save/resolve, recovery ownership and capture/cleanup barriers. [Object evidence](../history/implementation/implementation-2026-09-30.md), [workspace contract](../contracts/workspace-editing-contract.md), [CLI/MCP/SDK qualification](../reviews/2026-11-12-workspace-editing-mcp.md). | Additional wrapper/store coordination, protected-policy profiles, two real consumers and receipt lifecycle beyond current bounds. W02/W26. |
| Retention and capacity | Registry caps/deletion, persisted dependency holds, native filesystem object holds and admission bookkeeping are landed. | Registry expiry races, physical disk-full/headroom, protected and broader adapter accounting. W03. |
| Resource policy | Core selectors/intersection, per-decision Source, object/multipart/copy/list/batch, capture and run-through/background gates exist. The native CLI direct-capture Source now has named revision/expiry/unknown-policy qualification and an explicit unsupported-mode guard. | Runtime-host cheap/nonblocking Source/freshness bindings, policy-aware receipts and protected-profile evidence remain separate W04/W05/W18 work. No multi-tenant or OS-isolation certification. |
| Resumable transfers | Consumer-owned uploader/downloader; SDK retained restart, memory loss, overwrite refusal and damaged-prefix/progress/interrupted-body cases. [W06.B/C evidence](../benchmarks/2026-11-14-resumable-transfers/README.md) records 24 bounded Railway cost samples. | Named published-binary consumer and physical second host remain W19/W21; signed-link expiry needs its own profile; portable unfinished operations remain W12. |
| Workspace access | W23–W26 native APIs shipped in v0.4.0. Local Free Router read-only review and same-host Luna saved-view/editing evidence remain. [Published v0.4.1 direct Luna interruption/continuation](../history/implementation/2026-11-14-interrupted-cross-host.md) passed from macOS ARM64 to a separate native Linux amd64 cloud host. | Resource-only saved-view access on a second host and protected profiles remain open; the new run reads an adopted mutable workspace. Earlier Free Router editing/strict-output failures remain failed. W19/W25/W26. |
| MCP / callers | Scoped stdio and sessionless HTTP, explicit remote-listener consent/bearer token, request/resolve receipts and caller-owned continuation fixtures. [Direct Luna/SDK caller qualification](../history/implementation/2026-11-14-interrupted-cross-host.md) records published artifacts, interruption, recovery and cross-host adoption. | Other caller/application profiles remain W19/W21; the consumer still owns execution, quiescence and shutdown. |
| Distribution | Native and Go v0.4.4 published. The release record owns archive and source identity and packed-consumer qualification. npm serves the core package and four v0.4.4 platform packages. | Live-provider qualification and registry trust remain separate W20 work. |

### Browser project storage extension on 2026-10-12

The browser extension under [ADR 0019](../adr/0019-browser-project-content.md) is
implemented: asynchronous host-backed content, chunk transport, atomic project
history and conditional manifest publication. [Usage](../guides/browser-project-storage.md)
and the [dated workload receipt](../benchmarks/browser-project-2026-10-12.json)
remain authoritative for their scope. The completed [execution record](../design/browser-project-plan.md)
is frozen; ongoing regression/performance work belongs to W16/W20.

### 0.4.0 release candidate qualification

The candidate ladder RC1–RC5 is **closed by publication**, not an active queue.
[PR #139](https://github.com/chester-hill-solutions/stow-s3/pull/139) merged at
`3bb3e89`; [main CI](https://github.com/chester-hill-solutions/stow-s3/actions/runs/43619657925)
and the [tagged release workflow](https://github.com/chester-hill-solutions/stow-s3/actions/runs/43619704722)
passed. Four public native archives/checksums and the public Go module were verified.
The release uses a native-download policy; the live-provider job was explicitly
skipped, and npm/PyPI v0.4 publication was not enabled. W20 owns future release work.

Earlier disk-space interruptions and candidate test-setup failures remain historical
non-passes. They were followed by corrected, revision-bound qualification; they are
not evidence of a remaining release blocker. The original dirty checkout and its
missing tracked dist files were preserved. Older local/model/browser receipts keep
their original dates and limits; release CI does not relabel them new field studies.

## 3. Gaps, conflicts, or redundancies to fix

| Finding | Reconciled disposition | Work owner |
| --- | --- | --- |
| One offline promise hides two different actions | The [native offline mode](../guides/run-through.md#working-with-the-network-gone) keeps a new write local even after reconnect. An older authorized delivery may resume. [Browser project sync](../guides/browser-project-storage.md#explicit-project-sync) is explicit. Prove each separately before proposing a shared interface. | W04/W16/W20 |
| A listed key may lack usable bytes | [Cache inspection](../guides/run-through.md#inspect-cached-keys) probes a nonempty body with one byte. Require a full offline read against a trusted digest for every selected key; report misses individually. | W16 |
| An early refusal could copy the whole store | M31 retained separate discovery. Reject traversal fusion that allocates unbounded metadata before admission. Capture a deterministic work count before changing any other pass. | W03/W16 |
| A passing request can hide a wrong outcome | Check the returned result against readable bytes, generations, receipts, usage, leases and disk contents after restart. Use the [seven regression groups](blood-release-acceptance.md#release-blockers). | W02–W04, W06, W20, W25–W26 |
| Experimental gains include changes to guarantees | Separate correctness, one-change measurements and release qualification. All 69 RC5 experiments remain unapproved. | W16/W20 |
| Future tense schedules landed work | Resource-policy and upload-restart implementations already exist. W23–W26 native APIs shipped in v0.4.0. Replace duplicate implementation with named remaining qualification. | W04/W06/W19/W20/W23–W26 |
| Compatibility text conflicts with current symbol | ADR 0010 still directs removal in its original decision/consequences, while its later enforcement amendment records `environment.promote` as ungated and current code exports `EnvironmentPromote`. **Open documentation conflict:** reconcile those specific ADR consequences before any promotion/API change. The compatibility default for current work is to preserve the symbol and explicit ungated status; no incidental breaking removal or claim of enforced promotion. | W01/W04/W20 |
| Runtime gates mistaken for a protected host | Per-call Source and background checks exist, but trusted identity, host freshness bounds and endpoint/direct-filesystem access still require profile qualification. Ordinary unscoped APIs preserve compatibility. | W04/W05/W18 |
| Transfer primitives mistaken for complete continuation | Upload/download SDK restart and failure conformance qualify the bounded repository profile. Consumer/provider/physical-host acceptance remains W19/W20/W21; portable unfinished payloads remain a separate extension. | W06/W12 |
| Bounded receipts mistaken for an approved retirement policy | Current receipts fail closed at bounds. The retirement proposal does not select archive ownership/durability/budgets or a replay horizon. Preserve unknown outcomes; do not silently evict or re-execute old keys. | W02/W03, deferred decision |
| Scale proposal mistaken for an unstarted backlog | Sized streaming/COPY REPLACE and verified parent-checkpoint payload reuse are implemented. Unsized buffered writes and broader index/dedup changes require a measured named need. No general persistent ordered index claim. | W16 |
| Logical quotas mistaken for physical recovery space | Holds/admission landed; physical headroom, disk-full behavior and broader adapter guarantees require independent evidence. | W03 |
| Saved bytes mistaken for readiness or takeover | Current bytes do not establish current inputs, one sender, consumer release or permission. Ready reports, portable operation sections and confirmed takeover remain separate planned contracts. | W09/W11/W12/W13 |
| Accepted target mistaken for shipped profile | Durable notification schema/delivery, encrypted persistence, recovery envelopes and protected Workers/Railway profiles remain planned. | W07–W15/W17/W18 |

Old proposal bodies remain design/history references, with leading supersession
notices. Actual usage, source and dated evidence resolve implemented names/defaults.
The standalone [collaboration plan](https://github.com/chester-hill-solutions/gangcode/blob/main/docs/plan.md) owns
shared editing, presence, harness observation and controls; no RT work is scheduled here.

## 4. Existing code/product references to reuse or extend

| Concern | Reuse boundary |
| --- | --- |
| Publication cost at `6c18b3ba` | [PUT and part handlers](../../blood/app/s3_operations.blood) lines 126–168, [prepared digest](../../blood/core/put_payload.blood) 75–96, [discovery](../../blood/core/body_publication.blood) 131–180 and [snapshot](../../blood/core/snapshot.blood) 115–166, 242–250. See the [research and platform limits](blood-durable-publication.md). |
| Availability and delivery at `6c18b3ba` | Extend [cache admission tests](../../blood/app/cache_admission_tests.blood) 258–294, 450–458, [intent tests](../../blood/app/outbox_intent_tests.blood) 24–63, 83–140 and restart cases from `6c18b3ba:conformance/bloodapp/blood_outbox_safety_test.go` 104–125, 171–218, 316–367. Compare [browser sync](../../packages/stow-s3/scripts/browser-tests/sync.spec.mjs) 4–68 and [project recovery](../../packages/stow-s3/scripts/browser-tests/project.spec.mjs) 191–224. |
| Blood publication and embedding | [Filesystem publication](../../blood/core/filesystem.blood), [C ABI](../../blood/cabi/abi.blood), [native black-box tests](../../conformance/native/) and [direct Store](../../blood/core/api.blood). |
| Blood workspace and host lifetimes | [File-save barrier](../../blood/app/workspace_file_save_barrier.blood), [checkpoint resources](../../blood/app/mcp_workspace_checkpoint_resources.blood), [host storage](../../blood/wasm/host_store.blood) and [bridge](../../packages/stow-s3/src/wasm-bridge.ts). |
| Identity, grants, write conditions | [Workspace policy](../../blood/app/workspace_policy.blood), [outbox routing](../../blood/app/outbox_intent.blood) and [conditional delivery](../../blood/app/outbox_delivery.blood). |
| Capture, lifecycle and receipts | [Checkpoint admission](../../blood/app/checkpoint_admission_tests.blood), [writer](../../blood/app/checkpoint_writer.blood) and [recovery](../../blood/core/body_recovery.blood). |
| Portable data and Git | [Checkpoint transfer](../../blood/app/workspace_checkpoint_transfer.blood). Preserve supported import/restore behavior. Do not copy raw .stow or create another registry. |
| Transfer | [Multipart implementation](../../blood/core/multipart.blood) and [signed transfer cases](../../conformance/native/multipart.py). |
| Origin/cache and pending writes | [Cache reads](../../blood/app/cache_read.blood), [admission](../../blood/app/cache_admission_tests.blood) and [mirror readback](../../conformance/native/readback.py). A webhook POST has different semantics from an S3 mutation. |
| API surfaces | MCP (`blood/app/mcp_workspace.blood`), existing native CLI/workspace commands, [WASM bridge](../../blood/wasm/wasm.blood), [embedded wrapper](../../packages/stow-s3/src/embedded.ts), [persistent wrapper](../../packages/stow-s3/src/persistent-embedded.ts), Python/TypeScript lifecycle wrappers. Keep wrappers thin. |
| Qualification | Shared [conformance](../../conformance/CONFORMANCE.md), [coverage map](../history/assessments/compatibility-coverage-2026-09-29.md), existing release/provider/script checks, portable workload benchmarks and OpenCode fixtures. Extend uncovered cases rather than copying test suites. |

The [shared identity/admission contract](../storage-admission-contract.md) fixes W01
semantics and separates current profiles from target guarantees. Normative contracts
also include [S3 compatibility](../contracts/compat-contract.md),
[workspace](../workspace-contract.md), [preparation](../contracts/task-manifest.md),
[browser persistence](../guides/browser-persistence.md), and accepted ADRs. Current
[usage](../guides/portable-workspace-usage.md) is the runnable surface. Prior detailed plans
retain rationale/examples, not independent work orders or stronger implemented claims.

## 5. API impact and validation notes

**First delivery: no API, protocol or disk-format change.** Use the existing
S3 response and full GET, `/_stow/status` for routing, `/_stow/inspect` for
cache and delivery evidence and `/_stow/metrics` for aggregate counts. The
application needs three answers for a key and version:

- **Availability:** which bytes can I read locally, and when did I verify them?
- **Local outcome:** did my save commit, fail before commit or lose its reply?
- **Delivery:** did I request publication, and is it pending, confirmed,
  blocked or still uncertain?

These are questions for the acceptance tests. They are not new wire fields.
Record where the public surface cannot answer. A local success, an empty
outbox or a matching ETag alone cannot establish that a particular change
reached the destination. Keep admin-only evidence out of ordinary clients.

Keep ABI 1, legacy entry points and the five-operation [persistence adapter](../contracts/persistence-adapter.md).
Negotiate optional native reply retrieval. Test old and new callers before using it.
Resolve [format, cursor, shared-writer and transport decisions](blood-release-acceptance.md#compatibility-decisions)
before changing observable behavior. Retain verified GET when HEAD cannot prove chunk identity.

The W04 CLI correction rejects `--policy` combined with `--request-key` or
`--resolve`, where the flag was previously ignored. It adds no public Go policy
or receipt API; direct capture and legacy unscoped receipt contracts remain. The
defaults below distinguish accepted targets from current implementation; each W
row states what remains. Future extensions add contracts;
freeze versioning, capability refusal and replay meaning before emitting new state.
Preserve current S3/legacy unconditional behavior, caller-owned execution, separate
live-write consent and explicit upstream selection/bucket scope.

### Shared identity, access and guarded work

- Bind trusted principal/namespace, resource and scope in core; caller-supplied tenant
  names/headers are not identity. Preserve S3 key identity separately from OS paths.
  Protected profiles default deny and attenuate grants, with explicit-deny precedence.
- Authorize before cache hits/decryption/origin fetch and across list/count/Head/range,
  copy, batch, multipart, capture/export/import, historical diffs and background retries.
  Recheck current policy after restart; define expiry, local revocation, in-flight
  boundaries and bounded cross-host refresh. Host filesystem access remains externally enforced.
- New managed read/edit/save defaults to a resource-bound expected read identity or
  explicit expected absence. Stale saves conflict without overwrite; unconditional
  replacement is deliberate and still authorized. Define content/version/metadata
  semantics and supported coordination; do not promise every intermediate edit or ABA detection.
- Optional caller-declared input basis defaults to current authorized versions at
  ready admission. Changed/missing/denied/unverifiable input blocks publication and
  preserves the draft. Explicit snapshot mode records historical inputs; omitted basis
  makes no freshness claim. Check inside qualified core admission; external writers
  require caller quiescence. Input references alone do not create indefinite holds.
- Expose committed/refused/uncertain outcomes separately from denied/conflict/blocked/
  unavailable/unsupported. Bind retained request identity to operation, scope and
  admitted meaning. Resolve uncertainty before retry; missing/expired receipts do not
  prove no effect. A checkpoint receipt is not a universal save/effect receipt.
- Scoped artifacts declare completeness only within requested authorized scope.
  Unauthorized full/explicit requests refuse, never silently filter. Destination grants
  are independent; absence outside scope never authorizes deletion. Unsupported scoped
  diff/delta/restore combinations refuse until qualified.

### Retention and capacity

- Unfinished owned operations protect their smallest required data/recovery set through
  expiry until completion or explicit authorized discard. No silent deletion of required
  pending data; unrelated disposable copies remain evictable. Unreadable protection
  records fail closed. Cleanup and dependency changes share admission/locking.
- Unified namespace budgets charge managed files/objects/checkpoints/transfer staging/
  pending records and encryption/publication overhead under a total host ceiling.
  Define shared-payload charging and reconcile after restart/host edits.
- Admit bounded recovery bookkeeping with operations; new payloads and other namespaces
  cannot consume its reserve. First profile permits no reserve borrowing or payload
  overcommit. Quota ceilings do not guarantee future payload space. Physical headroom,
  crash-safe updates and actual disk-full behavior require adapter evidence; direct host
  writes/platform failure remain outside Stow admission.
- Provide paged, permission-safe usage/holds/blockers and explicit retry/release/discard
  operations. Bound history, response size, memory, concurrency and comparison work;
  metrics/logs must not disclose another namespace's paths or secrets.

### Notifications, readiness and delivery

- Observe declared-path create/modify/delete first. Watcher hints trigger bounded
  content reconciliation against a durable baseline; startup/periodic reconciliation
  detects net offline changes. Gaps/coalescing/unsupported coverage are explicit.
  Observations imply neither every intermediate edit nor readiness/writer identity.
- Exact, ancestor-path and workspace subscriptions preserve original path/revision.
  Overlap for one subscription produces one delivery. Stable consumer identity,
  bounded pending/replay and at-least-once acknowledgement survive same-workspace reopen.
  Observation/sending require explicit owning lifetime, not a hidden daemon.
- Ready reports reference committed verified immutable saved output with required
  retention. Caller decides readiness and quiesces capture. Default comparison base
  is the previous ready version of the same output/scope; explicit saved-base override
  is allowed. Freeze base/target identities and concurrent publication order, independent
  of recipient acknowledgement history. Missing/pruned/first base is explicit.
- Optional content detail is a complete text diff if it fits, otherwise bounded
  changed-line ranges/counts without line text by default, otherwise explicit omitted
  detail plus authorized saved-version reference. Binary/unavailable outcomes are
  explicit; never label a truncated patch complete. Check both versions' permissions,
  including deleted/context content, and bound input size/CPU/memory/time.
- One generated Protobuf schema is primary; optional generated ProtoJSON encodes bytes
  as base64. Complete encoded-body default is configurable 64 KiB (65,536 bytes) under
  profile ceilings, including envelope/encoding overhead. If both representations are
  admitted, detail must fit both before freezing. Semantic equality is separate from
  serialization/signing bytes; no gRPC or unmeasured performance claim is required.
- Transport acceptance stops retries once durably recorded. Explicit authenticated,
  idempotent artifact release ends only that consumer's hold after it secures data or
  no longer needs Stow's copy. Other holds remain; GET/task success does not imply release.
  Administrative discard is distinct. Cover late/lost/out-of-order receipts and restart.
- Revocation of any disclosed resource/version pauses the whole queued report. No
  automatic trimming/rewrite under old identity; explicit newly scoped report has a
  new identity and does not erase original holds. Recheck full scope before retry;
  already transmitted bytes cannot be recalled.
- Optional webhook POST uses this journal, stable event/delivery identity and frozen
  destination revision/body/encoding. Host-local endpoint/secret configuration is
  explicit; HMAC-SHA256 signs exact bytes with a versioned timestamp/window contract.
  HTTPS default, literal loopback HTTP for development, bounded private-network policy,
  no URL credentials/fragments/redirects. Destination changes never silently retarget
  pending work. No network I/O while holding workspace mutation/capture locks.
- Receiver 2xx means durable acceptance, not artifact release/exactly-once effects.
  Retry network/timeout/408/429/5xx with bounded backoff/jitter/Retry-After; retain other
  failures and exhausted attempts for inspection. Serialize per subscription initially,
  isolate healthy destinations, persist intent, coordinate claims and cancel safely on close.
  Correlation/causation on explicit reports is optional; consumers prevent feedback loops.

### Encryption, portable recovery and keys

- Opt-in authenticated encrypted records bind namespace/resource/format/key version;
  preserve logical size/validators independently of ciphertext. Inventory metadata,
  temp/multipart/outbox/checkpoint/notification dependencies and export staging. No
  plaintext fallback in a protected profile; ordinary directory workspaces remain plaintext.
- Keys have independent namespace lifecycles; host providers may serve multiple namespaces
  without sharing lifecycle authority. Normal rotation preserves access to required older
  data until verified re-protection/removal. Explicit emergency revocation stops key use
  and may block recovery without deleting protected ciphertext. Host owns custody.
- Recovery carries captured data plus selected owned transfer/upstream/notification state,
  not arbitrary caller tasks or raw .stow. Bound and verify each section/payload and
  required capabilities. Upload IDs do not carry remote part bytes; offsets do not carry
  verified download prefixes. Current archives exclude unfinished multipart/private state.
- Adoption imports data but does not activate external operations. Apply current
  destination grants/configuration/keys, preserve original operation/event identity
  and provenance, distinguish destination-local stream identity and reconcile uncertain
  prior effects. Imported history is evidence, never permission to send to old endpoints.
- Confirmed takeover is default: source durably relinquishes selected work or shared
  ownership/receiver fencing prevents concurrent senders. Unreachability, elapsed local
  time and copied claims are insufficient. Bind evidence to snapshot/operations/recipient;
  test source restart, two recipients and pre-relinquishment backups. Without current
  evidence, keep external effects paused. No forced takeover or exactly-once promise.
- Valid artifacts may recover partially: affected operations/dependents stay blocked,
  independent operations explicitly activate after their own checks, and permitted
  blockers support re-evaluation. Corrupt/unsupported required artifacts still refuse.
- Recipient-encrypted handoff wraps the verified archive in a qualified authenticated
  envelope for a trusted authorized recipient's own provider/key; source storage keys
  stay source-side. Protected staging is part of the contract. Decryption grants neither
  destination permission nor activation/takeover.
- Optional backups are prepared before failure for a separately held recovery key.
  Its private key stays outside the archive; no silent escrow/hosted custody. Hosts own
  schedules and retained key versions. Qualify recovery with source/provider absent;
  losing every usable key is unrecoverable, and source revocation cannot recall copies.

### Target profiles and compatibility

Native first; Railway initially one native/container instance with an explicit volume,
secrets, authenticated networking and qualified shutdown/redeploy. Workers first proves
shared-core execution and minimal persistence; select topology from measured needs.
Its Cache API is disposable acceleration, not durable/global policy or journal storage.
Workers observe managed changes/origin reconciliation, not native filesystem watchers.

Publish capabilities by host/API/operation, including confidentiality, coordination,
offline freshness, revocation bounds and size/memory limits. Do not transplant native
locks/process lifetimes into request-scoped execution. Unknown required security/recovery
capabilities refuse; Protobuf permissiveness is not authority. Define old-reader refusal,
bounded decoding, optional-field round trips, migration and rollback before new formats
ship. Existing S3/CLI/MCP protocols remain separate; AWS ACL/IAM/SSE wire APIs are not
implied by Stow policy/encryption.

## 6. Final adjusted plan, summarized

### One open work queue

Status is profile-specific: **complete/released** closes only the named contract,
**partial** carries explicit remaining acceptance, **planned** is absent extension,
and **conditional/deferred** has no implementation dispatch until its stated gate.
Dependencies mean qualified profiles, not universal capability. Stable W IDs are the
only backlog; the milestones below decompose those IDs without a second queue.

| ID | Slice and completion evidence | Depends on | Legacy trace |
| --- | --- | --- | --- |
| W01 | **Complete, 2026-09-29.** ADR 0010 §§4–5 visibly retain the qualified Store seam; [shared admission contract](../storage-admission-contract.md) defines trusted namespace/resource/scope, comparison, effect/reason and capability semantics. Public conditional adapter compatibility tests passed locally. The target identity/policy model is not a shipping namespace/ACL API; remaining legacy authority gaps stay in W04/W20. | Existing source/ADRs | S0-2, S1-7, S1-10 |
| W02 | [M60](#m60-separate-local-and-remote-validators) verified independent working and upstream validators. [M55](#m55-expose-reusable-blood-operations) verified typed Store operations from a core-only caller. [M39](#m39-publish-one-selected-offline-revision) verified signed, create-only publication of one selected generation on the native filesystem listener. **Partial; native object saves and W26 workspace editing shipped.** Reuse managed observations, generation/content/metadata checks, bounded request receipts and reopen resolution; see [object contract](../contracts/object-mcp-contract.md) and [workspace contract](../contracts/workspace-editing-contract.md). Qualify additional wrappers/custom stores, declared coordination and two real consumers; do not reimplement the native editor. **Deferred receipt lifecycle:** the native filesystem object-save profile's current 1,024-record / 8 MiB bounds fail closed. Before extending them, decide archive owner/durability/access/budgets/marker growth versus an explicit replay horizon with permanent refusal. The [retirement proposal](../design/receipt-retirement-proposal.md) approves neither option; unknown evidence never means no effect, and current generation must remain retained. | W01 | S1-10 |
| W03 | **Partial.** [M57](#m57-qualify-interrupted-writes-and-restart) verified guarded saves across interrupted snapshot replacement. [M54](#m54-accept-caller-defined-collections) verified caller-defined private count and byte limits. [M51](#m51-protect-selected-copies-within-a-budget) verified a two-object private budget. [M43](#m43-retain-and-recover-selected-data) verified a single application-managed copy in a private Blood Store. The existing [workspace journal reader](../../blood/app/workspace_holds.blood) checks checkpoint holds. The [cache eviction pause](../../blood/app/cache_index.blood) lasts only within the running process. **Historical evidence before Go retirement:** the registry held checkpoints and refused cleanup/capture that would strand them, on a checksummed journal with an identity marker, so a missing or unreadable journal blocks deletion rather than forgetting the dependency. The retired [Go object API](https://github.com/chester-hill-solutions/stow-s3/blob/fe9af036/pkg/stow/object_recovery.go) let consumers pin the bytes they read. The filesystem store refused put, guarded save, delete and batch delete until release, even across reopen. An unreadable hold journal refuses mutation for the same reason the registry's does. Admission reserves transition bookkeeping before publication and withdraws the reservation when the effect fails, so a failed write cannot leave a store permanently unable to admit; payload and recovery budgets are accounted separately and the reserve is excluded from payload growth. Focused store, capacity and SDK tests, the resume conformance suite and full standards passed locally, and the landed paths then ran green on ubuntu-latest (Build, Conformance, Test, Lint, Ratcheted standards, and the TypeScript corpus lanes). Still open: registry-level expiry races, adapter disk-full behaviour, protected profiles, and any physical-headroom claim. | W01 | S1-4, S1-9 |
| W04 | [M63](#m63-exercise-portable-requests-from-both-clients) verified receipt resolution and independent adoption in both clients. [M62](#m62-preview-and-exclude-checkpoint-inputs) verified preview and selection across portable handoff. [M61](#m61-close-silent-protocol-gaps) verified range and listing rules and explicit unsupported-field errors. [M60](#m60-separate-local-and-remote-validators) verified the remote-only condition and cache after reopening. [M59](#m59-refuse-unsupported-versioned-deletes) fixed batch deletion of the wrong generation on the local branch. [M56](#m56-use-offline-collections-in-pantry) verified selected recipe editions without network access. [M55](#m55-expose-reusable-blood-operations) verified signed reply handling without granting send permission. [M54](#m54-accept-caller-defined-collections) verified selected recipes and binary data offline. [M53](#m53-recover-interrupted-work-deliberately) verified deliberate recovery after lost replies. [M52](#m52-explain-synchronization-offline) separated working and publication evidence offline. [M50](#m50-check-required-objects-together) verified both required representations under cooperative ownership. [M48](#m48-verify-a-fieldbook-read-and-identify-its-source) verified caller-selected offline reads. [M41](#m41-verify-selected-objects-offline) and [M42](#m42-synchronize-from-an-embedded-blood-application) verified signed reads and embedded publication on dedicated native stores. [M40](#m40-check-one-revision-from-the-application) verified signed revision status without upstream traffic. [M38](#m38-keep-retries-on-the-original-destination) verified native destination and retry checks locally. **Partial overall; W04.A qualified for native direct CLI capture, 2026-11-14.** Core resource/multipart/copy/list/batch, capture and background gates remain implemented. The existing local-admin `capturePrincipal` rereads a persisted policy per capture admission; Source tests (`conformance/bloodapp/blood_workspace_locks_test.go`) prove same-principal allow-to-deny revision, typed missing/damaged/expired errors and no new checkpoint. Source [`c18892504f9ac1385a571242cef007bbeb98e9e3`](https://github.com/chester-hill-solutions/stow-s3/commit/c18892504f9ac1385a571242cef007bbeb98e9e3) also repairs one reproduced W04.B bypass: mode regressions (`conformance/bloodapp/blood_workspace_locks_test.go`) verify explicit refusal of `--policy` with keyed capture/replay/resolve, no metadata disclosure or state change, and preserved unscoped receipt behavior. Published v0.4.0 still ignores that flag combination; the correction is included in v0.4.1. [Profile limits](../storage-admission-contract.md#threading-a-principal-into-the-out-of-session-capture): local `authority.All()`/LocalNamespace, no cached revision at admission, no cancellation of already admitted captures. Disk lookup is outside the runtime mutex and does not qualify a cheap/nonblocking embedded-host Source. Existing runtime reach/Source and outbox revocation tests remain gates. Runtime-host identity/freshness, policy-aware receipt APIs and protected/encrypted/Railway/Workers profiles remain open under W04/W05/W18. Preserve nil/unscoped compatibility and `EnvironmentPromote`; further W04.B changes require a reproducer. | W01 | S0-2, S1-7 |
| W05 | **Partial prerequisite; scoped artifact contract remains planned.** [M62](#m62-preview-and-exclude-checkpoint-inputs) added explicit exclusions during capture. Workspace capture authorization and external authorized capture exist. Extend explicit scoped export/restore/diff and versioned completeness only where current checkpoint contracts do not cover them. Prove forbidden/full refusal, destination authorization, metadata disclosure and preservation outside scope. Existing checkpoint reads are not universal protected historical-version access; refuse unsupported deltas. | W04 | S1-2, S1-7 |
| W06 | **Historical qualification for the bounded same-store Go SDK profile.** W06.A covered download restart and upload conformance; [PR #140](https://github.com/chester-hill-solutions/stow-s3/pull/140) records initial integration. **W06.B/C implemented and measured, 2026-11-14:** source `f8c0b2c5893a37ea97117614394fc53c261b80e0`, failure tests refused corrupt/truncated prefix and progress without GET/mutation and recovered after a 64 KiB interrupted range. The [Railway report](../benchmarks/2026-11-14-resumable-transfers/README.md) records 24 fresh-process upload/download samples across four profiles, exact bytes/digests, allocations/RSS/disk and zero acknowledged-part or verified-prefix resend. Memory remains volatile; retained restarts apply to filesystem/runtimefs/workspace. These small-fixture costs do not qualify large media, a live provider, signed-link expiry or physical second-host use. Product APIs are unchanged; caller acceptance is W19/W21 and portable unfinished payloads remain W12. | Existing multipart/range | S0-4, S1-5, S4-1 |
| W07 | Implement bounded encrypted native persistence and independent namespace key lifecycle across retained/staging paths. Prove tamper/wrong-key refusal, range/validators, crash publication, interrupted rotation, emergency revocation and explicit plaintext boundaries. | W03, W04 | S1-8 |
| W08 | Implement content reconciliation, durable baseline/journal, parent matching, bounded replay/acks and explicit observation lifetime. Define the primary generated Protobuf envelope/ProtoJSON compatibility now. Prove external/managed edits, missed hints, gaps, overlap, restart and concurrent observers without duplicating the store. | W03, W04 | S1-6 |
| W09 | Publish immutable ready versions with holds, guarded declared-input checks and separate consumer acceptance/release state. Prove changed inputs preserve drafts, strict atomic-coverage refusal, snapshot/omitted modes, multi-consumer delayed fetch, lost/out-of-order receipts and revocation. | W02, W03, W05, W08 | S1-6, S1-10 |
| W10 | Add bounded optional text diff/line report to the shared schema. Freeze previous-ready/explicit base and target; prove permission to both versions, first/pruned base, concurrency, binary/unavailable outcomes and complete binary/ProtoJSON body boundaries. | W09 | S1-6, S1-7 |
| W11 | Add explicit signed webhook dispatch over the journal, host-local configuration and coordinated bounded retries. Prove acceptance/release separation, crash duplicates, endpoint/key changes, denial pause, healthy-destination isolation and close/cancel. Optional diff support is not required to send a plain ready report. | W08, W09 | S1-6 |
| W12 | Extend verified archives with versioned selected owned recovery sections, consistent bounded payloads and inactive adoption. Preserve operation/event identity; prove missing dependencies, repeat import, partial operation recovery and corrupt/unsupported refusal. Sections depend on their owner; do not block transfer-only profiles on every notification feature. | W03, W05, W06; W08/W09 for notification sections | S1-9 |
| W13 | Qualify confirmed takeover/fencing and uncertain-effect reconciliation for portable external operations. Prove current source release/shared ownership, source restart, two recipients and stale backups; absence of evidence leaves sends paused. No forced failover. | W04, W12 | S1-9 |
| W14 | Add recipient-encrypted handoff using the verified archive/envelope and protected staging. Prove wrong recipient, namespace/scope binding, destination authorization and inactive effects. Data-only export can precede portable operation sections. | W05, W07; W12 for recovery sections | S1-8, S1-9 |
| W15 | Add opt-in separately held recovery-key backup support. Prove fresh-host recovery with original provider absent, rotated/wrong/missing keys, protected staging, current grants and no revived sends. Host retains custody/scheduling. | W14 | S1-8, S1-9 |
| W16 | **Partial.** [M61](#m61-close-silent-protocol-gaps) expanded development coverage to 61 signed cases per configuration. [M59](#m59-refuse-unsupported-versioned-deletes) verified eight signed deletion paths. [M57](#m57-qualify-interrupted-writes-and-restart) verified process recovery and simulated storage faults. [M49](#m49-report-readiness-after-worker-startup) verified readiness after shard preparation. [Transport and SDK limits](#changes-after-y8) are in source. Filesystem quarantine remains unqualified. Follow the [post-RC6 actions](#post-rc6-actions) for engine and cache work. Preserve the [private results](#integrated-checks-on-2026-12-28), dated [comparisons](../benchmarks/2026-10-19-marketing-comparison) and browser receipts. Measure changed capture, transfer, list, index, range and concurrency profiles separately. Sized `PutObjectStream` and S3 COPY REPLACE staging are implemented; unsized readers may buffer. Parent checkpoints can link verified payloads. The [scale proposal](../design/plan-storage-scale-and-transfer.md) is a frozen design reference: further streaming, a general persistent ordered index or broader COW/dedup needs a named measured bottleneck, bounds and regression acceptance. | Existing baseline; repeat for each changed profile | S0-3–S0-6, S1-5 |
| W17 | Run an early Workers shared-core/execution/persistence spike with synthetic data. Select a minimal adapter topology and supported operations; reject unsupported native assumptions before building a deployment promise. | W01; existing WASM/browser mechanisms | S4-4 |
| W18 | Qualify protected native, Railway and Workers profiles separately. Prove warm denial, outage/freshness, key/policy expiry/rotation, restart/redeploy, persistence and resource bounds. Initial edge profile is read-only; write propagation needs separate qualified behavior. | W04, W07, W16; W17 for Workers; W08/W11 only if advertised | S4-4 |
| W19 | [M63](#m63-exercise-portable-requests-from-both-clients) verified local TypeScript and Python checkpoint requests on two hosts. [M56](#m56-use-offline-collections-in-pantry) verified receipt recovery and offline shopping in Pantry. **Partial; published-binary direct Luna profile qualified, 2026-11-14.** [Receipt and method](../history/implementation/2026-11-14-interrupted-cross-host.md) prove a model-written progress save, an actual midturn interruption with post-interrupt status, confirmed owner/bridge shutdown, explicit save-receipt recovery, checkpoint export and sender deletion, then fresh-context continuation on a separate native Linux cloud host. Both macOS ARM64 and Linux amd64 use verified public v0.4.1 binaries; no local QEMU substitute. This direct `gpt-6-luna`/medium official-SDK profile does not qualify Aboiteau, other callers, OS isolation or protected tenancy. Earlier OpenCode/Free Router outcomes remain unchanged. | Existing baseline; explicit model/host profile | S3-1–S3-3, S4-1 |
| W20 | **Stable: v0.4.4. Blood: [RC6 on hold](#m64-rehearse-installation-and-recovery); [0.5.0-rc.7 downloads-only prerelease published under scoped provider exception](#candidate-0500-rc7-successor-qualification); [0.5.0 tagged, provider setup failed before publication](#m67-qualify-r2-and-railway-for-050); 0.5.1 authorized subject to fresh qualification.** [M44](#m44-carry-the-http-507-correction-locally) passed on two hosts as a separate local build. [M45](#m45-qualify-blood-0028-separately) deferred 0.0.28. [M46](#m46-measure-mcp-preview-body-opens-independently-of-descriptor-numbers) resolved the preview test failure. [M47](#m47-qualify-tls-client-and-server-migration) verified loopback compatibility only and retained 0.0.26. The [release notes](../releases/v0.4.4.md) document the adapter fixes. The [release record](https://github.com/chester-hill-solutions/stow-s3/releases/tag/v0.4.4) provides four native archives and checksums. npm serves **0.4.4** with [anonymous verification](npm-publishing.md#published-044) of all five packages. Python is source-only. npm publication is gated on the approved tag and verified providers. PyPI remains disabled. R2 and Railway custom live-provider evidence is local at `011a9d48`; AWS S3 remains unverified under the [0.5.0 and 0.5.1 exceptions](#m67-qualify-r2-and-railway-for-050). Preserve legacy-format diagnostics, reproducible artifacts and scoped provider exceptions. | Applicable feature evidence, W16, required Linux/provider checks | S2-1–S2-5 |
| W21 | **Application consumer pilot remaining; direct caller acceptance qualified.** The [interrupted direct Luna host](../history/implementation/2026-11-14-interrupted-cross-host.md) closes the bounded alternate caller profile, not Aboiteau application adoption. Aboiteau pins published 0.4.4. The [handoff trial](#aboiteau-handoff-trial) found a consumer validator change needed before the stable Blood upgrade. Preserve failed QEMU runs. cococlips/pg_backup remain source-fit S3 transfer candidates after demonstrated access/ownership. No new Stow runner/client SDK. | W06; supported artifact/profile | S4-1 |
| W22 | Run independent repeat-use study and decide deepen/narrow/rework. Two teams each complete at least three genuine save/reopen/review events over two weeks and retain use; measure setup/recovery effort, correctness and costs against actual alternatives. Research/outreach requires its own actual evidence/authorization. | Usable supported workflow; W19/W21 evidence | S4-2, S4-3 |
| W23 | **Released v0.4.0 native profile.** Opt-in live workspace overview, bounded complete direct-child observations, regular-file resources, shared read leases and exclusive registered-removal guard. [Contract](../contracts/workspace-resources-contract.md) and [dated qualification](../reviews/2026-11-11-workspace-resources.md). Maintain platform regressions; host/second-host/protected claims remain separate. | Existing workspace/MCP baseline; W04 for protected claims | Workspace access extension, 2026-11-11 |
| W24 | **Released native host-usability surface; named local read-only pilot passed.** Static folder scope, bounded metadata/pages and optional same-bundle browser; [qualification](../reviews/2026-11-11-workspace-resource-hosts.md) records OpenCode 2.2.7 / Free Router resource review. Native release CI closes its platform/artifact gates, not live App-host or second-physical-host acceptance. No new UI work is scheduled. | W23; W04 for protected profiles; W16/W19/W20 for qualification/release | Workspace access extension, 2026-11-11 |
| W25 | **Native APIs released; same-host resource-only Luna continuation qualified.** [Saved-view contract](../contracts/checkpoint-resources-contract.md), [native qualification](../reviews/2026-11-11-checkpoint-resources.md) and [same-host model receipt](../reviews/2026-11-12-checkpoint-luna-continuation.md) remain. The [new Mac-to-Linux interrupted continuation](../history/implementation/2026-11-14-interrupted-cross-host.md) proves adoption and model editing from saved bytes on a separate host; its model reads a mutable adopted workspace, so resource-only saved-view model access on that host remains open. Both earlier Free Router strict-output failures remain failed. Broader W03/W05 protected retention/scope and application acceptance remain separate. | W23/W24; qualified W03; W05 for scoped saved views; W19 | Workspace access extension, 2026-11-11 |
| W26 | **Native SaveFile/ResolveSave and recovery shipped v0.4.0; direct Luna interruption/cross-host editing qualified on published v0.4.1.** [Recovery](../reviews/2026-11-11-workspace-editor-recovery.md) and [CLI/MCP/SDK](../reviews/2026-11-12-workspace-editing-mcp.md) remain platform gates. Earlier [same-host editing/repeat](../reviews/2026-11-12-workspace-editing-luna-direct.md) is supplemented by [actual interrupted macOS sender and fresh Linux receiver](../history/implementation/2026-11-14-interrupted-cross-host.md), with replayed saves and exact immutable bytes. Free Router F.1/F.2/F.4/F.5 remain unqualified; F.6 fake-CLI diagnostics are not live acceptance (see [frozen detail](../design/workspace-resource-plan.md)). Other callers, protected-policy and deployment profiles remain open. Honor `host_quiesced`, explicit recovery and unknown outcomes; no OS sandbox claim. | W02 workspace capability, W03, W04, W23/W24 | Workspace access extension, 2026-11-11 |
| W27 | **Conditional:** a named shell-only consumer and repeat-use evidence must justify filesystem attachment. Compare local directories, checkpoint materialization, existing S3 adapters and an MCP-backed mount first. If justified, qualify one OS/read-only Stow checkpoint profile, lifecycle/cache/range/name behavior and real CLI tools. No arbitrary MCP or writable POSIX compatibility claim. | W25; W16/W22 evidence; consumer gate | Workspace access extension, 2026-11-11 |
| W28 | **Conditional:** a named caller must need executable discovery beyond ordinary README/scripts. Evaluate a small versioned descriptor and one caller-owned adapter, bound to verified saved bytes. Prove no execution from read/list/import and caller-owned runtime, sandbox and effects. No Stow runner or plugin registry. | W25; named caller gate; independent of W27 | Workspace access extension, 2026-11-11 |

### Post-RC6 actions

**First demonstration:** an application selects two objects from a larger
bucket, confirms which versions it can open offline, edits one, restarts and
finds its own bytes. On a separate authorized save, the application can tell
whether the upstream accepted that version or another writer won. A conflict
must preserve both versions in their respective stores. Use disposable
loopback fixtures and the public surfaces first. Record any step that requires
operator access.

The milestones below split the existing W items for `post-rc6/zero-go`.
M32 and M33 passed on Linux and macOS at their original revisions.
[M37 verification](post-rc6-zero-go.md#verification-and-remaining-limits)
covers the Go-free checkout. M34 uses signed native loopback checks.
The engineering manager owns integration and independent review.
Performance and release qualification remain separate.

| Order | Owner and scope | Deliverable and decision |
| --- | --- | --- |
| M32 | Storage + Multipart · W03/W06/W16 | Count work per mutation. Select one safe reduction or close with evidence that the candidate does no duplicate work. |
| M33 | Cache · W04/W16 | Prove selective offline availability under restart and eviction. Identify what can be promised for an exact version. |
| M37 | Engineering manager + release engineering · W16/W20 | **Complete.** [Removed all 828 Go files](#m37-remove-go-from-the-working-tree). Linux and macOS passed without Go. |
| M34 | Sync + recovery · W02–W04/W20 | **Complete locally.** [Signed restart checks](#m34-prove-restart-and-conflict-behavior) distinguish local-only edits, conditional delivery and terminal conflicts. |
| M35 | Clients + product · W04/W19/W20 | **Accepted locally.** [Existing workflows](blood-offline-sync.md) have limits. Publishing only one chosen revision requires a separate opt-in capability. |
| M36 | Embedding + consumer owner · W02/W03/W21 | **Verified locally.** [Pantry](post-rc6-zero-go.md#m36-pantry-shopping-lists) uses the direct Blood Store. External adoption remains open. |
| M38 | Sync + recovery · W02–W04/W20 | **Verified locally.** Bind native recovery to a destination and stop ambiguous resends. [Compatibility decision](#m38-keep-retries-on-the-original-destination). |
| M39 | Storage + sync · W02–W04/W19/W20 | **Verified locally.** [Publish one selected offline revision](#m39-publish-one-selected-offline-revision) while later edits remain local. |
| M40 | Storage + sync · W02/W04/W19/W20 | **Verified locally.** [Check one revision](#m40-check-one-revision-from-the-application) for local commit, offline readability and delivery. |
| M41 | Cache + clients · W04/W16/W19 | **Verified locally.** [Verify selected objects offline](#m41-verify-selected-objects-offline), including partial availability under pressure. |
| M42 | Embedding + sync · W04/W19 | **Verified locally.** [Synchronize from an embedded Blood application](#m42-synchronize-from-an-embedded-blood-application) with caller-controlled connections. |
| M43 | Retention + recovery · W03/W04/W16 | **Verified locally.** [Retain and recover selected data](#m43-retain-and-recover-selected-data) under a storage limit. |
| M44 | Compatibility · W19/W20 | **Verified locally.** [Carry the HTTP 507 correction locally](#m44-carry-the-http-507-correction-locally) for opt-in builds. |
| M45 | Compatibility · W19/W20 | **Adoption deferred.** [Qualify Blood 0.0.28 separately](#m45-qualify-blood-0028-separately) before changing any pin. |
| M46 | MCP + storage · W19/W20 | **Verified locally.** [Measured preview body opens](#m46-measure-mcp-preview-body-opens-independently-of-descriptor-numbers) without assuming increasing descriptors. |
| M47 | TLS · W19/W20 | **Adoption deferred.** [Qualify the TLS migration](#m47-qualify-tls-client-and-server-migration) in disposable exports. |
| M48 | Offline reads · W04/W19 | **Verified locally.** [Verify a Fieldbook read and identify its source](#m48-verify-a-fieldbook-read-and-identify-its-source) after cache eviction. |
| M49 | Launcher · W16/W20 | **Verified locally.** [Report readiness after shard preparation](#m49-report-readiness-after-worker-startup). |
| M50 | Offline readiness · W04/W19 | **Verified locally.** [Check required objects together](#m50-check-required-objects-together) before disconnecting. |
| M51 | Retention · W03/W04 | **Verified locally.** [Protect selected copies within a budget](#m51-protect-selected-copies-within-a-budget) across eviction and restart. |
| M52 | Sync visibility · W04/W19 | **Verified locally.** [Explain synchronization offline](#m52-explain-synchronization-offline) for saved revisions and their operations. |
| M53 | Recovery · W04/W19 | **Verified locally.** [Recover interrupted work deliberately](#m53-recover-interrupted-work-deliberately) after reopening. |
| M54 | Offline collections · W03/W04 | **Verified locally.** [Accept caller-defined collections](#m54-accept-caller-defined-collections) and verify them against independent expectations. |
| M55 | Embedding · W02/W04 | **Verified locally.** [Expose reusable Blood operations](#m55-expose-reusable-blood-operations) with explicit authority and limits. |
| M56 | Application · W04/W19 | **Verified locally.** [Use offline collections in Pantry](#m56-use-offline-collections-in-pantry) with Cookbook content. |
| M57 | Durability · W03/W16 | **Verified locally.** [Qualify interrupted writes and restart](#m57-qualify-interrupted-writes-and-restart) on both native hosts. |
| M58 | Capacity · W16 | **Parked.** [Railway measurements](#independent-decisions) require fresh authorization and budget. |
| M59 | Batch deletion · W04/W16 | **Verified locally.** [Refuse unsupported versioned deletes](#m59-refuse-unsupported-versioned-deletes) before dispatch. |
| M60 | Mirror conditions · W02/W04 | **Verified locally.** [Separate local and remote validators](#m60-separate-local-and-remote-validators) with signed checks. |
| M61 | S3 compatibility · W04/W16 | **Verified locally.** [Close silent protocol gaps](#m61-close-silent-protocol-gaps) in the shared corpus. |
| M62 | Workspace capture · W04/W05 | **Verified locally.** [Preview and exclude checkpoint inputs](#m62-preview-and-exclude-checkpoint-inputs) under the capture rules. |
| M63 | Client coverage · W04/W19 | **Verified locally.** [Exercise portable requests from both clients](#m63-exercise-portable-requests-from-both-clients) including resolution after lost output. |
| M64 | Release readiness · W16/W20 | **Local rehearsal complete. Shipment blocked.** [Rehearse installation and recovery](#m64-rehearse-installation-and-recovery) with verified historical readers and local builds. |
| M65 | Release build · W16/W20 | **Verified locally.** [Carry the HTTP 507 patch in standard app builds](#m65-carry-the-http-507-patch-in-standard-app-builds) and retire the opt-in executable. |
| M66 | Offline cache · W03/W04 | **Verified on four hosted binaries.** [Keep selected keys offline](#m66-keep-selected-keys-offline) across capacity pressure and restart. |
| M67 | Distribution · W20 | [Qualify R2 and Railway for 0.5.0](#m67-qualify-r2-and-railway-for-050). AWS S3 remains unverified. |

The engineering manager accepts each milestone against the exact commit and
records the test inputs, expected and actual outcomes, failures and reviewer.
For native changes require Linux and macOS builds, Blood tests/check/lint,
ABI, signed protocol and relevant fault and reopen checks. Include the client and
browser suites for affected interfaces. Reuse passing fixtures; add
only missing cases. A failed safety check blocks the change regardless of
speed. No measurement, hosted run, provider access or publication is scheduled.

#### M37: remove Go from the working tree

The product decision is to discontinue Go embedding. At `7db14fdb`, 498 of
828 Go files were tests. The shipping server, CLI and MCP already use Blood.
The old embedding SDK, its private runtime and its development tools account
for work that a native consumer should never have to install or run.

1. **Remove the implementation and its callers together.** Retire `pkg/stow`,
   its private Go implementations, Go examples, adapter interfaces, callback
   APIs, and tests and coverage rows exclusive to deleted packages. Retire the
   Go entry point in [ADR 0003](../adr/0003-embedded-runtime.md) through the
   decision process. Keep its requirements for explicit capabilities and safe
   failure. Do not port features solely for Go compatibility. Existing Go
   consumers must use historical source or migrate. The [FUSE bridge](post-rc6-zero-go.md#consumer-bridge)
   was tested and remains unapplied; its consumer is outside this checkout.
2. **Preserve checks for shipped behavior.** Start with [native conformance](../../conformance/native/),
   Blood tests, C ABI fixtures and existing client suites. Identify the
   assertion, passing case and failure control before replacing a shared check.
   Keep signed protocol, recovery, migration, quotas, policy, concurrency,
   provider consent, release selectors and rollback enforceable. Preserve
   coverage requirements for surviving code. Retain historical readers and
   benchmark evidence. Report any unverified behavior and block affected
   qualification. No new Go code, including tests.
3. **Prove removal in the actual checkout.** Require zero tracked Go source,
   module files and toolchain pins, and no Go setup or calls in supported
   build, test, CI, documentation generation or packaging paths. Run independent
   Build, Lint, Test and Conformance checks with Go unavailable on Linux and
   macOS. A filtered export alone cannot pass this gate. Record the revision,
   file counts, retired checks and remaining risks in the [transition record](post-rc6-zero-go.md).
   Four-platform installed-package and hosted qualification remain separate
   release gates. Historical release records stay intact.

#### M32: account for engine work

1. In disposable builds, compare create, overwrite, existing and missing
   DELETE, upload-part replacement (including empty), completion and refusal.
   Repeat with 0 and 512 unrelated keys, quotas on and off, with an active
   multipart reservation and after it closes. Count rows visited, metadata
   cloned, bytes hashed by purpose, encoded bytes and finalized entries.
   Separate work under the mutex from work before admission. Keep counters
   out of shipping builds. These are deterministic correctness checks.
2. Ordinary signed PUT already prepares checksums outside the mutex. Trace
   `Content-MD5` through [validation](../../blood/app/s3_request.blood)
   lines 310–325 and [part installation](../../blood/core/multipart.blood)
   176–183. If validation and ETag generation hash the same bytes twice,
   try binding the computed digest to that immutable payload for one upload.
   Require one fewer full pass with the header, no extra pass without it,
   and identical rejection order for invalid digest, wrong upload and full quota.
   Keep the current lock scope. Test changed and empty replacements, reordered
   parts, cancellation, independent uploads and concurrent completion.
3. Compare baseline and candidate v3 snapshots and intents byte for byte with
   fixed identities. Exercise the 10,002-record boundary, 16 GiB scratch peak,
   8 MiB intent limit and a later malformed entry. Preserve the two-pass
   admission check, file ownership, journal-before-fill ordering and every
   sync. Stop on extra unbounded refusal work, stale digest reuse or changed
   outcomes. A multipart improvement cannot explain a single-object workload.

**M32 local result.** Across 82 signed operations per tree, an accepted
UploadPart with Content-MD5 now hashes the immutable payload once for MD5
instead of twice under the same mutex. Headerless parts and ordinary PUT
still hash once. Refusal order was unchanged. Fixed fixtures matched all
130 v3 snapshots and 75 intents including setup. Counts and scope:
`@blob:m32-work` on the transition board. No rate claim.

#### M33: verify the selected offline set

Use a locally created in-scope bucket, two selected keys with trusted digests
and one unselected control. Reuse [prewarm](../guides/run-through.md#prewarm-exact-keys)
with the same explicit data and cache paths as the server. Keep the directories
distinct. Finish prewarm before reopening offline. Assert zero upstream calls
while offline and verify every selected body, size, metadata and digest via
signed GET. Capture the effective policy, cache inventory and actual result
for each key. A successful command alone is insufficient.

Repeat with space for only one object, an expired entry, a substituted body,
a pending delete and a local override. Check the local override survives cache
pressure. Exercise a watched listing racing a fill and a confirmed removal.
Reject stale resurrection, cross-bucket reads and fresh access to an unknown
local bucket. Keep [bucket scope](../adr/0012-run-through-serves-only-its-own-buckets.md)
and read authorization independent. Record cache bytes, object count and
journal growth separately. Report availability at verification time; a durable
pin would need capacity reservation, release and expiry rules.

**M33 local fixture.** At `7db14fdb`, the selected offline reads in
`conformance/bloodapp/blood_cache_expiry_test.go` compare signed full GETs
with trusted digests after prewarm and restart. The companion
`blood_watch_failure_test.go` interleaves a fill and a confirmed removal
with a paginated scan.
Reuse the selection and its observed survivors for M34. This proves
point-in-time availability only. See [research](blood-offline-sync.md)
for limits and `@blob:m33-offline` for coverage.

#### M34: prove restart and conflict behavior

The table records the M34 profile. [M38](#m38-keep-retries-on-the-original-destination)
changes when a replacement may be resent after an interruption.

Use the [durable outbox](../guides/outbox.md) and a scripted upstream that
records conditional requests. Disable client retries for fault cases. Isolate
each row in a fresh store. Save the local version, upstream validator, intent
phase, observed response, send count and both final digests. Reopen twice.

| Case | Required observation |
| --- | --- |
| Write while explicitly offline, then reconnect | Local bytes survive. No new propagation intent or later send for this edit, even with consent on reconnect. |
| Online in scope without consent | Mirror policy refuses; read-through policy keeps the edit local. Neither sends a write. |
| Authorized online PUT, upstream `503`, restart | Observe the local commit warning and pending entry. With consent and scope restored, retry the recorded version under the original condition. Verify remote content and metadata. |
| Same interruption, competing upstream writer before retry | Original condition fails. Preserve the local edit and competing remote bytes. Surface terminal conflict; no unconditional retry. |
| Confirmed absence, known presence or unknown baseline | For create-only, retain atomic `If-None-Match: *` on send and retry. Known presence refuses before commit. Unknown provenance must never authorize a send. Preserve legacy intent conditions. |
| Reply lost after upstream effect | Reconcile the recorded version, content type, metadata and requested checksum. Equal bytes with different metadata cannot confirm success. Never substitute a later local version. |
| Crash around local commit, full disk, damaged journal or revoked authority | Verify the local effect independently. A failed local mutation must never propagate. Preserve uncertain evidence, suppress unsafe sends and expose the recovery action. |

Use [routing](../../blood/app/outbox_intent.blood) lines 40–46 and
[conditional delivery](../../blood/app/outbox_delivery.blood) 55–109.
Check ordered PUT/DELETE on one key and progress on an unrelated key. Preserve
admin checks on manual retry and discard. Stop on any unconsented network
write, lost acknowledged version, guessed success or silent conflict overwrite.
A conditional resend can occur; do not promise exactly-once delivery.

**M34 local evidence.** At `a95e6277`, Linux x86_64 and macOS arm64 passed
the Go-free native gates. The [reconnect checks](../../conformance/native/reconnect.py)
observed zero sends for the offline edit. The authorized edit retained its
original `If-Match` after a 503: 200 on delivery or 412 against a competing
writer. Both copies survived conflict. Lost-reply checks distinguish matching
state from divergent metadata when A and B have different ETags. DELETE
conflict used a scripted 412; file capacity was limited per process.
See transition board `@blob:m34-recovery` for fault controls, limits and review.
No API or sync policy changed. Release qualification remains separate.

#### M35: decide how an offline edit can be published

Give a native caller and a browser caller the same scenario and compare the
three answers in section 5. Use the browser's existing explicit sync, including
a lost manifest reply and a competing writer. Keep each host's persistence,
credentials and transport separate. Record which answers require admin access
or remain unknowable after a restart.

If a caller needs to publish a previously local-only edit, first specify an
**explicit, opt-in action** for one immutable local version and one destination.
Require a trusted remote baseline or confirmed absence, fresh authorization,
[separate consent](../adr/0005-live-write-requires-explicit-consent.md),
bounded retention and a recoverable operation identity. Specify what happens
on stale version, changed target, cancellation, lost reply, expiry and conflict.
Offer a deliberate choice to keep the local edit or reconcile against a fresh
observation. Never convert old local writes into pending uploads on upgrade.
Review the capability, compatibility and migration decision before changing
a route, SDK, journal or default. If existing calls suffice, ship a tested
recipe instead. Reuse the same delivery and recovery logic.

**M35 decision.** At `8fa364ea`, Linux x86_64 and macOS arm64 verified
the [narrow workflows](blood-offline-sync.md). A native PUT is a new save.
Browser sync can also publish a newer edit after recovery. Neither interface
promises “publish only B” or pins the destination across reconfiguration.
A content ETag can miss competing metadata changes. No silent promotion on
reconnect or upgrade. Strict publication requires a separate opt-in capability;
no interface changed. See `@blob:m35-verification` for evidence and limits.

#### M36–M37: qualify embedding and retire Go

1. Choose a real caller and its required operations. Use the [Blood Store](../../blood/core/api.blood)
   lines 13–29 and 119–240 for an in-process Blood caller, or [ABI 1](../../blood/README.md#retained-replies-and-traps)
   for a non-Blood host. Exercise create, guarded overwrite, stale refusal,
   quota exhaustion, missing reply, resolution and reopen. For ABI 1 serialize
   each handle, retrieve short replies before another mutation and verify trap
   cleanup. Record which operations need the configured HTTP adapter. Qualify
   in-process use, network sync and [application adoption](#next-milestone-supported-continuation)
   separately. A fixture alone cannot close W21.
2. Record the required capabilities and any adoption gaps in the
   [consumer inventory](post-rc6-zero-go.md#m28-go-embedding-boundary-at-7c64f0a3).
   The [M37 decision](#m37-remove-go-from-the-working-tree) stands independently
   of this application pilot.

**M36 engineering result.** [Pantry](../../examples/cookbook/pantry/README.md)
at `f81c68fe` persisted Cookbook recipes in-process and generated shopping
lists after reopen on Linux x86_64 and macOS arm64. Both Go-free runs
passed guarded saves, quotas, owner exclusion and lost-reply recovery.
See the [consumer inventory](post-rc6-zero-go.md#m36-pantry-shopping-lists)
and `@blob:m36-verification`. W21 adoption remains open. No public surface,
storage format or default changed.

#### M38: keep retries on the original destination

**Decision for `post-rc6/zero-go`.** In [the native cases](../../conformance/native/recovery_boundaries.py)
at `b94c3aaa`, a lost reply followed by an endpoint change sent B to two
destinations. A retry overwrote a competing metadata edit made after the
initial PUT. This happened after both a lost success reply and a 503. The latter
also happened when A and B had different bytes. The unchanged ETag belonged
to A before and after the competing edit. See `@blob:m38-checkpoint`.

- Bind native intents and recorded upstream conditions to the configured
  destination. A different route must neither receive the write nor supply
  evidence of success. Check automatic and manual recovery, prepared work,
  redirects and return to the original target. Retain local bytes and
  journal evidence. Scope, authorization and consent remain independent.
- Reconcile attempted replacements and deletes by reading the original
  destination. A matching object or confirmed deletion can resolve the
  requested state. Retry transient read failures with backoff. If a content
  ETag is the only protection and the state differs, stop and preserve both
  copies for review. This gives up automatic replacement after some 503s,
  including a failed first attempt that left A untouched. Create-only
  retries retain atomic `If-None-Match: *`. Check same-key ordering,
  unrelated progress, local version guards and offline behavior.
- Version the native journal. Earlier readers must refuse the new format.
  Even an empty queue can retain upstream observations. Never assign those
  to the current target on open. Require an explicit offline operation on
  a stopped, backed-up store to bind a reviewed legacy journal to the
  operator-confirmed original destination. Refuse changed input and rebinding.
  Preserve conditions, prepared and pending work and unresolved outcomes.
  Binding authorizes no delivery. Roll back only from the untouched stopped
  backup with the matching executable.

**Limits.** A configured route cannot identify an account remapped behind
it. A separate HEAD cannot guard against metadata changes during the first
write. Browser hosts still control remote mapping; their project and file
tests characterize the risk. Keep sync paused if the original mapping or
authority is uncertain. The [M35 requirements](blood-offline-sync.md#requirements-for-strict-publication)
for publishing local-only edits remain separate.

**Local acceptance.** `df8d3458` introduced schema 5 and `recovery_held`.
`725286ce` corrected the check for a contradictory active version behind
an older journal's prepared or terminal entries. See the [operator procedure](blood-offline-sync.md#stopped-store-migration)
at `30820669`, updated with `bind-outbox` help at `154f0b8a`. The command
checks the journal backup. The operator must verify the complete stopped
pair. A changed access key ID or bucket filter holds the entire journal;
there is no rebind. Signed upstream requests refuse all 307/308 redirects.

Linux x86_64 and macOS arm64 verified that a changed route received no
recovery requests, restoring the original route reconciled B by HEAD, and
metadata conflicts survived without a second mutation. The pre-M38 reader
refused schema 5 on macOS. Linux passed 280 Blood tests, 95 native controls,
28 shell cases and 14 ABI fixtures. Both platforms checked the CLI against
20 documents at `704fb505`. Two independent reviewers cleared the recovery
and pairing corrections. Evidence: `@blob:m38-linux`, `@blob:m38-darwin`,
`@blob:m38-help` and `@blob:m38-review`. Browser behavior is unchanged.
[Public guide corrections](blood-offline-sync.md#qualification-and-release-notes)
and live provider qualification remain open before release.

#### M39: publish one selected offline revision

**Decision: native create-only publication.** Capture the current local
generation while it is still available. Ordinary receipt recovery cannot
restore its bytes after replacement. A content ETag cannot identify a local
generation or protect remote metadata. Use the [signed extension](../contracts/compat-contract.md#04-policies-and-propagation)
only for a verified absent key, with `If-None-Match: *` on every send.
The operator owns the stable account mapping behind the configured route.
Keep SDKs, browser sync, direct Store and ABI 1 unchanged.

Reserve one payload up to 1 MiB per data/cache pair for at most 24 hours.
Bound metadata and recovery records separately. Reserve one of 64 receipt
slots at selection. Keep results for up to seven days after release.
Refuse excess work before capture. These limits make no throughput
or physical disk-space guarantee.

The reservation ends at expiry. Block new sends and retained-copy reads
then, even if the listener was stopped when the deadline passed. Keep
any data still required to resolve an admitted operation. Reclaim it
under the same ownership rules as dispatch. A possible remote effect
stays uncertain until there is evidence. Neither expiry nor cleanup
promises physical erasure. Keep payloads out of diagnostics and terminal
receipts. The [protected cache profile](../adr/0016-scoped-access-encrypted-cache.md)
requires separate qualification.

Preserve the original data/cache pair and matching executable in a stopped
backup before opting in. Keep ordinary schema-5 stores on schema 5. First
durable selection upgrades the journal to schema 6. Retain that format
after payload release. Older readers must refuse it. Never downgrade in
place. Restore only the verified pre-upgrade pair and reconcile subsequent
work separately. M38 binding still applies to unbound legacy journals.

**Recovery boundary.** Schema 6 binds the store ID and the filesystem
identities of both directories. A file copy to new directories cannot
resume publication, even with only receipts left. Keep the original pair
and export important local revisions while they are readable. A portable
restore with continuing delivery authority requires a separate decision.

On macOS arm64, `d48a8077` refused byte-identical copies of the active and
receipt-only pairs without changing their journals. An offline restore of
the stopped schema-5 backup with `c5809f8e` recovered B. The original
schema-6 pair reopened with C and the receipt for B. The loopback origin
still held B. See `@blob:m39-caller-restore`. At both zero bytes and
1 MiB the signed caller recovered a lost success by observation, kept C
local and preserved competing metadata (`@blob:m39-caller-bounds`).

**Acceptance test.** The application saves B locally while disconnected.
It names that revision in a separate publication request, then saves C
locally before delivery. Close and reopen. Verify B at the destination
and C in the working store, including exact bytes and metadata. Repeat
with a lost success reply and with a competing writer. Inspect the actual
requests. There must be no transmission of C, unconditional retry, fallback
to another destination or automatic publication on reconnect.

Apply the [M35 requirements](blood-offline-sync.md#requirements-for-strict-publication)
and [M38 destination checks](#m38-keep-retries-on-the-original-destination).
Prove the caller can obtain the selection identity through supported calls.
Refuse a stale selection, including identical bytes under a new generation.
After durable selection, a newer local generation must leave the selected
payload intact. A matching receipt for B says nothing about delivery of C.

- Bind the operation to the selected generation, exact key, verified payload,
  metadata, original destination and remote condition. A different meaning
  under the same request ID must conflict. A lookup must never send.
- Verify scope, fresh authorization and separate live-write consent before
  every send. Missing authority, damaged evidence, a changed destination
  or an unsupported condition must stop the operation.
- Check the storage limit, a refused reservation, restart, cancellation,
  expiry and reclamation. Distinguish interruption before dispatch from a
  possible remote effect. Preserve the original edit or a recoverable copy
  on conflict. Missing evidence cannot establish failure.
- Keep ordinary offline writes local. Test existing callers and old readers
  and document recovery and rollback before accepting new persistent state.

**Local acceptance.** `5eb5554d` added selective publication. Use the
[signed workflow](blood-offline-sync.md#signed-application-requests):
save B offline, select it online while current so the origin can confirm
absence, wait for the receipt, then save C locally. Send B explicitly.
The native loopback origin received B once. After a lost success reply,
a complete read recovered a match with unknown authorship. In a separate
race with a competing writer, the caller could retrieve B, the working
store held C and the origin kept the competitor's metadata.

`02c95c1c` charged downloads to the shared server allowance and limited
acknowledgement to HTTP 200. A direct capacity refusal returned 503
without losing the selection. Existing HTTP/TLS checks cover release of
the allowance. An injected 202 left B readable and the effect unknown
after restart. Cancellation before dispatch prevented the write. Once
admitted, the send can finish before cancellation returns.

macOS arm64 at `02c95c1c` and Linux x86_64 at `15a0c180` differed only in
two documentation files. Both passed build, lint, test and conformance:
291 Blood tests (38 cached on macOS), 95 native controls, 28 shell cases
and 14 ABI fixtures each. The previous reader refused active and
receipt-only schema-6 journals. On macOS the [caller example](blood-offline-sync.md#reproduce-the-application-workflow)
and both payload limits passed again at `15a0c180`. Two independent Luna
reviewers cleared the implementation; one also reviewed the corrections.
Evidence: `@blob:m39-darwin`, `@blob:m39-linux`, `@blob:m39-reader`,
`@blob:m39-caller-final`, `@blob:m39-review` and `@blob:m39-correction-review`.

This qualifies the native filesystem listener with a single trusted
application authority and a stable route to a synthetic native origin.
The cache journal can contain unencrypted object data. Existing remote
keys, selection while disconnected, other providers and browser hosts
remain outside this guarantee.

#### M40: check one revision from the application

**Decision.** Support two [signed inquiries](../contracts/compat-contract.md#04-policies-and-propagation)
on the native filesystem run-through listener. A revision alone checks
only the working object. To include the selected copy and delivery
evidence, the caller also supplies the original publication ID and
destination digest. Never choose a publication by key, digest or recency.
M39 already retains the evidence needed for this scope. Add no history
or journal format. At `1426809f` the caller could read B and C separately
but the listener lacked this inquiry (`@blob:m40-characterization`).

**Acceptance test.** A caller saves B offline and keeps its revision.
Select B online, save C locally and reopen offline. Ask about each
revision with the normal application credentials. Repeat after explicit
delivery and after losing a success reply. The inquiry itself must work
without upstream contact, live-write consent or an admin token.

| Evidence to check | Local commit | Readable here now | Delivery |
| --- | --- | --- | --- |
| Current C, never selected | Current committed generation | Verify C in the working store | Unknown |
| B selected before C | Selection proves B had committed | Verify B in the retained copy | No attempt for this operation |
| B after a lost upstream reply | Same selection | B still retained | Possible effect, unknown result |
| B after explicit reconciliation finds a match | Receipt for B | Released; C is current | Observed match, writer unknown |
| B after a confirmed create in a separate run | Receipt for B | Released; C is current | Acknowledged for B only |
| Superseded B with no surviving evidence | Unknown | No verified B in the supported sources | Unknown |

Use the [M39 workflow](#m39-publish-one-selected-offline-revision) as the
control. Repeat with identical bytes and distinct generations. Compare
successful answers against full signed reads and trusted digests. Test a
missing or damaged body, changed destination, conflicting request ID,
cancellation, receipt expiry and refused byte admission. A held or unknown
operation must never turn into an acknowledgement on lookup.

Keep the inquiry bounded and read-only. Verify the snapshot and journal
stay unchanged. Check online and offline upstream request counts, restart
and concurrent replacement. A check describes one observation; it cannot
pin bytes for a later read or establish what the destination holds now.
Keep ordinary S3 behavior, M39 status, the journal and ABI unchanged.

**Local acceptance.** `1eac497f` implemented the signed inquiry.
`f9dbce85` covers replacement during inquiry, identical saves, retained
fallback, damaged files, isolation and cancellation. At `05244ca1`, the
[application example](blood-offline-sync.md#reproduce-the-application-workflow)
and [wire guide](blood-offline-sync.md#m40--check-one-revision-from-the-application)
show how to verify the returned digest and distinguish a lost reply from
an acknowledged create. A separate macOS run cancelled one publication
and acknowledged another for the same generation. After restart the first
still reported `not_attempted`, the second `acknowledged`, and C's delivery
remained `unknown`. The inquiries sent no upstream requests and left the
store files unchanged.

Both Linux x86_64 and macOS arm64 passed build, lint, test and conformance
at `05244ca1`: 292 Blood tests (38 cached on macOS), 95 native controls,
28 shell cases and 14 ABI fixtures per platform. The M39 binary reopened
the original pair with its journal unchanged. Independent Luna review
cleared the implementation. See `@blob:m40-linux`, `@blob:m40-darwin`,
`@blob:m40-reopen`, `@blob:m40-review` and `@blob:m40-application`.

The native run-through listener verifies objects up to 1 MiB and evidence
files up to 2 MiB each. A damaged body can leave commit confirmed and
readability unknown. A 404 for a publication cannot establish failure.
Retry a busy 503 with a fresh signature. The existing `--read-only`
listener refuses this POST. Cache-only copies and other hosts remain
outside the scope. No new persistence format or upstream access is needed.

#### M41: verify selected objects offline

**Application test.** Choose `map.bin` and `legend.bin` in one authorized
bucket without listing it or fetching `notes.bin`. Keep a trusted record
of each expected representation outside the cache. Prepare only those
keys, stop the listener and reopen offline. Show the result for each
selection with ordinary application credentials. Verify the complete
body, length, SHA-256, content type, metadata and supported checksum.
Compare the actual requests with the selection. Offline verification
must issue zero upstream requests.

Repeat with room for only one object. Account for the surviving copy
and the miss even if both online fetches succeeded. Also cover expiry,
damage, changed destination, denied scope, a newer local edit and a
pending delete. Preserve local edits and deletion decisions. A cached
copy cannot establish a local save, remote freshness or delivery.

Start with the [M33 controls](#m33-verify-the-selected-offline-set) and
the [M40 caller](#m40-check-one-revision-from-the-application). Prefer
an executable recipe if the existing public calls suffice. Require a
compatibility decision for any new interface. A successful check gives
no reservation against subsequent eviction. Pinning remains separate.

**Local acceptance.** `59f64bf4` added the controls and `0a69860f`
documents the [signed recipe](blood-offline-sync.md#m41--verify-selected-objects-offline).
Each preparation fetched only `map.bin` and `legend.bin`. Both verified
after restart with two slots. With one slot, only `legend.bin` verified;
`map.bin` returned 404. Expiry left neither readable. Controls rejected
damaged bytes, denied reads and a changed launch configuration, preserved
the local edit and respected a pending delete. Offline checks generated
no upstream traffic. The host controls the launch and must protect the
original directory pair. Matching paths alone cannot prove its identity.

Linux and macOS passed build, lint, test and conformance at `0a69860f`
with independent Luna review. See `@blob:m41-linux`, `@blob:m41-darwin`
and `@blob:m41-review`.

#### M42: synchronize from an embedded Blood application

A standalone application owns its data and cache
directories, chooses when to connect and never starts a local Stow
listener or helper process. Use a synthetic upstream to observe each
request. Exercise the public package from a separate consumer, as in
[M36](post-rc6-zero-go.md#m36-pantry-shopping-lists). Start by testing what
`Store`, `RunthroughRuntime.open` and `handle_stow_http` already allow.
Distinguish direct `Store` calls from signed requests handled in process.
Keep one implementation of authorization, delivery and recovery.

1. Prepare selected keys, close, reopen offline and verify the expected
   bytes. Save a local draft B at a new key. Reopening online must leave
   that draft local and send no mutation.
2. Select B explicitly for a create, save C locally, then send B with
   fresh authority and consent. After restart, verify B upstream, C
   locally and separate commit, readability and delivery evidence.
3. Repeat with a competing create and a lost reply. Preserve both writers'
   work, report uncertainty honestly and never retry blindly. Reject a
   changed destination and missing authorization before mutation.
4. Show who holds the directory locks, limits request and reply bytes,
   controls network access and releases resources on failure. Test a
   second owner and reopen after exit. Preserve the existing journal,
   ABI, local-only defaults and ordinary server behavior.

Require a compatibility decision for any new public API. No background
scheduler, general overwrite, new disk format or provider qualification.

**Local acceptance.** [Fieldbook](../../examples/fieldbook/main.blood)
at `2961f603` uses `Store` for trusted setup and the signed in-process
handler for application operations. [Host responsibilities](blood-offline-sync.md#m42--synchronize-from-an-embedded-blood-application)
at `2ef9eb27` cover both locks, dedicated directories, one request per
invocation and caller-owned buffers. A 4 KiB output limit applies after
buffering. Fieldbook refuses a nonempty ordinary outbox. It provides no
general startup recovery for those intents.

The synthetic origin received B on a successful create. On a competing
create it kept the other writer's bytes and received no PUT. Dropping
the success reply left B's delivery unknown. C remained readable locally
in all three cases. Independently, a native Stow loopback origin verified
the signed requests: two selected reads, two absence checks and one
conditional PUT. After reopening, B was acknowledged, C's delivery was
unknown and neither inquiry contacted the origin (`@blob:m42-native-interop`).

Linux and macOS passed build, lint, test and conformance at `2ef9eb27`.
See `@blob:m42-linux`, `@blob:m42-darwin` and independent Luna review
`@blob:m42-review`. For each of M41 and M42, each platform passed 292
Blood tests (38 cached on macOS), 95 native tests, 28 shell cases and 14
ABI fixtures. Neither milestone changes the runtime, disk format or ABI.
These disposable examples do not qualify external adoption or a provider.

#### M43: retain and recover selected data

Start with one explicit retention request and a bounded
store. Establish what survives eviction and restart, how the caller can
inspect and release a hold, and how insufficient space is reported
without losing previous holds, local edits or pending delivery evidence.
Separate recovery of bytes from permission to resume delivery. Define
the failure and rollback rules before changing persistence. Portable
delivery authority and key management require separate decisions.

**First application profile.** Test a separate, private filesystem Store
for one explicitly retained copy. Verify identity and metadata before
capture and again on read. Require exclusive ownership and release of
the exact retained generation. An old release request must leave an
identical replacement intact. Test lost replies and unreadable data.
A caller-managed copy uses its own logical budget; this profile cannot
reserve physical disk space or pin entries inside the read-through cache.

**Application evidence.** `dcf27622` adds the [Fieldbook retention
example](../../examples/fieldbook/kept.blood). The [reproduction and
rollback guide](blood-offline-sync.md#m43--keep-one-verified-copy-outside-the-cache)
at `b4a81366` covers its third Store, cooperative ownership and one-object,
six-byte logical limit. The same pressure that evicted the cached map
left its verified private copy readable. A second keep was refused until
release. Lost keep replies resolved by save ID and current generation.
After a lost release reply, inspection showed the slot was empty. An old
release could not remove an identical replacement. Damaged bodies, wrong
metadata and a busy Store produced no successful release.

An independent macOS test fetched the fixtures from a native Stow
loopback origin, then stopped that origin and moved both live directories
out of reach. The caller read the map, resolved the original save and
released that generation using only the private Store. After restoring
the original directories, the working snapshot and outbox were byte
identical. C remained current and B remained selected without a send.
See `@blob:m43-native-interop`.

The original cache-pressure control, failed attempts and independent
Luna review are recorded in `@blob:m43-cache-pressure`,
`@blob:m43-first-attempts` and `@blob:m43-review`. Review added checks
for missing and publicly accessible directories. No runtime, API, journal
or format changed. The application can stop using the private Store
without rewriting the live pair. Preserve it separately if its bytes are
still needed. General cache pinning, automatic expiry, physical headroom,
backups and portable delivery authority remain open.

**Local acceptance.** Linux x86_64 and macOS arm64 passed native build,
lint, test, conformance and Fieldbook at `b4a81366` with Blood 0.0.26
and Go absent. Each passed 292 Blood tests (38 cached on macOS),
95 native tests, 28 shell cases and 14 ABI fixtures. See
`@blob:m43-linux-pinned` and `@blob:m43-darwin`. The earlier Linux
cross-build (`@blob:m43-linux`) also ran the example. A first native
job stopped before compilation because the queued snapshot differed
from the requested tree (`@blob:m43-linux-native`). The passing native
job used a detached checkout and verified the exact tree before build.

#### M44: carry the HTTP 507 correction locally

[Blood #12981](https://github.com/anomalyco/blood/issues/12981) tracks
the empty reason phrase. With automatic `Expect: 100-continue`, botocore
can report a closed connection when the server has already refused an
empty PUT at quota. The [original comparison](https://github.com/chester-hill-solutions/stow-s3/issues/239#issuecomment-8197397036)
isolated the phrase. Preserve the refusal and the client's normal request.

**Decision.** Carry the two 507 mappings as a local patch against the
locked Blood 0.0.26 HTTP source. Build a separate opt-in executable.
Keep the patch and its upstream identity under version control. Stage
private inputs, verify the original and patched content, and stop on
drift or an already applied fix. Keep the shared toolchain, dependency
cache, default build and release inputs intact. No maintained fork or
change to the frozen artifacts is required.

**Acceptance.** Compare the ordinary and patched builds with the
[existing probe](../../conformance/native/empty_put.py). Require one
SDK-generated empty PUT per attempt on both ordinary and workspace
listeners. Check success with room, a typed `507 InsufficientStorage`
at quota, absence of the refused key and immediate replacement and
readback on the same client. Check that failed patch preparation cannot
silently produce an unpatched success. Record platform and artifact
identities. Exercise the original path again without the opt-in.

Remove the patch when a supported pin passes the same tests unmodified.
Until then, local use and release qualification remain separate decisions.

**Local acceptance.** At `a29183df`, [the opt-in build](blood-http507.md)
reports `0.5.0-rc.6+local.http507`. With stock boto3 and botocore 1.45.8,
both listeners passed the unchanged quota probe on each of two builds
per host. The ordinary binary was identical before and after on each host
and still reproduced `ConnectionClosedError` on both listeners.

| Host | Patched executable SHA-256 (both builds) | Evidence |
| --- | --- | --- |
| macOS arm64 | `99c7af63b09adf9b476e9117246cf99f8c60f6e528cb4b6178c708d32a0016ca` | `@blob:m44-darwin` |
| Linux x86_64 | `5d2b9214b1b35f306e493a837183118d864575134242c0efb867dc096378ccb1` | `@blob:m44-linux` |

Drift, already-fixed inputs and a no-op patch were refused. Independent
Luna review found no isolation blocker (`@blob:m44-review`). On macOS
the staged files matched the diagnostic patch and the mapping assertions
passed (`@blob:m44-mapping`). The full upstream HTTP suite needs a
dependency outside the lock and was not run. Remove the opt-in output
to roll back. No installed package or default artifact needs restoring.

[HTTP permits an empty reason phrase](https://www.rfc-editor.org/rfc/rfc9112.html#section-4).
[Botocore #3811](https://github.com/boto/botocore/issues/3811) tracks the
parser bug. An isolated equivalent of [PR #3812](https://github.com/boto/botocore/pull/3812)
also recovered the typed 507 (`@blob:boto-3812-507-verified`). Keep stock
clients in the acceptance test. The Blood patch covers existing clients.
No four-platform release qualification follows from these local builds.

**Separate site blocker.** Standalone documentation checks passed.
The site build stopped at `site/index.html:139`: it still includes
`examples/stow-recipes/go/start-small/main.go`, removed at `8f56b0c5`.
The reference predates M44. Keep the website frozen until its examples
can be updated separately. The site test suite did not run.

At `968338c7` all 45 documentation pages had source files. Across
those pages and the homepage, 13 of 14 example inclusions expanded.
The retired Go recipe was the only missing input (`@blob:site-inputs-968338c7`).
The [site claims check](../../scripts/check-site-claims.mjs) still
requires the Go install command. When website changes are authorized,
update that check and its tests with the homepage, agent instructions,
`llms.txt` and launch cards. Preserve versioned release history and
the historical API and adapter references. Verify the site build and
tests without restoring Go sources or publishing unreleased features.

#### M45: qualify Blood 0.0.28 separately

**Decision to test.** Can Stow move from Blood 0.0.26 to
[0.0.28](https://github.com/anomalyco/blood/releases/tag/v0.0.28)
without changing its public behavior or adding dependencies? Start
with disposable exports of `968338c7`. Keep the committed compiler,
workspace, lock, CI setup, release selectors and M44 patch pinned.
The new AWS-LC backends and MCP helpers are separate packages outside
the current dependency graph. Evaluate their adoption separately.

1. Check native compiler archives against the release checksums and
   record the package revisions and graph. Build the stock candidate
   first. Keep failures and identify the smallest reproducible cause.
2. Exercise build, lint, tests, ABI, signed conformance and the Pantry
   and Fieldbook callers on Linux x86_64 and macOS arm64. Retain the
   exact toolchain, platform and source identity for each result.
3. Run the stock boto3 quota check. Verify the committed M44 build
   refuses changed inputs. If the workaround is still needed, check
   whether a separately reviewed patch applies in a disposable export
   and repeat the same SDK checks. Never relax the original guards.

Report what passed, what failed and what remains untested. A toolchain
change needs separate review of the pins and the new evidence. These
checks do not qualify four-platform distribution or lift the RC6 hold.

**Decision: defer adoption.** [M45 findings](blood-v28-qualification.md)
at `4b799f4a` record the inputs, reproduction and artifact hashes. On
both macOS arm64 and Linux x86_64, version edits alone failed to lock.
Qualifying the existing grants by source kept all six packages and
exposed incompatible TLS client and server APIs. The core (85 tests),
95 native controls, 14 ABI fixtures and Pantry passed independently.

Only a disposable integration with the pure Blood TLS provider reached
signed conformance and Fieldbook. It passed those checks, but one of
292 Blood tests could no longer count body opens. Stock HTTP still lost
the quota error on both listeners. With the same TLS integration and
reviewed patch inputs, both returned typed 507 errors to stock boto3.
The patched executable received focused SDK checks only. Discard the
first Linux wrapper's success message after compilation failed. The
final receipts name the actual executable. Independent review confirmed
these limits (`@blob:m45-review`, `@blob:m45-darwin-stock`,
`@blob:m45-darwin-tls`, `@blob:m45-linux`, `@blob:m45-counter`).

Keep 0.0.26 and M44 unchanged. Before revisiting adoption, qualify TLS
provider selection, server handle ownership on failure and shutdown,
and both client and server behavior. The diagnostic provider is unaudited.
No public TLS or production-readiness claim follows from these tests.

#### M46: measure MCP preview body opens independently of descriptor numbers

`MemFs` can reuse a descriptor after close. The old marker calculation
could report minus one after a successful open (`@blob:m46-baseline`).
At `4f2527e7` the [preview test](../../blood/app/mcp_tests.blood) checks
the path of every `Fs.open` during `resources/read` and counts successful
opens. With a four-byte limit, three and four bytes each opened only the
selected body once. Five bytes opened nothing. Exact replies matched
and no observation or token was retained.

**Verified locally.** [Results and controls](blood-v28-qualification.md#m46-follow-up-direct-mcp-preview-opens)
at `f420fdef`: all 292 tests ran and passed on macOS arm64 and Linux
x86_64 with both Blood 0.0.26 and disposable 0.0.28 exports. All four
runs detected duplicate opens at each permitted size, an oversized
open and an open of the wrong body. The restored preview test passed
each time (`@blob:m46-darwin`, `@blob:m46-linux`). Luna independently
reviewed the test and found no blocker (`@blob:m46-review`). Only tests
and documentation changed. Keep 0.0.26 pinned pending TLS qualification.

#### M47: qualify TLS client and server migration

**Decision to test.** Can the [M45 adaptation](blood-v28-qualification.md#scope-of-the-disposable-tls-and-http-checks)
preserve the current client and server behavior on Blood 0.0.28? The
standing Engineering Manager owns the disposable builds, Luna review
and technical findings. The Chief of Staff owns the adoption decision.
Use `b7bd7ff0` as the baseline on macOS arm64 and Linux x86_64. Keep
0.0.26 pinned and the existing dependency graph intact.

1. Compare trusted loopback transfers and exact bytes, untrusted
   certificate refusal and hostname mismatch on the relevant client
   paths, including Fieldbook. Exercise the server with a real TLS peer.
2. Account for server handle ownership at validation, startup failure,
   handoff, repeated connections and shutdown. Distinguish observed
   cleanup from ownership inferred from source. Record any gap.
3. Keep build, lint, tests and signed conformance results separate.
   Include ABI, Pantry and Fieldbook. Identify which exact binaries
   received the stock boto3 controls with and without the M44 correction.

Report the migration changes, failures and remaining limits by platform.
Leave unsupported cases open. The upstream warning about `tls.Unaudited`
still applies after a successful loopback test. Provider adoption, a
toolchain upgrade and release qualification each need a separate decision.

**Decision: keep 0.0.26.** The [M47 comparison](blood-v28-qualification.md#m47-tls-migration-qualification)
at `329ee5fc` found the same explicit warning against production use
of the pure Blood TLS provider on both versions. The diagnostic 0.0.28
adaptation passed the tested functional cases. Neither the pin nor the
provider changed. On both hosts and versions, build, lint with advice,
292 Blood tests, 95 native controls, 14 ABI fixtures, signed conformance,
Pantry and Fieldbook passed. Stock HTTP still lost the quota refusal.
The guarded binaries passed the separate 507 checks on both listeners.

Controlled trust roots and a diagnostic HTTPS Fieldbook client exercised
trusted transfers and rejection of untrusted issuers and wrong hostnames.
The shipped example still accepts only loopback HTTP. Server checks
covered invalid startup, signed transfers, shutdown and port reuse.
System trust discovery and internal slot reclamation remain unverified.
Forced pool failure on the adapted build balanced provider calls but
exposed a premature readiness message. See M49. Evidence: `@blob:m47-darwin`,
`@blob:m47-linux`, `@blob:m47-linux-extra`, `@blob:m47-adaptation`
and `@blob:m47-final-review`.

#### M48: verify a Fieldbook read and identify its source

A caller needs the trusted map or legend offline. The map can be absent
from the cache while the application's private copy remains usable.
Give the caller one way to read the catalog entry and identify which
source supplied its verified bytes. Keep [M43](#m43-retain-and-recover-selected-data)
exact-generation reads, resolution and release strict even when a
replacement has identical bytes.

- Reuse Fieldbook's ordinary signed offline GET and private Store checks.
  Verify the full representation against the independent catalog. Keep
  the existing route, ownership, lock order and logical limits.
- [M41](#m41-verify-selected-objects-offline) showed a pending deletion
  can produce a 404. A 404 alone cannot authorize fallback. If an
  ordinary miss is indistinguishable from a hidden object or failure,
  require explicit source selection. Never report a private recovery
  as a current working read. Preserve local overrides and refusals.
- Test cache availability, eviction and restart, retained recovery,
  damage, contention, wrong selection and release. Prove no upstream
  traffic, no refill from retained bytes and no change to working C
  or pending B. Run the existing Fieldbook controls with Blood 0.0.26
  on macOS and Linux. Record the observed failure boundaries.

The standing Engineering Manager and Luna own the example, guide and
verification. This scope adds no engine API, cache pin, automatic sync
or delivery claim. The website repair remains parked under M44.

**Verified locally.** [Fieldbook catalog reads](blood-offline-sync.md#m48--read-a-catalog-fixture-from-one-explicit-source)
at `3f634a11` and guide `26c8b1db` require `cache` or `retained`.
Eviction and pending deletion produce the same `404 NoSuchKey`. Never
switch sources on that response. The explicit private read after cache
eviction returned the verified map and left the next cache read a miss.
Catalog reads require the original live pair. M43 exact-generation
recovery is still available independently of that pair.

Both native hosts passed the Fieldbook scenarios, focused check and
lint with Blood 0.0.26. The checks found no upstream calls or changes
to the fixture tree during catalog reads. Local overrides, pending
deletion, contention, damage and wrong destinations prevented reads.
The working draft and selected publication survived. The additional
whole-workspace check in the staged example reported 65 imported-app
refusals, reproduced unchanged on the pre-M48 macOS baseline. See
`@blob:m48-darwin`, `@blob:m48-linux` and `@blob:m48-review`.

#### M49: report readiness after worker startup

Reproduce M47's early announcement on pinned Blood 0.0.26. A launcher
must not receive credentials or a success record if a required worker
pool or shard TLS configuration fails during startup. Account for both
ordinary and workspace listeners and identify which paths share startup.

Preserve the descriptor and legacy formats. Verify a single successful
announcement and signed requests, failure on a later shard, broken
readiness output, shutdown and port reuse. Require cleanup on partial
startup and no serving before startup succeeds. Keep the current
admission limits, protocol, bind fallback and parent supervision.
The Engineering Manager and Luna own native changes and verification.
Review any wider lifecycle or lock changes before implementation.

**Verified locally.** At `26c8b1db`, forced pool refusal exposed credentials
before exit 1 in all six combinations of plain, TLS and workspace listeners
with stdout and `--ready-fd`. Both macOS arm64 and Linux x86_64 reproduced
it (`@blob:m49-pinned-before`, `@blob:m49-linux-before`).

`d7f84170` prepares every bound shard's worker pool and any TLS identity
before writing the readiness record. A queued shutdown cancels the handoff.
Reactors and retries start only after the write succeeds. The
[manual startup checks](blood-release-acceptance.md#native-launcher-readiness-m49)
at `87e95d64` cover partial failure, shutdown, broken output, disposal,
signed reads and port reuse. A closed pipe can still terminate the process
with SIGPIPE. Partial writes cannot be retracted. Readiness confirms
preparation; use a health check to establish responsiveness.

Both hosts passed all six startup cases, build, lint, 292 Blood tests,
95 native controls, 14 ABI fixtures and signed conformance with Blood
0.0.26 (`@blob:m49-final`, `@blob:m49-linux`). On macOS all six caught
deliberately premature output and served signed reads after forced
single-shard fallback (`@blob:m49-negative`, `@blob:m49-fallback`).
Luna review prompted the shutdown check and found no remaining blocker
(`@blob:m49-review`). Cleanup checks cover disposal calls and port reuse.
Allocator internals and other listener lifecycles were outside this test.

#### M50: check required objects together

Before disconnecting, Fieldbook needs both the map and its legend.
Start at `8781cf37`. Reuse the [M48 source choice](#m48-verify-a-fieldbook-read-and-identify-its-source)
and trusted catalog. Report the requested source and verification
outcome for each entry in one machine-readable result. Return success
only when every required representation verifies under the same period
of cooperative ownership. Refuse an incomplete or invalid selection.

Show both cache hits, a partial result after eviction and success with
the retained map and cached legend after restart. Check contention,
bad data or metadata, changed routing, local overrides and pending
deletion. A failed read alone cannot explain why bytes are missing.
Do not fall back to another source. Check that no origin requests,
refills, journal changes or mutations of working C or selected B occur.
A positive answer covers this check only. It cannot reserve the data,
prove freshness or establish local commitment or delivery.

**Verified locally.** The [M50 check](blood-offline-sync.md#m50--check-the-map-and-legend-together)
at `edff99d0` and guide `6ee0fc2c` cover the fixed map and legend
catalog. Both cached objects verified together. After eviction, the
cache-only report returned `ready: false` with `http_404` for the map
and `verified` for the legend. Requesting the retained map with the
cached legend succeeded after restart. Rechecking the cache alone still
failed. Both entries are `unchecked` on a failed shared precondition.

The Fieldbook suite and focused check and lint passed on macOS arm64 and
Linux x86_64. A separate control confirmed all three locks were held
between the two reads. Tests covered authorization refusal, an injected
503, damage, mismatched metadata, invalid selections and local overrides.
The checks left the tree, working C and pending B unchanged and made no
origin requests. See `@blob:m50-baseline`, `@blob:m50-darwin`,
`@blob:m50-linux`, `@blob:m50-locks` and `@blob:m50-review`.

#### M51: protect selected copies within a budget

Use M43's private Store and M50's readiness result to keep both required
objects available across cache pressure and restart. Preserve the original
one-object profile. Bound total logical bytes and item count independently.
Require explicit capture and release, per-object receipts and verification
of the exact generation before release. Verify both orders of selection,
a full budget, interrupted capture, a lost reply, an identical replacement
and a stale release. An incomplete set must stay visibly incomplete.
Never evict another retained copy to finish a request. Document how to
recover each item without claiming an atomic set or physical disk reserve.

**Verified locally.** The [budgeted Fieldbook profile](blood-offline-sync.md#m51--keep-both-copies-within-a-budget)
at `46a7bcf7` and guide `cf0589dd` use the private Store's sole bucket
to identify the chosen limits. The default remains one item and six
bytes. With `--keep-budget 2 9`, either capture order gave two verified
copies after restart and cache pressure. `2 8` and `1 9` each refused
the second copy with `Full` and preserved the first copy and its receipt.

Stopping between captures produced an incomplete report. The original
save ID resolved a lost reply after commit. Releasing one generation
preserved its sibling, and the old release failed after an identical
replacement. No retention operation contacted the origin or changed
working C or selected B. The Fieldbook suite and focused check and lint
passed on both native hosts. See `@blob:m51-baseline`, `@blob:m51-darwin`,
`@blob:m51-linux` and `@blob:m51-review`. These tests do not simulate
a crash inside a write. Receipts and filesystem overhead are outside
the object budget.

#### M52: explain synchronization offline

Use the caller's known key, revisions, operation ID and destination.
Reuse the signed M39 and M40 inquiries. Show current local C alongside
the selected B after restart. Keep commitment, readability, publication
state and delivery evidence distinct. Check selection, conflict, uncertain
delivery, matching bytes of unknown authorship and acknowledgement. Treat
missing, expired, inaccessible or mismatched evidence conservatively.
No origin request, dispatch or silent reconciliation is allowed. State
what the application cannot infer about ordinary outbox work or other keys.

**Verified locally.** The [offline synchronization report](blood-offline-sync.md#m52--inspect-synchronization-offline)
at `2b47a554` and guide `0570ebfc` use the recorded draft key, two
revision IDs, operation ID and destination. The selected revision B
reported `not_attempted` before dispatch and on a competing create
observed before PUT. A lost upstream reply yielded `uncertain` and
`unknown`. A separate authorized observation matched B with one GET
and no second PUT. A direct PUT 200 gave `acknowledged`. None of those
results established delivery of working C.

The inquiry runs under both cooperative locks. A read-only guard blocks
M39's attempted expiry cleanup. On a live receipt after capture expiry,
M40 preserved known commitment and effect even though the operation
state became unknown. A forgotten receipt left no such evidence. The
Fieldbook suite and focused check and lint passed on both native hosts,
including unchanged files and zero origin calls during inquiries.
Disposable probes exercised expiry and malformed replies. See
`@blob:m52-baseline`, `@blob:m52-darwin`, `@blob:m52-linux` and
`@blob:m52-review`.

#### M53: recover interrupted work deliberately

Reopen after losing a caller reply or an upstream reply. Inspect before
acting. Preserve current C, retained B and any competing upstream object.
Show the effect of a deliberate recovery decision, including a lost PUT
reply followed by a verified match without a second write. Prove that
reopening alone cannot send an edit. Require the original destination,
a fresh authorization and explicit consent for any synthetic online action.
Exercise refusal on uncertain identity and damaged evidence. State the
limits of cancellation, expiry and rollback.

The standing Engineering Manager owns Fieldbook, the guide, verification
on macOS arm64 and Linux x86_64 with Blood 0.0.26, and independent Luna
review. The Chief of Staff records each acceptance and resolves scope
changes. Use verified local application behavior first. Review any new
engine interface or persistent format separately. These milestones do
not authorize external adoption, real provider writes, publication,
performance runs or website changes.

**Verified locally.** The [recovery workflow](blood-offline-sync.md#m53--recover-a-selected-draft-after-a-lost-reply)
at `e6d5b26f` and guide `80b057f2` distinguishes lost application output
from a lost upstream reply. After a lost selection reply, the original
operation identified B. After a lost caller acknowledgement, inspection
found the recorded success without sending again. After an upstream
success with no reply, a separately authorized recovery matched B
with one GET and no second PUT. The writer remains unknown.

The offline read verified B during conflict without changing C. An
intervening create won the conditional PUT and remained intact. Recovery
requires the original key, generations, digest, operation and destination.
A send also requires the inspected state, fresh signature and explicit
permission to create if absent. It cannot undo a remote effect.

The full Fieldbook suite and focused check and lint passed on macOS arm64
and Linux x86_64. Eleven disposable fault probes per host covered expiry,
authority, representation, throttling and receipt failures. Both locks
remained held through the recovery GET and conditional PUT. See
`@blob:m53-baseline`, `@blob:m53-darwin`, `@blob:m53-linux` and
`@blob:m53-review`. These results cover lost replies and cooperative
owners. They do not cover failure inside a durable write.

#### M54: accept caller-defined collections

Start at `060a4629`. Fieldbook verifies the map and legend, but an
application cannot substitute a recipe or image without editing the
program. Let the caller specify a bounded nonempty selection, trusted
lengths, SHA-256 digests, types, full user metadata and explicit sources.
Accept independent object and byte budgets. Define supported keys,
limits and refusal behavior. Reject duplicate or ambiguous selections
before writes. Keep the original profiles usable.

Exercise at least three tracked Cookbook Markdown files and a binary
case. Check all requested entries under cooperative ownership, report
each outcome and fail the aggregate if any cannot be verified. Prove
capture, inspection, exact read and release, eviction and restart,
independent capacity failures, lost replies and stale release after
an identical replacement. Refuse damaged or mismatched evidence,
contention, changed routes, local overrides and pending deletions.
Preserve working edits and publication evidence. Offline operations
must make no origin requests. Keep the example independent of the
future engine interface until the call sites establish what is needed.

**Verified locally.** At `23360167` and [guide](../../examples/fieldbook/README.md)
`3d2b33c1`, Fieldbook accepted three tracked recipes and a new binary
key with independent metadata (3,247 bytes). It verified every selected
item in one ownership interval, including mixed cache and retained reads
after eviction and restart. The normal commands require prepared stores.
Only the synthetic build can fetch a new key. Luna caught a response
buffering issue there; a one-byte excess now fails before cache admission.

The caller selects 1–8 keys totalling at most 4,096 bytes. Private
retention counts current objects and logical bytes. Capture commits one
object at a time. Both one-short budgets preserved prior captures. Lost
replies, stale release after identical replacement, invalid selections,
changed routes, contention, damage and pending work passed their controls.
Offline checks left the origin silent, C current and B selected.

The standalone build, full Fieldbook suite and focused check and lint
passed on macOS arm64 and Linux x86_64 with Blood 0.0.26. Both hosts
matched on 41 results and 21 input hashes. See `@blob:m54-baseline`,
`@blob:m54-darwin`, `@blob:m54-linux` and `@blob:m54-review`. Original
profiles remain usable. This example adds no engine interface or format.

#### M55: expose reusable Blood operations

Review the M54 call sites against [ADR 0003](../adr/0003-embedded-runtime.md).
Move shared verification and retention logic to its narrowest existing
owner. Expose typed operations for readiness, retention, synchronization
evidence and deliberate recovery. Keep catalog inputs, commands, display
and product policy with the caller. Preserve the distinction between
direct Store access and signed publication authority. An offline caller
must not acquire a network dependency or permission to send.

Prove the public boundary from a separate consumer. Exercise invalid
inputs, quota refusal, ownership, stale generations and unknown outcomes.
Keep ABI 1, the durable formats, existing grants and toolchain intact.
Review the interface before expanding it. Replace superseded example
logic when the shared implementation lands.

**Interface review.** Fieldbook supplies independently trusted object
attributes and signed offline GET replies. Pantry saves `text/markdown`
through `Store.put_object` without a stored SHA-256 header and reads
a specific local edition. Both need a complete body checked against
independent expectations. Pantry also needs to reject a superseded
generation even when the replacement has identical bytes.

- Put representation checks, aggregate readiness and bounded private
  retention in `stow_core`. Use the existing Store, quota projections,
  save request receipts and owned reads. Recompute the digest over the
  full body. Keep the required wire checksum check on Fieldbook's path.
  A trusted local file can have an independent digest without a stored
  checksum header. Do not infer the expected digest from the bytes being
  checked. Validate typed inputs even when no CLI parser ran.
- Keep HTTP response handling and signed operation evidence in `stow_app`.
  Require the caller's actual identities and expectations. Treat missing
  or contradictory replies conservatively. Read-only inquiry, recovery
  of retained bytes and permission to send are separate decisions.
  No credentials, endpoint, draft content or automatic retry belong in
  the shared interface.
- Leave selection syntax, presentation, trusted catalog custody and
  offline policy with the application. Document who owns each lock and
  buffer. Do not split verification and deletion across ownership periods.
  Preserve the interpretation of existing retained profiles. Test a
  core-only consumer without granting HTTP or network capabilities.

**Verified locally.** Implementation `907bdf92` and [embedding guide](../../blood/README.md#typed-offline-operations-blood-0026)
`d7e0d5a0` expose `read_edition`, `offline_readiness`, `retain`,
`resolve_retained` and `release_retained` on Store. The separate
[core caller](../../examples/fieldbook/local.blood) reopened headerless
Markdown and rejected a bad digest, incorrect checksum policy and
superseded generation after an identical replacement. Readiness accepts
1–64 distinct editions, up to 1 MiB each and 8 MiB total.

Fieldbook now uses `verified_cache_get` and `observe_revisions`. Partial
evidence survives a failed working inquiry, while recovery requires a
complete observation. The caller must pair each request with the direct
authenticated handler result, hold the locks, and authorize any send.
The helpers cannot authenticate arbitrary replies or dispatch requests.

On macOS arm64 and Linux x86_64, Blood 0.0.26 passed independent Build,
Lint, Test and Conformance, 298 Blood tests, 95 native controls, 28
synthetic provider cases, 14 built and 15 private ABI fixtures, 220
signed cases, Fieldbook and Pantry. Luna cleared both API boundaries.
The 20 existing lint advisories remained. A separate whole-workspace
check of staged Fieldbook still reports 65 imported service wiring
refusals, identical to the Darwin baseline. Focused checks passed.
ABI 1, grants, durable formats and the package lock are unchanged.
See `@blob:m55-baseline`, `@blob:m55-staged`, `@blob:m55-darwin`,
`@blob:m55-linux` and `@blob:m55-review`.

#### M56: use offline collections in Pantry

Build on the [Pantry shopping list](../../examples/cookbook/pantry/README.md)
and existing Cookbook Markdown. Select a meal, verify the chosen editions,
work offline, make a guarded edit and reopen before shopping. Compare
the resulting checklist with the intended recipe editions. Exercise
stale edits, missing or damaged recipe data and a lost save reply.
Preserve the existing local commands, receipt semantics and network-free
package. This in-repository consumer does not close W21 or W22.

**Verified locally.** Pantry `ad5344ef` and [walkthrough](../../examples/cookbook/pantry/README.md#shop-specific-editions-offline)
`6ef25d0e` use the public core API without a network grant. `plan`
pairs committed generations with lengths and digests from trusted
source files. The caller protects the unsigned JSON outside the Store.
`ready` checks the chosen editions. `shop-plan` verifies again under
the cooperative lock before returning the ordered checklist.

Both hosts resolved a lost guarded pasta edit reply, refused the stale
plan and produced the same 19 items for pasta and cookies after removing
the input copies. Invalid selections, contention, damaged or missing
recipes and identical replacements produced no checklist. A historical
receipt remains evidence of commitment only. Accept output on exit zero.

On macOS arm64 and Linux x86_64, the walkthrough, Pantry suite, staged
check and lint, 90 core tests, Fieldbook and six launcher paths passed.
Luna independently reviewed the change. See `@blob:m56-baseline`,
`@blob:m56-darwin`, `@blob:m56-linux` and `@blob:m56-review`.
This covered lost output after a save. M57 tests failure during a save.

#### M57: qualify interrupted writes and restart

Reuse the Pantry process-loss test and native publication, outbox and
editor controls. Distinguish termination during a write from interruption
between commands and from lost output after commitment. Exercise bounded
space and write failures with isolated faults. Never exhaust a host
volume. Distinguish injected errors from actual filesystem observations.
Reopen, verify bytes and generations, resolve receipts and show that
no acknowledged save was lost, no replacement was deleted and no
uncertain work dispatched automatically. Preserve failed evidence.
Review any change to persistence or locking separately.

The standing Engineering Manager owns implementation, Luna review,
integration and native verification. The Chief of Staff reviews each
milestone before the next starts. Include Fieldbook and M49 launcher
regressions in repeatable local checks without coupling the independent
Build, Lint, Test and Conformance gates. Use Blood 0.0.26 on macOS arm64
and Linux x86_64. Keep release selectors, hosted runs, public website
and provider operations outside this work.

**Verified locally.** Tests `5f6acac6` and [local gate](blood-durable-publication.md#local-interrupted-write-and-restart-checks)
`583cda53` passed on macOS arm64 and Linux x86_64. Run `make test-restart`
to repeat the Pantry, Fieldbook, native loopback, editor and launcher checks.

- Killing a disposable Pantry writer before snapshot replacement left the
  original generation intact. The edit had no receipt and resolved as
  `unknown`. After replacement, before body installation, reopening with
  the ordinary executable completed the exact attempted generation and
  resolved `committed`. Changed and identical bytes passed two reopens.
  A substituted file with identical bytes blocked recovery twice; the
  file and pending evidence survived.
- The public Store passed modeled power cuts and 384 simulated space,
  short-write and I/O trials. Acknowledged saves survived. The editor
  exercised seven process-loss boundaries with child-only file limits.
  Process termination leaves the kernel running. Physical power loss
  and device caches remain unqualified.
- Fieldbook preserved working C and retained B through offline restarts
  after an uncertain send. Stale or missing consent produced no origin
  requests. Unknown status never authorizes a retry.

Independent Build, Lint, Test and Conformance passed on Blood 0.0.26,
including 300 Blood tests, 95 native controls, 28 synthetic provider
checks and 14 built ABI fixtures. Both hosts also passed 15 private ABI
fixtures, 220 signed cases and all six launcher paths. The 20 existing
lint advisories remained. Luna review closed with no outstanding findings.
Production persistence, locks and grants are unchanged. See
`@blob:m57-baseline`, `@blob:m57-attempts`, `@blob:m57-controls`,
`@blob:m57-darwin`, `@blob:m57-linux` and `@blob:m57-review`.

#### M59: refuse unsupported versioned deletes

The incoming assessment exercised frozen RC6 `fe9af036`. Start with
`f23c2fda` on the Blood branch. The authenticated request decoder calls
`delete_request` before dispatch. The shared XML parser records `Key`
but drops `VersionId`, allowing deletion of the current object. Refuse
the whole request with `400 InvalidArgument` as for a single versioned
DELETE. Check a normal key on either side of a versioned entry, Quiet,
empty selectors and namespaces. Preserve valid unversioned requests,
checksum checks, authorization and existing conditional refusals.

Use disposable memory and filesystem stores, actual workspace files
and a loopback mirror. Verify bytes and generations after reopen, the
workspace index, cache and journal, and zero upstream requests. Review
the baseline and fix before moving to M60. Keep the frozen artifacts,
main, release, publication, provider and budget holds in place.

**Verified locally.** At `f23c2fda` a signed mixed batch returned 200
and removed both keys on memory and filesystem stores. A single
versioned delete returned 400. The shared XML repair `548f755e` records
the presence of `Object/VersionId` and rejects the whole parsed batch
before dispatch. It adds no versioning support. The frozen artifacts
and the remote branch at `f23c2fda` still have the defect.

[Signed regression checks](../../conformance/native/delete_batch.py)
`0f0cc09c`, corrected at `f336f05e`, passed in both binaries on memory,
filesystem, workspace and mirror. The ordinary binary prepared the cache
because the plain one lacks an outbound HTTP client. Mixed order, Quiet,
namespaces, empty selectors, persisted files, index, local revision,
cache, journal identity and origin silence passed. Ordinary deletes
still succeeded. Both native hosts passed independent Build, Lint,
Test and Conformance with 301 Blood tests and 220 signed corpus cases.
Luna cleared the fix and fixture. See `@blob:m59-baseline`, `@blob:m59-red`,
`@blob:m59-mirror-setup`, `@blob:m59-darwin-attempt`, `@blob:m59-linux-attempt`,
`@blob:m59-fixture`, `@blob:m59-darwin`, `@blob:m59-linux` and `@blob:m59-review`.

#### M60: separate local and remote validators

The RC6 create-only mirror finding is already covered by `c6f96b79`
and `c796cd68`. [The existing control](../../conformance/native/readback.py)
passed on both hosts at M57 (`@blob:m57-darwin`, `@blob:m57-linux`).
It covers occupied cold and warm keys, absence, concurrent creation and
restart. Keep its exact upstream `If-None-Match: *` assertions. Unknown
baselines and previously prepared intents retain their documented limits.

Exercise the inverse independently. A native PUT checks `If-Match`
against the current local object. A read-through cache hit supplies no
local working generation. Require `412 PreconditionFailed` for a remote-only
key even with its exact ETag. Check no local commit, outstanding delivery,
cache loss or upstream mutation across reopen. Demonstrate a matching
local edit and a stale one, with the mirror separately guarding delivery
using the recorded upstream condition. Never infer write authority from
a cached read. Document the boundary in the technical guide.

**Verified locally.** At `0e39aca8`, a signed GET returned upstream A
and its exact ETag. A mirrored PUT with that ETag and no local working
object returned 412. The working store stayed unchanged, the origin
received no requests during refusal and the cache returned A and its
ETag offline after reopen. No prepared or pending work remained.
The journal can change as the mirror prepares and clears an intent.
With local B current, its validator passed and the upstream PUT used
the original validator for A. After C replaced B, the old validator
failed. See the [workflow](blood-offline-sync.md#workflows-available-today).

Only tests and documentation changed. Both hosts passed independent
native gates, 301 Blood tests, 95 native controls and 220 signed cases.
Luna cleared the regression. See `@blob:m60-baseline`, `@blob:m60-journal`,
`@blob:m60-controls`, `@blob:m60-darwin`, `@blob:m60-linux` and
`@blob:m60-review`.

#### M61: close silent protocol gaps

Add shared signed cases and relevant workspace and cache checks before
changing behavior. Use seven bytes, a satisfiable `bytes=1-2` HEAD and
an unsatisfiable `bytes=50-60` HEAD. Require correct lengths, status and
empty response bodies, preserving read preconditions. Distinguish an
explicit `MaxKeys=0` from an omitted limit for both list versions,
including common prefixes. Do not silently accept unsupported tagging
on PUT, or ignore response overrides on reads. Support the requested
semantics or return an explicit error before side effects. Retain ordinary
requests, including existing range and listing behavior. Record exact
case counts and expected refusals. The assessment's selected diagnostic
sets do not establish general compatibility or a ranking.

**Verified locally.** The six new [signed cases](../../conformance/corpus/native.json)
at `7f9ae464` failed against `e7f00f8d`. Implementation `9fa8dbc8` and
[branch contract](../../conformance/CONFORMANCE.md#post-rc6-native-branch)
`8ef87d09` passed them. A seven-byte object now returns a bodyless 206
with length two for the selected range and 416 for the unsatisfiable
range. A cold ranged HEAD uses only origin metadata. Both list versions
honor explicit zero while preserving the core default. Unsupported tags
and response overrides now return 501 before dispatch.

Both hosts passed independent native gates with 302 Blood tests, 95
native controls and 244 signed cases. The single-archive requirement
remains 55 cases. On Darwin a workspace download returned 503; the
focused check passed on baseline and candidate. A later write failed
at 181 MiB free. The cause was unconfirmed. After cleanup, the team
verified all 1,807 exported files and completed qualification. Luna
cleared the change. See `@blob:m61-baseline`, `@blob:m61-comparison`,
`@blob:m61-darwin`, `@blob:m61-linux` and `@blob:m61-review` for the
failed attempts and final evidence.

#### M62: preview and exclude checkpoint inputs

Keep v1 file-only capture and v2 portable capture distinct. Retain the
existing archive preview. Provide a bounded pre-capture view of included
and excluded inputs, limits and profile omissions using the same scan,
authorization and ownership rules as capture. Publish no checkpoint or
receipt during preview. State that empty directories are omitted, and
show the difference for extra buckets, object metadata and working
directory. Do not infer exclusions from Git ignore rules.

Use explicit workspace-relative exclusions with deterministic identity.
Skip excluded subtrees before descent. Never follow symlinks; refuse
remaining symlinks. Test a dependency tree containing `.bin` symlinks
and an ignored file. Prevent excluded bytes from returning via portable
object mappings. Preserve built-in sensitive and private exclusions,
receipt compatibility for existing options, and request conflicts when
selection changes. Review selection semantics before implementation.
Keep archive formats, quotas and durability fences intact.

**Selection review.** Use a preview option on `workspace checkpoint`.
Keep `workspace preview --archive` unchanged. Share discovery and
admission with capture. Hold the same locks and stop before staging,
publishing or reserving a receipt. Reject preview combined with a
request key or resolution. A preview is an observation; capture must
scan again. Bound the output and never present a partial list as complete.

Use a bounded set of literal relative paths. Match exact components and
their descendants, so excluding `build` leaves `builder` alone. Apply
that rule to workspace files and corresponding primary-bucket keys,
including escaped representations. Other buckets are separate namespaces;
show them in portable preview. Reject ambiguous paths and refuse symlinks
outside excluded subtrees. Keep ordinary listings and quota scans complete.
Sort the selections for the options digest, preserve old digests when
none are supplied, and resolve existing requests without a fresh scan.
Keep MCP's existing scope and the no-exclusion defaults.

**Verified locally.** Native change `672921d1` and [selection controls](../../conformance/native/checkpoint_selection.py)
at `d4287901` passed on macOS arm64 and Linux x86_64. The [native contract](../../conformance/CONFORMANCE.md#workspace-checkpoint-selection-native-development-contract)
covers `--preview` and repeated `--exclude PATH`. Preview may create
locks but publishes no checkpoint or receipt. It reports full counts
and flags truncated inventories. Portable capture refuses to exclude
the working directory. After adoption, the excluded primary object
was absent, the same key in another bucket retained its metadata,
and an ignored file still travelled. Reordering exclusions resolved
the original receipt; changing the set conflicted. The historical
portable options digest stayed unchanged.

Both hosts passed the native gates, 303 Blood tests, 95 native controls,
14 built and 15 private ABI fixtures, and 244 signed cases. On macOS,
the first mirror test observed an extra create-only PUT. Its timing
relative to restart remains unknown. The unchanged suite passed on
the verified binaries. Keep both traces for any recurrence. Luna
cleared selection after the unfiltered fixture was corrected.
See `@blob:m62-review`, `@blob:m62-mac`, `@blob:m62-darwin-resume`
and `@blob:m62-linux`.

#### M63: exercise portable requests from both clients

Extend the existing TypeScript and Python checkpoint wrappers to cover
portable capture, request key, resolution and timeout. Carry supported
selection options consistently. Use the native executable on synthetic
local workspaces. Verify uncertain output followed by explicit resolve,
missing receipts, conflicting options and timeout behavior. Resolution
must never create a new checkpoint. Check handoff after the sender is
gone, binary and Unicode files, modes, metadata, additional buckets and
working directory. Retain refusal of wrong digests and truncated archives
and regression checks for MCP stale saves and restart receipts. Keep
unkeyed callers working. No package publication or pin changes.

**Verified locally.** TypeScript `62448aec`, shared controls `5ac67ac6`,
the native timeout validation adjustment `05aebaec` and Python `e07281b7`
passed on macOS arm64 and Linux x86_64. The existing `checkpointWorkspace`
and `checkpoint_workspace` calls now support portable capture, preview,
literal exclusions, request keys, resolution and native deadlines. See
[client usage](../../conformance/CONFORMANCE.md#client-checkpoint-controls)
and the [shared scenario](../../conformance/native/client_checkpoints.py).

Both clients made one capture call when the successful reply was lost.
Explicit resolution returned the original receipt without scanning changed
inputs. Missing receipts returned `not_found`. Conflicts, invalid durations
and deadline expiry produced no checkpoint. After removing the sender,
adoption preserved the binary file, Unicode name, mode, extra bucket,
metadata and working directory. Wrong digests and truncated archives
failed. MCP refused a stale save and recovered the prior receipt on restart.

Luna cleared the changes. Both hosts passed 170 Python tests, 303 Blood
tests, 95 native controls, 14 built and 15 private ABI fixtures and 244
signed cases. The extra M62 retry did not recur. macOS passed 558 Node
tests together. On Linux the combined run timed out after test 291 for
an unknown reason. Per-file runs on Node 22 passed 488 and skipped 70
JSPI tests. On Node 24 the four affected files passed all 248 tests,
covering those skips. Six existing TypeScript lint warnings remain.
See `@blob:m63-mac`, `@blob:m63-mac-type`, `@blob:m63-lin`,
`@blob:m63-linux-resume` and `@blob:m63-linux-jspi`. These checks used
local client builds and the native development binary. Package pins and
published artifacts are unchanged.

#### M64: rehearse installation and recovery

**Scope.** The engineering manager started from the pushed Blood branch
at `963b524b`, tree `3a7b49079424c98fadd4c867281f3c210441099c`.
The local builds report the RC6 version. Keep their digests separate
from the [frozen rehearsal](post-rc6-zero-go.md). The frozen RC6 lacks
M59. Its mixed-version batch can delete unversioned keys. The
[successor checklist](blood-release-acceptance.md#candidate-qualification)
now uses the native entry points and records the difference between
checkout tests, installed consumers and extracted executables.

**Local rehearsal, shipment failed.** On macOS arm64 and Linux x86_64
the installed Node package and Python wheel each resolved to the same
executable as the host archive. Both used unpatched Blood 0.0.26.

| Target | Archive SHA-256 | Executable SHA-256 |
| --- | --- | --- |
| darwin-arm64 | `d1b03f92210d0245fb6e3311e18a89315bf6131db54eae57934dc397bcaf9077` | `c06990b2fce1850d478cbafbaecda2970410d00dc2c66e7e55327f4d76a5b2a1` |
| linux-amd64 | `ebd84d19e80b6966863891998baa8af700ee19dfa07f3d4e498375b2f86d5d9a` | `8124f7e71cf75b14a12035161b0f19480e0780e2e8949a7621cf4c2ac738434c` |

Both hosts authenticated the v0.4.4 and 0.5.0-rc.4 readers against the
[pinned manifests](../../conformance/native/identity.py). Linux passed
30 archive checks. Darwin passed 29 with the existing non-UTF-8 filename
waiver. Migration preserved the stopped source and resumed the pending
upload. A fresh backup copy reopened on v0.4.4 without later writes.
Both hosts passed 15 safety checks including real reader expiry, 244
signed cases, all four batch deletion paths on each binary, M61/M62
controls and installed Node, Python and MCP checks including M63 handoff.
Each retry key had two guarded PUTs, one before and one after reopen.
The extra M62 PUT remains unexplained.

Stock boto3 1.45.8 sent automatic `Expect: 100-continue`. Empty PUT
and replacement succeeded within quota. At quota, both listeners on both
hosts raised `ConnectionClosedError` and all refused keys stayed absent.
**0/4 readable 507 responses.** Both shipment runs exited 1. The required
immediate same-client replacement after a typed refusal remains unverified.
See `@blob:m64-results`, `@blob:m64-darwin-build-pack`,
`@blob:m64-maccount`, `@blob:m64-darwin-safety` and `@blob:m64-linux-host`.

**Local changes.** After all 30 archive selectors, `88d108fa` makes
`--shipment` run the signed M59 batch tests against the same extracted
executable, including mirror warmup. It requires one result each for
memory, filesystem, workspace and mirror. Missing, extra, reordered or
wrong-binary receipts, a nonzero exit and a changed executable all stop
the run. The independent stock boto3 test follows another hash check.
The 55-case archive corpus and the separate 244 development combinations
are unchanged.

The M63 lint warnings failed the historical ratchet. At `17ff8a44` the
corpus driver writes the same receipts to stdout and separates signed
response assertions. TypeScript lint, duplication, state machines and
type escapes passed against `fe9af036` without changing baselines
(`@blob:m64-history`, `@blob:m64-integrated-history`). The default Node test
list omitted the shared workspace contract. `222a8ae5` includes it once
and leaves browser tests separate (`@blob:m64-contract-list`).

**Documentation.** Two missing-compiler controls each left an empty
temporary directory. `d2c350c1` removes the directory on spawn or build
failure, preserves the error and leaves unrelated siblings intact.
Blood 0.0.26 confirmed nine commands, 17 workspace verbs and 89 flags
across 20 documents. In a disposable export the generated API check
failed on the committed TypeScript page. Regeneration changed
`typescript.md`, `workspace.md`, `python.md` and `inventory.json` in
`docs/api`. The regenerated reference passed its five checks but
showed only the preview overload of `checkpointWorkspace`
(`@blob:m64-node-api`). At `d924470e` the generator lists all four
public signatures once under each export and uses the broad signature
for the parameter and return summary (`@blob:m64-signatures`).
These pages feed the frozen website. Refresh the four files and check
them against the chosen candidate when the website hold lifts.

**Linux sessions.** At `963b524b`, running two test files at a time
failed during 100 concurrent session starts on Node 22 and 24. The
Node 24 run subsequently reported `EAGAIN` on spawn. The earlier M63
log stops before recording a cause. In the test, one rejected start
could bypass the cleanup for every successful sibling. `f48029b7`
waits for all starts and closes both early and late successes before
reporting the original failure. An injected failure covers the case
where a close also fails. All 100 real sessions still start in parallel.

**Independent check.** At `d924470e` (tree
`b3b0d1c8d5b871ebf1c82327304c2e8bbf9693d0`), the Chief ran all 30 SDK
files on Linux with `--test-concurrency=1`. Node 24.24.0 passed 559/559.
Node 22.22.3 passed 489 with 70 JSPI skips. A default server used seven
threads. Tasks peaked at 750 of 768, returning to two after each run.
Resource pressure is plausible. The original two-file run remains
unqualified. Keep files serial on this runner.

The same export passed type checking, lint, 202 script tests across 19
files and 16 native qualification controls. After scratch regeneration,
all 12 API pages verified and all six reference tests passed. The stale
committed pages still block standards. Luna independently reviewed the
six tooling and test changes. See `@blob:m64-final-linux`,
`@blob:m64-session-failure`, `@blob:m64-gate-tests`,
`@blob:m64-doc-cleanup` and `@blob:m64-overloads`. Earlier setup failures
include a missing compiler (`@blob:m64-chief-checks`), a mismatched
snapshot (`@blob:m64-native-docs-node`) and an exported tree without
the Git index needed for install claims (`@blob:m64-chief-release`).

**Stop.** Keep the [shipment hold](#independent-decisions), website
freeze and Blood 0.0.26 pin. The two local archives do not qualify
any future release. No publication, hosted run, live write or performance
measurement followed this rehearsal.

#### M65: carry the HTTP 507 patch in standard app builds

**Decision.** After reviewing Blood and botocore updates, no upstream
correction had landed. Carry the pinned two-mapping patch in ordinary
Stow builds instead of waiting for one. Keep Blood 0.0.26, the locked
dependency graph and the frozen RC6 archives. Retire M44's opt-in-only
`build-local-http507` target and synthetic executable identity.

**Implementation.** At `a5944f75` (tree
`f32a9ddda15678ddf7ed880d07de7a383536c670`), `scripts/http507.py`
stages a private copy of the working Blood tree, copies the six locked
packages from the package cache, checks preimage, postimage and final
package digests, applies `scripts/http507.patch`, and makes the private
workspace local for Blood 0.0.26. Upstream package tests and test
dependencies are removed only from that staged workspace. Compiler output
is published atomically only after a successful run; failed builds leave
existing outputs untouched. Missing cache, drifted inputs, already-fixed
packages and unexpected outputs fail closed. Compiler home, cache and
temporary files are private; compiler settings pass through. Core-only
C ABI and WASM targets stay direct.

The standard Makefile application, check, lint, test and cdylib targets,
the command-surface, API-reference and site-claim gates, and the native
startup and race builds use the helper. `make check-http507` runs the
seven helper tests from `standards`. Stock boto3 still sends automatic
`Expect: 100-continue` without retries or header changes. See the
[carried patch guide](../../docs/development/blood-http507.md).

**Verified locally.** On macOS arm64 and Linux x86_64 with Blood 0.0.26
and the pinned cache, standard builds ran the helper in a Go-free
environment. The stock boto3/botocore 1.45.8 probe passed both `plain`
and `workspace` listeners: automatic Expect, one empty PUT, typed
`507 InsufficientStorage`, absent refused key and immediate
same-client replacement/readback. The seven helper tests passed on both
hosts. macOS passed `make blood-check`, `make blood-lint`,
`make blood-test` (303/303), `make blood-build-cdylib`,
`make test-conformance`, `make check-doc-commands`, the API-reference
build, the startup fault matrix and the carried build probe. Linux passed
the exported-tree build, one-listener-pair probe, helper controls,
`make test`, `make test-conformance` and the standalone startup fault
matrix; the combined Linux run reached its 750s runner limit during
startup after test and conformance passed. Linux ThreadSanitizer passed
303/303 tests with instrumented read/write verification and six safety
variants (`@blob:m65-linux-tsan`). See `@blob:m65-mac`,
`@blob:m65-mac-conformance`, `@blob:m65-linux-full` and
`@blob:m65-linux-startup`.

**Limits.** Local builds still report `0.5.0-rc.6`; a successor candidate
still needs its own version and release notes. The frozen website hold
also leaves the regenerated `docs/api` pages stale. Fresh four-platform
archive qualification, installed consumers, migration/rollback and
supported-provider evidence remain outstanding. No release, tag,
publication, hosted run, live write or performance measurement followed.

#### Candidate 0.5.0-rc.7: successor qualification

**Candidate:** commit `df53ef240b7014a9288519dc94536ed46b722da9`, tree
`c600d790f3ec8dde236f2ff5dda43650375f5fce`, on
`post-rc6/zero-go`. Blood remains pinned to 0.0.26. Release-owner approval
published `0.5.0-rc.7` as a downloads-only GitHub prerelease under an explicit
scoped provider exception; it is not a stable release, npm/PyPI publication or
main change. Qualification evidence is recorded at
`37a9324497866646e0c884bacb4a5e1b48bb578f`; post-candidate website/docs
commits include `7a7b2a270d86444cd8c8e3a6380e7c82ab34ef28` and the release-notes
and site refresh that links this prerelease.

Scope includes M59 versioned batch refusal and M65 carried HTTP 507 mappings,
plus the post-RC6 protocol cleanup, generated-output verifier and retired Go
site-claim cleanup. No Stow app wiring or publication change was made.

**Release rehearsal.** [Release run 53041445297](https://github.com/chester-hill-solutions/stow-s3/actions/runs/53041445297)
was dispatched on `df53ef24` with version `0.5.0-rc.7`; the plan resolved
`publish_packages=false` and skipped live-provider publication gates.
All jobs succeeded: Verify release, four Build jobs, four Packed consumers
jobs and Release rehearsal.

- Verify release passed `make check-generated`, `make test-all` (303 Blood
  tests, 170 Python tests, 559 Node tests, 230 script tests, ABI `--built 14`,
  28 provider shell cases) and `make standards` (version, site claims,
  install claims, generated output, API reference 12 pages, 457 documentation
  links, ADR index, file size and lint gates), then packed the npm tarball.
- Each Packed consumers job passed the extracted archive checks, migration
  and rollback against the checksum-pinned v0.4.4 and 0.5.0-rc.4 readers,
  installed npm/wheel/MCP consumers and `check-native-parity.sh --shipment`:
  30 archive selectors on Linux x64/arm64; 29 plus the approved
  `TestBloodMigrationRefusesInvalidFilenames` Darwin filename waiver on
  Darwin x64/arm64; four signed M59 batch-deletion paths (memory, filesystem,
  workspace, mirror) and two stock-boto3 empty-PUT 507 paths (plain,
  workspace) per executable (8/8 typed 507 results).
- Local qualification on the exact extracted archives: `--qualify` passed
  all 15 safety groups with real five-minute reader expiry on darwin-arm64,
  darwin-amd64 (Rosetta) and Linux x86_64 (testbox). Linux arm64 was not
  executed for the local safety stage; its archive/shipment and consumer gates
  passed in the hosted run. Local checkout startup controls passed all six
  plain/TLS/workspace stdout/descriptor modes; local M59 and empty-PUT probes
  passed both listeners.

**Artifact digests.** GitHub artifact ZIP digests and file digests from run
53041445297:

| Target | Archive SHA-256 | Extracted binary SHA-256 | Wheel SHA-256 |
| --- | --- | --- | --- |
| darwin-amd64 | `a1bc0c15493b62e89fc4c2357d258f04ebe93d4d13cfb02ae1adb1c78b4c7596` | `dd4b209754c4f212495309f5840dbb29c79712b2ede47a31a0456d43d3b2de11` | `3b1f0f89b19b421f0e1fefe3c4577496d52d4981c5d2ef134bbc3c4756a8f764` |
| darwin-arm64 | `584b5a716ba3b5b53eacfb28011c292072bbcb4b2f9e1ab0e95f52749899cfe6` | `bd4ecf800607b010152caf0578183880117fc024dde9be9b241e447d2c5db373` | `f187f2b605a9d608d3e3c5a451a802c54c3292a519e9c77fbb89941fd6dfaa58` |
| linux-amd64 | `41f5778ffaab7d1b4a1e8ed4184ef8592cde4cbf0b6160a4f6da2526322b4c6b` | `019d03ff80848a2790d9948a9877d85e2895841e694b93f26b37c4e6c868d0cb` | `f49316bcd2b1e96d99c7b4dc25c840cf83799cc496d6dd4321a041b7ee72183b` |
| linux-arm64 | `ea1a7c4da86dbb422cde3079d2db94cf0369b88985d72c90371715ac84cd0737` | `46a00e82933e2bbdffb2c1f8ca0e009b325315d3eb3eac03dab011cb1349361d` | `c8cb3dd2787deddf3a097be8def07fe202d51376b1e8ef4b3cab3fe0685b4f1b` |

npm tarball: `chester-hill-solutions-stow-s3-0.5.0-rc.7.tgz`, SHA-256
`04de64fddfd279c0f99a73bac6dbde1cb7c483ddc8c8b615f00ca439e1d65ae7`.
GitHub artifact ZIP digests: npm-package `sha256:11ac82150c6961abbe66c9fdfa5d5ab846dedc3a63204e417c8c7a02d2807233`;
stow targets `sha256:dfa6b73f17eb864d55493dd78393fd6c40e916be9f4bb01b6c28a11e6af97aff`
(darwin-amd64), `sha256:6c3fcb0f032cc0a7b15d1ba2fbcdb9d8d4588f11cf316d0fe603419faa015a3a`
(darwin-arm64), `sha256:3c2cee74dfbf97c0ada76aa4cae1d4d9279736fbc0e964e573793ab5014c1503`
(linux-amd64), `sha256:194cfed6fcf0c62b1cc4ef0834ced6f9b1fa80f57969a2ee618d9cbf0ceeeaaa`
(linux-arm64); wheels `sha256:271ea36de2e35fd8dc74a93198cf13ba32f52c73b92f4d27fe02234b30bd1134`,
`sha256:0d377724fdc5eacc944c14fb94b065c69d3b690c31b6eeedb9c4eb067672151a`,
`sha256:75d55afad88835396a238b7f085e7ca7766b5daaec879870c3c31b67eaca6c5c`,
`sha256:aefd105a510ae3d1f01874f055323688351dc99230393f7faa47357c66a6ed36`
respectively.

**Provider evidence: missing configuration.** [Live run 53041861889](https://github.com/chester-hill-solutions/stow-s3/actions/runs/53041861889)
on `df53ef24` ran all three profiles (aws-s3, cloudflare-r2, custom);
each resolved `active=false provider=none reason=missing-configuration`.
Its receipts are explicitly `status=unverified, scope=none`. Local
`STOW_*/S3_*/AWS_*` provider variables are absent, GitHub environment
secret/variable listings for the three profiles are empty, and
`conformance/live-provider.sh test` fails closed with
"live provider writes are disabled pending native ownership and cleanup
qualification" even with a synthetic endpoint. No provider result is claimed.

**Scoped provider exception and remaining holds.** The release owner approved
publishing `0.5.0-rc.7` as a downloads-only GitHub prerelease under an
explicit scoped exception: AWS S3, Cloudflare R2 and custom live-provider
qualification are unverified for RC7 because configuration is absent and the
native provider writer is disabled. The tag targets exact artifact source
`df53ef240b7014a9288519dc94536ed46b722da9`; archives and
`SHA256SUMS.txt` are attached to the GitHub prerelease only. Stable v0.4.4,
npm/PyPI disablement, DNS/domain and main remain unchanged; stable promotion
and W20 adoption remain on hold. Parked M58 remains unchanged.

**Published outcome.** [GitHub prerelease 0.5.0-rc.7](https://github.com/chester-hill-solutions/stow-s3/releases/tag/0.5.0-rc.7)
was published as a prerelease targeting `df53ef24` with the four qualified
archives and `SHA256SUMS.txt` (its SHA-256 is
`653019e098f7715ca941345816a8bf24ed272df5af53ebff73199198c508362a`).
Public downloads matched the four archive digests above. Website release
docs were committed at `118622eaa396e535c178cb3229a5636ffbd7f326` and
deployed to `stow-site` as version `1779d761-15ca-4a36-a0fa-05966aebde7b`;
the live release page, sidebar link and stable 0.4.4 install guidance were
verified, while `/docs/api/go/` returns 404. Release body, assets and
prerelease status were verified through the public GitHub release endpoint.

#### Post-RC7 native live-provider qualification evidence

At revision `011a9d48c4abede906d7e25b6cce819eaccd2920` (local at the time of the exercise), the bounded native provider gate and driver are implemented. `conformance/live-provider.sh test` now requires explicit disposable consent, matching HTTPS provider/profile configuration, bucket/prefix/credentials and the built native executable, then runs `conformance/native/live_provider_driver.py`. The driver exercises a unique disposable prefix through the native run-through server: conditional mirror create, raw and local readback (plus cold native readback when requested), a competing-writer `412 PreconditionFailed` refusal with unchanged remote bytes and no local commit, conditional competitor removal and a retried create, then fail-closed conditional cleanup with HEAD and complete prefix-LIST absence checks. It writes a credential-free receipt only after cleanup verification. The live workflow installs the pinned parity Python environment, passes the profile/receipt path, and accepts a verified receipt only when profile, provider, commit, run, attempt and executed scope all match; [`check-live-receipts.mjs`](../../scripts/check-live-receipts.mjs) requires verified receipts with scope `mirror-write-readback-conflict-retry-cleanup` for all three release profiles. Shell controls now cover 31 cases.

Local macOS qualification ran against the two authorized providers at that revision:

- **Cloudflare R2:** profile/provider `cloudflare-r2`, bucket `stow-conformance`, disposable prefix `conformance/live`, using short-lived temporary credentials scoped to that prefix (900 s TTL) derived from a temporary user token that was deleted after the run. Scope `mirror-write-readback-conflict-retry-cleanup` verified; receipt SHA-256 `7c42f18c57fd6edcc5f4c4f698a00df5159df488f7e5ca0931179a91371ced8a`. The prefix and bucket list were empty after cleanup.
- **Railway S3 custom profile:** profile/provider `custom`, bucket `stow-conformance-kvun-ytc`, endpoint host `t3.storageapi.dev`, virtual-host addressing, disposable prefix `conformance/live`, using Railway bucket credentials without logging them. Scope verified; receipt SHA-256 `ced2c26e3e660b93b1b2530c97f5f581d9a3ad90304843ab1f08c20158c817de`. The conformance prefix was empty after cleanup; two pre-existing `stow-pilot/f549276` objects outside that prefix were retained untouched.
- **AWS S3:** explicitly unverified. No AWS credentials were configured and no live AWS run or verified receipt was produced. The release receipt gate still requires all three profiles, so stable promotion remains blocked.

Credential-free receipt summary: `@blob:live-provider-evidence-011a9d48` (SHA-256 `5dfd8ce2230feefdfb2cb0cb51226419d04324a7cb0eb9d5cb4fdeecc4516cd1`). Local ignored copies remain in `.cache/live-provider-evidence/`. These runs establish bounded mirror/readback/conflict/retry/cleanup evidence for R2 and the Railway custom endpoint only; they do not qualify AWS S3, other custom providers, large media, Linux/hosted live runs or any release promotion.

#### Stable 0.5.0 candidate qualification

Candidate commit `b02aeb2190747d05dce8f2a295479f3bb2e792f8` (tree `173a17b55764b82158052c573b99aa3c1fce9ce1`) on `post-rc6/zero-go` is pushed to origin and prepares stable `0.5.0`: Blood, npm and four platform manifests/lock, Python metadata, archive identity and generated Python API reference all report `0.5.0`. `scripts/release-policy.json` remains `publishPackages: false`; `RELEASE_VERSION=0.5.0 node scripts/release-plan.mjs` resolves `publish_packages=false` and `notes_file=docs/releases/v0.5.0.md`. No tag, GitHub release, npm/PyPI publication, main change or website install/stable claim was made; `v0.4.4` remains stable and `0.5.0-rc.7` remains the downloads-only prerelease.

**Release rehearsal.** [Release run 53065587698](https://github.com/chester-hill-solutions/stow-s3/actions/runs/53065587698) was dispatched with `version=0.5.0` on exact head `b02aeb21` and completed successfully. The plan resolved `publish_packages=false`; the live-provider gate was skipped; Verify release passed generated-output verification, `make test-all`, `make build`, `make standards` and packed the npm artifact. All four native builds and wheels passed. All four packed-consumer jobs passed archive version/doctor checks, migration and rollback against checksum-pinned v0.4.4 and 0.5.0-rc.4 readers, wheel and packed npm/MCP consumers, and `scripts/check-native-parity.sh --shipment` (M59 signed batch deletion on four paths and 8/8 typed 507 automatic-Expect empty PUT results across both listeners per target). The Release rehearsal job verified the npm package, four platform packages and four wheels, produced checksums, skipped every tag-only publication/provider/registry step and stated that nothing was published.

| Target | Archive SHA-256 | Executable SHA-256 | Wheel SHA-256 |
| --- | --- | --- | --- |
| linux-amd64 | `66716fa6b58e9733e3e24522d36969b6d9a9d3f15d38319bf8e2448fceca3497` | `ee3ed5ec530ee53d72ae8f6c80a60442a2f0e1596f3f918943efe7b98a55d9ba` | `68d92b9351cab0a6d035c09d9f248be86cfea7fa121877492d7bb29532afbe89` |
| linux-arm64 | `33c5de12a34dc8fb1adc46473234b610b82c7a49834fbe649c0d4e79cfa3e80a` | `f48df8a7867c65f4269562a1274d620b12e5edf411cfaf7a5a2ae869d8bad89d` | `53502e74889202b2e9910e6f3e2802fcc9b124b254cfbeb3cbac65440b17e331` |
| darwin-amd64 | `200a7bff3230205e1e91f4fe909d3ae0982132b39ff25ef53be942a8a7a03ba4` | `cb3101ee815a6484115cda1b250e9af8d24615654a1e945a814be6a7eb59bfb9` | `b253375e31592306e443b5e4a1a2309c92f943f6eb7d6db7e26ae8e2d88ea438` |
| darwin-arm64 | `0be511b46c15be6647a05efbe6a862532844b1bc632e00d79d24c79232c08a96` | `d672538de71b94c2507ace39e044f08502f870d11b8f82b3491e4242447f7a75` | `e3e720e590ad38bcdc86490065b0d8927ce59f980b3f66c9de71882c21d1abbf` |

npm package `chester-hill-solutions-stow-s3-0.5.0.tgz` SHA-256 `d54df4b8f58e3757866a1c6f6ce5518c059f5c30a68a21423f3c6b20a89377e5`; artifact ZIP and per-wheel ZIP digests, local qualification logs and workflow metadata are preserved in `@blob:stable-0-5-0-candidate-53065587698` (SHA-256 `10862476b257ede978fa932090df5cc24cdb0597674750a21d0d143fd74cedc0`).

**Local extracted-archive qualification.** On exact candidate archives, `scripts/check-native-parity.sh --qualify` passed the 30 archive selectors and all 15 safety groups including real five-minute reader expiry for darwin-arm64, darwin-amd64 (Rosetta) and Linux amd64 via testbox. Local `--shipment` also passed on both macOS targets (M59 batch deletion and 507 plain/workspace probes); hosted consumers covered all four targets. At rehearsal time Linux arm64 local safety was pending; its hosted archive, shipment and consumer checks passed. Local `make lint`, 100 native unit tests, 57 Node tests, 31 provider shell cases and `make test-restart` passed.

**Historical provider status at `b02aeb21` (superseded by [M67](#m67-qualify-r2-and-railway-for-050)).** Cloudflare R2 and the Railway custom endpoint are verified locally at revision `011a9d48` with the receipts recorded above; AWS S3 remains explicitly unverified because no credentials, live run or verified receipt exist. A proposed **narrow AWS-only exception** is pending release-owner decision; it is not approved here and does not lift the repository gate. The release receipt gate still requires verified receipts for all three profiles unless that exception is documented and implemented; automated tag publication would also need commit-bound receipts at the candidate/tag rather than the earlier `011a9d48` local receipts. Current blockers for npm/PyPI automation are: `publishPackages=false` in release policy; the tag-only `Block publication pending native qualification` step in `release.yml` exits before artifacts can publish; all five `npm-publish-readiness.json` entries have unconfirmed trusted-publisher and allow-publish assertions; public npmjs serves 0.4.4 for all five packages and no 0.5.0; PyPI returns 404 for `stow-s3`, `STOW_PUBLISH_PYPI` is unset and no trusted publisher is configured; and GitHub provider environments/repository have no provider secrets or variables configured. No stable tag, release, registry publication, main merge or website release-page/install update is part of this candidate preparation.

#### Pre-release follow-up: build and provider checks

**2027-01-01 · local only.** The Engineering Manager and Luna reviewed
the build tooling. The Chief checked the integrated changes and the EM
independently reviewed the receipt gate and W21 adaptation.

- `901ef396` removes a scratch-directory leak when the compiler is missing.
  `fe8b07ce` resolves the installed toolchain before isolating `HOME`,
  checks its actual version and validates staged inputs and output publication.
  `3249d13f` also rejects macOS case and Unicode destination aliases.
  This fixes the default launcher's false “0.0.26 is not installed” error.
  macOS passed the default and explicit checks, refused an explicit 0.0.22
  and passed 18 helper and 18 documentation tests. A clean export of
  `3249d13f` built with default `make build` on macOS arm64. Its local
  executable (`8e089819e1c5b6c13b2bbd8c05a7cf8d8bd2d5718a2cd0790e4bd4b55ae9eaa7`)
  passed four signed deletion paths and both stock 507 probes.
- Linux x86_64 at `fe8b07ce` passed check, lint, 303 Blood tests, both
  groups of 18 controls, the release build, both stock probes and shared
  library/header output. Input hashes stayed unchanged. Five Linux output
  tests passed on `3249d13f`. See `@blob:stable-tooling-mac`,
  `@blob:stable-tooling-mac-alias`, `@blob:stable-tooling-linux` and
  `@blob:stable-tooling-linux-outputs`.
- `ba47146f` requires the three verified provider receipts to match the
  release commit, workflow run and attempt. Synthetic checks passed:
  31 provider shell cases, 225 Linux script tests and the state-machine
  check. All seven API-reference tests passed separately on macOS.
  No live qualification was attempted.

**Original candidate, Linux ARM64.** On January 1 the Chief verified
the ZIP for artifact `18370927475` from run `53065587698`, the archive
and its executable against the recorded digests. An isolated ARM64 Linux
guest on Apple Silicon (HVF, LinuxKit 6.4.16, UID 1001, loopback only)
ran the `b02aeb21` parity checks for executable identity, four signed
batch-deletion cases, both stock boto3 1.45.8 quota probes and all 15
safety groups, including real five-minute reader expiry. The digest
matched again after the checks. The hosted run supplies the 30 archive
selectors and historical readers for this target. See
`@blob:stable-linux-arm64-safety`. This completes the missing safety
coverage for the four original candidate executables.

**Release decision: hold.** The additional commits change the build and
release checks. Rehearse the final reviewed revision before tagging; the
above archive results belong to `b02aeb21`. No AWS exception was granted.
The earlier R2 and Railway results cannot satisfy the new release run.
Anonymous metadata still shows 0.4.4 on all five npm packages; PyPI
returned 404. The [distribution and branch checks](blood-release-acceptance.md#stable-distribution-and-branch-checks)
remain open. M58 is parked.

#### M66: keep selected keys offline

**Scope for 0.5.0.** Protect exact keys in one bucket from byte and
object pressure in the existing native run-through cache. Apply the
[same configuration](../guides/run-through.md#keep-selected-keys-offline)
on every open. Keep TTL, explicit invalidation, local authority and
pending-delete rules. Preserve the cache and outbox formats. The
application still verifies its own working set before disconnecting.
M51's separate retained copies remain useful for specific generations.

**Baseline.** The [previous release rehearsal](https://github.com/chester-hill-solutions/stow-s3/actions/runs/53162059556)
passed on `cdd21484`. All nine ZIP digests and all 60 safety groups on
the four downloaded executables passed. Two macOS archive checks used
the existing filename waiver. See `@blob:hosted-53162059556-report`.
On its macOS ARM64 executable, both model files warmed successfully.
After three other GETs under a three-object, 16-byte budget, neither
file was readable on offline restart.

**Local acceptance at `9776584d`.** The same trace on macOS ARM64
returned both objects and their metadata after restart with zero offline
requests to the upstream. A 10-byte budget refused to open without losing
either file. Releasing the manifest and reopening with four bytes kept
only the labels. Linux and macOS each passed 312 Blood tests and the
patched build. Linux passed check and lint. Both passed signed loopback checks for capacity,
prewarm, offline restart, release, watch removal and configuration.
See `@blob:m66-mac-before`, `@blob:m66-mac-after` and `@blob:keep-keys-linux-accept`.

[Rehearsal 53176899884](https://github.com/chester-hill-solutions/stow-s3/actions/runs/53176899884)
passed on `790704b4`. All nine artifact digests matched. The four downloaded
binaries passed offline checks, 60 safety groups and 140 detail checks.
The only archive waivers covered non-UTF-8 filenames on macOS. A forced
shutdown preserved both selected keys on macOS ARM64. This rehearsal
skipped live providers and publication.

#### M67: qualify R2 and Railway for 0.5.0

On January 1, 2027, the release owner approved an AWS S3 exception for
**stable 0.5.0 only**. The later recovery decision below extends the exception
to stable 0.5.1. AWS S3 remains unverified. Other versions retain the
three-provider requirement. The engineering
manager owns the release checks and independent review. The release
operator owns one authorized GitHub qualification on `post-rc6/zero-go`.
Restrict the two environments to that branch before providing credentials.
Remove temporary settings and restore both environments after the run.

Require Cloudflare R2 and Railway's S3 endpoint to pass conditional mirror
creation, readback, conflict refusal, retry and verified cleanup under
disposable prefixes. Both receipts must identify the exact revision, run
and attempt. A branch run cannot satisfy a later tag run. A new live run
requires its own authorization.

**Branch result.** [Run 53184500178](https://github.com/chester-hill-solutions/stow-s3/actions/runs/53184500178)
passed both profiles at `cb46b2f3`, attempt 1. Independent listings found
both test prefixes empty. The operator removed temporary credentials and
restored the two environments.

**Stable release decision.** The owner authorized the `v0.5.0` tag after
a successful final rehearsal, one fresh tag-only R2 and Railway qualification,
four GitHub archives and five public npm packages. Use the tagged Linux amd64
archive for both providers and verify the executable digest on both receipts.
Stop on any failed gate. The owner subsequently authorized the website
and reviewed `main` transition. PyPI and Aboiteau remain on hold.

**Tag attempt 1, January 1, 2027.** [Rehearsal 53187327991](https://github.com/chester-hill-solutions/stow-s3/actions/runs/53187327991)
passed at `4fd1bab4`. The [tag run](https://github.com/chester-hill-solutions/stow-s3/actions/runs/53190424407)
passed all four builds and packed consumers. All four executables and the
core npm tarball matched rehearsal. Both provider jobs received the bucket
variables but lacked the endpoint and access credentials. They failed at
`Resolve live provider`. Neither ran live conformance. GitHub skipped
the evidence and publishing jobs. All five exact npm versions returned 404.
Both test prefixes were empty, the two Railway pilot objects were unchanged,
and the operator removed temporary credentials and restored both environments.

The release caller omitted the [named secret mappings required by GitHub](https://docs.github.com/en/actions/how-tos/reuse-automations/reuse-workflows).
Forward only the four declared names. Keep values scoped to their provider
environments. A dry rehearsal cannot verify delivery of real credentials.
The existing tag still uses the original workflow. Changing the tag or
starting another live run requires fresh authorization. Keep all publication
gates, including the first-attempt and same-run executable requirements.

**Recovery decision: 0.5.1.** Preserve the original `v0.5.0` tag. The
owner authorized `v0.5.1` after an independent review and fresh dry
rehearsal of that exact commit. Run one tagged R2 and Railway qualification
against the new Linux amd64 executable. The owner extended the AWS S3
exception to stable 0.5.1. Earlier receipts cannot qualify this release.
Require both new receipts, all four consumer checks and matching
executable identities before publishing the four archives, checksums and
five public npm packages. Stop on a failed gate. Verify public downloads
and anonymous installs before proceeding with the reviewed `main` transition.
Check the resulting `main` build before deploying the site. Keep PyPI,
Aboiteau and performance work on hold.

The [five npm grants](npm-publishing.md#future-oidc-requirements) await
their first successful OIDC publishes. The earliest window closes January 3
at 18:36 UTC. Renew expired grants before use.

#### Independent decisions

- **Capacity · W16.** The [RC6 results](https://github.com/chester-hill-solutions/stow-s3/issues/235#issuecomment-8205340552)
  and [workload analysis](blood-durable-publication.md#workload) show sustained
  drops at 100/s and bursts at 60/s with at most 24 named objects. No sustainable
  filesystem quarantine rate is qualified. Prepare a private diagnostic isolating
  queue wait, mutex wait and hold, intent, stage, metadata replacement, install,
  cleanup and GET. Separate payload and verdict DELETEs. Collect no object data
  or credentials. Measurements require new Railway authorization and budget.
  Keep the [paired experiment rules](blood-release-acceptance.md#railway-measurements):
  at least eight balanced pairs for a focused change, identical-binary controls
  and a repeat without instrumentation. Check multipart work with multipart
  inputs. For quarantine, separate lock contention from per-store I/O with a
  one-store run and independent-store controls. Preserve 1 MiB, four workers,
  queue 128, 10 s timeout, 30 s warm-up and 1 GiB reserve. Retain the
  [62-window qualification and separate 60/s follow-up](blood-release-acceptance.md#sustained-qualification).
  Require zero failures and drops, stable queues, separate drain counts,
  complete untruncated cleanup, verified bytes, reserve and restart recovery.
  A faster average alone fails. Keep [design review](blood-release-acceptance.md#changes-requiring-a-design-review)
  mandatory for lock changes, group commit, stable reader snapshots or a new log.
- **Shipment · W20.** Use the M65 patch until a supported Blood pin passes
  the same stock checks without it. Rebuild all four platforms from an
  identified candidate that includes the M59 fix.
  Require the [shipment checks](../../conformance/CONFORMANCE.md#release-qualification)
  on each executable, including signed batch deletion before the
  [default boto3 probe](../../conformance/native/empty_put.py)
  on ordinary and workspace listeners: automatic Expect, one empty PUT, typed
  507, absent refused key and immediate same-client replacement/readback.
  Require 8/8, exact archives, matching wheels, packed clients, migration and
  rollback checks. Preserve the [provider exclusions](post-rc6-zero-go.md#provider-safety).
  A green probe alone cannot release the candidate.
  [Blood 0.0.28](https://github.com/anomalyco/blood/releases/tag/v0.0.28)
  still lacks both 507 mappings in its [HTTP/1.1 response tables](https://github.com/anomalyco/blood/blob/c3b7430d145ebedb7248e0b92a86780d14c8c211/pkg/http/h1/response.blood#L44-L94).
  The [fallback writer](https://github.com/anomalyco/blood/blob/c3b7430d145ebedb7248e0b92a86780d14c8c211/pkg/http/h1/response.blood#L253-L266)
  still emits an empty reason phrase. This source check leaves the hold
  and the 0.0.26 pin in place. No 0.0.28 artifacts were qualified.
- **Later product choices.** Use W21 and W22 to decide whether customers need
  persistent version pins beyond M66, automatic tiering or cheaper workspace forks. Require
  real usage and explicit bounds before expanding scope. Peer replication,
  automatic conflict merging and general multi-object transactions stay deferred.

### Blood release sequence

**W20 is on hold for stable Blood distribution.** The following sequence
records the RC5 repair and verification process. Keep the regression gates
for a future candidate. The [current order](#post-rc6-actions) governs
post-RC6 work.

The first review should answer three questions: Can a write report the wrong result?
Can concurrent callers exceed a limit? Can recovery lose an acknowledged write or
delete a replacement? Give those cases first access to integration and review.
All seven groups below must pass on the exact candidate, including listing.

| Step | Accountable owner and work | Exit condition |
| --- | --- | --- |
| 1. Establish the baseline | Release engineering pins binaries, source, contracts and fixtures. Each team contributes its smallest failing case and a passing control. | A reviewer can reproduce each failure and distinguish RC5, the Go API and Explorer. Record [source-only findings](blood-release-acceptance.md#findings-to-reproduce) separately. |
| 2. Repair correctness in parallel | The teams below work independently. Resolve each compatibility decision before its affected change. | All [release blockers](blood-release-acceptance.md#release-blockers) pass on the integrated build, including fault injection, concurrent writers and reopen. A failed integrity check stops promotion. |
| 3. Reduce measured work | W16 owners can start isolated comparisons as soon as their own functional checks pass. Release engineering owns the single Railway measurement schedule. | Keep only [independently verified changes](blood-release-acceptance.md#performance-experiments). Defer changes requiring a new format, scheduler or API decision. |
| 4. Qualify one candidate | W20 freezes the integrated revision. An independent reviewer repeats the [qualification and rollback checks](blood-release-acceptance.md#candidate-qualification). | Deliver a revision-bound decision with failures, exclusions, supported profiles and recovery evidence. A change after freeze requires rerunning affected checks on the new revision. |
| 5. Decide distribution | The maintainer reviews the evidence and any provider exceptions. | Separate explicit decisions govern a GitHub prerelease, stable promotion, package publication and site changes. Keep `v0.4.4` stable in the meantime. |

#### Integrated checks on 2026-12-28

The private Y8 build starts from `5b3556b9` (RC5 plus Explorer). This table
records the results and open work **at Y8**. Keep its source, distribution,
failures and Railway results distinct from later changes and published builds.

| Work | Verified in the private build | Still open |
| --- | --- | --- |
| W02/W03 · writes and recovery | Tested short-reply handling in Go, publication rollback, durable retirement, interrupted staging and receipt reservations. On Linux, 32 of 512 competing writes committed across 32 forced restarts. All 16 interrupted stages were reclaimed. | Preserve files whose ownership cannot be proved. Verify conversion on stopped copies before changing migration or downgrade guarantees. |
| W04/W16 · cache and listings | All 96 watched listing walks matched: 48 with overlapping scopes and 48 single-scope controls. The outbox preserves observed absence through cache eviction and restart, so a later upstream creation can stop propagation of a local write. | [Two watcher checks still fail](blood-release-acceptance.md#watched-listings): prefetch can restore a deleted key’s bytes, and a missing upstream timestamp can break SDK listings. Qualify both fixes before promotion. Budget for the watcher index and journal outside cache quotas. Keep committed local results and surface conflicts before retry. |
| W02/W16 · native cache and routing | [Prewarm and foreground reads](../guides/run-through.md#when-eviction-fails) can leave the cache over budget after eviction fails. Reopen can refuse the store. | Check retained bodies and journal state separately. Online LIST can silently omit keys. A mirrored PUT can succeed locally with a terminal upstream refusal. |
| W02/W20 · client safety | Direct stores verified full-object CRC64NVME completion and retry. Mixed AWS CLI transfers can fail after writes commit. | [Check mutation outcomes](blood-release-acceptance.md#client-and-mutation-checks). Destination conditions can be ignored on delete and completion. SDK reset can remove unrelated or active data. |
| W06/W20 · multipart | All 24 live-marker traversals matched. With the marker upload removed, **all 24 continuations were wrong**. Of these, 23 skipped uploads and 11 repeated them (152 omissions and 31 repetitions across the walks). | A lexical upload ID cannot recover the missing initiation position. Decide between retained ordering evidence with a defined lifetime and an explicit restart response. Repeat the same walks before promotion. |
| W16 · allocation | In both stores, a 1 KiB range of a 16 MiB object allocated under 31 KiB per operation at the median. All 72 oversized Worker reads avoided body reads and copies. See [allocation results](blood-release-acceptance.md#private-allocation-results-december-28). | Full GET still allocates about five times the body size; PUT about three. Bound transport queues separately from handler admission. |
| W16 · capacity | Traced [13 ownership boundaries](blood-release-acceptance.md#allocation-and-ownership). In 16 trials, 16 overwrites held 64 KiB of payload per trial while usage showed one 4 KiB object. The eight host-backed trials also verified 16 adapter stages each. All 256 slots were reclaimed. | Define aggregate staging and queue limits, including whether to wait or refuse excess work. Bound concurrency in callers now. |
| W16 · queued writes | [Two queue checks](blood-release-acceptance.md#queue-checks-before-integration) exposed stale raw upload snapshots and premature editor acknowledgements. A separate SDK build released only the retired token’s snapshots and passed 413 client tests. | Keep terminal calls ordered. The first editor proposal interrupted text composition. A correction passed 18 Chrome cases. Decide how to handle provisional text and stalled storage. Qualify any patch against its own artifacts. |
| W20 · build and compatibility | Two different macOS builds each passed 15 gates. The first race run on the reviewed build failed a checkpoint open. The isolated unchanged suite then passed all 25 package groups. Linux passed 216 Blood tests, 265 application cases and the ABI and embedding checks. | Keep the original failure. The cause of that refusal and the precise cause of the macOS build difference remain unknown. Repeat qualification on the exact proposed release artifacts. |
| W23–W26 · editing and reads | Exercised cancellation, save replay, journal limits, timed release of both checkpoint leases and verification of the manifest and the entire selected file on checkpoint range reads. | Keep started filesystem operations and transport buffers in the failure model. Repeat live-host checks only with separate authorization. |

#### Changes after Y8

These are **unreleased source changes**. The selected Blood builds passed
241 native tests on each of Linux amd64 and macOS arm64. The signed
application suite passed 274 cases on Linux and 273 on macOS, where the
filesystem refused the invalid-filename fixture. Both platforms passed
the ABI and public embedding checks. All four five-minute reader expiry
cases passed separately on macOS. Retain the original failures and repeat
the [acceptance checks](blood-release-acceptance.md#checking-the-changes-after-y8)
on any proposed release.

| Owner | What changed | Remaining limit |
| --- | --- | --- |
| HTTP · W16/W20 | A request occupies a slot through worker completion and response drain. The [download allowance](../running-and-probing.md) covers overlapping replies across shards and TLS pipelines. Readiness reports the assigned port and a usable IPv4 endpoint. | A large read can use the allowance exclusively. Recheck write completion on every HTTP or TLS update. Protocol copies, metadata and total process memory remain separate. |
| Clients · W16 | [Browser writes](../../packages/stow-s3/README.md#pending-browser-writes-in-this-checkout) and [direct host calls](../guides/browser-worker-runtime.md) reserve bytes and slots before copying. Staging counts replacement bytes even at zero net growth. Project reads retain their selected revision. | Observe the per-owner limits and exclusive writer contract. Releasing a single retired upload’s queued snapshots and changing editor input pacing remain separate proposals. |
| Sessions · W02/W20 | Ordinary TypeScript and Python sessions remove only their own empty directory after confirmed shutdown and identity checks. TypeScript refuses pre-cancelled startup before reset. | Use a trusted temporary parent. Explicit reset and older SDKs can still remove unrelated data. The private managed-store format and reset protocol require a separate decision. |
| Watcher · W04/W16 | Foreground reads invalidate matching prefetches. Unknown LIST dates are omitted. Reopen validates the complete index and preserves newer rows and omissions when pruning overlapping scopes. | A failed read can cost a speculative fill. The [index recovery rules](../guides/run-through.md#index-recovery) can require the prior prefixes. Index and journal growth remain independent of cache quotas. |
| Cache · W02/W16 | [Inspection](../guides/run-through.md#inspect-cached-keys) selects a bounded page before probing bodies. Offline prewarm checks the same proof. A failed journal refresh identifies the last confirmed entries. | A probe checks current identity, length and limited readability. Foreground admission now commits the new version and its victims together. Interrupted prewarm or a failed final sweep can still leave an over-budget store. |
| SDK · W03/W16/W20 | Readiness framing enforces the 256 KiB boundary across UTF-8 chunks and complete records in TypeScript and Python. WASM returns staging charges only on confirmed retirement while uncertain host work stays charged. The plain executable uses the stateless `NoUpstream` provider. | A restored charge reflects confirmed cleanup only. Plain builds still have no TLS or outbound HTTP. Workspace controls and legacy readiness compatibility remain required. |

The three approved isolated changes were integrated on 2026-12-28. The final
macOS builds are `c052d367…` (full) and `2c5d20d5…` (plain); the rebuilt WASM
matches the baseline `2616ee3c…`. On the full build, the offline SDK
qualification passed 543 Node tests, three IndexedDB tests, 50 local browser
cases, 121 Python tests, generated/WASM regeneration, typechecking, ESLint,
packing, strict consumer compilation, exports and the wheel. Blood 0.0.22
passed check, lint and 243 tests (211 executed, 32 cached). The plain isolation
control passed. All 18 WASM runtime tests passed after moving shared setup to
`wasm/runtime-harness.mjs` to keep both files within the 500-line limit.

The final full macOS build passed all 11 focused controls and 273 signed
application tests under the Go race detector. The filesystem rejected
non-UTF-8 filenames, so the migration test could not create its fixture
and skipped. The suite excluded the two idle-reader tests; the separate
five-minute expiry results above apply to the preceding build.

On the preceding macOS build (`m6`), Go 1.25.6 passed vet and the coverage
gate (15,787 of 19,815 statements, 79.67%). The ordinary and race runs each
reported 1,571 top-level passes across 25 packages and 386 skip records.
Both parent-exit tests passed separately under the race detector with the
executable configured. Protocol checks covered 22 MCP profiles, 19 tools
across 30 calls, inspection, 858 CLI records, restarts and both host surfaces.
Y8 and the successor served byte-identical browser HTML for the same workspace.
Preparing separate workspaces changed the random ID in the overview URI.

**Earlier findings and decisions (before the P0 repairs below):**

1. **Writes and recovery.** Require an explicit ownership and conversion
   policy for reset and copied stores. Decide how to refuse unsupported
   destination conditions before DELETE or multipart completion. Until then
   [check both the stored bytes and pending operations](blood-release-acceptance.md#client-and-mutation-checks)
   before retrying. In 16 fresh interrupted replacements, two new versions
   became visible without an acknowledgement. Every recovered target matched
   a complete version; both reopens preserved the sentinel and no scratch remained.
2. **Listing and routing.** All 24 fresh live-marker walks matched. All 24
   failed after aborting the marker: 138 omissions and 31 repetitions across
   the walks. Choose retained ordering evidence or an explicit restart
   response. Also decide how to report incomplete online LIST, a terminal
   upstream `403` after a local commit and configured but disabled upstream
   access in read-only mode. Keep read-only isolation in place.
3. **Compatibility and distribution.** AWS CLI 2.27.1 reported a mixed
   transfer timeout on both macOS executables even though all four objects
   survived reopen. Closing after an empty Expect PUT lost the next reply
   in a split TLS pipeline. Keep that workaround out. Resolve the remaining
   [compatibility decisions](blood-release-acceptance.md#compatibility-decisions)
   and [release checks](blood-release-acceptance.md#candidate-qualification).

At Y8, the Go embedding contract remained in force. The checks above
establish correctness for specific inputs. Y8 failed the sustained filesystem
quarantine targets. See the [post-RC6 actions](#post-rc6-actions) for the
later capacity evidence and the transition decision.

#### Review repairs on feature/blood

The branch uses Blood 0.0.26 and six verified packages. Earlier results
above refer to their original compilers and artifacts. The plain entry
point shares the application package and supplies its own offline client.
The loopback isolation test observed zero outbound requests and confirmed
TLS refusal, offline reads and a pending mirror retry after restart.

- Foreground cache admission checks each victim before committing one
  snapshot. The 18 admission tests cover power cuts, write faults, stale
  identities, tie ordering and nested prewarm holds.
- Object mutations report refusal, confirmation or recovery under the store
  lock. Recovery keeps the prepared journal entry. Storage names decode once
  and keep the original string representation in the publication record.
- CLI and MCP share checkpoint admission, measurement, staging, publication
  and request summaries. Both report incomplete multipart publication
  separately from unresolved file saves. Cleanup preserves the same cause.
- Worker admission rechecks cancellation and closure after reading options.
  Materialized project reads pin their revisions. IndexedDB reports both
  opening and cleanup failures. The WASM bridge negotiates writer receipts
  and calls the Blood predicate again at host publication. Older modules
  retain their compatibility path.

**P0 decisions for this checkout.** Restart multipart listing on an
unprovable key/ID pair. Refuse guarded deletes and completion, existing-path
SDK reset and implicit adoption. A failed live LIST returns 502; failed
mirror delivery after commit returns a local commit warning. Prewarm
release and reopen publish a single eviction plan. Only AWS CLI 2.27.1
receives a reconnect hint after an empty Expect PUT. Repeat the
[acceptance checks](blood-release-acceptance.md#client-and-mutation-checks)
on a future candidate. Managed reset remains synthetic-only. Provider and
sustainable-rate gates remain open. Published versions and RC5 are unchanged.

#### Parallel assignments

The engineering manager assigns one owner per shared file. Start with the first
change in each row concurrently. Each arrow separates independently reviewable changes.
Pair each fix with its regression test. Keep the failing baseline result in the review.

| Team and scope | First change → dependent work | Integration boundary |
| --- | --- | --- |
| Storage · W03/W16 | [Publication faults](blood-release-acceptance.md#storage-and-recovery) → owned retirement → interrupted stage recovery → bounded staging | Own `core/filesystem.blood` and coordinate `core/store.blood` with Multipart. |
| Go embedding · W02/W03 | [Short native replies](blood-release-acceptance.md#go-embedding) → negotiated retrieval → quota reconciliation | Agree on ambiguous outcomes with Storage. Test the public API and the C boundary separately. |
| Workspace · W03/W04/W20 | [Registry race and Git refusal](blood-release-acceptance.md#workspace-admission-and-editing) → final admission across publishers → transfer checks | Own `workspace_backend.blood` and `workspace_checkpoints.blood`. Preserve nonblocking lock order for existing lock holders. |
| Editor and MCP · W02/W23–W26 | [Save replay and recovery](blood-release-acceptance.md#workspace-admission-and-editing) and [expiry](blood-release-acceptance.md#checkpoint-readers) → cross-interface lifecycle tests | Run journal and reader tests in parallel. Serialize changes to `mcp_workspace.blood` and coordinate checkpoint publication with Workspace. |
| Cache · W04/W16 | [Overlapping watch scopes](blood-release-acceptance.md#watched-listings) → cache read selection → coordinated fills | Own `runthrough.blood`. Share local response selection with HTTP. Keep mirror ordering independent. |
| Multipart · W06/W16 | [Marker fixtures](blood-release-acceptance.md#multipart-listing) → projection → approved continuation behavior → bounded assembly | Test all engines first. Land changes to `store.blood` with Storage; hand XML changes to HTTP. |
| WASM · W03/W16/W20 | [Open and close](blood-release-acceptance.md#wasm-and-workers) → reset and stream cleanup → shared-writer enforcement | Own the runtime and host bridge. Agree on transfer ownership with Clients before changing Worker behavior. |
| HTTP and TLS · W16/W20 | [Shutdown and protocol controls](blood-release-acceptance.md#transport-and-upstream) → isolated read and write changes → upstream review | Own `main.blood` and `s3.blood`. Keep dependency work separate from Stow changes. |
| Clients · W16/W19/W20 | [Package and consumer checks](blood-release-acceptance.md#findings-to-reproduce) → SDK and browser regressions → verified project sync | Own Node, Python and browser callers. Coordinate checksum headers with Storage and HTTP. Review Explorer separately. |
| Release engineering · W16/W20 | [Quality gates](blood-release-acceptance.md#structural-review) → integrated conformance → paired measurements → rehearsal | Own test infrastructure and evidence. Keep builds, analysis and unrelated reviews moving while a measurement runs. |

**Integration order for shared code:**

1. Storage establishes publication and ownership in `store.blood` before Multipart
   changes part mutation or assembly. Multipart can test marker rules independently.
2. Workspace lands registry admission before changing checkpoint import and restore.
   Editor lands save recovery before integrating reader expiry in `mcp_workspace.blood`.
   Then exercise save, capture, expiry, prune and destroy together.
3. HTTP integrates shutdown before scheduling changes. It owns response selection
   in `s3.blood` before Cache reuses it or Multipart changes response markers.
   WASM lands the host and runtime lifetime changes together before Clients enable
   new stream behavior. Require the writer contract before allowing shared writes.
4. Release engineering retests each shared path after integration. If a change breaks
   an invariant, isolate it, preserve the failing input and rerun its dependents.
   Leave the affected release gate open. Independent fixes can continue.

**Earlier W16 measurement order:** start with bounded reads, shutdown, digest reuse and
redundant scans. Then compare the repaired checkpoint, native reply, WASM, multipart
and workspace paths. Reserve changes to lock scope, publication format, scheduling
and checksum semantics for [design review](blood-release-acceptance.md#changes-requiring-a-design-review).
Defer any optional experiment that would delay a correct release candidate.

### Next milestone: supported continuation

**Outcome:** qualify a supported native storage continuation workflow using the
published surface. W06.A is implemented and W04.A is qualified for the native
direct CLI profile below. W06.B/C now supply bounded failure and Railway cost
evidence. The [published-binary direct Luna profile](../history/implementation/2026-11-14-interrupted-cross-host.md) now qualifies
interruption and cross-host adoption. W21 is the next **adoption** task.
Use an explicitly pinned, supported artifact independently of Blood promotion. Resource-only
second-host saved views and stronger protected hosts remain profile-specific. Success adds precise access,
transfer and consumer evidence without adding execution, a filesystem mount or
new UI. The W06 implementation does not imply consumer or second-host runs.

1. **W06.A — SDK download across retained-server restart (implemented).**
   The [implementation and qualification record](https://github.com/chester-hill-solutions/stow-s3/pull/140)
   closes the code gap; preserve the acceptance below as regression requirements,
   rather than dispatching it again. The tests extend conformance beside `conformance/resume_upload_test.go`, reusing its
   `resumeHost`/`resumeSource`/`resumeWire` helpers and the existing `Downloader`.
   Seed through the ordinary AWS SDK; persist one verified bounded range; stop and
   reopen the same fs/runtimefs/workspace profile; recreate client/downloader and
   complete from that offset. Accept only exact final bytes/digest, no prefix resend,
   and correct If-Match, 206 and Content-Range behavior. Keep memory restart loss
   explicit. No new transfer journal/SDK wrapper; change product code only for a
   reproduced defect. Does not depend on completing protected deployment.
2. **W04.A — native direct CLI policy-Source qualification (qualified).**
   Named host: `workspace checkpoint --policy`, local administrator authority and
   `LocalNamespace`, using `capturePrincipal`/`policystore` before capture locking.
   Source [`c18892504f9ac1385a571242cef007bbeb98e9e3`](https://github.com/chester-hill-solutions/stow-s3/commit/c18892504f9ac1385a571242cef007bbeb98e9e3) and the linked W04 tests qualify
   a persisted successor on the same principal, stale/damaged/missing-policy errors
   distinct from denial, and refusal without a new checkpoint. Local macOS ARM64
   focused/race tests and the built native CLI reproduction pass; integrated
   qualification is tracked with that source revision's associated review/CI.

   A completed policy replacement before the next read is observed; no cached
   revision is reused. This states no latency bound while file I/O is blocked,
   cross-host refresh, or cancellation after admission. Disk lookup is outside the
   runtime's cheap/nonblocking Source requirement. Existing core tests retain
   environment attenuation and background revocation coverage; this CLI has no
   background-source adapter. Protected endpoint/runtime-host wrappers remain
   W04/W18, not implied by the CLI result.

   **W04.B — reproduced flag bypass repaired:** policy-enabled keyed capture,
   replay and resolve now refuse explicitly before registry/receipt handling.
   Policy-aware receipt operations remain unsupported, pending an explicit
   authorization/replay contract. v0.4.0's published binary does not contain this
   correction; the native/Go patch is v0.4.1. Additional W04.B fixes require a new concrete reproducer.
3. **W06.B/C — bounded refusal and cost profile (implemented/qualified).**
   The [report and raw evidence](../benchmarks/2026-11-14-resumable-transfers/README.md)
   at source `f8c0b2c5893a37ea97117614394fc53c261b80e0` cover damaged prefix/progress
   refusal before GET, interrupted-body retry from the last verified prefix and
   24 Railway upload/download cost samples. All exact bytes/digests and payload
   accounting pass. Retain these as regression requirements, not new dispatches.
   The task-owned runner was stopped after export. Small, in-process loopback
   fixtures do not qualify large-media capacity or a consumer. Remote overwrite
   remains qualified on filesystem; broaden only for a named gap. Signed-link
   expiry requires its own profile. Portable multipart/private state stays W12.
4. **W19/W26 — published-binary interrupted direct caller (qualified); W21 application consumer remains.**
   The [November 14 record](../history/implementation/2026-11-14-interrupted-cross-host.md) qualifies a cooperative direct Luna/official
   MCP SDK host: published v0.4.1 macOS ARM64 sender, actual interrupted turn after
   model-written progress, confirmed cleanup, recovered committed receipt and
   verified checkpoint; sender paths removed before a fresh Luna context resumes
   on a separate native Linux amd64 Railway host. The receiver verifies exact
   final saved/checkpoint bytes. This is model/cross-host evidence, distinct from
   native CI and the scripted harness smoke. W25 resource-only saved-view access
   on the receiver remains open: the model read an adopted working tree.

   **Next:** preserve Aboiteau's B2 and C2 receipts and the published
   0.4.4 pin. Complete the [consumer handoff](#aboiteau-handoff-trial)
   for the stable Blood release, using synthetic state and caller-owned
   interruption/cleanup. Do not repeat the failed local QEMU attempts as a stand-in
   for native execution. Other callers and protected profiles remain separately
   named gates; this proof does not qualify a production deployment or W22 use.
5. **W22 — independent repeat use after a usable qualified workflow.** Two teams,
   three genuine save/reopen/review events each over two weeks, with setup/recovery
   effort, correctness and retained use compared to their actual alternatives.
   Outreach requires explicit authorization; no outreach is scheduled by this edit.
   The result determines deepen/narrow/rework and whether W27/W28 deserve a proposal.

**Ownership and verification:** the engineering manager owns the integrated result.
The maintainer decides product scope and compatibility changes. Future bounded implementation/test tasks go to
`gpt-6-luna` at `medium` effort, one owning subsystem/file set per task, with a separate review
of behavior and claims. W06.A/B share fixtures and serialize edits; W04 can proceed
independently. Before dispatch, each task names exact owned files, test commands,
profile, done-when and stop condition; an unknown host/caller is a missing evidence
input, not a reason to invent infrastructure. Update this queue with resulting
revision-bound receipts. Planning review is not an implementation receipt.

**Ownership boundaries:** W06.A/B receipts describe the historical transfer
example and Go SDK. PR #140 records the original slice. W04.A owns CLI
source and mode checks against the candidate Blood executable. Keep policy
enforcement, capture, revocation and outbox checks for supported interfaces.
A new embedded host or policy-aware receipt API needs its own profile before
dispatch. W04.B requires a demonstrated missed path before assigning files.
Neither qualification closes physical second-host acceptance.

**Later dependency order:** W03/W04 qualification gates stronger W05 retention/scope;
W07/W08 lead into W09–W11, and owned recovery sections W12 precede W13 activation.
Data-only W14 need not wait for every notification section; W15 follows W14.
Workers W17 and protected three-target W18 remain separately qualified profiles.
W23–W26 maintenance uses W16/W19/W20/W22 rather than a second extension backlog.
W27/W28 stay conditional on their named consumer gates even after a successful release.

### Aboiteau native consumer intake — 2026-11-11; rechecks — 2026-11-12

The intake captured the earlier `cf-opencode` generic filesystem-store path as a
historical gap. B2 later integrated native Workspace prepare/identity/readiness,
and the consumer plan records B2 native-amd64 CI and C2 R2 recovery as passed.
The current controller source matched the cached image used for two local
rechecks. See the [consumer requirements and outcome](../design/aboiteau-native-consumer.md),
[first review](../reviews/2026-11-12-aboiteau-consumer-recheck.md) and
[retry review](../reviews/2026-11-12-aboiteau-consumer-retry.md).

Both QEMU full-smoke attempts on the local aarch64 Docker daemon failed before
full completion. The first stopped at its final container-state observation;
the authorized retry stopped before the lifecycle stream, with a main-container
OOM event recorded. Neither result establishes a specific consumer bug. After
the authorized Docker Desktop restart, the earlier and retry-owned containers
were confirmed absent. The 32 host contract tests passed separately. These
attempts do not replace prior native-amd64 CI or C2 evidence, and do not close
the local consumer container-smoke, second-host/protected ACL or W22 repeat-use
gates. Public native W26 editing was subsequently released in v0.4.0; this old
consumer failure does not reopen that release gate. No consumer source, cloud resource or model changed or
ran. Stow owns storage; the consumer owns execution, authorization and external
persistence.

#### Aboiteau handoff trial

On 2027-01-01 the Chief checked Aboiteau's [controller and image](https://github.com/chester-hill-solutions/cf-opencode/tree/feae09ecb0be7274f5911495d436db19db39102d).
The Dockerfile pins published 0.4.4 npm binaries with fixed SHA-512 digests.
`PORT-4-STOW-HANDOFF` keeps that pin until stable Blood. The Chief
verified the ARM64 package and its executable, then compared it with the
exact `b02aeb21` Linux ARM64 artifact. The isolated trial used the
consumer's unchanged workspace parser, Blood Wasm module, request signer
and probe client. Both binaries passed identity, descriptor readiness,
signed writes, restart, secret rotation, readback, stale `If-Match`
refusal and four synthetic files owned by 1001:1001.

**Handoff failure.** The consumer's `scripts/stage-native-handoff.py`
accepted 0.4.4 but rejected the candidate's `ws_` plus 32 hex digits
at its 16-digit check. The candidate also records two explicit zero
checkpoint limits outside the old registry allowlist. A proposed local
consumer patch accepts exactly 16 or 32 hex digits and permits the two
extra fields only together as integer zeroes. Six consumer tests passed.
The patch is retained as `@blob:w21-aboiteau-handoff` (SHA-256
`6f5b061ae18410f3738c01dee9fa98c6bfc64e8b5540652cc1d71860c065577d`).

**Retry.** Two fresh Linux ARM64 guest boots on one physical Mac used
the adapted sender and receiver with each version separately. After
SIGKILL of the extraction child between workspace and state, a fresh
retry of both archives preserved workspace identity, file contents,
UID:GID 1001:1001 and mode 0644. Signed reads and stale-write refusal
passed after restore. See `@blob:w21-aboiteau-linux-arm64` and
`@blob:w21-aboiteau-retry`. The consumer checkout and pins are unchanged.

**W21 remains open.** This synthetic subset omits a full controller
deployment, Git revision continuity, protected customer recovery and
a second physical host. Before repinning, the consumer owner must
integrate the reviewed adapter, qualify the published stable bytes in
the real image, verify `.git` and `.stow`, committed revision, backup
and rollback, and record the hosted interrupted-handoff result.
Keep W22 repeat use separate.

### Legacy item disposition

| Previous IDs | Reconciled disposition |
| --- | --- |
| S0-1 | Local defects repaired; preserve regression/provider evidence through W16/W20. |
| S0-2, S0-3 | Existing authority/confinement locally implemented; ADR/policy/host qualification goes to W01/W04/W16/W20. |
| S0-4 | Existing local corpus/coverage retained; uncovered resume/client/provider evidence goes to W06/W16/W20. |
| S0-5, S0-6 | Request/transport bounds and standards locally pass; broaden measured workload evidence in W16, maintain gates in W20. |
| S0-7 | Shared capture/publication/cleanup and checkpoint receipts locally implemented; preserve semantics while extending W03/W05/W12. |
| S1-1, S1-2, S1-3 | Baseline facade/portable-v2/Git direction implemented; scoped additions W05, workload/host evidence W16/W19/W20. Self-contained Git bases and enhanced deltas stay deferred. |
| S1-4 | Standing registry policy complete; new dependency/budget/reserve work W03. |
| S1-5 | Existing cost measurements retained; further transfer/resource evidence W06/W16. |
| S1-6 | Core notifications/readiness/codecs/diffs/webhooks W08–W11; portable sections W12. |
| S1-7 | Trusted identity/policy/scope enforcement W01/W04/W05 plus all delayed-operation checks. |
| S1-8 | Encrypted records/lifecycle W07, recipient and recovery envelopes W14/W15. |
| S1-9 | Dependencies W03, portable state/takeover W12/W13, encrypted recovery W14/W15. |
| S1-10 | Conditional prerequisite complete; richer identity/guarded save W01/W02 and input-basis readiness W09. |
| S2-1–S2-5 | Pipeline/version preparation retained; actual release, installs, providers and docs W20. |
| S3-1–S3-3 | Local adapter/caller/receipts and meaningful local model work retained; interruption/Linux/MCP caller acceptance W19. |
| S4-1 | Meaningful fixture/transfer/agent evidence W06/W19/W21. |
| S4-2, S4-3 | Independent adoption and investment decision W22. |
| S4-4 | Workers spike and three-target qualification W17/W18. |

### Release and product acceptance

- Select and document the supported profile and scenario traceability. Required checks
  cannot silently skip. Preserve pinned SDKs, explicit unsupported operations and formats.
- At the actual release revision pass native unit and concurrency tests, all applicable local conformance,
  language/WASM/caller tests, raw auth/protocol/run-through/outbox checks, standards and
  reproducible artifacts. Keep rehearsal and publication receipts separate.
- Preflight and verify exact artifacts before publication; handle partial retries by
  identity and distinguish missing packages from lookup errors. Verify actual published
  anonymous consumers afterward before declaring release complete.
- Retain separate revision-bound disposable AWS S3, R2 and custom-profile evidence for
  required conflict/retry/restart/multipart cases and cleanup. Use isolated short-lived/
  session credentials; missing credentials block the claim. Any exception needs an
  explicit recorded scoped decision, not application credentials or a silent skip.
- Check secret-safe logs/metrics, local credential separation, shutdown, artifact contents,
  checksums, versions/tags and actionable legacy-record refusal. No silent migration.
- Product completion additionally requires usable movable saved state, current supported
  metadata/modes/deletions, real caller continuation on the supported second host,
  meaningful fixture use and W22 repeat use. A release is not proof of product fit.

### Deferred and transferred scope

Execution registries, model brokers, sandbox/CPU allocation, full chat/process-memory
restoration, hosted accounts/scheduler/remote MCP, automatic forced takeover, general
collaborative editing and AWS ACL/IAM/SSE APIs are not scheduled. Further streaming/index/deduplication optimization,
new compilers, extra hosts/handles/pools, Windows expansion, self-contained Git base
bundles and enhanced deltas require a measured named need and supported contract.
The retired custom S3-client replacement and old release ladders remain retired.

Native/Workers/Railway adapters and resource ACL/encryption are specifically authorized
by the accepted foundation scope; they do not reactivate every earlier deploy-anywhere
proposal. Preserve existing browser persistence. Collaboration is transferred to its
own repo; optional public Stow integration does not make Stow its execution owner.

## 7. Handover items for engineering, enumerated

1. [M45](#m45-qualify-blood-0028-separately) retained the current toolchain.
   [M46](#m46-measure-mcp-preview-body-opens-independently-of-descriptor-numbers) passed on both toolchains.
   [M47](#m47-qualify-tls-client-and-server-migration) retained 0.0.26.
   [M48](#m48-verify-a-fieldbook-read-and-identify-its-source) passed locally.
   [M49](#m49-report-readiness-after-worker-startup) passed on both hosts.
   [M50](#m50-check-required-objects-together) passed locally.
   [M51](#m51-protect-selected-copies-within-a-budget) passed locally.
   [M52](#m52-explain-synchronization-offline) passed locally.
   [M53](#m53-recover-interrupted-work-deliberately) passed locally.
   [M54](#m54-accept-caller-defined-collections) passed locally.
   [M55](#m55-expose-reusable-blood-operations) passed locally.
   [M56](#m56-use-offline-collections-in-pantry) passed locally.
   [M57](#m57-qualify-interrupted-writes-and-restart) passed locally.
   M58 requires fresh Railway authorization and budget.
   [M59](#m59-refuse-unsupported-versioned-deletes) passed locally.
   [M60](#m60-separate-local-and-remote-validators) passed locally.
   [M61](#m61-close-silent-protocol-gaps) passed locally.
   [M62](#m62-preview-and-exclude-checkpoint-inputs) passed locally.
   [M63](#m63-exercise-portable-requests-from-both-clients) passed locally.
   [M64](#m64-rehearse-installation-and-recovery) reproduced the HTTP 507
   failure on both hosts. [M65](#m65-carry-the-http-507-patch-in-standard-app-builds)
   corrected the standard build. See the [latest local checks](#pre-release-follow-up-build-and-provider-checks)
   and [W21 trial](#aboiteau-handoff-trial). Keep the stable
   release, website, provider and publication holds in place.
   For subsequent work, attach the failing input or characterization, control,
   result, reviewer and stop decision. Use disposable copies.
   Back out isolated changes on regression; keep the evidence. Restore only a
   stopped, untouched backup with its matching binary. Reconcile subsequent edits
   before switching stores. Never downgrade a modified store in place.
   Update the owning W item here with exact changed API/profile, revision,
   platform and evidence. Do not maintain progress checklists in retired proposal bodies.
   For Blood, attach the failing case, passing control, final test and rollback result.
   Name the reviewer, any unresolved risk and the next dependent change.
2. W01 is complete: use the amended ADR 0010 and shared admission contract for
   W02/W04. The plan authorizes no silent breaking removal or unenforced permission;
   retain per-profile qualification and explicitly track the legacy lifecycle gaps.
3. Implement small native slices through the existing core. Each owning subsystem
   defines its bounds, durable outcome/replay contract and capability refusal before
   wrappers/export sections/host adapters consume them.
4. Verify behavior through real public consumers and shared fixtures. Include stale saves,
   changed input basis, lost replies, cleanup holds, full budgets/physical failure,
   warm denial/outage, interrupted key rotation, delayed fetch/release, encoded limits,
   source restart/two owners/old backups and wrong recipient/recovery keys as applicable.
5. Keep evidence gaps separate from bugs. A source observation requires reproduction
   before a compatibility-changing fix. Scope same-store/native results precisely;
   neither compilation nor synthetic local smoke tests prove cross-host/production behavior.
6. Keep [planning index](planning-index.md) as a document disposition map only. Prior
   detailed designs retain stable paths/anchors; accepted ADRs and current usage remain
   active references. The [previous queue](../history/plan-before-foundation-consolidation-2026-09-29.md)
   is frozen history, with every old item accounted for above.
7. For documentation-only edits run `git diff --check`, `make check-doc-links`
   and `make check-adr-index`. Implemented slices additionally use their affected
   source tests and revision-bound integrated CI; document validation does not
   refresh native/model/provider evidence. Backout is a documentation revert or
   the owning implementation commit's reversal, preserving historical receipts.
8. Treat publication, deployment, provider mutations and consumer integrations as concrete
   later work with their applicable authorization/evidence. This reconciliation performs
   none of them and does not reopen settled interview choices.
