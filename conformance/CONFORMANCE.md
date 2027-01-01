# Native conformance

From the repository root, use the pinned Blood toolchain, a C compiler, Python
3.12 and uv. The SDK dependencies are hash-locked in `native/parity-requirements.txt`.

```sh
make test
make test-conformance
make test-loopback
```

`make test` runs the Blood tests, native controls and provider shell cases.
The old backend, external binary and contract selectors are unsupported.
`make test-conformance` builds the ordinary and plain applications and the C
archive. It runs ABI fixtures, signed protocol probes, process and recovery
tests, workspace and registry checks, admission and quota scenarios, and
offline cache probes. The multipart race requires one successful completion,
one missing upload and the original bytes after invalid replacements. The
offline probes distinguish a cached hit from an origin request, including a
deletion during a paginated refresh.

## Batch deletion

`make test-conformance` runs the [signed batch checks](native/delete_batch.py)
against both native binaries. Stow does not support S3 version selection.
A well-formed `DeleteObjects` request containing `Object/VersionId` returns
`400 InvalidArgument` for the entire batch, as for `DeleteObject` with a
`versionId` query. An empty element still selects a version. Neither record
order nor `Quiet` changes the refusal. Unversioned requests retain the
usual deletion and quiet-response behaviour.

The checks use disposable memory and filesystem stores, a workspace and
a loopback mirror. They compare persisted files across reopen, including
the workspace index, cache and outbox. The ordinary executable warms
both fixtures because the plain build has no outbound client. Each binary
then handles the signed refusals with zero origin requests and verifies
local and cached bytes offline. The shared corpus continues to check ordinary
and quiet deletion with the SDK.

## Shared declarative corpus

The [Node runner](../packages/stow-s3/test/shared-corpus.ts) uses the
[shared cases](corpus/cases.json). Native Linux CI verifies each case ID on
both filesystem and memory backends for each binary. For the independent
four-way corpus check in a clean checkout with Bun and Node installed, build
both binaries and run `scripts/check-native-parity.sh --corpus`.

### Post-RC6 native branch

On `post-rc6/zero-go` the following rules take precedence over the
[compatibility contract](../docs/contracts/compat-contract.md) for zero
page sizes and tagging on PUT. Released builds retain their original contract.

- HEAD evaluates read conditions before applying the same single-range
  bounds as GET. For seven bytes, `bytes=1-2` returns 206, `Content-Length: 2`
  and `Content-Range: bytes 1-2/7`. `bytes=50-60` returns 416 with
  `Content-Range: bytes */7`. Neither sends a body. A cold ranged HEAD uses
  upstream metadata without fetching the object. Workspace reads still
  verify file contents to detect host edits.
- V1 and V2 listings with explicit `MaxKeys=0` return an empty, untruncated
  page without a next cursor, including with a delimiter. Missing buckets
  still fail. Omission defaults to 1,000. Direct core callers retain the
  zero-as-default convention.
- Object tagging headers on writes and the six S3 response overrides
  (`response-cache-control`, `response-content-disposition`,
  `response-content-encoding`, `response-content-language`,
  `response-content-type`, `response-expires`) return `501 NotImplemented`
  before dispatch. Presigning does not enable these options.

The four-way development run appends [six signed cases](corpus/native.json)
to the 55 archive cases. Each run has 61 cases and 23 expected errors:
20 existing errors plus one 416 and two 501 responses. This gives 244
cases across the four combinations. The single-archive probe still uses
55 cases and 20 expected errors. [Native checks](native/protocol_edges.py)
also inspect HEAD bytes on the socket, workspace files, merged listings,
mirror state and loopback origin traffic.

## Release qualification

The archive gate requires the shared corpus, workspace, registry, six admission
selectors and at least 21 migration and destination checks. The native runner
compares individual starts and results with the manifest and historical reader
registry. Missing readers, incomplete receipts or an unexpected skip fail
qualification. The sole filename waiver requires the specific Darwin filesystem
refusal. See the [transition record](../docs/development/post-rc6-zero-go.md).

After those archive checks, `--shipment` runs signed batch deletion against
the extracted executable, which also warms the mirror cache. It requires one
receipt each for memory, filesystem, workspace and mirror, in that order.
The runner rechecks the executable hashes before the separate default boto3
empty PUT check. Both plain and workspace listeners must return a readable
507 InsufficientStorage response and pass the follow-up reads and writes.
The shipped executable must come from the standard application build carrying
the [HTTP 507 patch](../docs/development/blood-http507.md); the shipment probe
runs against the unchanged executable, not a locally substituted binary.

## Live-provider matrix

