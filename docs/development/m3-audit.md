# Milestone 3: archive assertion audit

Scope: read the original release selectors at `fe9af036` and compare their
assertions with the standalone checks. The executable inputs remain the RC6
rehearsal artifacts and the checksum-pinned 0.4.4 and RC4 readers. No source
build or execution of the original test drivers is part of this audit.

| Reference group | Selectors | What to inspect |
| --- | ---: | --- |
| [S3 corpus and CLI](m3-corpus.md) | 3 | Status, payloads, errors, registry routing, output channels and refusals |
| [Admission](m3-admission.md) | 6 | Saturation, disconnects, signals, draining and byte budgets |
| [Migration](m3-migration.md) | 10 | Refusal diagnostics, unchanged trees, interruption and publication |
| [Checkpoint and recovery](m3-checkpoints.md) | 8 | Modes, exclusions, restoration, delta and refusal side effects |
| Released stores below | 3 | Historical validators, rollback, mixed layouts and durable bytes |

`test_assertions.py` binds the reviewed corpus and workspace JSON to their
digests and checks that each release selector has exactly one mapping row.
`receipts.py` independently requires the release groups and discovered
migration/released checks, starts and terminal outcomes. The 30 names alone
cannot detect a removed expectation inside a scenario. An edited fixture
requires a fresh comparison. The old receipt's 184 subtests do not expose
every intermediate value; these comparisons use source and observed outputs.

## Released stores

Source: `conformance/bloodapp/blood_migration_test.go` and
`blood_migration_records_test.go`. Replacement: `conformance/native/stores.py`.
All cases use explicit executables. The historical driver verifies both
version lines; the parity launcher additionally checks file identity before
and after execution. Every fixture server must drain on SIGTERM with exit 0.

| Original selector | Reference assertions → native observations |
| --- | --- |
| `TestBloodReleasedStoreMigration` | `writeMigrationFixture` → `write_fixture`: 200 for two buckets, the binary payload, HEAD, empty object and 129/1024-character keys. `checkMigrationFixture` → `verify`: compare raw Last-Modified, ETag, type, provenance and SHA-256; matching GET 200 and bytes, unchanged 304, mismatch 412, range 206 bytes 17–58 and total, empty bucket HEAD and one nested list entry. `checkMigratedPart` → one part, matching ETag and size 4 on old, migrated and rollback stores. `released_store`: RC4 and candidate reject original layout; stopped copy unchanged; repeat migration and downgrade refuse without changing destination. Complete upload and write another key; reopen for both bodies and multipart headers. Old rollback has neither new object (404); original snapshot unchanged. |
| `TestBloodReleasedDowngradeGuard` | `downgrade`: create RC4 bucket and object (200); 0.4.4 sees 404 on disposable copy. Require “mixed” on serve and migration with full snapshot equality. Upgrade untouched RC4 original, GET exact `rc4` bytes, then require old-reader “buckets” refusal and unchanged upgraded tree. |
| `TestBloodReleasedCompositeETag` | `composite`: complete 5 MiB plus four bytes on 0.4.4, require a two-part suffix, compare If-Match GET 200, entire body, ETag and whole-body SHA-256. Repeat after migration with original and substituted all-zero composite validators. Each report must disclose one preserved composite and request verification. Flipping the final byte of each source must cause checksum refusal. Original snapshot remains intact. |

## Staged consumer rehearsal

The workflow runs the added step after packed npm, wheel and MCP checks.
The local simulation starts at that step with the release directory layout:
`dist/native/stow-$TARGET.tar.gz`, extracted `$RUNNER_TEMP/stow-s3`, and
`$RUNNER_TEMP/{v0.4.4,0.5.0-rc.4}` containing the matching tarball, checksum
file and executable. It requires an absolute runner directory and a clean SDK
dependency path. Each extracted file must be regular, executable and match
its archive. Doctor must report the resolved candidate path, platform,
version and successful required checks. Recheck all three digests on exit.

The earlier checkout install could collide with another process. The new
script copies tracked SDK output, corpus sources and the archive runner to
a private directory. Bun 1.4.4 imports the existing SDK lock with the runtime
dependencies and tsx as roots. The native unit suite checks those roots
against the manifest. On Darwin, uv 0.13.4 installs seven hash-pinned wheels into a
private Python 3.12 environment; a floating resolution had selected
botocore 1.45.9 instead of the exercised 1.45.8. No project dependency was
added. The runner drops Node and Python import overrides and uses isolated
child configuration. It still relies on trusted PATH tools and package
availability.

Only the Bun install receives `BUN_INSTALL_CACHE_DIR=$work/bun-cache`.
The private directory starts empty and the existing exit trap removes it.
The regression supplies an inherited cache path, checks the install writes
inside the private tree, verifies the next command sees the inherited value,
and forces a failure to check cleanup. Earlier rehearsals used a warm cache.

At `3d40d4ac` a Darwin arm64 run with a read-only SDK started with no
private cache. Bun 1.4.4 populated it; all 30 installed package versions
matched lock records with integrity entries. The inherited directory retained
only its unchanged marker and the private staging directory was gone on exit.
The exact RC6 run matched 29 passing selectors and the approved filename
waiver. See worktree board `@blob:m3-private-cache`. Linux amd64 and Rosetta
results predate cache isolation. The later Linux read-only submission timed
out waiting for a testbox slot before execution.

Bun imports the SDK package-lock.json with the staged roots and runs with
`--frozen-lockfile --ignore-scripts`. A version match and a recorded integrity
field do not independently verify downloaded or installed bytes. This
rehearsal relies on Bun's lock import, package handling and registry access.
The executable identity checks and uv wheel hash checks are separate.

