# Running and probing a Stow server

Use this guide to start a server, read its endpoint and credentials, and check readiness.
<!-- repo-only:start -->
Tests in `internal/s3api/probe_contract_test.go` and `conformance/bloodapp` verify the protocol behavior.
<!-- repo-only:end -->

## Start a server

Choose how to manage the server:

| Shape | Use when | Credentials |
|---|---|---|
| `withStow()` / `with_session()` (TypeScript, Python) | One test, one bucket, throwaway | generated for you |
| `stow-s3 serve --port 0` | A server you start and stop yourself | generated unless you pass them |
| `stow-s3 serve --port 9000` | A fixed port you need | generated unless you pass them |

`--port 0` asks the OS for an ephemeral port.
Read the bound endpoint from readiness output. A requested fixed port can be unavailable.
Legacy single-dash spellings from the old Go CLI (`-port`, `-data-dir`, `-json`, `-id`, ...)
are normalized to their `--flag` forms; unknown flags are rejected.

On POSIX, `serve` chooses up to four HTTP reactor shards by default.
`--http-shards N` or `STOW_HTTP_SHARDS` overrides the count. Each shard has its
own worker pool and shares the listening socket. `SIGINT` and `SIGTERM` drain
in-flight requests across all shards.

`serve` and `workspace serve` admit up to 16 requests per process by default.
`--max-concurrent-requests` sets that limit across all shards. Admission happens
before body buffering and authentication. A saturated server replies with
`503 SlowDown` and `Retry-After: 1`. Retry with backoff.

`--max-request-bytes` defaults to 8 MiB per request, including each uploaded part.
It leaves download sizes unrestricted. Oversized bodies normally return S3
`EntityTooLarge`. If a chunk-size line arrives separately after the request
headers and exceeds the parser's buffer bound, Blood 0.0.22 returns HTTP `413`
and closes the connection. Clients should handle both responses and reduce
the request size before retrying.

Credentials are generated unless you supply `--access-key` and `--secret-key`,
or `STOW_LOCAL_ACCESS_KEY_ID` and `STOW_LOCAL_SECRET_ACCESS_KEY`.
Use the reported credentials in your client.

## Learn the endpoint and the credentials

Use the versioned readiness channel for launchers. The legacy stdout line is available for manual use.

**The versioned channel (use this).** Pass `--ready-fd <n>` and the server writes
exactly one JSON object to that inherited descriptor instead of printing
credentials to stdout:

```json
{"protocolVersion":1,"binaryVersion":"0.4.4","endpoint":"http://127.0.0.1:39115",
 "region":"us-east-1","accessKeyId":"...","secretAccessKey":"...","mode":"local",
 "backend":"memory","capabilities":{"persistent":false,"multipart":true,
 "upstream":false,"conditionalWrites":true,"presignedUrls":true,"maxBytes":0,
 "maxObjects":0,"maxRequestBytes":8388608,"maxConcurrentRequests":16,
 "maxMultipartUploads":1024}}
```

`capabilities` reports enforced limits. Zero for `maxBytes` or `maxObjects`
means that storage limit is unset. Reject unknown `protocolVersion` values.
`workspace serve` reports `max_request_bytes`, `max_concurrent_requests` and
`max_multipart_uploads` in its workspace readiness object. Each pending upload
uses a slot. Parts also count toward the storage byte limit. A workspace can
narrow the persisted byte and object limits for a session.

**The legacy line.** With no `--ready-fd`, the server prints one line to stdout:

```
STOW_READY endpoint=http://127.0.0.1:39115 access_key=... secret_key=... mode=local
```

Parse the legacy line only if your launcher explicitly supports it.
Resolve the binary by absolute path to avoid the unrelated GNU Stow package manager.
Validate `binaryVersion` on the versioned channel or `mode=` on the legacy line.

Read a fresh readiness record for each process. Do not reuse files from earlier runs.
A per-run pipe avoids stale files and closes when the process exits.

## Confirm it is up

Diagnostics live under `/_stow/`, outside S3 authentication:

```bash
curl -sf "$endpoint/_stow/health"     # {"status":"ok"}
curl -sf "$endpoint/_stow/status"     # mode, policies, version, uptime, bucket and object counts
curl -sf "$endpoint/_stow/metrics"    # Prometheus text
```

Use `/_stow/status` to check `mode`, `write_policy`, `version` and `uptime_sec`.

Read-only diagnostics, including `/_stow/inspect`, need no token on loopback.
From other addresses, send the configured `STOW_ADMIN_TOKEN` as `X-Stow-Admin`.
The two outbox mutation routes require that token on every address, including loopback.
Unauthorized requests return `404`.

`/health` is an S3 path, not a health probe.
An unsigned request returns `403 AccessDenied`; this does not indicate server health.

## What the defaults will not do

