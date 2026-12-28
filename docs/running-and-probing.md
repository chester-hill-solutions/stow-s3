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

The TypeScript `resetOwnedData` option, deprecated `cleanSlate` alias and
direct `resetOwnedData()` helper in this checkout require an absent path.
They refuse existing stores, empty directories and links without deleting
anything. Choose a fresh path under a trusted parent. The check does not
reserve the name.

Older clients can recursively delete marked directories before the server
starts, even while another process holds the store lock. Upgrading only the
binary cannot protect those callers. Avoid reset flags with older clients.

`--port 0` asks the OS for an ephemeral port.
Read the scheme and bound port from readiness output. A requested fixed port can be unavailable.
In this checkout, both readiness formats report the bound IPv4 address
and the assigned port when you request `--port 0`. `localhost` resolves to
`127.0.0.1`. The exception is `--host 0.0.0.0`: the listening message and
`/_stow/status` show the wildcard address, while readiness gives local
callers `127.0.0.1`. Remote callers need a reachable address or the proxy's
configured URL. A wildcard bind still requires remote consent, provisioned
credentials and an admin token.

Published `0.5.0-rc.5` can report `127.0.0.1` even when bound to another
address. A different process may be listening on loopback. Verify the
host, scheme and port before probing or sending credentials.
Legacy single-dash spellings from the old Go CLI (`-port`, `-data-dir`, `-json`, `-id`, ...)
are normalized to their `--flag` forms; unknown flags are rejected.

On POSIX, `serve` chooses up to four HTTP reactor shards by default.
`--http-shards N` or `STOW_HTTP_SHARDS` overrides the count. Each shard has its
own worker pool and shares the listening socket. `SIGINT` and `SIGTERM` drain
in-flight requests across all shards.

The following limits and admission rules describe this checkout. Check
the defaults for your installed build.

`serve` and `workspace serve` admit up to 16 requests per process by default.
`--max-concurrent-requests` sets that limit across all shards. Admission happens
before body buffering and authentication. A saturated server replies with
`503 SlowDown` and `Retry-After: 1`. Retry with backoff.