Paths with spaces, invalid inherited Node/Python, STOW and AWS overrides,
pre-existing consumer files and a read-only SDK exercise the staging boundary.
A directory or symlink at SDK node_modules causes refusal before installation.
An injected install failure must retain its exit code and leave no staging
directory. The initial Rosetta run completed the selectors but exited 1:
the private copy inherited read-only subdirectories. Cleanup now restores
owner write permission on private directories without following symlinks.
The failed run is excluded from passing totals. Removing execute permission
from each of the three Darwin amd64 binaries in turn stopped the launcher
before doctor. The Darwin arm64 comparison preserved 513 files across the
SDK and runner trees, including their modes, inodes and content digests.

## Platform evidence

| Target | RC6 comparison | Execution scope |
| --- | --- | --- |
| Linux amd64 | 30 passed | Testbox job `job-xm36g0v2`, before the final workspace containment, test discovery and cleanup changes. Subsequent 240 s and 300 s admission waits expired before execution. Neither produced a test result. |
| Darwin amd64 | 29 passed, one filename waiver | Rosetta, read-only SDK, after cleanup repair and before cache isolation. |
| Darwin arm64 | 29 passed, one filename waiver | Includes the fresh install at `3d40d4ac` described above. |
| Linux arm64 | 30 passed, no skips | Owner verification at `2f5f349d`, exact RC6 executable and both published readers, matched 162683339812. |

The Linux arm64 run used the same isolated LinuxKit ARM64 guest under HVF
as M2. The owner prepared dependencies on the host from locked inputs with
a private cold Bun cache and hashed uv requirements. The guest passed
same-key conditional and distinct-key quota competition in memory and
after SIGKILL/reopen, both partial PUT SIGTERM cases, all seven editor crash
boundaries and reader integrity and lease release. It did not exercise idle
expiry, hosted setup or the later script's cache override. Primary board:
`@blob:zero-go-arm64-2f5f349d`, SHA-256
`a93a646bd0858b8a7b366c973012e27783da8bf69b14e2030936d0cd2240ec81`.

## Additional safety coverage

Run the following from the checkout with the exact candidate path in
`BINARY`. These checks are separate from the historical 30. The reader
expiry option takes a real five minutes. All endpoints are local.

```sh
set -eu
for probe in safety editor_kill; do
  uv run --no-project --with-requirements conformance/native/parity-requirements.txt \
    python -B "conformance/native/$probe.py" "$BINARY"
done
uv run --no-project --with-requirements conformance/native/parity-requirements.txt \
  python -B conformance/native/reader.py "$BINARY" --expiry
```

- `blood_storage_quota_test.go`, concurrent conditional PUT: four distinct
  1 MiB bodies race with `If-None-Match: *`, one attempt each. Require one
  winner and three 412 PreconditionFailed responses on the same key, or
  three 507 InsufficientStorage responses on distinct keys. Independently
  derive the winning ETag, check the single LIST row and full GET. Repeat on
  disk and compare again after confirmed SIGKILL and reopen.
- `blood_transport_controls_test.go`, stop during upload: on one and two
  shards, require 100 Continue on a signed PUT, send only seven of 32 bytes,
  SIGTERM and disconnect, require clean exit, reopen and compare original
  bytes and validator. The release admission checks separately exercise
  held GETs and idle connections during shutdown.
- `blood_editor_kill_test.go`: calibrate limits from a real committed receipt.
  Set a file-size limit only in the child, use the first response byte as a
  dispatch barrier, then kill with the reply undrained. Cross-check payload
  inode, bytes, index and journal before death and after recovery. All six
  nonterminal cuts must block resume, checkpoint and destroy. Replay the
  acknowledged save, resolve and replay the interrupted save, and ensure
  recovery preserves the payload inode and modification time.

| Editor cut | Evidence at SIGKILL | Required result |
| --- | --- | --- |
| prepared | Original file, prepared intent | not_committed |
| publishing | Original file, publishing intent | unknown |
| bytes / bytes-same | Replaced inode, publishing intent, including identical content | unknown |
| published | Publication proof, original index | committed |
| indexed | Publication proof, new generation in index | committed |
| terminal | Receipt only, indexed generation | committed |

Unknown outcomes retain exact pending bytes, reject a different save and
never invent a receipt. Terminal outcomes must preserve the generation.
These cuts exercise post-dispatch process death; torn system calls and
power-loss durability require different evidence.

- `blood_checkpoint_reader_test.go`: check the two-byte range across 64 KiB,
  second file and EOF. Refuse changed permissions, corruption outside that
  range and a substituted checkpoint root with reused children. Verify
  restored bytes between faults. Probe workspace and checkpoint locks by
  nonblocking exclusive `flock` after setup refusal, graceful close and kill.
  Three stdio readers and one disconnected HTTP reader verify the reported
  four-to-five-minute lifetime, active destruction refusal, idle lock release
  before another read, error without a result after expiry and successful
  fresh reads. HTTP uses independent loopback requests.

## Residual coverage

1. A separate hosted run is required to demonstrate runner setup, artifact
   download, package availability and the final workflow on each architecture.
   The Linux arm64 evidence covers the M3 driver at `2f5f349d` only.
2. The CLI, S3 and JSON-RPC assertions establish external behavior. They do
   not establish Go embedding API or SDK-specific behavior. Preserve the
   installed-package, historical-reader and existing release checks.
3. Reader pruning, in-flight close, deadlines and backpressure, overlapping
   TLS reservations and pipelined byte-credit return remain separate cases.
   These and multipart reservation recovery are the next safety priorities.
4. The synthetic origin cannot establish live-provider semantics. Coverage
   thresholds, downstream support and retirement require separate decisions.