`stow-s3 serve` binds `127.0.0.1` by default, which only the machine that started it can reach.
`--host` selects another interface.
Any host that is not loopback is refused unless `--allow-insecure-remote` is passed, and the refusal happens before the listener opens, so a mistake exposes no port.
See [serving beyond loopback](#serving-beyond-loopback) for what a remote bind requires.

Local mode is the default. Upstream credentials alone do not enable run-through mode.
Use `--mode run-through` or `STOW_MODE=run-through` to select an upstream.
Enable writes separately with `--allow-live-writes` or `STOW_ALLOW_LIVE_WRITES=true`.
The startup banner reports the effective settings:

```
stow mode: local
  cache policy: none
  write policy: local-only
  upstream: not in use; run-through requires --mode run-through or STOW_MODE=run-through
```

In local mode, the banner says `upstream: not in use`.
Run-through mode reports an `override:` note.
A `mirrorWrites` policy without live-write consent refuses mutations when upstream use is enabled; it stays local when upstream use is unavailable or unauthorized.
Set `--mode local` explicitly in launchers that require local-only storage.

Use HTTPS for upstream storage. HTTP is allowed for literal loopback addresses;
DNS names such as `localhost` require `--allow-insecure-upstream`. The endpoint
must omit user information and URL fragments. Stow follows 307/308 redirects
only within the original scheme, host and port, with a ten-request limit.

Run `prewarm` before starting the server. It needs exclusive access to the data
and cache directories. Run-through live writes require a filesystem store.
Stow records the upstream condition and local version in the
[durable outbox](guides/outbox.md) and checks for due retries at startup and
every second. If an error says to verify the outcome before retrying, inspect
the local object and `/_stow/inspect`: the local change may already be visible.

## Serving beyond loopback

The server can terminate TLS 1.3 itself with `--tls-cert FILE --tls-key FILE`:

```bash
stow-s3 serve --host 0.0.0.0 --allow-insecure-remote \
  --tls-cert cert.pem --tls-key key.pem \
  --access-key "$ACCESS_KEY" --secret-key "$SECRET_KEY" --admin-token "$ADMIN_TOKEN"
```

Alternatively, terminate TLS in front of it and pass the consent flag, which says the cleartext socket behind the proxy is deliberate:

```bash
stow-s3 serve --host 0.0.0.0 --allow-insecure-remote \
  --access-key "$ACCESS_KEY" --secret-key "$SECRET_KEY" --admin-token "$ADMIN_TOKEN"
```

A remote bind requires those three values, from flags or from
`STOW_LOCAL_ACCESS_KEY_ID`, `STOW_LOCAL_SECRET_ACCESS_KEY` and `STOW_ADMIN_TOKEN`.
On a non-loopback listener, the server refuses to start if any of the three
values are missing. Send the admin token with every diagnostic request to
that listener, even from the same machine.

Prefer keeping the process on loopback and terminating TLS in a proxy on the same host: that shape needs no consent flag and exposes no other interface. The proxy must set forwarding headers (for example `X-Forwarded-For`) or restrict `/_stow/*`; otherwise proxy-originated requests can qualify for token-free loopback diagnostics.
[Run-through mode](guides/run-through.md#serving-a-shared-cache-node) describes that deployment as a shared cache node.
The [MCP surface](contracts/object-mcp-contract.md#serving-the-surface-over-http) can be served over HTTP with the same posture, and its token is separate because it is a caller credential rather than an operations one.

TypeScript callers that deliberately bind remotely use `allowInsecureRemote: true`
and provision `accessKey`, `secretKey` and `adminToken`. The token is passed in
the child environment, never the process arguments. Loopback callers need no opt-in.

One server serves one credential pair and one environment authority: every client shares them.
Scoped per-caller principals are not implemented yet.
A browser client also needs its origin in `--cors-origin`, which permits loopback origins only by default.
<!-- repo-only:start -->
Scoped per-caller principals are the remaining work of [ADR 0016](adr/0016-scoped-access-encrypted-cache.md).
<!-- repo-only:end -->

## Platform support

Native package targets are Linux and macOS on amd64 and arm64.
Workspaces require a supported advisory file lock and refuse unsupported hosts.
The S3 server has no workspace-lock requirement. Use WSL on Windows for the workspace workflow.

## A launcher that does all of this correctly

```bash
#!/usr/bin/env bash
set -euo pipefail
STOW_BIN="${STOW_BIN:?set STOW_BIN to the stow-s3 binary}"

# Use a new temporary file for this run; the server writes through descriptor 3.
umask 077
ready=$(mktemp); exec 3>"$ready"
"$STOW_BIN" serve --port 0 --mode local --data-dir "$PWD/.stow" --ready-fd 3 &
server=$!
trap 'kill "$server" 2>/dev/null || true; exec 3>&-; rm -f "$ready"' EXIT

# One record, one line, on the descriptor.
for _ in $(seq 1 100); do [ -s "$ready" ] && break; sleep 0.05; done
[ -s "$ready" ] || { echo "no readiness record" >&2; exit 1; }

endpoint=$(python3 -c 'import json,sys; m=json.load(open(sys.argv[1])); print(m["endpoint"])' "$ready")
export AWS_ACCESS_KEY_ID=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["accessKeyId"])' "$ready")
export AWS_SECRET_ACCESS_KEY=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["secretAccessKey"])' "$ready")
export AWS_REGION=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["region"])' "$ready")

# Confirm the server answers before continuing.
curl -sf "$endpoint/_stow/status" >/dev/null || { echo "not serving" >&2; exit 1; }
```

For S3 itself, use an SDK and path-style addressing, as every snippet here does.
`stow-s3 doctor` performs the equivalent checks for a human: binary path, binary
version, platform, temp directory, backends, S3 configuration, and a live bind plus
a `/_stow/health` round trip.

## See also

- [`docs/contracts/task-manifest.md`](contracts/task-manifest.md) — the agent workspace lifecycle.
<!-- repo-only:start -->
- [`docs/workspace-contract.md`](workspace-contract.md) — what a workspace is and
  which host can provide one.
<!-- repo-only:end -->
- [`docs/contracts/compat-contract.md`](contracts/compat-contract.md) — the S3 surface, including what
  is deliberately not implemented.
- [README](../README.md) — the full reference.
