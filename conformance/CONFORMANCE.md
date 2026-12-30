# SDK Conformance Tests

Local-mode tests in this package exercise the real `s3api.Server` with **SigV4 auth** (not `DevBypass`). The shared corpus is run through the AWS SDK for Go v2 (`service/s3`) and the Node AWS SDK v3 (`@aws-sdk/client-s3`).

Contract reference: [docs/contracts/compat-contract.md](../docs/contracts/compat-contract.md) §2 SDK flows.

## Run

```bash
make test-conformance
# or
scripts/with-frozen-bridge.sh go test ./conformance/... -count=1 -v
# Node shared-corpus runner (after the package build)
cd packages/stow-s3 && npx tsx --test test/integration.test.ts
```

## Shared declarative corpus

`corpus/cases.json` is the single source of truth for cross-SDK behavior. Each
case is isolated, declares its own setup and expected SDK-visible result, and is
executed by both runners:

- the Go runner in `corpus_*.go` uses the AWS SDK for Go v2 and the configured
  conformance store (`STOW_CONFORMANCE_BACKEND`: `memory`, `filesystem`,
  `runtime`, or `adapter`);
- the Node runner in `packages/stow-s3/test/shared-corpus.ts` uses
  `@aws-sdk/client-s3` against a fresh local instance for each case.

A case can declare `requires`. The runner skips a case whose requirement the
configured backend does not provide, and reports it as a skip rather than a
pass, so a capability the backend lacks is visible instead of silent. Today the
only requirement is `multipart`, which the `adapter` backend does not offer.

### Run the corpus against a persistence adapter

The corpus is importable. A host with a Go adapter runs every case in its own
repository:

```go
import (
	"testing"

	"github.com/chester-hill-solutions/stow-s3/conformance/corpus"
	"github.com/chester-hill-solutions/stow-s3/pkg/stow/persistence"
)

func TestMyAdapter(t *testing.T) {
	corpus.RunAdapter(t, func(t *testing.T) persistence.Adapter {
		return myAdapter(t)
	})
}
```

