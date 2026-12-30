# Stow user journeys · 26 December 2026

**Follow-up:** the four Must items and the [Explorer and folder access improvements](#explorer-and-folder-access-follow-up) have since been exercised.
See [acceptance results](#acceptance-results) for the tested builds and limits.
The original findings describe the checkout before those changes.

**First change: take deletion out of the website’s copyable export example.** A failed export can currently be followed by `workspace destroy` in an ordinary shell. An operator could lose the working directory and the checkpoints they were trying to keep. End the example with verification. Make disposal a separate, deliberate decision.

For an agent operator, the next three questions are **Did the write land? Which version can another agent open? How do I get the host into the right directory?** The answers span the terminal, the host, Explorer and the saved records. The biggest opportunities are at those transitions.

[Setup](#1-choose-and-prepare) · [Saving](#3-save-a-change) · [Recovery](#6-recover-the-right-state) · [Handoff](#7-continue-on-another-host) · [Other surfaces](#supporting-journeys) · [Priorities](#priority-matrix) · [Acceptance backlog](#user-stories-and-acceptance-checks)

## Scope and evidence

This maps user goals across the public product, integrations and runnable examples in `0427e5b9` plus the local Explorer changes. Agents and their operators take priority. Developers, reviewers and storage administrators appear where they launch, consume, move or maintain the work.

- **Observed previously:** all seven [Explorer profiles](../../extensions/stow/explorer/UAT.md) passed against the local macOS ARM64 build in Chrome, including touch emulation. The existing extension run included [editing recovery](../../extensions/stow/test/workspace-editing.test.mjs) and [receiver continuation](../../extensions/stow/test/checkpoint-transfer.test.mjs).
- **Traced here:** checked local CLI help, public contracts, source, guides, host configurations and test assertions. The React scanner found six package workspaces and zero framework routes, pages or components. A separate extension scan also returned zero. The [static site manifest](../../site/docs.mjs), [Explorer state](../../extensions/stow/explorer/index.tsx), [MCP app](../../extensions/stow/src/app.ts) and command dispatch supply the missing navigation.
- **Limits:** this is a journey review. Friction and priority are hypotheses. No user interviews, live provider tests, new cross-machine run or production changes. A linked test describes existing coverage unless marked as observed. Proposed acceptance cases below still need execution.
- **Versions:** the [release notes](../releases/v0.5.0-rc.5.md) identify 0.4.4 as stable and 0.5.0-rc.5 as a native prerelease. Explorer requires this checkout’s build; the local version string alone cannot establish availability. Check `ui --help` before directing a user there.

## Choose the right continuation

| What the operator actually needs | Starting evidence | Action | Verify before continuing |
| --- | --- | --- | --- |
| Continue the latest local edits | Original registry, team and workspace ID, or a local handoff | `workspace resume` | Same identity, correct working directory; edits may postdate every checkpoint. |
| See exactly what was saved | Workspace and retained checkpoint IDs | Explorer saved view or selected-checkpoint MCP resources | Saved identity and required bytes; a current reference can change. |
| Recover an earlier tree locally | Retained checkpoint and a fresh destination | `workspace restore` | New identity and expected files; original work remains intact. |
| Continue on a different machine | Handoff document **and** archive | Transfer together, verify, `workspace adopt`, capture a receiver baseline | New workspace, original provenance, receiver-owned checkpoint and readable saved bytes. |
| Recover an uncertain write | Original request key and operation details | Resolve the original save or capture | Confirm the recorded outcome; matching current bytes alone cannot establish it. |
| Move an old filesystem object store | Stopped, eligible 0.4.4 store and backup | Offline `migrate` on a working copy | Read-only verification and a separate rollback copy. Workspace archives serve a different purpose. |

## Primary journeys

Diagrams show choices an operator makes, including recommended verification steps. They do not imply automatic transitions or extra Explorer controls. CLI workspace verbs below follow `stow-s3 workspace`.

### 1. Choose and prepare

**Trigger:** a developer wants an agent’s changes to survive exit. The agent needs a directory and a way back.

```mermaid
flowchart TD
  A["Website, README or agent instructions"] --> B{"What must survive?"}
  B -->|Nothing after the test| C["Scoped S3 session"]
  B -->|Named objects| D["Owned store and bucket"]
  B -->|Task directory| E["Check version and doctor"]
  E --> F["Declare inputs, working directory and registry"]
  F --> G["Prepare and inspect launch result"]
  G --> H{"Required inputs present?"}
  H -->|No| I["Review exclusions, paths and limits"]
  H -->|Yes| J["Start agent in returned working directory"]
```

1. On [Overview](../../site/index.html), select **Find your use case → Agent workspaces**. Follow **Documentation** for installation and **APIs** for the client. Agents enter through [agent.md](../../site/agent.md), [llms.txt](../../site/llms.txt) or the [Stow skill](../../skills/stow-s3/SKILL.md). Confirm suitability and installation permission.
2. Run `stow-s3 --version` and `stow-s3 doctor`. In the [task manifest](../contracts/task-manifest.md), specify a new root under an existing parent, declared local inputs or Git refs, and optional team, limits and working subdirectory.
3. Run `prepare --manifest task.json`. Check seeded files, exclusions and commits. Retain workspace ID, registry base, team and `working_directory`. Resolve relative paths from the manifest directory. The host launches the agent.
4. If the ID is lost, `list` in the same partition identifies candidates by directory, ID and last use. Check readability before choosing one. If the default registry is empty, check the configured team before preparing a duplicate.

**Friction:** the [README example](../../README.md#a-workspace-end-to-end) uses `root`, valid for its flat example. A nested checkout needs `working_directory`. A CLI team uses base registry plus `--team`; Explorer opens the effective `teams/TEAM` directory. Re-entering both forms invites double nesting. **Backlog D.**

### 2. Give a host the right access

**Trigger:** a user wants to show an agent a file, attach context or allow a guarded edit.

```mermaid
flowchart TD
  A["Configure host and check advertised capabilities"] --> B{"Which data?"}
  B -->|Object| C["Object directory and exact bucket"]
  B -->|Current file| D["Workspace ID, registry and read roots"]
  B -->|Saved file| E["Select checkpoint and read roots"]
  C --> F["Browse or use object tools"]
  D --> G{"Task?"}
  G -->|Read| H["Use resources or workspace App"]
  G -->|Write| I["Separate editing profile with write roots"]
  E --> J["Read saved resource or verified ranges"]
  F --> K["Confirm scope and bytes"]
  H --> K
  J --> K
```

1. [Claude Code, Codex and OpenCode](../guides/agent-hosts.md) register the executable and explicit scope. The Claude guidance plugin leaves server setup to the operator. The [local extension configurator](../../extensions/stow/README.md#codex-and-local-chatgpt-work) creates a separate read-only plugin copy for compatible hosts. Check actual tools and resources after reconnecting.
2. For a single bucket, use object mode. For a prepared workspace, select `--workspace-files` with relative read roots. Choose `--resources-only` to omit tools and prompts. Checkpoint tool grants are independent of file read roots. Stdio and configured HTTP transports still need the intended profile.
3. In a compatible App host call `stow_browser` or `stow_workspace_browser`. Page, preview, select up to ten references and update composer context. Verify the selection before sending. Without the host bridge, use advertised resources. Attachment does not send a prompt.
4. For immutable bytes select `--checkpoint-id` with workspace files. Follow the overview, tree, file or range URIs. Verify length and digest after assembling ranges. This profile has no browser. For editing, open the separately coordinated writer in journey 3.

**Friction:** a working reference follows current bytes. A checkpoint URI pins a file but grants no access. A host that can render the App may still lack composer updates. The [workspace view](../../extensions/stow/src/workspace/WorkspaceView.tsx) and [saved resource guide](../guides/checkpoint-resources.md) describe distinct routes. **Backlog G.**

### 3. Save a change

**Trigger:** an agent has read a note or object and wants to publish a replacement without losing another writer’s work.

```mermaid
flowchart TD
  A["Read for save and observe current state"] --> B["Persist intended change and unique request key"]
  B --> C["Save against observation"]
  C --> D{"Recorded outcome?"}
  D -->|Committed| E["Record generation and result"]
  D -->|Known conflict| F["Read latest and reconcile"]
  F --> A
  D -->|Uncertain or lost reply| G["Stop writing and resolve original request"]
  G -->|Proven| D
  G -->|Still unknown| H["Preserve evidence and escalate"]
  E --> I["Capture separately if continuity is required"]
```

- **Workspace:** quiesce outside writers. Use `--workspace-files --workspace-edit`, permitted write roots and `--coordination host_quiesced`. Call `stow_workspace_file_read_for_save`, then `stow_workspace_file_save` with the observation. A preview is insufficient. Release unused observations.
- **Object:** check `stow_object_capabilities`, then use `stow_object_read_for_save` and `stow_object_save`. Use the corresponding `resolve_save` tool after uncertainty. Check the returned outcome independently of the tool error flag.
- **Proof:** retain the result and generation. Resolve with the original key and target, including after restart where supported. A replay describes the original effect even if a later writer changed the bytes. A deliberate new attempt after known refusal needs a fresh basis and key.

**Friction:** the [file-save guide](../guides/workspace-file-saves.md#resolve-an-interrupted-reply) says even terminal-only records require recovery. The [host guide](../guides/agent-hosts.md), [ADR 0022](../adr/0022-a-file-save-journal-is-a-state.md) and [native barrier](../../blood/app/workspace_file_save_barrier.blood) distinguish settled journals from pending or unverifiable ones. Document version-specific behavior. Preserve the journal; use explicit recovery for a blocked edit and stop if proof remains unavailable. **Backlog B.**

### 4. Capture a resumable milestone

**Trigger:** a turn ends or an operator is about to close a session.

```mermaid
flowchart TD
  A["Pause writers and resolve pending saves"] --> B{"What must travel?"}
  B -->|Files| C["File checkpoint"]
  B -->|Objects and files| D["Portable checkpoint"]
  C --> E{"Capture contract?"}
  D --> E
  E -->|Keyed| F["Persist key and options before capture"]
  E -->|Policy required| G["Direct policy admission"]
  F --> H{"Confirmed?"}
  H -->|Uncertain| I["Resolve same request before continuing"]
  H -->|Yes| J["Record checkpoint ID, totals and exclusions"]
  I -->|Committed| J
  I -->|Unknown| K["Hold next turn for review"]
  G -->|Success| J
  G -->|Uncertain| K
```

1. Decide between a file checkpoint and `--portable` for logical objects, bucket membership and metadata. Neither carries the running process, external effects or credentials. Record task progress, next action and required inputs in ordinary included files.
2. Use `checkpoint` or `stow_checkpoint_create`. For keyed capture, persist key and exact options first. Confirm the exit status and committed result. After a lost reply use `--resolve` or `stow_checkpoint_resolve`. A direct `--policy` capture has a different contract; the current CLI refuses combining policy with keyed capture or resolution.
3. Inspect totals, exclusions, parent if supplied, and required files. Keep the saved identity separately from the agent’s task result. The [experimental OpenCode caller](../../examples/opencode/README.md) gates the next prompt on settled capture. Its `--recover` reconciles a capture without replaying the model turn. Ordinary host sessions provide no such guarantee.

**Friction:** a successful prompt, a committed file save and a confirmed checkpoint answer three different questions. A successful capture can preserve a failed or incomplete task. [Portable capture contract](../guides/portable-workspace-usage.md#portable-capture-and-reconciliation). **Backlog B, E.**

### 5. Review and compare

**Trigger:** an operator needs to know which version to trust before recovery or handoff.

```mermaid
flowchart TD
  A["Start local Explorer and open private link"] --> B{"Source?"}
  B -->|Registry| C["Select workspace"]
  B -->|Single bucket| D["Find by key prefix and preview"]
  C --> E["Working files or saved checkpoint"]
  E --> F["Page, filter, inspect and copy reference"]
  C --> G["Compare two checkpoints"]
  G --> H["Inspect changes and check version order"]
  H --> I{"Required evidence available?"}
  I -->|Yes| J["Record IDs and return to working files"]
  I -->|No| K["Check manifest or read saved ranges"]
```

1. Run `stow-s3 ui` against the intended registry. Open the printed private link. In the empty state prepare externally and choose **Refresh storage**. In the bucket profile stop other store owners first and supply `--object-dir` and `--bucket`.
2. Use **Storage → Working files** or **Saved views**. In [Browser and Preview](../../extensions/stow/explorer/views.tsx), page, filter, sort, open a folder, follow breadcrumbs and choose **Copy reference**. Bucket **Find** searches a prefix; the workspace filter covers the displayed page.
3. With two retained checkpoints choose **Compare**, verify both selectors and inspect changed entries. Compare includes bucket and object changes. File previews show before and after text. **Working files** returns to live state. Refresh also returns to working state.
4. For a scripted review, use checkpoint inspect pages and `stow_checkpoint_diff` where supported. [Native CLI diff](../../blood/app/workspace_checkpoints.blood) is file-only. For portable objects use Explorer, the [portable MCP comparison](https://github.com/chester-hill-solutions/stow-s3/blob/cb9e5b55089c5237d61f8e06004aefe4c9436bd6/conformance/bloodapp/blood_mcp_workspace_files_test.go) or Go `ComparePortableCheckpoints`.

**Friction:** Compare takes two saved versions. A working edit after the latest save is outside that comparison. A partial history scan (up to 1,000 registry manifests), a page filter, binary content or a 64 KiB preview cap can hide relevant evidence. Do not interpret missing results as proof of absence. Explorer is read-only. **Backlog E, F, G.**

### 6. Recover the right state

**Trigger:** the original agent stopped, returned unexpected results or lost its workspace ID.

```mermaid
flowchart TD
  A["Find registry, team and workspace"] --> B{"Any unresolved operation?"}
  B -->|Yes| C["Preserve evidence and reconcile first"]
  C -->|Settled| D{"Which state is needed?"}
  C -->|Still unknown| E["Stop for operator review"]
  B -->|No| D
  D -->|Latest on disk| F["Resume original workspace"]
  D -->|Saved version| G["Inspect checkpoint and restore into fresh root"]
  D -->|Only archive remains| H["Preview and import into chosen registry"]
  H --> G
  F --> I["Verify ID, working directory and sentinel file"]
  G --> I
```

1. Check that the old writer stopped. Use `list` and inspect the exact registry partition. Preserve any blocked workspace. For an unresolved managed file save use the original configured editing scope with `--recover-file-saves` and resolve the original path and key.
2. To keep later edits use `resume --id` with the same registry/team, or `resume --handoff` for a local reference. The handoff form carries its own scope. A referenced checkpoint does not rewind the original directory.
3. To recover saved bytes, verify the intended checkpoint and run `restore --checkpoint-id … --root …` into a **new** destination. For an archive use `preview` then `import` first. Verify returned identity, working directory and expected contents. Keep the old tree for comparison.
4. For an RC4 checkpoint with old permission metadata, follow the [version-specific recovery procedure](../workspace-contract.md#recover-an-rc4-checkpoint). Stop if the destination is occupied or required data cannot be verified.

**Friction:** “resume from checkpoint” can mean continuing today's edits or reconstructing yesterday's result. The safest test uses different known bytes in each. [Restore tests](https://github.com/chester-hill-solutions/stow-s3/blob/cb9e5b55089c5237d61f8e06004aefe4c9436bd6/conformance/bloodapp/blood_workspace_portable_test.go). **Backlog B, E.**

### 7. Continue on another host

**Trigger:** a second agent must continue with no sender directory or chat history.

```mermaid
flowchart TD
  A["Sender saves progress and confirms checkpoint"] --> B{"Original workspace reachable?"}
  B -->|Yes and live state wanted| C["Local handoff and resume"]
  B -->|No or independent copy needed| D["Create document and archive"]
  D --> E["Move both together and verify"]
  E --> F{"Valid pair and fresh destination?"}
  F -->|No| G["Stop and preserve source and transfer evidence"]
  F -->|Yes| H["Adopt into receiver registry"]
  H --> I["Verify new identity, working directory and inputs"]
  I --> J["Capture receiver baseline"]
  J --> K["Fresh agent reads receiver checkpoint and continues"]
```

1. Sender includes progress, next step and a known input in a confirmed capture. Use `handoff --id … --checkpoint-id … --archive … --output …`. Transfer both files with relative layout intact. A reference alone cannot reconstruct missing data.
2. Receiver checks the expected digest and `preview` output, then uses `adopt --handoff … --root …` with the receiver registry and fresh root. Where enabled, `stow_handoff_export` and `stow_handoff_adopt` use configured bundle and destination roots. Check for a retained import before retrying a failed restore.
3. Record **sender workspace → source checkpoint → receiver workspace → receiver checkpoint**. Verify required files, object metadata where applicable and the working subdirectory. Capture a local baseline before starting a receiver parent chain. Give the new agent the receiver’s authorized saved-resource scope.
4. For incremental file-only transfers, `delta` and `apply` require the named base and verified payloads. Confirm the sender’s document digest. Use a full portable transfer for object checkpoints.

**Friction:** adoption preserves source provenance while changing workspace identity. The [receiver fixture](../../examples/workspace-resources/receiver-continuation.mjs) captures again to expose receiver-owned saved URIs. [Prior direct-agent evidence](2026-11-12-checkpoint-luna-continuation.md) demonstrates same-machine continuation only. **Backlog C.**

### 8. Retire work without losing the last copy

**Trigger:** an operator wants storage back after a task, transfer or expired lease.

```mermaid
flowchart TD
  A["List ownership, TTL, readers and holds"] --> B{"Work must survive?"}
  B -->|Yes| C["Export outside workspace and verify independently"]
  C --> D{"Expected files restored and checked?"}
  D -->|No| E["Keep original and investigate"]
  D -->|Yes| F["Confirm cleanup authority and target"]
  B -->|No| F
  F --> G{"Which target?"}
  G -->|Eligible expired work| H["Collect"]
  G -->|Missing directory record| I["Prune after checking checkpoint references"]
  G -->|Specific owned workspace| J["Destroy only after explicit confirmation"]
  H --> K["Re-list and verify retained work"]
  I --> K
  J --> K
```

- `list` reveals ownership, readability and TTL. Check active users and recovery state separately. A missing directory can still have saved references. A zero countdown needs the `has_ttl` field for interpretation.
- `collect` handles eligible expired work; `prune` removes stale registrations and checkpoint references; `destroy` removes an eligible owned workspace and its associated checkpoints. Closing a session has different consequences. See [lifecycle rules](../workspace-contract.md) and [lease tests](https://github.com/chester-hill-solutions/stow-s3/blob/cb9e5b55089c5237d61f8e06004aefe4c9436bd6/conformance/bloodapp/blood_workspace_locks_test.go).
- **Risk:** [the website’s finish snippet](../../site/index.html#L210-L222) puts capture, export and destroy in one copy operation without checking export success. The diagram adds the proposed independent recovery check. No deletion was performed for this review. **Backlog A, H.**

## Supporting journeys

Each row follows a distinct goal from trigger through the controls or API calls to a checkable outcome. These paths share storage concepts with the primary journeys but have different rules for persistence.

| ID · user and trigger | Steps and surface | Proof of completion · likely friction |
| --- | --- | --- |
| S1 · Evaluator choosing a runtime | [Site](../../site/index.html) → use case → language example → Copy → [installation](../guides/getting-started.md) → run a first write/read. Maintainers preview built pages with `site serve` and check the [agent representation](../../site/README.md). | Example runs with the selected distribution. Stable, prerelease and checkout-only features can look interchangeable. |
| S2 · CI developer needs an isolated bucket | [TypeScript](../api/typescript.md) `withStow` or [Python](../api/python.md) `with_session` → use returned client → create or select bucket → put/get → exit scope. See [storage recipes](../../examples/stow-recipes/README.md). | Read expected bytes; check temporary cleanup and survival of explicitly retained artifacts. Python requires explicit bucket creation and a source install. |
| S3 · Automation author needs a durable directory | [TypeScript workspace helpers](../api/workspace.md), Python helpers or [Go Workspace](../api/go.md) → prepare → serve workspace to an S3 client → close owner → resume and capture. | Same workspace reopens. `workspace serve` exposes that workspace; a separately launched `serve` has its own store. |
| S4 · Application needs in-process storage | Go `Runtime` or [Node WASM host](../api/node-wasm.md) → [EmbeddedStow](../api/embedded.md) → inspect capabilities → create bucket → conditional write/read → close runtime then host. | Failed condition leaves original bytes. Memory is volatile. Host-backed async dispatch has runtime requirements. [Dogfood](https://github.com/chester-hill-solutions/stow-s3/blob/fe9af03627fe56d262c64b3631e30fc400f6355b/examples/storage-dogfood/README.md) checks durable Go reopen and receipts. |
| S5 · S3 operator launches or diagnoses a service | [Serve](../running-and-probing.md) → fresh readiness record → `/_stow/health`, `status`, `metrics` or `inspect` → verify mode and policy → SDK request → close or restart. | Expected object survives a persistent reopen. `/health` is an S3 path. Check [compatibility](../contracts/compat-contract.md), origin, endpoint style and quotas before blaming storage. |
| S6 · Field operator expects network loss | [Run-through](../guides/run-through.md) → create local bucket → stop competing owners → `prewarm` exact keys → start offline against same data and cache → read a hit and miss. | Retained keys work offline; absent, evicted or oversize keys can fail. Credentials alone do not enable run-through. |
| S7 · Operator needs a remote change confirmed | Explicitly enable permitted live writes → make local change → inspect [outbox](../guides/outbox.md) → reconcile lost reply or condition conflict → authorize retry or discard only after review. | Verify remote metadata and bytes. A local commit can remain unsent. Repeating a stale condition cannot settle a conflict. |
| S8 · Transfer client is interrupted | [Go transfer example](https://github.com/chester-hill-solutions/stow-s3/tree/fe9af03627fe56d262c64b3631e30fc400f6355b/examples/resumable-transfer) → start upload or download → retain progress → resume against the same source and destination → verify final object or file. | Interrupted work completes with expected contents. A multipart transfer and a workspace handoff use different recovery records. |
| S9 · Browser editor loses connectivity | [Editor](../../examples/browser-editor/README.md) → edit → wait for **Saved on this device** → offline reload → Undo/Redo → **Sync current stage** → resolve conflict via **Use remote version** if appropriate. | Local stage survives. [File history](../guides/browser-file-history.md) resolves uncertain sync before adopting remote; unsent edits and remote deletion need deliberate handling. |
| S10 · Browser app needs durable objects off the UI thread | [Worker](../guides/browser-worker-runtime.md) and browser WASM loader → select memory or [persistence adapter](../guides/browser-persistence.md) → await write → close and reopen namespace. | Last committed generation returns on persistent storage. An interrupted reply may hide a committed write; check state before replaying. |
| S11 · Project editor saves related assets | [BrowserProject](../guides/browser-project-storage.md) → open content store → commit related files atomically → inspect revision and protections → sync chunks and then manifest. | Reopen the selected revision with matching assets. Project publication differs from [whole-file S3 sync](../api/browser-s3.md). |
| S12 · Contributor reviews editions | [Cookbook](../../examples/cookbook/README.md) → Index → Edit recipe or local Agent → Record edition → compare editions → add photograph or export volume → reload. | Edition and selection persist. Single-writer namespace limits concurrent tabs; the demonstration agent parses commands locally. |
| S13 · Administrator upgrades a store | [Migration guide](../guides/filesystem-store.md#move-a-044-store-to-blood) → stop clients → preserve offline original and executable → check eligibility → migrate a working copy into a new sibling → verify read-only before cutover. | Bytes, metadata and pending uploads match. Protected stores remain on original backend. Roll back on a fresh backup copy and reconcile later writes separately. |

## Recommended changes to the existing surfaces

| Moment | Where to change it | What the user should see or do |
| --- | --- | --- |
| Finishing a task | Website **Save the result, then dispose** | Split the example at verification. Stop on any error, show the checkpoint ID and inspect the archive. Put the destructive command in a separate section after a successful recovery check. |
| Launching a host | Manifest example and host guide | Reuse the preparation result to show the agent directory, CLI registry and team, and effective directory for readers. Show a nested example once and link to it from the empty Explorer state. |
| Reopening after an interruption | File-save guide and operation result | Distinguish settled, pending and unverifiable evidence. Show the operation being resolved and the last confirmed checkpoint. Keep request keys in caller-owned state. |
| Reviewing a checkpoint | Explorer inspector and Compare | Label both endpoints as saved, make full IDs easy to copy and explain why recent live edits are absent. Offer the matching read-only inspection instructions when preview limits apply. |
| Accepting a handoff | CLI and MCP handoff examples | Show the source identity alongside the new local identity and the verified next input. End with the receiver reading that input without sender access. |

## Priority matrix

The shared `priority-scorer.js` uses 1–10 inputs: **R**each among target users, **I**mpact of failure, **C**onfidence in the finding, **E**ffort and strategic **A**lignment with safe agent work. Score = R × I × C × A ÷ (10 × E), rounded to one decimal. Must ≥100, Should ≥40, Could ≥10, Won’t <10. Inputs estimate product priority, not measured incidence, time or defect severity.

| ID | Improvement | R | I | C | E | A | Score | Priority |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | --- |
| A | Separate export verification from disposal | 9 | 9 | 9 | 4 | 10 | 182.3 | Must |
| B | Align save outcome and journal recovery instructions | 8 | 10 | 9 | 5 | 10 | 144 | Must |
| C | Prove receiver continuation independently | 7 | 10 | 9 | 5 | 10 | 126 | Must |
| D | Carry launch and registry scope across hosts | 7 | 9 | 9 | 5 | 10 | 113.4 | Must |
| E | Show which state resume, restore and Compare use | 6 | 9 | 8 | 5 | 10 | 86.4 | Should |
| F | Explain incomplete review and next steps | 6 | 8 | 8 | 5 | 9 | 69.1 | Should |
| G | Verify reference semantics across host capabilities | 6 | 8 | 8 | 6 | 9 | 57.6 | Should |
| H | Make lifecycle consequences visible before cleanup | 5 | 8 | 8 | 6 | 9 | 48 | Should |
| I | Verify first task for each distribution and SDK | 5 | 7 | 7 | 6 | 8 | 32.7 | Could |
| K | Verify offline and remote outcomes separately | 4 | 8 | 7 | 6 | 6 | 22.4 | Could |
| J | Carry migration evidence through rollback | 4 | 7 | 7 | 6 | 6 | 19.6 | Could |
| L | Add a unified cross-runtime history viewer | 3 | 6 | 6 | 7 | 4 | 6.2 | Won’t |

**Sequence:** address A first because a documentation change can prevent loss. B and D can reuse existing result fields and contracts. Use D’s nested-directory fixture in C. Keep Explorer read-only while validating E–G. Defer L: browser stages, object receipts and workspace checkpoints have different semantics.

## User stories and acceptance checks

The IDs below name proposed cases. They are not additional commands accepted by the Explorer runner. Use disposable stores and synthetic inputs. Retain redacted results without private links, credentials or observation tokens.

| ID · priority | Story | Acceptance check and evidence |
| --- | --- | --- |
| A · Must | As a sender, I want to verify my archive before disposal so that a failed export cannot erase my only copy. | Copy the website example with an unavailable destination. It must stop, leaving the original and checkpoint readable. On success restore separately and verify a known file. Keep removal out of the copied sequence. |
| B · Must | As an interrupted agent, I want one recovery instruction per outcome so that I never repeat an uncertain change. | Exercise settled restart, a lost file-save reply, a lost checkpoint reply and unverifiable evidence. Assert original generation or checkpoint ID when proven, no second write or replayed prompt, and a preserved hold otherwise. Record build and profile. |
| C · Must | As a receiving agent, I want verified progress in my own workspace so that I can work without sender access. | Extend the existing receiver fixture to independent machines. Omit the archive once; expect refusal. Then transfer both, verify contents, capture locally, change live input and answer from the receiver’s saved URI. Record both identity pairs and digest checks. |
| D · Must | As a host operator, I want to reuse preparation results so that the agent starts in the intended checkout. | Prepare a nested Git working directory in a custom team registry alongside a decoy. Launch from the returned directory, find the same ID via CLI, MCP and Explorer, and show how to correct a wrong partition without creating duplicate work. |
| E · Should | As a reviewer, I want to identify live and saved state so that I can choose the right recovery action. | Capture A and B, then edit to C. Compare A/B, resume C, restore B separately and check C unchanged. Include portable object metadata. Record identities alongside bytes. |
| F · Should | As a reader, I want to know what a result excludes so that I do not treat a partial list as complete. | Use a second-page match, partial history, binary file and a large saved text file. Verify scope and limit messages, then reconstruct the saved file through ranges. |
| G · Should | As an agent user, I want to know what a shared reference will resolve to so that later edits do not silently change my evidence. | Copy live and saved references, change live bytes, and resolve each in its matching authorized profile. Repeat with composer support disabled. Verify existing context and absence of automatic submission. |
| H · Should | As a registry owner, I want to distinguish stale entries from expired work so that cleanup preserves needed history. | Compare list results before and after isolated lifecycle tests with live, held, missing, adopted and expired fixtures. Verify preserved roots and separately account for checkpoint references. |
| I · Could | As an integrator, I want a first example matched to my installed build so that I can verify setup quickly. | Follow site and agent entry points on stable and checkout builds. Check available commands, SDK bucket defaults, expected bytes and teardown. |
| K · Could | As an offline user, I want separate local and remote confirmation so that I know when collaborators can see my edit. | Test browser conflict and run-through outbox conflict separately against isolated fixtures. Show durable local data and an unconfirmed remote state until reconciled. |
| J · Could | As a storage operator, I want a rehearsed rollback so that I can preserve changes during an upgrade. | On copies, verify object and multipart inventory before cutover, keep an ineligible store untouched and account for post-cutover writes during rollback. |

## What the seven Explorer profiles establish

| Existing profile | Evidence from the earlier run | Remaining boundary |
| --- | --- | --- |
| `first-run` | Empty state → external prepare → refresh | Custom registry, team and nested launch (D) |
| `workspace` | Filter, clear, sort, nested navigation, text and size limits | Cross-page results and large saved reads (F) |
| `history` | Ordered saved comparison and unchanged working bytes | Live resume versus restore, portable metadata and receiver identity (E, C) |
| `keyboard` | Visible focus, keyboard open, dismiss and focus return | Compare selectors and reference-copy fallback (G) |
| `mobile` | Touch preview and nested navigation in emulation | Physical device and long identity strings (D, G) |
| `reconnect` | Same-tab reload sees an external edit | Server restart and unresolved save are separate cases (B) |
| `bucket` | Empty prefix result → successful lookup and preview | Store ownership contention and host attachment (G) |

Keep these seven as the viewer suite. Place A in site example tests, B in managed editing and capture tests, C in transfer qualification and D in a host integration fixture. The operator’s release check is whether a fresh agent can identify the right version, prove it survived and continue without relying on the original conversation.

## Acceptance results

Automated follow-up on macOS ARM64 with the local RC5 build and synthetic workspaces. The Linux ARM64 peer ran the checksum-verified GitHub RC5 release in Docker Desktop’s Linux VM with networking disabled. This exercises separate operating systems on one physical computer. The receiver used a fresh MCP client; no live model, customer data or production storage was involved.

| Profile | Expected outcome | Observed result | Verdict | Evidence |
| --- | --- | --- | --- | --- |
| A · Export | Failure retains the original; success restores independently. | With a directory blocking the archive path, the source stayed readable and the checkpoint restored. A separate successful run verified matching bytes and rejected a later mismatch on both stable 0.4.4 and the local build. | PASS | [Copied command tests](../../site/test/examples.test.mjs) |
| B · Recovery | Resolve a lost reply without repeating a write or agent turn. | Reopening a settled editor returned the original checkpoint after a later edit. Missing receipts produced no capture. An unverifiable journal blocked ordinary startup and remained intact. | PASS | [Editor tests](../../extensions/stow/test/workspace-editing.test.mjs) · [Turn tests](../../examples/opencode/controller.test.mjs) |
| C · Transfer | Continue independently with only the transferred pair and expected digest. | Both directions refused a missing archive, preserved the source checkpoint identity, and produced a distinct receiver workspace and checkpoint. The saved CSV returned 41 despite live value 99. | PASS | [Two-host recipe](../../examples/workspace-resources/README.md#two-host-continuation-without-a-model) |
| D · Launch | Find the same nested project in CLI, MCP and Explorer. | A fresh Git clone supplied tracked files. The base registry showed only a decoy, an incorrect team was empty, and the returned team directory led to the expected ID and bytes. | PASS | [Team profile](../../extensions/stow/explorer/UAT.md) |

The published RC5 binary ignored a nonempty `repositories` array in the original example. This checkout now refuses that input before creating a workspace. The revised example stages tracked files through Git and passes them as `inputs`; it provides a file tree without `.git`. Operators who need repository metadata should review the [Git input differences](../contracts/task-manifest.md#git-inputs).

To reproduce from the repository root with Git, Bash, jq, Node, Chrome and project dependencies installed:

```sh
make build
node --test site/test/examples.test.mjs extensions/stow/test/workspace-editing.test.mjs \
  extensions/stow/test/checkpoint-transfer.test.mjs examples/opencode/continuity.test.mjs \
  examples/opencode/controller.test.mjs
(cd extensions/stow && bun run uat team)
```

The default transfer test runs locally. For separate systems, run the linked sender and receiver recipe once in each direction. Keep only the redacted evidence after verification; the fixtures are disposable.

## Explorer and folder access follow-up

The local read-only viewer and the optional [self-hosted service](../guides/self-hosted-explorer.md)
have separate entry points and access boundaries. Verification used synthetic
accounts and files on macOS ARM64 in Chromium 159. No customer invitation was sent.

| Journey | Acceptance result | Evidence |
| --- | --- | --- |
| E · Review state | Compared a saved text file with the same working path. After two checkpoints and another edit, resume preserved the edit and a separate restore returned the second saved version. The existing native comparison test also passed for portable objects. | [Restore profile](../../extensions/stow/explorer/review.test.mjs) |
| F · Review limits | Found a second-page file after a first-page miss, saw the partial-history warning with an unreadable manifest, identified a binary file and verified all 65,537 downloaded bytes from saved ranges. | [Limits profile](../../extensions/stow/explorer/UAT.md) |
| G · Share references | Chrome copied live and saved references. After a later edit, the live MCP profile returned the edit and the selected checkpoint returned the original. Separate extension fixtures cover composer context preservation and unsupported hosts. Live commercial hosts remain unverified. | [Reference profile](../../extensions/stow/explorer/review.test.mjs) · [Composer tests](../../extensions/stow/test/workspace-controller.test.mjs) |
| H · Cleanup | Inspected ownership, expiry and checkpoint counts. Pruning a synthetic missing registration removed its checkpoints and preserved the moved directory. Collection kept held, current and adopted records with their files and checkpoints. A native conformance test verified live-session refusal. | [Lifecycle tests](../../extensions/stow/explorer/review.test.mjs) · [Native session tests](https://github.com/chester-hill-solutions/stow-s3/blob/cb9e5b55089c5237d61f8e06004aefe4c9436bd6/conformance/bloodapp/blood_workspace_locks_test.go) |
| Directory roles | A recipient accepted an invitation in a separate Chrome profile, downloaded one folder's file, edited it after promotion and lost access on revocation. Tests exercised distinct accounts and folders, expiry, cancellation, replacement, restart, stale edits and the default read-only host. | [Hosted tests](../../extensions/stow/host/test.mjs) |

All twelve local [Explorer profiles](../../extensions/stow/explorer/UAT.md)
and three hosted tests passed. A separate smoke test used the two built files
outside the checkout, a local HTTPS reverse proxy and a temporary self-signed
certificate. The administrator generated an email draft, and the recipient
opened the included link, obtained a Secure, HttpOnly, SameSite=Strict cookie
and read the designated file. This did not exercise public DNS, trusted
certificate issuance or delivery through a mail provider.
