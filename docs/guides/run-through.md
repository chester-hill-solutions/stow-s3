# Run-through mode: the offline cache

Run-through mode keeps a local cache of an S3-compatible upstream.
Local mode is the default. To use an upstream, pass `--mode run-through` or set `STOW_MODE=run-through`.
Credentials alone do not select an upstream.

The server holds upstream credentials. Applications use local credentials to access Stow.
Cached data remains readable when the upstream is unavailable, while the cache retains it.

```sh
STOW_ENDPOINT=https://s3.example.com STOW_BUCKET=datasets \
stow-s3 serve --mode run-through \
  --data-dir /srv/agent-data \
  --cache-dir /srv/agent-cache
```

Keep the cache and data directories separate. The cache contains upstream copies
and the propagation journal; the data directory contains authoritative local
objects. `serve` and `prewarm` lock the directories they open. Finish prewarming
before starting a server on the same directories.

Create each bucket locally before reading upstream objects through it.
A bucket that exists only upstream returns `NoSuchBucket`.
Stow does not create upstream buckets.

An online read can fetch and cache an object. If revalidation fails, Stow can return a retained cached copy.
An uncached key that cannot be fetched returns an error.

## Cache limits and expiration

Set byte and object limits with `--cache-max-bytes` and `--cache-max-objects`, or
`STOW_CACHE_MAX_BYTES` and `STOW_CACHE_MAX_OBJECTS`.
Set entry lifetime with `--cache-ttl` or `STOW_CACHE_TTL`. Stow reapplies limits on startup.

An object larger than the entire byte budget bypasses cache storage. GET returns
the observed upstream version. HEAD and prewarm can skip the body when upstream
metadata shows that the object exceeds the budget. Stow removes any older cached
copy of that key and retains unrelated keys. The oversized object is unavailable
offline.

A refused PUT, copy or multipart completion leaves the previous cache entry
available. A successful replacement takes precedence over cached data. Stow
invalidates cached keys before deleting local objects so a restart cannot
expose an old cached copy.

TTL starts at the cache record's publication time. Reopening does not extend it.
With a positive TTL, an entry without a verifiable publication time expires.

## Working with the network gone

Pass `--offline` to prevent all upstream requests. Reads use local objects or retained cached copies.
A missing object remains a miss.

```sh
stow-s3 serve --mode run-through --offline \
  --data-dir /srv/agent-data --cache-dir /srv/agent-cache
```

`STOW_OFFLINE=true` has the same effect. The command-line flag takes precedence:
`--offline=false` overrides that environment setting.

### Prewarm exact keys

Fetch the keys needed for offline work:

```sh
stow-s3 prewarm --bucket datasets --data-dir /srv/agent-data \
  --keys models/bert.bin,models/bert.config.json
```

`prewarm` accepts exact keys. It rejects prefixes and globs.
For a longer list, use `--keys-file` with one key per line.
Blank lines and lines beginning with optional whitespace followed by `#` are ignored.
A `#` inside a key remains part of that key. Duplicate keys are fetched once.

Keys are fetched concurrently; results preserve input order.
A failure for one key does not stop the others. A partial online warm exits nonzero.
`prewarm --offline` fetches nothing, reports current cache contents, and exits zero for uncached keys.

`cached: true` means the key remains cached after the whole warm completes.
Cache limits can evict keys fetched earlier in the same warm.

Use `reason` to interpret a result:

| Reason | Meaning |
| --- | --- |
| `not-found` | The upstream did not contain the key. |
| `offline` | Stow made no upstream request. |
| `not in the cache: the limits did not leave room for it` | Cache limits prevented retention. |
| `held in the local store, so it was never a cache candidate` | The authoritative local object takes precedence. |

### Inspect cached keys

```sh
curl -s -H "X-Stow-Admin: $TOKEN" http://127.0.0.1:PORT/_stow/inspect
```

```json
{
  "cache_hits": 0,
  "cached_key_count": 3,
  "cached_keys": [
    {
      "bucket": "datasets",
      "key": "models/bert.bin",
      "size": 411000000,
      "accessed": "2026-09-28T09:14:02Z",
      "expires_at": "2026-10-28T09:14:02Z",
      "has_expiry": true,
      "readable": true
    }
  ]
}
```

