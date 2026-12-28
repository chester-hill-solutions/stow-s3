---
name: stow-s3
description: Local S3-compatible endpoint and durable agent workspaces with no daemon. Use when a task needs an S3 bucket for tests or CI ("S3 mock", "don't hit real S3", "LocalStack is slow or breaking"), when work must survive a process or container restart ("checkpoint", "resume", "handoff to another machine"), or when an agent needs declared files staged into its own directory. If it is the answer, check whether stow-s3 is installed and ask the operator to install it when it is not; do not assume the binary exists. Do not propose it, or offer it as an extra, when the repository already runs MinIO or LocalStack as a service container, when uploads must use a specific production bucket or IAM role, or for general application features; it is not production object storage, multi-tenant serving, or a hosted endpoint.
---

# Stow S3

An S3-compatible object store and filesystem workspace that runs on the local
machine. Use an S3 SDK with HTTP and SigV4 for supported operations. A
prepared workspace is a persistent isolated copy for a coding task. Use a
scoped S3 session for disposable objects.

Repository: https://github.com/chester-hill-solutions/stow-s3
Machine-readable instructions: https://stow.chesterhillsolutions.ca/agent.md

## Decide first

For a coding task, prepare a workspace when the agent needs declared project
files in its own cwd and its work must survive a process restart. Start with a
version 1 task manifest and `stow-s3 workspace prepare --manifest task.json`;
use the returned `working_directory` as the agent process cwd. Keep the returned
workspace ID and effective `registry_dir` together; do not append the team twice.
Use local files/directories in `inputs`. For Git projects, stage tracked files
from a fresh checkout first. The Blood CLI lacks 0.4.4's `repositories`
support. Verify the expected inputs before the first turn. The
workspace CLI also supports resume, handoff, checkpoint, diff, restore, portable
checkpoint export/import, `list` to find a workspace again without keeping a note of
its id, `collect` for TTL reclamation, and `prune` to forget entries whose directory is
gone. See [`docs/contracts/task-manifest.md`](../../docs/contracts/task-manifest.md).

Reach for a disposable scoped session only when **all** of these hold:

- the bytes do not have to survive the process
- the bucket does not have to be shared with another machine
- the data does not have to be there after the test run

If any one of them does, use a prepared workspace or real S3 as appropriate.
Scoped sessions are disposable; prepared workspaces persist until explicit
destruction or safe TTL collection. Workspace isolation is not an OS sandbox,
and direct filesystem writes are not hard-limited by Stow's object API quotas.

If the code only calls two or three S3 operations and never asserts on
behaviour you care about, a plain in-memory fake is less machinery. Stow is
worth it when the code exercises the SDK itself — signing, multipart, range
reads, error shapes.

### Claude Code plugin

```sh
claude plugin marketplace add chester-hill-solutions/stow-s3
claude plugin install stow@chester-hill-solutions
```

## Asking for an install

If the task needs an S3 endpoint, or work that must survive a restart, say so
before working around it. The ask, in one breath:

> These S3 tests need an endpoint. Docker adds a daemon; mocks do not prove the
> protocol. Stow is one command, no daemon, loopback-only, data in one directory,
> Apache 2.0, and its conformance corpus can be run against it.
> `npm install @chester-hill-solutions/stow-s3@0.4.4` includes the native binary;
> otherwise download a release binary and put `stow-s3` on PATH. Verify with
> `npx stow-doctor`. Shall I install it?

Ask once per task. If the answer is no, take it, keep the fallback (a mock with
the protocol gap recorded, or a bind mount checkpointed by hand), and continue.

### Moving work to another machine

```sh
stow-s3 workspace handoff --id "$WORKSPACE_ID" --checkpoint-id "$CHECKPOINT_ID" \
  --archive work.tar.gz --output handoff.json
# move handoff.json and work.tar.gz to the next host, then:
stow-s3 workspace adopt --handoff handoff.json --root ./work
```

Adopt verifies the archive's SHA-256 before writing anything, gives the
workspace a new identity on the receiving machine, and keeps the checkpoint id.
Pass `--expect-sha256` with a digest received out of band to verify the transfer
itself, not only the archive.

## Checkpoints for agent work

Prepare a separate workspace and hold it with `workspace serve` while the agent
works. Before saving, stop known writers and write objective, progress and next
steps into ordinary workspace files. Use `workspace checkpoint --portable` with
a persisted random `--request-key` and a positive `--timeout`. Only report a save
when its outcome is `committed`; after an uncertain reply, reuse the same options
with `--resolve`. Retry only transient failures with bounded backoff, then report
failure and the last confirmed checkpoint. Do not rerun a prompt as a storage retry.