`make test-loopback` exercises signed mirror and readback behavior locally.
`conformance/live-provider.sh resolve` validates profile selection.
`STOW_CONFORMANCE_DRY_RUN=1 ./conformance/live-provider.sh test` makes no
provider request and produces no evidence. A configured `test` requires
explicit disposable consent, a valid HTTPS endpoint matching the selected
provider, the configured bucket/prefix/credentials, and the built native
executable (`STOW_BLOOD_APP`). It then runs
`conformance/native/live_provider_driver.py` against one unique disposable
prefix: conditional mirror create through the native run-through server, raw
upstream and local readback (plus cold native readback when
`STOW_CONFORMANCE_NATIVE_READBACK=1`), a competing-writer conflict refusal
followed by a retry after the competitor is conditionally removed, and
fail-closed conditional cleanup with HEAD and complete prefix-LIST absence
checks. The driver writes a credential-free receipt only after cleanup is
verified; the workflow accepts it only for the matching profile, provider,
commit, run, attempt and executed scope. The [release gate](../scripts/check-live-receipts.mjs)
requires AWS S3, Cloudflare R2 and custom S3 by default. Only the first
`v0.5.1` tag push qualifies with two receipts: Cloudflare R2 and Railway S3,
both bound to that attempt's packaged Linux amd64 executable. AWS S3 remains
unverified. For historical 0.5.0 evidence, use the checker preserved at
`4fd1bab4`; those receipts cannot qualify 0.5.1. After a failed attempt, check for
unresolved objects and obtain fresh consent before rerunning all required
profiles together. Earlier receipts cannot qualify a later attempt. No
dry run, loopback check or synthetic test qualifies a live provider.

## Historical Go transfer continuation