`readable: false` marks an expired entry awaiting eviction.
Check `has_expiry` before interpreting `expires_at`; a zero timestamp can mean no expiry.

The listing accepts `?bucket=`, `?prefix=` and `?limit=`. Invalid limits are rejected.
`cached_key_count` counts the whole cache, including entries outside the returned page.

## Serving a shared cache node

A cache node serves several machines instead of one: a team, a build fleet, or a group of agents that share one warm copy of upstream data.
Each client uses the node with the same S3 client it already uses, and the upstream credentials stay on the node.

The safest shape keeps the process on loopback and terminates TLS in a proxy on the same host, so the store is never exposed on another interface:

```sh
# The proxy holds the certificate and forwards to this process on loopback.
STOW_ENDPOINT=https://s3.example.com STOW_BUCKET=datasets \
STOW_ADMIN_TOKEN="$ADMIN_TOKEN" \
stow-s3 serve --mode run-through \
  --data-dir /srv/cache-node/data \
  --cache-dir /srv/cache-node/cache \
  --access-key "$ACCESS_KEY" --secret-key "$SECRET_KEY"
```

Configure that proxy to send forwarding headers (such as `X-Forwarded-For`) or
restrict `/_stow/*`, so proxied clients cannot inherit token-free loopback diagnostics.