`RunAdapter` starts a private SigV4 server per case over the adapter bridge
(`internal/adapterbridge.Bind`), runs the case, and reports pass, fail or skip.
The adapter contract has no multipart operation, so multipart cases skip and say
so. The package imports `internal/...` for the bridge, signing and server, so it
is this repository's lane rather than a package a host imports; a host qualifies
its adapter with `pkg/stow/persistence/adaptertest`, which is
[importable](../docs/contracts/persistence-adapter.md#verifying-an-implementation).

Inside this module's tests, a storage that is already an S3 endpoint runs the
same cases with `corpus.Run`, which builds the client from an endpoint and
credentials:

```go
corpus.Run(t, func(t *testing.T) *corpus.Env {
	return &corpus.Env{
		Endpoint:    "http://127.0.0.1:9000",
		Credentials: corpus.Credentials{AccessKeyID: "...", SecretAccessKey: "..."},
	}
})
```

The cases are read from `cases.json` next to the runner, so a run needs a source
checkout; it is the same file every SDK driver uses. The `adapter` value for
`STOW_CONFORMANCE_BACKEND` runs the directory reference through the same path in
this repository's suite.

## Coverage (local mode)

| Flow | Test |
|------|------|
| PutObject round-trip | `TestPutGetRoundtrip` |
| HeadObject metadata | `TestPutGetRoundtrip` |
| ListObjectsV2 prefix | `TestListObjectsV2Prefix` |
| DeleteObject | `TestDeleteObject` |
| CopyObject | `TestCopyObject` |
| Range GET | `TestRangeGetObject` |
| Multipart upload | `TestMultipartUpload` |
| Presigned GET/PUT | `TestPresignedGetPut` |
| DeleteObjects batch | `TestDeleteObjects` |
| SigV4 enforced | `TestSigV4RejectsUnsigned` |
| Shared declarative corpus | `TestSharedCorpus` (Go v2; memory/filesystem/runtime adapter) and the Node shared-corpus suite |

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

## Live-provider matrix

The [live workflow](../.github/workflows/live.yml) runs separate `aws-s3`,
`cloudflare-r2` and `custom` jobs. Each job uses its own environment's
`STOW_LIVE_ENDPOINT`, `STOW_LIVE_ACCESS_KEY_ID`, `STOW_LIVE_SECRET_ACCESS_KEY`,
optional `STOW_LIVE_SESSION_TOKEN`, `STOW_LIVE_BUCKET` and `STOW_LIVE_BUCKET_PREFIX`.
`auto` compares each HTTPS endpoint with its profile; several configured
environments can run. For one authorized scope, select the **specific** profile.
Missing configuration skips unless `require_configured=true`.

The weekly schedule always runs credential-free. Manual dispatch defaults to
`dry_run=true`; only explicitly setting it to `false` permits provider access
and the disposable write. The reusable release call retains its existing
boolean input and default: explicit `true` stays dry, and explicit `false`
allows the configured gate to run. A single decision controls both steps'
credentials, disposable consent, the test and receipt eligibility. Dry runs
supply no endpoint, access keys or session token to either step.

Before any live run, record the approved provider, bucket, isolated prefix,
operations, limits, cleanup owner and candidate/client versions. Keep secrets
out of evidence. See [candidate qualification](../docs/development/blood-release-acceptance.md#candidate-qualification).
The separate browser workflow requires explicit consent for disposable writes
and temporary localhost CORS. It does not inherit permission from this suite.

| Scope | What a pass establishes |
|---|---|
| Loopback only | The built Blood CLI serves signed requests against synthetic storage: paged listing, GET/HEAD, local multipart checksum, completion and abort, local conditional writes, and separate mirror conflict and retry tests. |
| `go-mirror` | One Go adapter mirror into the disposable prefix. Verify bytes, ETag and content type locally and remotely. |
| `go-mirror-native-readback` | The same Go mirror plus signed GET and HEAD through a fresh Blood run-through server for the same object. The local bucket is initialized without enabling upstream writes. |

The additional readback requires manual `native_readback=true` and a concrete
provider. Locally set `STOW_CONFORMANCE_NATIVE_READBACK=true` and point
`STOW_BLOOD_APP` at the full CLI in addition to the existing live configuration
and `STOW_CONFORMANCE_DISPOSABLE=1`. No native live writes, multipart uploads
or new cleanup targets are enabled. A live pass covers only the recorded scope.
Real-provider pagination, multipart, native conditional writes and native
mirror recovery still require separate authorization and evidence.

Both live paths use a single generated key under the approved prefix with
provider, run/attempt and nonce. Require `If-None-Match: *` on creation.
After success delete only that key with `If-Match`, then check absence via
HEAD and exact-key prefix listing. On an ambiguous write, validator mismatch
or unsupported conditional delete, stop and reconcile the run's prefix with
the owner. Never retry cleanup with an unconditional or recursive delete.

For offline checks, use an isolated checkout with the pinned Blood and Go
toolchains. From the repository root:

```bash
make build blood-build
export STOW_BLOOD_APP="$PWD/bin/stow-s3"
scripts/with-frozen-bridge.sh go test ./conformance -count=1 -run '^TestNativeReadbackLoopback$'
scripts/with-frozen-bridge.sh go test ./conformance/bloodapp -count=1 -run '^TestBloodProviderLoopbackSignedS3$'
STOW_LIVE_PROFILE=aws-s3 STOW_CONFORMANCE_DRY_RUN=true ./conformance/live-provider.sh resolve
STOW_CONFORMANCE_DRY_RUN=true ./conformance/live-provider.sh test
```

Dry runs build and exercise loopback in CI, then skip the live test before
provider configuration or requests. Skipped, failed and dry runs cannot
produce a verified receipt. With no opt-in, normal Go tests skip live access.

## Gaps / not yet covered

- **Range reads** (§2.9): covered as of 2026-09-27 by seven `rangeGet` cases in
  the shared corpus — plain, suffix, open-ended, a clamped end, a whole object
  requested as a range, and two unsatisfiable requests. Still not covered at the
  wire in `internal/s3api` for a checksummed object, which is where the defect
  the corpus cases found lived.
- **Virtual-hosted URL style** (§2.8): path-style only in this suite; virtual-hosted smoke test pending.
- **ListObjectsV2** token bounds/invalid-token behavior (§2.4): the shared corpus covers prefix, delimiter, `encoding-type=url`, and multi-page continuation; the negative token matrix is pending.
- **CopyObject** remaining conditional/status combinations (§2.6): cross-bucket copy, `REPLACE` metadata, and `if-none-match` are in the shared corpus; the full date/if-match matrix is pending.
- **Presigned URL** expiry and OPTIONS preflight (§2.3): happy-path GET/PUT only.
- **Run-through / upstream** (§6.4): the provider matrix and disposable object lifecycle are implemented, but the live suite still covers one mirror round-trip rather than all six contract scenarios.
- **Node AWS SDK v3** (`@aws-sdk/client-s3`): the shared corpus runs through the Node runner in `packages/stow-s3/test/shared-corpus.ts`; direct-runtime differential cases remain future work.