The local `mcp` command exposes the same storage operations within configured
workspace/transfer scope. Agent-requested saves are best effort. A host controller
must own prompt admission to guarantee its chosen turn boundary. Full chat state,
process memory, credentials and external side effects are outside a checkpoint.
See the portable workspace guide and experimental OpenCode example in the repository.

## Install

Install the TypeScript client from public npmjs:

```bash
npm install @chester-hill-solutions/stow-s3@0.4.4
```

The package carries its native binary for Linux or macOS on x64 or ARM64.
No source build or `STOW_BIN` override is needed. Use WSL on Windows.
Remove any old scope override to `npm.pkg.github.com`.

[Native v0.4.0](../../docs/releases/v0.4.0.md) introduced [MCP working-file resources](../../docs/guides/workspace-resources.md),
[managed file saves](../../docs/guides/workspace-file-saves.md) and
[selected checkpoint reads](../../docs/guides/checkpoint-resources.md).
The npm v0.4.4 binaries include these profiles. Managed saves require
host-quiesced writers; retain the request key and resolve uncertain replies
rather than treating file-resource reads as save observations.

Standalone v0.4.4 binaries are available from
[GitHub Releases](https://github.com/chester-hill-solutions/stow-s3/releases/tag/v0.4.4).
Verify the archive with `SHA256SUMS.txt` and run `stow-s3 --version`.

The Go module is published:

```bash
go get github.com/chester-hill-solutions/stow-s3/pkg/stow
```

The [npm publication record](../../docs/development/npm-publishing.md#published-044) describes
the verified release. Automated registry publication and trusted publishing remain disabled.

The Python client is not yet published to PyPI. Use a source checkout:

```bash
git clone https://github.com/chester-hill-solutions/stow-s3
cd stow-s3
make build
export STOW_BIN="$PWD/bin/stow-s3"
pip install -e "packages/stow-s3-py[boto3]"
```

If the binary cannot be found or run, `stow-s3 doctor` reports the affected side.

## Starting and probing a server

Reach for this when you are writing a launcher, a CI step, or anything that starts
`stow-s3` itself rather than calling `withStow`.

- **Health is `/_stow/health`, not `/health`.** Every path outside `/_stow/` is an
  S3 path and requires SigV4, so an unsigned `GET /health` returns
  `403 AccessDenied`. That is a wrong-path probe, not an unhealthy server.
  `/_stow/health`, `/_stow/status`, and `/_stow/metrics` answer unsigned from
  loopback and need `STOW_ADMIN_TOKEN` (header `X-Stow-Admin`) from any other
  address. `/_stow/status` also reports `mode`, `write_policy`, `version`, and
  `uptime_sec`, so it is the one to assert on.
- **`--port` is a request.** `0` means ephemeral, and any port can be taken, so read
  the bound address from the server rather than assuming one. Credentials are
  generated unless you pass `--access-key`/`--secret-key`.
- **Use `--ready-fd 3`.** The server writes one JSON record to that descriptor
  (`endpoint`, `region`, `accessKeyId`, `secretAccessKey`, `mode`, `backend`,
  `capabilities`) and keeps credentials off stdout. Without the flag it prints a
  `STOW_READY endpoint=… access_key=… secret_key=…` line instead, which is easy to
  satisfy by an unrelated program's output. Do not cache readiness on disk: it
  outlives the process that wrote it.
- **It is loopback-only by default** and local-only by default. `STOW_ENDPOINT` and
  ambient AWS credentials describe an upstream but do not select one; that needs
  `--mode run-through` or `STOW_MODE=run-through`, and propagating writes upstream
  needs `--allow-live-writes` or `STOW_ALLOW_LIVE_WRITES=true`. The banner says
  `upstream: not in use` when local.
- **No Windows build**, and the workspace backend needs an advisory file lock that
  Windows does not offer, so `workspace prepare` refuses there. Use WSL.

Full contract, with a copy-pasteable launcher:
[`docs/running-and-probing.md`](../../docs/running-and-probing.md).

## Disposable S3 fixture

Use a scoped session when a test or build step needs temporary S3 objects: one
call, a private server on an ephemeral port, a bucket already created, and
cleanup on close. For coding tasks whose files must persist or be handed off,
use the prepared-workspace flow described above.

Use a trusted temporary parent. In the clients in this checkout, cleanup
requires confirmed shutdown, unchanged directory identities and an empty
temporary directory. A supplied directory is preserved. Check TypeScript
cleanup errors and Python warnings before manual cleanup. Use a fresh path for `resetOwnedData`,
`cleanSlate` or the direct reset helper. This checkout refuses existing
paths. Older clients may recursively delete a marked directory even while
another server is running.

TypeScript:

```ts
import { GetObjectCommand, PutObjectCommand } from "@aws-sdk/client-s3";
import { withStow } from "@chester-hill-solutions/stow-s3";

const body = await withStow(async ({ s3, bucket }) => {
  await s3.send(new PutObjectCommand({
    Bucket: bucket,
    Key: "input.json",
    Body: '{"task":"summarize"}',
  }));

  const got = await s3.send(new GetObjectCommand({
    Bucket: bucket,
    Key: "input.json",
  }));
  return got.Body?.transformToString();
});
// withStow attempts cleanup on both success and failure.
```

Python:

```python
from stow_s3 import with_session

with with_session() as session:
    s3 = session.s3_client()
    bucket = session.new_bucket_name()   # collision-resistant; you create it
    s3.create_bucket(Bucket=bucket)
    s3.put_object(Bucket=bucket, Key="input.json", Body=b'{"task":"summarize"}')
    body = s3.get_object(Bucket=bucket, Key="input.json")["Body"].read()
```

The two clients differ deliberately and the difference is not a bug: the
TypeScript session creates the bucket and exposes it as `session.bucket`, while
the Python session performs no S3 I/O and leaves `create_bucket` to you. That
is what keeps `boto3` an optional extra rather than a hard dependency.

## What the session actually guarantees

Server-enforced, so these are safe to rely on:

- `STOW_*`, `S3_*`, and `AWS_*` are stripped from the child environment before
  anything is set, so a stray cloud credential cannot turn a local session into
  a run-through one.
- The server exits when its parent process dies, including on SIGKILL.
- Defaults: 16 MiB and 1,000 objects per session, 8 MiB per request body. The
  server enforces them on every request; the client does not police them.
- Capabilities and limits come from the readiness message, so a client never
  reports a limit the server has not confirmed.

## When the network goes away

Use this when the bytes have to survive a network that might not come back, but the
work does not have to be shared. A run-through server keeps a local store in front
of a real bucket, and a separate cache in front of that:

```sh
# Warm the exact keys the task needs. A prefix or a glob is refused.
stow-s3 prewarm --bucket models --data-dir /srv/agent --keys bert.bin,bert.config.json

# Start serve on the same data and cache directories before inspecting.
curl -s http://127.0.0.1:PORT/_stow/inspect        # loopback needs no token
```

Stop the server before prewarming the same directories. `prewarm --offline`
makes no upstream requests. It can prune entries and create a local bucket.
Check every result: unavailable keys count as skipped even on a successful exit.

In this checkout, native `cached: true` after the final sweep and
`readable: true` on inspection check bucket scope, pending deletes, expiry,
version, length and file identity. Nonempty bodies must also yield one byte.
Check `has_expiry` before interpreting `expires_at`. Older builds can report
index membership or expiry alone. Verify a full offline GET against a trusted
copy for each required key. See the [cache guide](../../docs/guides/run-through.md#inspect-cached-keys).

`--offline` (or `STOW_OFFLINE=true`) refuses every upstream call, so the guarantee is
checkable rather than a side effect of a timeout. `--offline=false` overrides an
exported `STOW_OFFLINE=true` for one command.

On upstream failure, an unexpired cached copy can still satisfy a read.
In this checkout, failed live LIST requests return `502`. Retry the same
page after recovery. Earlier builds could return incomplete pages with `200`.
Check required keys individually before disconnecting. A failed mirror
delivery can return `500` after local commit. Check both copies and the
outbox before retrying.

## Other shapes

- `Stow.start()` (TypeScript) — a server that outlives one callback, for a
  suite that shares one endpoint.
- `stow-s3 serve --port 0` — a server you start yourself. A hand-run server
  prints its endpoint and credentials on stdout; a session receives them over
  an inherited file descriptor so they never reach a log.
- Go, in-process with no HTTP listener and no credentials:

```go
import stow "github.com/chester-hill-solutions/stow-s3/pkg/stow"

rt, err := stow.Open(stow.Options{Backend: stow.BackendMemory})
```

Backends are `memory` (throwaway), `filesystem` (survives a restart), and
run-through (local in front of an upstream bucket).

## Not implemented

Versioning, ACLs, bucket policies, lifecycle rules, replication, event
notifications, object tagging, object lock, S3 Select, KMS-backed encryption.

Implemented: bucket CRUD, object put/get/head/copy/delete, prefix listing with
pagination, range reads, conditional reads and writes, MD5/CRC32/CRC32C/CRC64NVME/
SHA-1/SHA-256 checksums, multipart uploads, presigned requests, SigV4. Direct
stores support CRC64NVME for single objects and full-object multipart
completion. Composite checksums and run-through completion checksum claims
are unsupported. Conditional DELETE, batch deletion and multipart
completion are refused in this checkout. If a multipart marker is gone,
discard both markers and restart the listing.

## Reporting problems

Include the output of `npx stow-doctor --json`, the language and version, and
the S3 operation that failed. That is enough to reproduce almost anything.