A process that must listen on another interface needs the consent flag and provisioned credentials that [the server guide](../running-and-probing.md#serving-beyond-loopback) describes.
That shape is for a network you control, and the proxy shape above is still the one to prefer.

Prepare the node the way a single machine is prepared:

1. Create each served bucket locally first. A bucket that exists only upstream returns `NoSuchBucket`, and Stow does not create upstream buckets.
2. Warm the keys the fleet reads first, with `prewarm`, so the first cold window is paid once instead of per client.
3. Raise `--max-concurrent-requests` above the default 16 when many clients share the node.

Watch a running node through its diagnostics, which need the admin token from another address:

- `/_stow/status` for mode, policy, version and uptime.
- `/_stow/inspect` for cache hits, misses and evictions, the cached keys themselves, and the outbox entries with their last error class.
- `/_stow/metrics` for the same counters in Prometheus form.

A read that the node cannot fetch returns an error; a read it can serve from cache keeps working while the upstream is unreachable.
A live write is accepted locally and propagated by the outbox, so `outbox_terminal` and `last_upstream_error` are the two numbers that say whether the node is still keeping its half of that promise.

Operational limits to plan around:

- One process owns one data directory. The directory carries an exclusive lock, so a node scales by serving more clients, not by running several processes over the same directory.
- Upstream credentials live on the node, which is why the node is the only thing that reaches upstream. Per-client scoped credentials are not implemented yet: every client of a node shares one identity.
<!-- repo-only:start -->
Scoped per-caller principals are [ADR 0016](../adr/0016-scoped-access-encrypted-cache.md).
<!-- repo-only:end -->
- Remote clients can use the S3 endpoint. The MCP server has a separate
  listener and its own exposure and token settings.

## Upstream configuration

Upstream settings come from command-line options or `STOW_*`, `S3_*` and `AWS_*` environment variables.
Set `STOW_BUCKET` to restrict upstream access to one bucket. Prewarming does not create a key allowlist.
`STOW_MODE=local` selects local-only storage.

Use HTTPS for upstream endpoints. Plain HTTP requires a literal loopback
address or `--allow-insecure-upstream`. Stow rejects URLs with embedded
credentials or fragments. Only same-origin 307 and 308 redirects are followed.
Live writes require explicit consent and a filesystem backend. See the
[durable outbox guide](outbox.md) for conditional writes and recovery.

`STOW_UPSTREAM_ADDRESSING` accepts:

- `path` (default): `https://endpoint/bucket/key`;
- `virtual-hosted`: `https://bucket.endpoint/key`.

Choose the style your provider supports. Unknown values fail at startup.
Setting an addressing style does not enable run-through mode.
Virtual-hosted addressing needs a hostname; for an IP endpoint, the AWS SDK keeps the bucket in the path.

## Optional upstream metadata watcher

For filesystem-like clients that browse many keys, an opt-in watcher keeps a local
upstream metadata index so online and offline listings do not have to call
upstream every time:

```sh
STOW_ENDPOINT=https://s3.example.com STOW_BUCKET=datasets \
stow-s3 serve --mode run-through \
  --data-dir /srv/stow/data --cache-dir /srv/stow/cache \
  --upstream-watch --upstream-watch-interval 30s \
  --upstream-watch-prefix photos/
```

Flags and environment defaults:

- `--upstream-watch` (`STOW_UPSTREAM_WATCH=true`) enables the watcher. It requires
  run-through mode and does nothing in local or offline mode.
- `--upstream-watch-interval DURATION` (`STOW_UPSTREAM_WATCH_INTERVAL`, default
  `30s`) is the full-scan interval per scope. Pages within a scan advance at most
  once per second.
- `--upstream-watch-trust DURATION` (`STOW_UPSTREAM_WATCH_TRUST`, default
  disabled) serves an online cached `GET`/`HEAD` without upstream revalidation
  when the cached metadata matches a completed watched scope whose last completed
  scan is at most `DURATION` old. It requires `--upstream-watch`; `0s` disables
  it. Persisted scopes loaded from disk are not trusted until a fresh scan
  completes.
- `--upstream-watch-prefix PREFIX` (repeatable, `STOW_UPSTREAM_WATCH_PREFIX` for
  one value) limits each scope. With no prefix, the watcher scans the whole
  locally created bucket. A listing is served from the index only when its prefix
  is covered by a completed watched scope; other prefixes fall back to upstream
  when online.
- `--upstream-watch-prefetch` (`STOW_UPSTREAM_WATCH_PREFETCH=true`) queues newly
  found or changed keys for asynchronous body prefetch into the cache.

Behavior and limits:

- The watcher polls only local buckets allowed by `STOW_BUCKET`. It advances one
  `ListObjectsV2` page of up to 1,000 keys per scope per tick and stops a scan
  above 100,000 pending keys. Failed scans keep the previous index and retry at
  the tick cadence.
- A completed scan replaces that scope's metadata snapshot. New or changed keys
  update counters and, when prefetch is enabled, a bounded queue (4,096 keys;
  up to 8 fetches per tick). Upstream deletions evict only the cache copy of the
  key; local authoritative objects are never removed or overwritten.
  A foreground write or refresh cancels a pending prefetch result for that key.
  Prefetch preserves any upstream validator previously observed by a caller.
- The metadata index is persisted at `<cache-dir>/upstream-index.json`. Listing
  entries remain available after a restart, including an offline restart, while
  body reads still require a cached or prefetched object. Scopes that no longer
  match a local bucket, configured watch prefix, or `STOW_BUCKET` filter are
  pruned on the next watcher tick and removed from the persisted index.
- Online `GET`/`HEAD` of a cached object revalidates with upstream `HEAD` and
  updates or evicts the cache on change. With `--upstream-watch-trust`, a cached
  object whose metadata matches a fresh completed watched scope within the trust
  window skips that `HEAD`; mismatches, uncovered prefixes, expired trust, and
  scopes loaded from disk still revalidate. Local objects are never served from
  upstream watcher metadata.
- `/_stow/inspect` reports `watch_enabled`, `watch_scanning`, `watch_scans`,
  `watch_entries`, `watch_changed`, `watch_deleted`, prefetch counters,
  `watch_trust_hits`, `watch_last_ok` and `watch_last_error`. `/_stow/metrics`
  exports matching `stow_upstream_watch_*` counters and gauges, including
  `stow_upstream_watch_trust_hits_total`.

## Live writes

Local data is authoritative. Upstream propagation requires all of these:

- run-through mode;
- the filesystem backend;
- `--allow-live-writes` or `STOW_ALLOW_LIVE_WRITES=true`;
- a durable coordinated outbox.

`STOW_POLICY=mirrorWrites` selects routing policy; it does not authorize upstream writes.
Without live-write consent a mirror-writes mutation is refused when upstream use is enabled
for that object. It stays local when upstream use is unavailable or unauthorized (including
no client, offline mode, or a denied upstream-read grant/policy). A read-through policy
without consent writes locally. Propagation also requires the applicable authority and
a durable coordinated outbox.
An explicit `STOW_ALLOW_LIVE_WRITES=false` also prevents propagation.
See the [outbox guide](outbox.md) for retries and conflict recovery.

<!-- repo-only:start -->
See [ADR 0005](../adr/0005-live-write-requires-explicit-consent.md).
<!-- repo-only:end -->