The consumer-owned [resume example](https://github.com/chester-hill-solutions/stow-s3/blob/fe9af03627fe56d262c64b3631e30fc400f6355b/examples/resumable-transfer/download.go)
uses ordinary AWS SDK v2 calls and durable local progress. Upload restart and
lost-reply cases live in [resume_upload_test.go](https://github.com/chester-hill-solutions/stow-s3/blob/fe9af03627fe56d262c64b3631e30fc400f6355b/conformance/resume_upload_test.go). The
[download tests](https://github.com/chester-hill-solutions/stow-s3/blob/fe9af03627fe56d262c64b3631e30fc400f6355b/conformance/resume_download_test.go) add:

- `TestResumeDownloadRetainedRestartNoPrefixResend`: filesystem, runtimefs and
  workspace servers reopen the same retained store. A fresh SDK client/downloader
  resumes from the verified prefix, checks If-Match/ETag, 206, Content-Range and
  lengths, and verifies exact final bytes/SHA-256. A fresh completed downloader
  performs no further GET, including a full GET without Range.
- `TestResumeDownloadMemoryRestartDoesNotClaimRetention`: memory restart loses the
  remote object; a 404 missing-bucket/key refusal preserves the local prefix and state.
- `TestResumeDownloadRefusesOverwrittenRemoteAfterRestart`: on the filesystem
  profile, an SDK overwrite after restart produces PreconditionFailed/412 against
  the saved validator, with the prefix and state byte-for-byte unchanged.

The [failure tests](https://github.com/chester-hill-solutions/stow-s3/blob/fe9af03627fe56d262c64b3631e30fc400f6355b/conformance/resume_download_failure_test.go) add W06.B coverage on
filesystem, runtimefs and workspace:

- Corrupt/truncated saved prefixes refuse with `ErrChanged`; checksum-corrupt or
  truncated-JSON progress refuses with `ErrProgress`. Neither issues another GET
  or changes the damaged input files.
- `TestResumeDownloadContinuesAfterInterruptedRangeBody` injects a response-body
  error after 65,536 bytes of the second range. The verified 1 MiB prefix and
  progress file remain byte-identical. After another retained restart, a fresh
  SDK client retries the same range and original If-Match, then verifies exact
  final bytes/SHA-256. Seven range responses expose 5,308,733 client-consumed
  payload bytes, including the failed partial range. These are body-reader
  counts; transport prefetch and server/TCP egress are not measured.

Reproduce at `fe9af036` with `go test ./conformance -run TestResume -count=1` and
`go test ./examples/resumable-transfer -count=1`. The download fixture is
5 MiB + 317 bytes in 1 MiB ranges under a 32 MiB test ceiling: the uninterrupted
restart case's six successful
range responses transfer exactly 5,243,197 payload bytes in total. The first
1 MiB is retained before restart. These are correctness bounds, not throughput,
peak-memory or large-media measurements.

The W06.A test-source commit is `5e433f7a7dacdf5b2b4ec64a41ff878272165902`;
[PR #140](https://github.com/chester-hill-solutions/stow-s3/pull/140) records
integrated CI qualification. New download scenarios and example tests passed
locally on macOS ARM64; a later combined local run exhausted disk during existing
upload cases, so that combined run is not passing evidence. Native CI supplies
broader gates without weakening them. W06.B source is
`f8c0b2c5893a37ea97117614394fc53c261b80e0`; its focused/full conformance and
affected race checks pass locally on macOS ARM64. The separate
[W06.C Railway report](../docs/benchmarks/2026-11-14-resumable-transfers/README.md)
records bounded upload/download costs; the opt-in cost tests skip in ordinary CI.
This coverage does not qualify a live S3 provider, physical second host, portable
unfinished multipart state, signed-link expiry or large-media capacity. Remaining work stays in the
[canonical plan](../docs/development/storage-foundation-plan.md).

## Workspace checkpoint selection (native development contract)

`native/checkpoint_selection.py` exercises the executable on synthetic local
workspaces. Use `workspace checkpoint --id ID --registry-dir DIR --preview`
with optional `--portable` and repeated `--exclude PATH`. The separate
`workspace preview --archive FILE` inspects an existing archive.

- Pass each path as one argument. The native parser accepts up to 64 distinct
  roots, 1,024 UTF-8 bytes each and 8,192 in total. Use literal, case-sensitive
  workspace-relative components separated by `/`. No glob expansion, Git
  ignore rules, case folding or Unicode normalization. Reject absolute paths,
  leading `-`, empty or dot components, surrounding component whitespace,
  trailing dots, ASCII controls, backslashes, colons, `.git` and root `.stow`.
  `build` prunes `build` and descendants before descent, leaving `builder`.
  Remaining symlinks fail the scan. Sensitive defaults and private paths
  still apply. `--include-sensitive` cannot override an explicit exclusion.
- V1 (`files`) includes regular files only. V2 (`portable`) also captures
  logical objects, metadata, extra buckets and relative working directory.
  Primary keys follow the same literal selection even in escaped storage.
  Other buckets remain independent. Empty directories have no entries;
  portable restore creates the working directory if needed, so portable
  capture and preview refuse exclusions covering it. V1 restores at root.
- Preview holds the capture locks and measures inputs under capture admission.
  Lock files may appear. No staging area, receipt or checkpoint is reserved.
  Use the bare `--preview` switch, without `--request-key` or `--resolve`.
  A subsequent capture scans again. Preview grants no capacity or identity.
- JSON reports `version`, `profile`, `exclude` (requested roots), `excluded`
  (pruned roots, sensitive paths and omitted logical keys), `files`, `objects`,
  `buckets`, `omissions` and full counts. Private trees are skipped wholesale.
  Names are visible; treat the output as private. No contents, metadata values,
  credentials, provenance or absolute workspace root are printed. Each inventory
  list stops at 128 rows or 12 KiB. Check `truncated` before relying on lists.
  The whole response including newline is capped at 64 KiB; overflow fails.
  `max_files` counts files plus separate payloads (`payload_count`); `bytes`
  counts their combined sizes once. `max_bytes`, `max_files` and workspace
  and registry retention limits use zero for no explicit cap.
- For capture and resolution pass the same options, positive `--timeout` and
  `--request-key`; add `--resolve` for lookup only. Order of exclusions does
  not matter. The sorted `exclude` array enters the options digest only when
  nonempty. A changed set conflicts even for unmatched or redundant roots.
  Existing requests verify retained data without scanning current inputs.
  MCP continues to use its existing portable profile without selection flags.

### Client checkpoint controls

The existing `checkpointWorkspace` and `checkpoint_workspace` calls accept
`portable`, `preview`, `exclude`, `resolve`, `timeout` and `requestKey`
(Python: `request_key`). Pass an array or Python sequence of literal strings;
each item becomes one `--exclude` argument. The default unkeyed call still
returns `checkpoint_id`. Preview returns the native report directly.

For a keyed call supply a nonempty, unpadded key and a positive CLI duration
such as `10s` or `1m250ms`. Clients check pairing and reject missing,
non-string, blank or flag-like values before launch. The native CLI validates
units, fractional precision, positivity and overflow before dispatch. The
duration sets the checkpoint deadline inside the native process. Inspect `result.outcome` before using `result.checkpoint.id`.
A lost reply does not establish whether the checkpoint committed. Neither
client retries. Explicitly set `resolve: true` (Python: `resolve=True`) with
the same key and capture options. A missing receipt returns `not_found`.
Nonzero status, including conflict or cancellation, remains an exception.
Avoid logging arguments: the executable receives the key on its command line.

With the TypeScript package built, its dependencies installed without a
bundled platform binary, and Python using the native conformance environment,
run `python -EsB conformance/native/client_checkpoints.py bin/stow-s3`.
It uses the source Python package and compiled Node entry points. Both run
against disposable roots. A shim drops one successful reply and counts calls.
The receiver adopts only after the sender tree and registry are deleted.
The scenario also checks stale workspace edits and save receipts after restart.
