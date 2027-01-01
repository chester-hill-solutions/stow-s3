# Changelog

## 0.5.1 — 2027-01-01

- Ship the Blood-native server, CLI, MCP and embedded WebAssembly runtime.
  This ends the Go embedding API. The final Go source is at `fe9af036`.
- Protect selected cached objects from eviction with `STOW_CACHE_KEEP_KEYS`.
  Configure the same keys on every open. Expiry and deletion still apply.
- Return HTTP 507 for empty PUTs that exceed quota, refuse unsupported
  versioned batch deletes before mutation and recover pending mirror writes.
- Publish four native archives, checksums and five npm packages. The tagged
  Linux x64 executable passed Cloudflare R2 and Railway S3 qualification.
  AWS S3 remains unverified. The Python client is available from source.

Before upgrading a 0.4.4 store, stop all readers and writers, preserve a
backup and migrate a copy. See [upgrade and rollback](docs/releases/v0.5.1.md#upgrade-and-rollback).

## 0.5.0 (unreleased)

Tag `v0.5.0` remains at `4fd1bab4`. Provider setup failed before publication.
The [candidate notes](docs/releases/v0.5.0.md) are historical.

## 0.5.0-rc.7 (GitHub prerelease)

- Carry the pinned HTTP 507 response mappings in standard Blood application
  builds so stock boto3/botocore clients receive typed
  `507 InsufficientStorage` responses for automatic-Expect empty PUTs on both
  plain and workspace listeners.
- Refuse an entire DeleteObjects batch with `400 InvalidArgument` when any
  object selects a VersionId, before mutating or deleting unversioned keys.
- Include the post-RC6 protocol cleanup: HEAD ranges, explicit zero listing
  limits, strict unsupported marker/header refusal, remote-only If-Match
  checks, portable checkpoint preview/exclusion and client checkpoint controls.
- Add the explicit `make blood-pkg-fetch` cache prerequisite, complete the
  WASM export verifier, remove retired Go SDK site claims and refresh the API
  reference. No stable, npm or PyPI publication changed.

See the [candidate notes](docs/releases/v0.5.0-rc.7.md) for compatibility,
qualification limits and recovery guidance. At the time, stable was `0.4.4`.

## 0.5.0-rc.6 (unreleased)

- Report a confirmed local commit when mirror delivery fails. Return an error
  for incomplete upstream listings so callers can retry the affected page.
- Reject unsupported conditional deletes and multipart completion before
  mutation. Require a fresh listing if an upload marker disappears.
- Check cache ownership before eviction. Require a fresh data path for
  TypeScript reset options.
- Request a fresh connection after an empty, nonchunked PUT with
  `Expect: 100-continue` from AWS CLI 2.27.1.

See the [upgrade notes](docs/releases/v0.5.0-rc.6.md) for compatibility
and recovery details. At the time, stable was `0.4.4`.

## 0.5.0-rc.5 — 2026-12-26

- Add [offline migration](docs/guides/filesystem-store.md#move-a-044-store-to-blood)
  from a stopped 0.4.4 filesystem store. Blood refuses mixed layouts and
  protects its directories against an accidental start with 0.4.4.
- Restore 0.4.4-compatible permissions for newly captured workspace checkpoints.
  See [RC4 checkpoint recovery](docs/workspace-contract.md#recover-an-rc4-checkpoint).
- Compute single-part PUT checksums before taking the shared store lock.
  Conditional writes and quota checks still run under the lock.
- Report filesystem layout and recovery guidance through the Go embedding API
  when the Blood backend refuses to open a store.

See the [GitHub prerelease notes](docs/releases/v0.5.0-rc.5.md) for downloads,
upgrade limits and [concurrent upload measurements](docs/benchmarks/2026-12-26-blood-put/README.md).
Stable remains `0.4.4`.

## 0.5.0-rc.4 — 2026-12-26

- Complete the standalone Blood server, CLI and MCP implementation, and
  move the embedded WebAssembly runtime to Blood. Keep `pkg/stow` for Go.
- Share request limits across HTTP shards, drain active requests on shutdown
  and recover interrupted multipart writes and upstream changes.
- Accept directory inputs for workspaces and preserve permissions across
  workspace operations. See the [release notes](docs/releases/v0.5.0-rc.4.md)
  for native downloads, benchmark results and the late-chunk HTTP `413` limit.

## 0.4.4 — 2026-11-23

- Keep IndexedDB listings within the requested prefix, including Unicode and
  delimiter continuations, and hash the same byte snapshot that is stored.
- Honor HTTP date and ETag source preconditions before an adapter-backed copy
  writes its destination.

## 0.4.3 — 2026-11-21

- A settled workspace file-save journal no longer blocks its workspace; opening
  classifies it by the barrier's rule, and a pending or unverifiable journal
  still refuses. See [ADR 0022](docs/adr/0022-a-file-save-journal-is-a-state.md).
- Add the five-operation persistence adapter contract, `stow.OpenAdapter`, the
  directory reference, the shared `adaptertest` suite, an IndexedDB adapter and
  a corpus with per-case `requires`. See
  [ADR 0023](docs/adr/0023-a-persistence-adapter-is-five-operations.md).
- Multipart uploads accept CRC64NVME with full-object completion verified before
  publication; composite checksums remain refused. See
  [ADR 0024](docs/adr/0024-multipart-checksums-are-object-state.md).
- Workspace editing refusals report `not_committed` and a machine-readable
  `next` step; zero timestamps no longer appear as year-one values, and a
  repeated checkpoint import returns the existing checkpoint.
- Workspace editing accepts `--max-file-bytes` up to 1 MiB, and preparing a
  workspace skips credential paths and reports them in
  `excluded_sensitive_paths` instead of aborting.
- A streaming SigV4 request is refused by name, a committed save is proven to
  survive `SIGKILL`, and object writes refuse property headers the record cannot
  return with `501 NotImplemented` before mutating.
- Clear the remaining npm audit findings without changing shipped behaviour:
  patch the MCP SDK in the extension, the site's `wrangler` toolchain and the
  TypeScript package's ESLint chain. Lint, escape and DRY ratchets stay at zero.
- Ship a Claude Code plugin and marketplace manifest, an agent host setup guide
  for five hosts, and a balanced 20-case conversion eval with a host-neutral
  runner. Install docs are gated against the npm publication receipt.

See the [release notes](docs/releases/v0.4.3.md) for distribution and
compatibility limits. npm remains at 0.3.7; automated npm and PyPI publication
remain disabled.

## 0.4.2 — 2026-11-15

- Update Go and JavaScript AWS SDK dependencies and synchronize benchmark checksums.
- Update ESLint and typescript-eslint while preserving the existing standards gates.
- Add download-recovery conformance, bounded transfer-cost tooling and dated continuation evidence.
- Prepare the native workspace resources, managed saves and checkpoint reads for a future npm update; npm remains at 0.3.7.

See the [release notes](docs/releases/v0.4.2.md) for distribution and compatibility limits.
Automated npm and PyPI publication remain disabled.

## 0.4.0 — 2026-11-14

- Browse scoped working files through MCP resources with paged directories and bounded reads.
- Read a selected immutable checkpoint through resources, including verified byte ranges.
- Opt into managed file saves with observed-token comparison, retained request receipts and explicit recovery.
- Refuse checkpoint capture and cleanup while a file save remains unresolved; add workspace browser navigation.

Native GitHub downloads and the Go module are available at v0.4.0 on Linux
and macOS, x64 and ARM64. Public npm packages remain at 0.3.7; npm and PyPI
publication remain disabled. See the [release notes](docs/releases/v0.4.0.md)
for usage, limits and qualification evidence.

## 0.3.7 — 2026-11-06

- Make workspace, HTTP server, browser persistence and outbox lifecycles explicit.
  Preserve active-handler storage during interrupted shutdown and close browser
  database resources that finish opening after cancellation.
- Fence outbox updates by lease ownership, stop cancelled propagation, and use
  bounded exponential retry backoff with jitter.
- Add an AST-based lifecycle regression gate that rejects new implicit lifecycle
  flags and additions to its compatibility baseline.
- Update the embedded MCP browser's Zod validator to 4.6.6 and refresh compatible
  transitive dependencies with security fixes.

Native GitHub downloads, the Go module and all five public npm packages are
available at 0.3.7. PyPI and automated registry publication remain disabled.
See the [release notes](docs/releases/v0.3.7.md) for scope and compatibility.

## 0.3.6 — 2026-11-05

- Apply consistent private-file exclusions to benchmark source packages, reject
  invalid image options before copying, and hash the final payload accurately.
- Retire the obsolete multiplayer prototype and group specialized benchmark
  Docker recipes under `benchmark/docker/`.
- Archive generated historical evidence, organize current documentation, and
  clarify the website's use cases, including Docker startup overhead in CI.
- Keep source package versions aligned and run benchmark tooling regressions
  from a clean checkout in required CI.

Native GitHub downloads and the Go module are available at v0.3.6. Public npm
packages remain at 0.3.5; npm and PyPI publication are disabled for this release.
See the [release notes](docs/releases/v0.3.6.md) for scope and compatibility.

## 0.3.5 — 2026-11-05

- Add MCP over streamable HTTP, guarded memory saves through WASM, delimiter
  listings and classic S3 ListObjects support.
- Require explicit consent, provisioned credentials and an admin token for
  native S3 listeners beyond loopback. Remote MCP uses a separate caller token.
- Fix multipart refusals and upload-ID validation, readiness descriptor
  ownership, Git seed maintenance races and pinned-toolchain coverage.
- Defer filesystem listing headers until pagination and reuse verified parent
  checkpoint payloads while retaining full logical retention charges.
- Update dependencies, site deployment tooling and architecture documentation.

Native GitHub downloads and the public npmjs packages are available at 0.3.5.
PyPI and future automated registry publication remain disabled. See the
[release notes](docs/releases/v0.3.5.md) for migration requirements and qualification limits.

## 0.3.4 — 2026-11-01

Close the three correctness findings the bounded closure review left open after
v0.3.3. A signed HTTP header now covers every value it carries, so a request
that changes one after signing is refused
([repeated signed header fix](docs/reviews/2026-10-19-sigv4-repeated-header.md)).
An entity tag is compared as the opaque identifier it is rather than folded by
case, so a conditional request carrying a case-changed tag no longer matches
([opaque entity tag fix](docs/reviews/2026-10-19-opaque-etag.md)). The canonical
query is ordered by the encoded parameter names, as the signing rules require,
so a query signed by the pinned Node signer with an encoded name authenticates
([query order fix](docs/reviews/2026-10-19-sigv4-query-order.md)).

Also correct MCP plugin template copying on newer Node versions, strengthen
the conditional-write examples, and update the AWS SDKs and development tools.
Native GitHub downloads remain selected; npm and PyPI stay deferred. See the
[release notes](docs/releases/v0.3.4.md) for scope and compatibility.
The published v0.3.3 archives still carry the three issues their
[release notes](docs/releases/v0.3.3.md) list.

## 0.3.3 — 2026-10-18

Combine PR #77 cleanup, multipart identity, read-only snapshot reconciliation
and preparation/checkpoint resource admission with PR #78 core quality fixes.
Report only a confirmed absence as an absent object, so a create-only write is
refused over workspace bytes the store could not read.
Native GitHub downloads remain selected; npm and PyPI stay deferred. See the
[release notes](docs/releases/v0.3.3.md) for compatibility and known issues.

The public v0.3.2 tag identifies #78 before reconciliation. Its publication was
cancelled; no v0.3.2 GitHub release was published.

## 0.3.2 — 2026-10-18

Correct conditional COPY snapshots, ambiguous storage outcomes, short reads,
recovery and namespace capacity accounting. Reduce measured COPY, read, multipart
and outbox allocation costs. Outbox writes now use framed protobuf; older JSON
journals migrate on write and older releases cannot read the new format.

Four confirmed correctness limitations remain, including workspace create-only
overwrite on an unreadable destination. See the [release notes](docs/releases/v0.3.2.md)
for distribution, compatibility and the complete known-issue list.

## 0.3.1 — 2026-10-14

Adds reproducible performance measurement tools and carefully scoped benchmark
results to the documentation site. These exploratory measurements do not claim
sustained production capacity or broad performance superiority. Runtime APIs and
storage formats are unchanged from v0.3.0.

See the [release notes](docs/releases/v0.3.1.md) and [performance testing guide](docs/development/performance-testing.md).

## 0.3.0 — 2026-10-14

Native downloads for Linux and macOS on x86_64 and ARM64 are distributed through
GitHub Releases. npm and PyPI publication remain deferred; use source checkouts
for those clients. See the [release notes](docs/releases/v0.3.0.md) and
[verification checkpoint](docs/history/releases/release-verification-2026-10-14.md).

### Storage performance and compatibility

- Protobuf metadata and raw filesystem payloads, header-only metadata reads,
  incremental managed usage accounting and streaming GET/COPY.
- Bounded staging for ordinary unbound filesystem uploads outside the publication
  lock, with integrity checks and commit-time conditions and quotas.
- Safe overlapping reads, caller-owned GET results and adoption of internally
  owned HTTP request bodies.
- A smaller embedded WASM runtime, streaming browser instantiation where supported,
  and stream-buffer reuse after copying returned bytes into JavaScript.
- Compact native workspace indexes with unchanged fields and format version.
- Legacy JSON object records remain readable. New writes use version 2, which
  older Stow versions cannot read; preserve a backup if you need to downgrade.

### Browser storage

- Durable file stages with undo/redo, read-through access and conditional S3 sync.
- Atomic multi-file project revisions with shared content chunks, bounded caches,
  explicit migration and safe garbage collection.
- A binary WASM bridge, persistent workers, range reads and bounded object streams.
- A real offline editor demo, Chromium qualification and a dedicated Railway
  live-test workflow using encrypted environment secrets.

### Native storage and integration

- Prepared workspaces with immutable file/portable checkpoints, comparison,
  verified handoff, adoption and managed saves with replayable requests.
- Resource-scoped policy checks, explicit live-write consent and conditional
  upstream propagation with durable outbox recovery.
- Recovery checks content type, normalized metadata and requested checksums as
  well as the remote ETag; stale remote state is refused rather than overwritten.
- An opt-in read-only MCP bucket browser and caller-owned agent integration.
- Reproducible generated artifacts and gates for standards, conformance,
  installation claims, documentation and platform behavior.

The full dated development narrative and previous validation results are retained
in [development history](docs/history/changelog-through-2026-10-03.md).
Usage and limits live in the [documentation index](docs/README.md).

## 0.1.0

- Initial local S3-compatible development service and TypeScript wrapper.
