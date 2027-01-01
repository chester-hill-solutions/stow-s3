# Portable workspace usage

Use native workspaces for file editing, checkpoints, capture recovery, S3 access and local MCP tools.
Native downloads have included workspace APIs since v0.4.0.
The Go SDK is retired. Go examples and runtime methods below describe the
[frozen source](../development/post-rc6-zero-go.md#consumer-bridge).
For current guarded object edits, use [native object MCP](#native-object-mcp). See the [v0.4.1 patch notes](../releases/v0.4.1.md)
for the checkpoint policy-mode correction.
The TypeScript client is published as `@chester-hill-solutions/stow-s3@0.5.1` on npmjs.
Python wheels are not published to PyPI in 0.5.1; use a source checkout for Python.
Native package targets are macOS and Linux on arm64/x64.
Windows workspace capture is unsupported by the current rooted-read implementation.
<!-- repo-only:start -->
The [canonical plan](../development/storage-foundation-plan.md) owns current
release qualification and remaining work.
<!-- repo-only:end -->

## Workspace lifetime and S3

Historical Go callers used `Workspace.Facade()` to borrow the existing runtime's loopback S3
endpoint. `Close` drains HTTP before closing the runtime and releasing liveness.
Concurrent facade calls return the same endpoint. `Workspace.Destroy` requires
`EnvironmentDestroy` in the handle's resolved authority, even after `Close`.
`ReadOnly` and `ReadWrite` withhold that permission; closing a handle does not grant
deletion. `DestroyRegisteredWorkspace` and the explicit CLI destroy command are
ambient registry administration for a trusted host. They preserve live/adopted/
protected-directory refusal and do not widen issued handles or rewrite saved grants.
Files written by the host are
reconciled before quota-sensitive API mutations; quotas cannot prevent arbitrary
host filesystem writes.

```sh
stow-s3 workspace serve --id WORKSPACE_ID --registry-dir /absolute/registry
```

This process owns the workspace until shutdown. Its readiness descriptor contains
local S3 credentials: treat it as a capability, not a public log. TypeScript
`serveWorkspace` and Python `serve_workspace` provide the same lifetime. Closing
these handles preserves the workspace. A second owner is refused.

## Conditional object saves

Go `PutOptions` supports `IfMatch` and `IfNoneMatch` at the runtime/store write gate. Use the ETag from a read for `IfMatch`, or `IfNoneMatch: "*"`
for creation only when absent. A mismatch returns `ErrPreconditionFailed` without
replacing current bytes. Empty conditions retain unconditional writes.

`Runtime.Capabilities().ConditionalWrites` reports support. A supplied custom `Store`
must implement `ConditionalWriteStore` and return true only if it enforces conditions
atomically with its write. Otherwise conditional calls return
`ErrConditionalWritesUnsupported`; unconditional calls remain compatible. Memory and
workspace runtimes advertise support. Supplied stores, including filesystem
implementations, need explicit opt-in; existing internal filesystem condition support
does not qualify an arbitrary custom store.
The WASM/TypeScript embedded bridge exposes the same content-ETag contract and
refuses conditions against older hosts that do not advertise support.

These checks compare content ETags, not metadata or every intervening revision.
They do not coordinate arbitrary host writers or provide a committed-write replay
receipt after a lost response. Use managed saves below when metadata changes must also invalidate an observation.
Filesystem receipts support bounded recovery.
<!-- repo-only:start -->
Wrapper support and declared-input checks remain open in [W02/W09](../development/storage-foundation-plan.md).
<!-- repo-only:end -->

## Managed saves in native storage

The examples in this section use the retired Go runtime. For the current
CLI, see [native object MCP](#native-object-mcp) and the [filesystem
layout](filesystem-store.md).
An observation includes an opaque `SaveCondition` bound to that runtime and exact
bucket/key. Saving compares the managed record generation, content and logical
metadata at the store write gate. A metadata-only or same-byte managed replacement
invalidates an earlier observation, even when the ETag remains unchanged.

```go
object, condition, err := runtime.ReadForSave(ctx, bucket, "report.txt")
if err != nil {
    return err
}
// Edit a caller-owned copy, or create when condition.ObservedAbsence() is true.
result, err := runtime.SaveObject(ctx, bucket, "report.txt", edited, stow.SaveOptions{
    Condition: condition,
    PutOptions: stow.PutOptions{ContentType: object.ContentType, Metadata: object.Metadata},
})
if errors.Is(err, stow.ErrSaveConflict) {
    // Reread and reconcile; current bytes were not replaced.
    return err
}
if err != nil {
    // result.Outcome distinguishes known refusal from an unknown effect.
    return err
}
_ = result.Object
```

Reading a missing object in an existing bucket returns an explicit observed-absence
condition. An empty condition is invalid. For deliberate unconditional replacement,
set `SaveOptions.Condition` to `stow.ReplacementCondition()`; current write authority and quotas still apply.
Do not mix managed conditions with legacy `IfMatch`/`IfNoneMatch` options.

The result uses `SaveCommitted`, `SaveNotCommitted` or `SaveUnknown` independently
of the error reason. Memory commits are volatile and retain no save receipt.
Tokens are native values bound to the open runtime, cannot be serialized for a
bridge, and do not confer permission. Workspace and custom public stores refuse
with `ErrGuardedSavesUnsupported`, including stores qualified for ETag conditions.
The native object MCP profile below wraps these managed saves. WASM, in-process
TypeScript and S3 have no managed-save API.

<!-- repo-only:start -->
Resource ACLs and declared-input publication remain target work in the [shared contract](../storage-admission-contract.md).
<!-- repo-only:end -->

### Filesystem save receipts and recovery

`OpenFilesystem` owns an exclusively locked local directory on macOS or Linux.
It stores body and logical metadata in one object record. `Reset` is unavailable;
`Close` preserves the directory and releases ownership. Set quota and operation
mask options at open, and use normal bucket creation before the first save.

New objects use protobuf metadata followed by raw payload bytes in one atomic record.
Existing JSON records remain readable and change format only when overwritten.
Older Stow versions cannot read the new records.

```go
runtime, err := stow.OpenFilesystem(stow.FilesystemOptions{
    Dir: "/absolute/owned-object-store",
    Options: stow.Options{MaxBytes: 1 << 30, MaxObjects: 10000},
})
if err != nil { return err }
defer runtime.Close()
// Persist this caller-generated key and intended save meaning BEFORE calling.
requestKey := "caller-generated-unique-key"
_, condition, err := runtime.ReadForSave(ctx, bucket, "report.txt")
if err != nil { return err }
result, err := runtime.SaveObject(ctx, bucket, "report.txt", edited, stow.SaveOptions{
    Condition: condition, RequestKey: requestKey,
})
if result.Outcome == stow.SaveUnknown {
    // Also available after closing/reopening this same owned directory.
    result, err = runtime.ResolveSave(ctx, bucket, "report.txt", requestKey)
}
```

Check `Capabilities().DurableSaveRequests`. A nonempty `RequestKey` requires this
capability and current read/write authority; `ResolveSave` needs current read
authority. Reusing a key with different resource, guard, payload or logical options
returns `ErrSaveRequestConflict`. Within the same runtime, replay with the original
condition returns retained original metadata and `Replayed: true` without replacing
newer bytes. Opening still refuses a directory whose current usage exceeds the
configured opening quota; use an admissible quota to obtain a resolution handle.
After restart, resolve the saved key: an old condition cannot bind to
the new runtime. Do not fabricate a fresh expectation to blindly retry an uncertain
save. Missing receipts return `SaveUnknown`, never proof of no effect.

Recovery verifies a matching publication before acknowledging commitment. An
unresolved publication pauses all managed mutations, including legacy puts,
deletes and multipart operations; reads and resolution remain available. Recovery
does not automatically apply the intended body. Receipts retain metadata, not a
historical body; fetching the object later returns its current contents.

Retention is bounded to 1024 terminal entries, 8 MiB of encoded bookkeeping
admission, 64 KiB per entry and one pending slot. New keyed saves refuse when
retention is full; required evidence is not automatically expired. This is a
logical reserve, not preallocated disk space. Files and receipts are plaintext.

Before reaching either retention bound, start a fresh store generation at a new
directory and retain the old directory for receipt resolution. Carry forward only
verified current objects through the object API, without copying store identities
or journals; request keys remain associated with their original store. Budget for
retained evidence and migration staging: rotation does not reclaim receipt space.
Do not delete receipts or reuse a pending request key in the new generation to
make an unknown effect look like a fresh operation.

An unresolved `publishing` entry remains blocked if the recorded publication
cannot be verified. Preserve its journal and object record, stop writers and resolve
the original request before proceeding. Resolution is observation, not permission
to reapply the body. A retirement API would need caller acknowledgement of the
replay window, terminal-only eligibility, recovery-hold checks and a durable
tombstone; no automatic retirement or outcome override is provided.

A settled journal is not a blocked workspace. `workspace resume`, `workspace serve`
and `workspace destroy` classify the journal before opening: matching identity with
no pending record opens normally, and a second editing session adopts the journal
rather than refusing it. Only a pending or unverifiable record refuses those
surfaces, and `mcp --workspace-edit --recover-file-saves` is how it is resolved.
Do not delete `.stow/file-saves` to make a workspace openable; that discards the
evidence the refusal is about.

<!-- repo-only:start -->
The [receipt lifecycle proposal](../design/receipt-retirement-proposal.md) specifies the
archive ordering, replay behavior, bounded admission and decision required before
adding retirement.
<!-- repo-only:end -->

Arbitrary host edits, directory copies, shared-host fencing, pre-enrollment ABA
history and physical power-loss qualification are outside this profile.
Successful managed filesystem mutations update object and multipart accounting incrementally.
Opening, changed store revisions and uncertain mutations reconcile authoritative accounting.
Unresolved publication keeps reads and receipt resolution available while refusing mutations.
The public runtime returned by `OpenFilesystem` has no `RefreshUsage` method.
Editable workspaces retain conservative reconciliation and their separate refresh operation.

<!-- repo-only:start -->
Local evidence is recorded in [the implementation receipt](../history/implementation/implementation-2026-09-30.md).
<!-- repo-only:end -->

## Portable capture and reconciliation

```sh
stow-s3 workspace checkpoint --id WORKSPACE_ID --registry-dir /absolute/registry \
  --portable --request-key CALLER_GENERATED_RANDOM_KEY --timeout 30s \
  --max-bytes 1073741824 --max-files 100000
```

Persist the key and exact options before calling. Pause all writers first.

After an uncertain reply, use `--resolve` with the same arguments.
Resolution creates no new checkpoint.
The response includes `version`, `result` and a typed `error` on failure.
Success has `result.outcome=committed` and `result.checkpoint.id`.
Check the exit status as well as JSON.
Do not retry option conflicts or permanent failures as new captures.
Receipts remain valid only while retained.

The shared Go APIs are `CaptureCheckpoint` and `ResolveCheckpoint`, with
`CheckpointRequest{Key, Options}`. `CheckpointOptions.PortableObjects=true` selects
the new format. Plain `CheckpointOf` and `Workspace.CreateCheckpoint` still accept
file-only capture by default. All capture paths share locking and publication.

Publication synchronizes staged payloads, manifest, receipt and directories before
acknowledging durability on supported local filesystems. An error after rename
can have an unknown durable outcome; resolution verifies the saved payloads and
reestablishes the synchronization barrier. Locking failure is an error. This is
not a snapshot primitive for actively changing arbitrary filesystems.

### Direct capture with a stored policy

For a policy-checked capture, use direct mode:

```sh
stow-s3 workspace checkpoint --id WORKSPACE_ID --registry-dir /absolute/registry \
  --policy /path/to/revision.json --portable
```

The native CLI binds the local administrator's environment permissions and reads
the named policy for each capture admission. A missing, damaged or expired named
record is an error; an explicit policy denial is a distinct refusal. With no
`--policy` flag, the legacy unscoped profile applies.

`--policy` cannot be combined with `--request-key` or `--resolve`; those
combinations refuse before reading or creating a receipt in the development
CLI. Published v0.4.0 ignores the policy flag in receipt mode; use direct capture
for policy enforcement on that release. The receipt workflow above has no
policy-aware capture/resolve contract. Direct mode has no keyed
lost-reply resolution, so an error can leave an unknown capture outcome.

A policy revision changed before the next admission is observed. An already
admitted capture is not cancelled by a later revision. This is a local file-backed
policy source, not an authenticated multi-tenant service or OS sandbox; ordinary
host file access still requires external enforcement.

## What travels

| Profile | Preserved |
| --- | --- |
| v1 file checkpoint | Selected regular files, modes and hashes |
| v2 portable checkpoint | Files, logical object bytes, bucket membership (including empty buckets), content type, user metadata, valid checksums, relative working directory and declared Git provenance |

Private `.stow` state, credentials, multipart staging, `.git`, process memory and
external effects do not travel. Sensitive-path exclusions apply to object keys as
well as files. Host edits invalidate stale checksums while declared content type
and user metadata are retained. Restore reconstructs destination storage state;
original object version IDs and multipart ETags are not guaranteed.

The archive contains a versioned manifest and safe generated payload names.
Readers refuse unsupported formats and malformed references. v1 stays readable.
`ComparePortableCheckpoints` reports file, bucket and object/metadata changes.
File-only diff and delta APIs refuse v2 instead of dropping object state. Enhanced
delta transport is deferred.

Existing CLI handoff/export/adopt commands accept v2. A file-output handoff stores
its archive reference relative to the document; move both together unchanged.
Go `ExportHandoff` creates a new self-contained bundle directory atomically;
`AdoptHandoff` reports a retained import if later destination restoration fails.
Handoff operations are not automatically retried.

For Git-aware continuation, `RestoreCheckpointWithGit` accepts explicit local
repository mappings containing the recorded commits. It recreates HEAD/index
without checking base files out over captured deletions. No transported URL triggers
a fetch. Restore records origin provenance under a new workspace identity; capture
a local baseline before starting a new parent chain.

## Retention

`SetRegistryPolicy` records standing workspace-count, checkpoint-count and payload
byte caps. Zero means unlimited. `GetRegistryPolicy` reads them. Registration,
capture, import and delta publication share admission. No automatic eviction is
performed. `DeleteCheckpoint` refuses retained descendants and coordinates with
active capture/read operations; deleting a checkpoint deletes its replay receipt.
These policy and deletion APIs belonged to the retired Go SDK.

## Native object MCP

The object profile gives MCP callers guarded object editing and retained resolution
through the existing native binary. It owns one filesystem object store and one
configured bucket. Use a dedicated [Blood data directory](filesystem-store.md).

```sh
stow-s3 mcp --object-dir /absolute/owned-object-store --bucket reports \
  --create-bucket --max-bytes 1073741824 --max-objects 10000
```

`--create-bucket` explicitly creates the configured bucket if missing. Omit it when
requiring an existing bucket. `--read-only` permits reading and resolving prior
saves; it refuses saves and cannot be combined with bucket creation. Object mode
refuses workspace registry/ID, export/adopt and capture-only flags. MCP clients
choose object keys within the configured bucket; they cannot select host paths,
other buckets, backends or authority.

| Tool | Caller workflow |
| --- | --- |
| `stow_object_read_for_save` | Read bounded bytes/metadata or observed absence and obtain an opaque edit token. |
| `stow_object_save` | Supply exactly one `observation_token` or `replace: true`, plus the persisted `request_key`, key, base64 data and logical options. |
| `stow_object_resolve_save` | Resolve the original key/request key after an uncertain reply or host reopen; it starts no new save. |
| `stow_object_release_observation` | Release an edit token after inspection or terminal handling; object data and receipts remain. |
| `stow_object_capabilities` | Inspect persistence, read-only state and adapter limits. |

Persist a unique request key and the complete intended save before calling. Live
retries preserve the original token, key, bytes and options. After token expiry or
host restart, resolve the original request key. A new read is a new observation;
it does not prove an earlier uncertain save had no effect. Deliberate replacement
is explicit and still checks current authority and quota.

The version-1 object result keeps effect outcome separate from its error reason and
MCP `isError`. Only `outcome: "committed"` proves a save. An absent valid effect
result, including MCP validation/transport failure, leaves a keyed save unknown.
`available` reports whether requested read/receipt information is included; receipts
retain original metadata, while later reads return current bytes. No old body is held.

Bodies are limited to 64 KiB, observations to 256 with a 15-minute lifetime, admitted
tool calls to eight, tool names to 128 bytes, raw tool arguments to 256 KiB and complete encoded tool results
to 256 KiB. Hosts can narrow
body/observation limits with `--max-object-bytes` and `--max-observations`. Stdio
requests have a 1 MiB line limit. These payload limits do not imply an RSS ceiling
or streaming filesystem decoding. See the [object MCP contract](../contracts/object-mcp-contract.md)
for tool arguments, results and limits. This is a native object-record profile;
resource ACLs, encrypted storage and workspace-host-edit coordination remain open.

## Local MCP

```sh
stow-s3 mcp --registry-dir /absolute/registry --workspace-id WORKSPACE_ID \
  --timeout 30s --max-bytes 1073741824 --max-files 100000 \
  --export-root /absolute/existing-transfer-dir \
  --adopt-root /absolute/existing-destination-dir
```

The optional roots enable handoff export/adopt. Without them, the server offers
workspace inspection, capture, resolution, checkpoint inspection and diff. Tool
arguments cannot replace the configured registry or widen limits. Transfer names
are direct children of configured directories, and imported team values cannot
change registry scope. Treat these directories as caller-owned; adapter scope
checks do not isolate the host OS against another process changing paths.

Save and checkpoint tools return structured data and matching JSON text, including
typed failures. Stdio stdout contains protocol only. The workflow guide is
available at `stow://guides/checkpoints/v1`. The standalone MCP server runs in
Blood. Closing the connection preserves stored data.

To ensure a save between turns, the host must require a confirmed save before admitting another prompt.
An agent choosing when to call a save tool cannot guarantee this boundary.

<!-- repo-only:start -->
The [OpenCode example](../../examples/opencode/README.md) implements an experimental caller.
<!-- repo-only:end -->

## Cost and scope

Captures store full payload copies. Retaining five checkpoints costs roughly five copies plus manifests.
Measure your working set before choosing a capture deadline.

<!-- repo-only:start -->
Captures currently store full payload copies. With tests stopped on the local
macOS arm64 host, five-run measurements were:

| Working set | Median | Observed range |
| --- | --- | --- |
| 256 files / 8 MiB | 129 ms | 124–185 ms |
| 4,096 files / 64 MiB | 1.74 s | 1.53–11.10 s |

The large run included an 11.10-second first capture. The median is not a latency bound.
Capture uses at most eight copy workers and sixteen file flushes.
It waits for each barrier before verification and publication.
Five retained checkpoints cost roughly five payload copies plus manifests.
A tested parent-file sharing experiment was removed because it slowed saves on this filesystem.

Measure the actual working set before turn-by-turn use and choose a bounded
deadline accordingly. Transfer time, peak RSS and a second host remain separate
checks. These measurements are not service-level promises.
<!-- repo-only:end -->
Per-request body limits and storage quotas do not imply a process memory ceiling.
Stow's filesystem checks protect supported storage operations; arbitrary processes
with host access remain outside this boundary.

<!-- repo-only:start -->
See [implementation evidence](../history/implementation/implementation-2026-09-29.md) for validation and outstanding limits.
<!-- repo-only:end -->
