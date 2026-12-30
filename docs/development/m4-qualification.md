# M4: native safety qualification

Run from the repository root after authenticating the input artifacts as
described in the [transition notes](post-rc6-zero-go.md). Use the candidate
archive for the execution platform. The paths below are examples.

```sh
export TARGET=linux-amd64 RELEASE_VERSION=0.5.0-rc.6
export RUNNER_TEMP="/absolute/path/to/runner"
scripts/check-native-parity.sh --qualify "/absolute/path/to/stow-$TARGET.tar.gz"
```

Supply `stow-s3` extracted from the candidate at the root of `RUNNER_TEMP`.
Each of `v0.4.4/` and `0.5.0-rc.4/` beneath it must contain the published
`SHA256SUMS.txt`, `stow-$TARGET.tar.gz` and extracted `stow-s3`. Keep the
SDK dependency path clear. The runner requires Bash, Python 3.12, uv, Node,
Bun and OpenSSL. It uses the private Bun cache and hashed wheel environment
once for the whole invocation. Package installation needs access to the
configured package sources. All safety fixtures use local processes, files
and loopback connections.

**M4 alone cannot clear shipment.** The release consumer uses `--shipment`
to require a separate [default SDK check](post-rc6-zero-go.md#milestone-6-release-and-quality-checks)
on the same extracted binary. It does not use M4’s adjusted quota request.

With no arguments the launcher runs the archive checks only.
`--qualify` adds a mandatory second stage after successful archive checks.
The additional argument must be an absolute archive path. The launcher
checks executable bytes, pinned reader checksum files, execute permissions
and doctor identity. It rechecks permissions and all three digests after each
stage, before starting the next stage or reporting success.
Matching a candidate to its archive does not authenticate that archive's
provenance; the RC6 evidence comparison uses the frozen manifest pins.

## Required results

Require exit 0 and both accounting lines. Archive validation uses the live
release selectors and historical discovery, currently 30 names. Preserve
the sole Darwin fixture waiver. The 15 additional groups require a RUN and
PASS for every name, with no waivers. The verifier also compares 35 variant
receipts, including both guarded MCP scenarios on both versions, the seven editor outcomes, both TLS slot counts, three
pipeline modes and both multipart backends. Reader expiry must report three stdio
completions and one HTTP completion after their real deadlines. Each reader
has its own temporary workspace. Native Linux and qualification always wait for expiry.
Mixed Make targets use Python 3.12, uv and OpenSSL (Homebrew openssl@3 on
macOS). They install the hash-pinned wheels once per process suite in a
temporary environment. The other reader checks run by default; set
`STOW_TEST_READER_EXPIRY=1` to include the same five-minute wait.

The doctor has a 20-second limit. The archive and safety stages have separate
1,200- and 600-second limits. The safety stage includes one concurrent
five-minute expiry wait. A stage timeout or SIGTERM to the Python supervisor
kills the active process group. Both stages use its disposable temporary
directory, so cleanup also covers interrupted fixtures. Treat
partial output, a missing result, or a failed cleanup as failure. Keep the
first failure and its input identities. The additional probes do not replace
the release workflow, installed-package checks, ABI tests or coverage gates.

## Assertion map

Original references below are under `conformance/bloodapp/`. The native
drivers are under `conformance/native/`. See the [M3 audit](m3-audit.md)
for detailed conditional, signal, editor and idle reader observations.

| Required safety receipt | Native evidence |
| --- | --- |
| `TestGuardedMCP` | `guarded.check_guarded` (2025-11-25 and 2026-07-28): observation, stale and changed-back conflicts, quota, denial, replay and resolution after an unread reply. |
| `TestLoopbackReadback` | `readback.check_readback`: synthetic mirror, restart, competing writer, cold readback and conditional cleanup refusal. |
| `TestBloodNativeConcurrentConditionalPut` | `safety.competition`: four same-key or quota contenders in memory and on disk, including SIGKILL/reopen. |
| `TestBloodTransportStopDuringUpload` | `safety.partial_uploads`: one and two shards, SIGTERM with incomplete PUT, original bytes and ETag on reopen. |
| `TestBloodEditorKillBoundaries` | `editor_kill.check`: all seven journal boundaries, pending and terminal evidence, replay and unchanged payload. |
| `TestCheckpointReaderIntegrityAndLifecycle` | `reader.probe`: cross-block range, EOF, mode/content/root changes, refusal, normal close and SIGKILL lease release. |
| `TestBloodCheckpointReaderPrune` | Move the workspace while attached. Prune must leave the record in place; the reader must still return `saved`. |
| `TestBloodCheckpointReaderCloseWithRead` | Close stdin after submitting the range. Require a complete `aa` response, released leases and an immediate successful reattachment. |
| `TestBloodCheckpointReaderRequestDeadline` | Both stdio and HTTP reject the 1 ns request before admission. A subsequent live read creates the admission slot and returns `saved`. |
| `TestBloodCheckpointReaderBackpressure` | Fill stdout before dispatch, hold past 250 ms, check both leases, drain padding, require only an error, then read successfully on the same attachment. |
| `TestBloodServePipelineReturnsDownloadCredit` | Plain, TLS and workspace: consume a 12 MiB GET before 100 Continue. A second full GET fits the 20 MiB budget while the pipelined PUT waits. Drop the upload and check admission. |
| `TestBloodServeTLSOverlappingDownloads` | One slot: health and second download refuse. Two slots: gate on a cold fill and HEAD; a one-byte GET refuses. After the first 8 MiB drain, another 8 MiB fits while the second remains held. Verify bodies and recovery. |
| `TestBloodServeMultipartReservations` | Workspace and native stores share a target slot, charge staged bytes, preserve replacement and abort semantics, reject tighter quotas after shutdown, complete and retain the reservation across deletion. |
| `TestBloodServeNativeMultipartRecovery` | Missing descriptor, wrong owner and truncated part must fail startup. Repair from original bytes, complete with the original validator and require removal of the staged part. |
| `TestCheckpointReaderIdleStdioAndHTTP` | Three stdio and one disconnected HTTP attachment release both locks without a new read, reject expired reads and permit fresh readers. |

Reader reference: `blood_checkpoint_reader_test.go`. Pipelined and TLS
reference: `blood_response_admission_test.go`. Multipart reference:
`blood_storage_quota_test.go`. These are external behavior checks against
the extracted executable. They do not establish Go client API equivalence.

## Behaviors that distinguish the probes

- The deadline test checks that the admission file does not exist after each
  refused request. The control must both read the file and leave evidence of
  admission. The backpressure test fills the pipe before launching the
  reader, waits one second, drains exactly the padding and checks response
  IDs on the same pipe. A failed connection cannot satisfy the refusal.
- The two-slot TLS probe waits up to eight seconds for the loopback origin
  to send the signed cold GET's body. It then requires a successful retained
  HEAD and a 503 SlowDown on the one-byte GET. A second warm GET alone would
  not establish an overlapping reservation. The returned-credit GET has
  no retry. Recovery checks read the object again after both drains.
- The reservation test uses a four-byte seed, two object slots and eight
  total bytes. Both workspace and cross-bucket native storage must refuse
  the zero-byte PUT with HTTP 507 and InsufficientStorage. With the Python SDK's automatic
  Expect header the empty PUT failed while parsing the final status line. The fixture omits Expect only for that PUT and requires
  content length zero. A connection error, another HTTP status or a
  different service code fails. The pipelined PUT still requires 100 Continue.
- Recovery uses a stopped disposable store. Each damaged state must refuse
  startup within three seconds with the expected diagnostic on stderr.
  Signals and timeouts fail. Completion after repair verifies the exact
  payload and disappearance of the staged file.

## RC6 execution record

The first Linux amd64 run at `35cd90ff` is recorded in the
[transition notes](post-rc6-zero-go.md). The integrated command used the
probe implementations at `9ff1390d`. Two subsequent changes added an input
check between stages and cleanup on cancellation (`ae7e7b47`), then
required every variant receipt (`cc9b9bf4`). The actual probe functions
were unchanged. The archive-only command was exercised separately after
the supervisor change.

| Host | Archive comparison | Additional qualification |
| --- | --- | --- |
| Linux amd64 (`job-za8cjkgs`) | 30 passed, matched 162683338857 | 15 groups passed, all 26 variant receipts verified |
| Darwin arm64 | 29 passed, invalid-filename waiver, matched 162683338777 | 15 groups passed, all 26 variant receipts verified |

Each run used the exact RC6 executable, both published readers, an isolated
Bun cache and real idle expiry for three stdio readers and one HTTP reader.
The stricter verifier accepted both complete safety logs. Removing each
RUN, PASS or variant line individually failed in all 56 cases per host, as
did duplicating each line. The SIGTERM control terminated the active stage,
returned 143 and removed its temporary directory.

The worktree board receipt `@blob:m4-native-qualification` records the
individual outcomes, fixture hashes, driver revisions and controls for
continuation. Linux used Node 22 and Darwin used Node 24. This comparison
does not qualify the hosted setup, Linux arm64 or Darwin amd64 for M4.
The release gates and Go retirement decision remain unchanged.