`--max-request-bytes` allows up to and including 8 MiB (8,388,608 bytes)
per request body by default. Each uploaded part has its own limit.
This flag does not limit downloads. Cold run-through reads have a separate
[upstream response limit](guides/run-through.md#cache-limits-and-expiration).
Oversized request bodies normally return `400 EntityTooLarge`. If a chunk-size line arrives separately after the request
headers and exceeds the parser's buffer bound, Blood 0.0.26 returns HTTP `413`
and closes the connection. Clients should handle both responses and reduce
the request size before retrying.

At the defaults, 16 requests can bring in 128 MiB of body data at once.
In this checkout a slow reader holds a slot through the HTTP and TLS
writes. Disconnecting a client leaves any unfinished worker charged until
the server handles its result. A pipelined request can take over the slot
on its connection while the previous reply still has encrypted bytes to send.

The native listeners also share a download allowance: **8 MiB per configured
request slot, up to 128 MiB per process**. Overlapping replies on the same
connection count separately. When the next read cannot fit, expect
`503 SlowDown` and `Retry-After: 1`, even if a request slot is free.

| Read | Amount reserved |
| --- | --- |
| Local or retained object | Selected body or range length. A metadata-only response uses no download bytes. |
| Cold run-through fetch | 8 MiB before fetching the body, even for a short range, a conditional request or a HEAD that fills the cache. |
| Workspace GET or HEAD | Whole file, because Stow verifies the file and calculates its ETag before selecting the response. |

A read larger than the allowance can proceed when it has the full allowance
to itself. Use ranges for large local objects when possible. Leave memory for
the largest such read, protocol buffers, copies, listings and stored objects.
The allowance only accounts for object reads through these listeners.
Embedding applications that supply their own transport must bound their own
queues. Published RC5 can release a slot while a reply is still buffered.

Credentials are generated unless you supply `--access-key` and `--secret-key`,
or `STOW_LOCAL_ACCESS_KEY_ID` and `STOW_LOCAL_SECRET_ACCESS_KEY`.
Use the reported credentials only with the verified server.

## Learn the endpoint and the credentials

Both examples assume the default loopback bind. Use the versioned readiness channel for launchers. The legacy stdout line is available for manual use.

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

`capabilities` reports enforced limits. `upstream: true` can describe
configured run-through mode even when `--read-only` disables upstream and
cache reads. `conditionalWrites: true` does not cover every mutation.
Zero for `maxBytes` or `maxObjects`
means that storage limit is unset. Reject unknown `protocolVersion` values.
`workspace serve` reports `max_request_bytes`, `max_concurrent_requests` and
`max_multipart_uploads` in its workspace readiness object. Each pending upload
uses a slot. Parts also count toward the storage byte limit. A workspace can
narrow the persisted byte and object limits for a session.

**The legacy line.** With no `--ready-fd`, select the stdout line beginning
with `STOW_READY ` after the banner and listening message:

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

Direct requests to a loopback-only listener can read diagnostics without a
token. Send the configured `STOW_ADMIN_TOKEN` as `X-Stow-Admin` if the
request carries `Forwarded`, `X-Forwarded-For`, `X-Forwarded-Host` or
`X-Real-IP`. Every other listener requires the token even for local reads.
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
The startup banner reports the selected settings:

```
stow mode: local
  cache policy: none
  write policy: local-only
  upstream: not in use; run-through requires --mode run-through or STOW_MODE=run-through
```

In local mode, the banner says `upstream: not in use`.
Run-through mode reports an `override:` note.
Check launcher flags before startup: `--allow-live-writes` overrides
`STOW_ALLOW_LIVE_WRITES=false`. See [live writes](guides/run-through.md#live-writes)
for bucket scope, offline routing and pending deliveries.
Set `--mode local` explicitly in launchers that require local-only storage.

Use HTTPS for upstream storage. HTTP is allowed for literal loopback addresses;
DNS names such as `localhost` require `--allow-insecure-upstream`. The endpoint
must omit user information and URL fragments. Stow follows 307/308 redirects
only within the original scheme, host and port, with a ten-request limit.

Run [prewarm](guides/run-through.md#prewarm-exact-keys) before starting the
server. Set `--data-dir` and `--cache-dir` explicitly on both commands.
They need exclusive access to the directories.
Run-through live writes require a filesystem store.
Stow records the upstream condition and local version in the
[durable outbox](guides/outbox.md) and checks for due retries at startup and
every second. If an error says to verify the outcome before retrying, inspect
the local object and `/_stow/inspect`: the local change may already be visible.
In this checkout a failed [mirror delivery](guides/run-through.md#check-both-copies-after-a-mirrored-put)
after commit returns `500 InternalError` with “local mutation completed”.
A failed [live listing](guides/run-through.md#can-i-rely-on-an-object-listing)
returns `502 BadGateway`. Earlier builds could return success in either case.

## Verify writes and transfers

Use conditional PUT for a guarded replacement. This checkout refuses
conditions on DELETE, batch deletion and multipart completion with
`501 NotImplemented` before changing objects or parts. Earlier builds
could ignore the conditions. A separate HEAD leaves a race. Keep the
condition in place until you can exclude competing writers.

Direct memory, filesystem and workspace stores support `CRC64NVME`
multipart checksums. Declare the algorithm at initiation and send the
full-object checksum at completion. `400 BadDigest` leaves the upload
available for correction. Successful checksummed completion reports the
value and `FULL_OBJECT`. Full GET and HEAD report the value without a
checksum type, including for a checksummed single PUT. Composite checksums
and run-through completion checksum claims return `501 NotImplemented`
when the request otherwise passes admission.

This checkout asks AWS CLI 2.27.1 to reconnect after an empty,
nonchunked PUT with `Expect: 100-continue`. Other clients can reuse the
connection and pipeline requests over HTTP and TLS.

On earlier builds, AWS CLI 2.27.1 `s3 sync` or recursive `s3 cp` mixing empty and
nonempty files can report a read timeout or an `'ETag'` error. Some or
all files may already be stored. Serial transfers can also fail. Check
destination keys, lengths and content against the source and inspect
unfinished uploads before retrying. Use a separate CLI process for empty
files: for example, send those with `s3api put-object` and exclude them
from the other transfer. This passed local tests with that CLI version.
For files above the request limit use multipart; each non-final part
must be at least 5 MiB.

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

This example uses the default loopback bind and plain HTTP. Set `STOW_BIN`
to the absolute path of a trusted binary and `STOW_EXPECTED_VERSION` to its
expected version from your deployment record. A version string alone cannot
identify a build. Use a fresh working directory for this example.

```bash
#!/usr/bin/env bash
set -euo pipefail
STOW_BIN="${STOW_BIN:?set STOW_BIN to the stow-s3 binary}"

[[ "$STOW_BIN" = /* ]] || exit 1
: "${STOW_EXPECTED_VERSION:?set the expected binary version}"

# Use a new temporary file for this run; the server writes through descriptor 3.
umask 077
ready=$(mktemp); exec 3>"$ready"
"$STOW_BIN" serve --port 0 --mode local --data-dir "$PWD/.stow" --ready-fd 3 &
server=$!
trap 'kill "$server" 2>/dev/null || true; exec 3>&-; rm -f "$ready"' EXIT

# One record, one line, on the descriptor.
for _ in $(seq 1 100); do [ -s "$ready" ] && break; sleep 0.05; done
[ -s "$ready" ] || { echo "no readiness record" >&2; exit 1; }

endpoint=$(python3 - "$ready" "$STOW_EXPECTED_VERSION" <<'PY'
import json, sys
from urllib.parse import urlsplit

with open(sys.argv[1]) as source:
    record = json.load(source)
protocol = record["protocolVersion"]
if type(protocol) is not int or protocol != 1 or record["binaryVersion"] != sys.argv[2]:
    sys.exit("unexpected readiness version")
url = record["endpoint"]
port = urlsplit(url).port
if record["mode"] != "local" or not port or url != f"http://127.0.0.1:{port}":
    sys.exit("unexpected mode or endpoint")
for key in ("accessKeyId", "secretAccessKey", "region"):
    if not isinstance(record[key], str) or not record[key]:
        sys.exit("incomplete readiness record")
print(url)
PY
)
AWS_ACCESS_KEY_ID=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["accessKeyId"])' "$ready")
AWS_SECRET_ACCESS_KEY=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["secretAccessKey"])' "$ready")
AWS_REGION=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["region"])' "$ready")
export AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_REGION

# Confirm the server answers before continuing.
curl --noproxy '*' -sf "$endpoint/_stow/status" >/dev/null || { echo "not serving" >&2; exit 1; }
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
