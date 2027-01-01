# Run-through mode: the offline cache

Run-through mode keeps a local cache of an S3-compatible upstream.
Local mode is the default. To use an upstream, pass `--mode run-through` or set `STOW_MODE=run-through`.
Credentials alone do not select an upstream.

Use `stow-s3` for online access. The optional `stow-blood-plain` build can
serve local HTTP and read an existing cache with `--offline`. It has no
outbound HTTP client. A configured endpoint in status does not prove that
the server can reach it.

This guide covers the native 0.5.1 executable. Its
[mirror checks](../releases/v0.5.1.md#provider-qualification-status) cover
Cloudflare R2 and Railway S3. AWS S3 remains unverified.

The server holds upstream credentials. Applications use local credentials to access Stow.
Before disconnecting, try an offline GET for each required key and compare the
bytes with a trusted copy. A cached name alone cannot tell you whether its
body is usable or current.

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
Deleting an empty bucket through the run-through server also clears its watched
listings and cached bodies before removing it locally. Recreating the bucket
offline starts with an empty view. Online reads can fetch upstream objects
again. The upstream bucket and outstanding write records are unaffected.

An online read can fetch and cache an object. If revalidation fails, Stow can
return an unexpired cached copy for an ordinary key. For a
[protected key](#keep-selected-keys-offline) it returns the error. If the TTL expires
while waiting for the failed upstream HEAD, Stow evicts the copy and returns
the upstream read error. A confirmed upstream deletion evicts the copy.
An uncached key that cannot be fetched returns an error. If you enable body
prefetch, see [foreground reads and prefetch](#optional-upstream-metadata-watcher).

Before serving a retained object, Stow checks its local version and file
ownership, including for HEAD and conditional requests. A missing, resized
or replaced file returns `InternalError`, even when the replacement contains
identical bytes. Stow preserves the record and any unknown file for recovery.
Restarting offline does not make an unverified copy readable.

## Cache limits and expiration

For `serve`, use `--cache-max-bytes`, `--cache-max-objects` and `--cache-ttl`.
Native `prewarm` does not accept these three flags. To apply the same limits
to both commands, set `STOW_CACHE_MAX_BYTES`, `STOW_CACHE_MAX_OBJECTS` and
`STOW_CACHE_TTL` in both environments. Use duration units such as `30m`.
Zero disables the corresponding limit. A byte limit alone does not bound
the number of empty objects.

TTL starts at the local fill. A hit updates access time without extending
the lifetime. On reopen Stow uses the stored local timestamp and the
current TTL. Changing or disabling TTL can change which entries survive.

These limits apply to cached objects. Budget separately for the [outbox](outbox.md)
in the cache directory. Its journal records upstream validators and confirmed
missing keys for later conditional writes. Reading many distinct missing keys
can grow the journal and its in-memory index even when `cached_key_count` is
zero. A later online read can still contact the upstream for the same key.

Suppose a GET confirms a key is missing and another writer then creates
it upstream. With a durable outbox, live writes enabled and the recorded
absence unchanged, a PUT commits locally and sends a conditional write
upstream. If the upstream enforces that condition, it preserves the other
writer’s object. The client sees `500 InternalError` and a warning to
verify the outcome before retrying. The outbox records a terminal conflict.
A fresh observation can change the baseline.
Monitor free space on the cache volume and preserve the journal during recovery.

A successful GET can return an object larger than the cache byte budget.
Stow skips storing that version and keeps unrelated keys. HEAD and prewarm
can skip the body when upstream metadata shows it exceeds the cache budget.
The oversized version is unavailable offline.

**The native upstream client accepts response bodies up to 8 MiB.** Increasing
`--max-request-bytes` or `--cache-max-bytes` leaves this limit unchanged.
On a cache miss, Stow fetches the whole object before evaluating a range or
condition. Even a four-byte range or a matching `If-None-Match` can return
`502 BadGateway` when the upstream body exceeds 8 MiB.

A cold HEAD can also trigger a GET to fill the cache. For example, an object
one byte above 8 MiB returned `200` with a 1 KiB cache budget because HEAD
could skip the body. With a 64 MiB cache budget the same HEAD returned `502`.
If revalidation detects a changed object, Stow evicts the old copy before
fetching the replacement. A failed fetch can leave that key unavailable
offline even though the journal retains the prior validator.

A PUT, copy or multipart completion refused before local commit leaves
the prior cache entry in place. A committed local replacement takes
precedence over cached data. Stow invalidates cached keys before deleting
local objects so a restart cannot expose an old cached copy.

### When eviction fails

In this checkout, a foreground fill and the evictions it requires share
one cache snapshot. If Stow cannot verify a victim, it refuses the fill
before removing any of the planned victims. Recovery after interruption
selects the old or new snapshot. A changed upstream HEAD can still remove
the previous copy before the fetch starts. The validator journal commits
separately, so verify both stored bytes and validator after an error.

Without a keep list, prewarm can temporarily exceed the byte and object limits during a batch.
Each fill commits separately. The outermost release validates every victim
and publishes the entire eviction plan in one snapshot. If validation fails,
no planned removal commits. An interruption can leave the pre-sweep snapshot
over budget. Reopen applies the configured limits before serving any reads.

Stow checks limits on open, even offline. If it cannot safely remove an
entry, startup can fail. Stop writers and preserve both directories,
including the journal and any unexpected files. Do not delete files,
edit the index or copy identical bytes over a file to force cleanup.
A copy has a different identity. If the original file was moved, establish
its identity and ownership before restoring it with the server stopped.
Reopen with the same limits, then verify the retained keys and bytes.
Check the upstream separately before relying on a recorded validator.

## Working with the network gone

Pass `--offline` to prevent all upstream requests. Reads use local objects or retained cached copies.
A missing object remains a miss. For `serve`, keep the upstream endpoint
and credentials configured even offline. Inline environment assignments in
the online example apply only to that command. In offline mode, new local writes stay local
even after you reconnect. Previously queued deliveries can still resume
when online.

With `--read-only`, the native server disables upstream access, cache
reads and watching. S3 reads see local objects only and S3 mutations
return `403`. Readiness can still report `upstream: true` and status can
show the configured endpoint. These describe the selected mode. To check
offline availability, use `--offline` without `--read-only`.

To reuse saved listings, pass `--upstream-watch` and keep the same bucket
filter and exact prefixes. Changing them can prune the saved index even
offline.

```sh
stow-s3 serve --mode run-through --offline \
  --data-dir /srv/agent-data --cache-dir /srv/agent-cache
```

`STOW_OFFLINE=true` has the same effect. The command-line flag takes precedence:
`--offline=false` overrides that environment setting.

### Prewarm exact keys

Finish prewarming before starting `serve`. Configure the upstream for
the online command and specify the same directories for both commands:

```sh
stow-s3 prewarm --bucket datasets \
  --data-dir /srv/agent-data --cache-dir /srv/agent-cache \
  --keys models/manifest.json,models/labels.txt
```

An explicit `--cache-dir` wins. Otherwise, with `--data-dir` set,
`prewarm` uses `<data-dir>/cache` even if `STOW_CACHE_DIR` points elsewhere.
Without either flag it uses `STOW_CACHE_DIR` or `.stow/cache`. By contrast,
`serve` honors `STOW_CACHE_DIR` even with `--data-dir` and defaults to
`<data-dir>/cache` when neither cache setting is supplied.

Use `--keys` or `--keys-file`. Stow skips blank lines and lines starting
with `#` after trimming, splits on commas, trims items and skips empty
items. An embedded `#` is literal. A trailing `/` names one key. No prefix
is expanded. Stow rejects `*`, `?`, `[` and `]`.

Native prewarm processes distinct keys **one at a time**, in first-seen
order. With a [keep list](#keep-selected-keys-offline), it applies the
limits to each fill. Without one, it defers the general eviction pass
until the end. In that default mode, individual
entries can still expire, change or exceed the byte limit. Allow space for
existing data, the whole batch, temporary files and the journal. Both bytes
and object count can exceed their limits during the batch. Interruption
can leave extra committed entries for the next open to prune.

Ordinary key failures allow later attempts. A partial online warm exits
nonzero. If the final eviction pass fails, the command can exit without
JSON. Earlier fills and their journal observations can persist. The final
sweep publishes all planned removals together or leaves the previous snapshot.
Follow [eviction recovery](#when-eviction-fails) before retrying.

In this checkout, `cached: true` means the entry survived the final sweep
and passed the [cache checks](#inspect-cached-keys) below. Earlier keys can
be evicted. `prewarm --offline` works without credentials and makes no
upstream requests. It can create a local bucket and prune the cache. A
missing or unverified key counts as skipped offline, so **check every
result even when the command exits successfully**. If Stow cannot verify
the journal, the command can fail before printing the report.

| Reason | Meaning |
| --- | --- |
| `not-found` | Resolution returned a miss. Check bucket scope and pending deletions too. |
| `offline` | The key is missing, expired, outside the bucket filter or hidden by a pending delete. |
| `not in the cache: the limits did not leave room for it` | The key was absent after online processing, for example after bypass, expiry or eviction. |
| `held in the local store, so it was never a cache candidate` | The authoritative local object takes precedence. |
| `error: …` | Resolution or the check of a retained body failed. Preserve the cache and investigate before retrying. |

### Keep selected keys offline

Suppose an application needs a model manifest and its labels on a trip.
In native **0.5.1**, use `STOW_CACHE_KEEP_KEYS` to protect
those cached objects from eviction when other reads fill the cache.
Stop any server using the directories first. Use the same upstream, bucket
and directories for every step. Keep the endpoint and credentials available
for `serve`, even offline.

```sh
export STOW_BUCKET=datasets
export STOW_CACHE_KEEP_KEYS=models/manifest.json,models/labels.txt
export STOW_CACHE_MAX_OBJECTS=3
export STOW_CACHE_MAX_BYTES=1048576

stow-s3 prewarm --bucket datasets --keys "$STOW_CACHE_KEEP_KEYS" \
  --data-dir /srv/agent-data --cache-dir /srv/agent-cache
```

Here the two files share a 1 MiB budget with at most one other cached
object. Choosing keys does not fetch them or set aside disk space.
Verify both files fit before relying on them. With the same environment,
stop the server if it is running and check again without the upstream:

```sh
stow-s3 prewarm --offline --bucket datasets --keys "$STOW_CACHE_KEEP_KEYS" \
  --data-dir /srv/agent-data --cache-dir /srv/agent-cache
```

Expect `warmed: 2`, `failed: 0`, `skipped: 0` and `cached: true` for each
key. A successful offline exit can still report skipped keys. For a full
check, start the offline server and use the application's signed GET to
compare each file with its trusted bytes or digest:

```sh
stow-s3 serve --mode run-through --offline \
  --data-dir /srv/agent-data --cache-dir /srv/agent-cache
```

**Supply the setting on every open.** The selection lives in the process
environment. Put it in the service configuration as well as the prewarm
job. To release one key, remove it from the list and reopen. To release
all keys, unset `STOW_CACHE_KEEP_KEYS`. Released entries become eligible
for ordinary eviction, including at startup.

Use 1–64 distinct, case-sensitive keys, each 1–1,024 UTF-8 bytes, with at most 8,192 bytes
for the whole list including separators. Commas separate keys. Empty
items, surrounding whitespace, leading `#`, ASCII control characters and
the pattern characters `* ? [ ]` are invalid. A trailing slash names
one key. Set `STOW_BUCKET` or `S3_BUCKET`; if both are present, use the
same value. Pass that bucket to `prewarm`. For `serve`, use run-through
mode without `--read-only`.

If the protected copies already fill the cache, an online GET can
still return a different object without caching it. If you lower the
limits below the space the protected copies need, Stow refuses to open
the cache. Restore the limits or release some keys and open it again.
If the full selection would exceed the limits, the first copies that
fit stay protected. Later keys can fail to warm. Check each result.

**If the network drops during online revalidation**, Stow reports the
error for a protected key. To read the unexpired copy, reopen with
`--offline`. A failed upstream request cannot establish freshness.
TTL still expires entries, local
edits take precedence and pending deletes still hide keys. Confirmed
upstream changes and deletions can invalidate a copy, including during
a completed watch scan with prefetch off. Use a separate
backup if you need a specific version to survive those events.

### Inspect cached keys

For a verified default loopback listener, set `endpoint` to its URL.
This local read needs no admin token. With another bind, follow the
[server guide](../running-and-probing.md#start-a-server) to verify the
reachable host before probing or sending credentials. Published prerelease
`0.5.0-rc.5` could advertise loopback even when bound to another address.

```sh
curl --noproxy '*' -sf "${endpoint:?set the verified loopback URL}/_stow/inspect"
```

```json
{
  "cache_hits": 0,
  "cached_key_count": 1,
  "cached_keys": [
    {
      "bucket": "datasets",
      "key": "models/manifest.json",
      "size": 2048,
      "accessed": "2026-09-28T09:14:02Z",
      "expires_at": "2026-10-28T09:14:02Z",
      "has_expiry": true,
      "readable": true
    }
  ]
}
```

Use `bucket`, `prefix` and `limit` to select cached keys, oldest access
first. Ties sort by key, then by position in the cache index. The default
limit is 500, the maximum is 10,000, and `limit=0` omits the rows. Invalid
limits return `400`. `cached_key_count` still covers the entire cache.
The limit does not restrict the outbox or local inventory.

In this checkout, native `/_stow/inspect` checks the displayed rows against
the bucket filter, pending deletes, expiry, stored version, length and file
identity. For a nonempty object it also opens the file and reads one byte.
A missing, resized or substituted body fails this check. If Stow cannot
refresh the outbox, it reports `readable: false` for all returned rows.
The last confirmed outbox details and counts remain visible, even with
`limit=0`. Look for `outbox refresh failed; showing last known entries`
in `last_upstream_error`. A successful refresh restores the delivery
diagnostic. Preserve the journal and resolve that error before acting
on the entries.
The checks leave hit counts, access times and write baselines alone.

`readable: true` describes that cached copy at inspection time. A local
object still takes precedence. If the local bucket is missing, a signed
GET can return `404 NoSuchBucket` even for a readable copy. A probe cannot
verify every byte, upstream freshness or a later read. Before disconnecting,
check a full offline GET.
In prerelease `0.5.0-rc.5`, `readable` checked only expiry and offline prewarm reported
index membership. Check `has_expiry` before interpreting `expires_at`; a
zero timestamp can mean no expiry.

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
2. Before starting the node, run `prewarm` with `--data-dir /srv/cache-node/data --cache-dir /srv/cache-node/cache` and the same cache limits. Verify offline reads.
3. Raise `--max-concurrent-requests` above the default 16 when many clients share the node.

Watch a running node through its diagnostics, which need the admin token from another address:

- `/_stow/status` for mode, policy, version and uptime.
- `/_stow/inspect` for cache hits, misses and evictions, the cached keys themselves, and the outbox entries with their last error class.
- `/_stow/metrics` for the same counters in Prometheus form.

Monitor `outbox_pending`, `outbox_terminal` and individual entries.
Check [live write outcomes](#live-writes) before relying on a remote copy.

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
Virtual-hosted addressing needs a hostname; for an IP endpoint, Stow's native upstream client keeps the bucket in the path.

## Can I rely on an object listing?

When an online `ListObjects` or `ListObjectsV2` needs a live scan, a
failed upstream request, malformed page or stalled cursor returns
`502 BadGateway`. Discard that attempt and retry the same page once the
upstream recovers. No partial page is returned. For V2, pass the previous
continuation token unchanged. A walk has no snapshot across requests.
Use an independent inventory before deleting or reconciling objects.
Offline names can be stale and listing them does not check their bodies.

Local objects take precedence. Pending deletes hide upstream keys.
A complete watched scope can supply a listing without a live request.
Offline listings use retained information. Bucket and multipart listings
stay local.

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

- `--upstream-watch` (`STOW_UPSTREAM_WATCH=true`) enables the watcher in
  run-through mode. Offline servers use saved listings without polling.
- `--upstream-watch-interval DURATION` (`STOW_UPSTREAM_WATCH_INTERVAL`, default
  `30s`) sets the interval between scans for a scope. The next page of a
  scan becomes eligible after the shorter of that interval and one second.
  Other queued work and network waits can delay it.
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
- `--upstream-watch-prefetch` (`STOW_UPSTREAM_WATCH_PREFETCH=true`) asks
  Stow to fetch bodies for new or changed entries. It is off by default.

**Historical RC5 limitation:** leave body prefetch off on `0.5.0-rc.5` if you rely on offline freshness.
A delayed prefetch can store an older body after a foreground GET or HEAD
has confirmed a deletion or a different version. An offline restart can
then return those old bytes. Verify previously prefetched data against the
upstream before relying on it offline. The metadata watcher works without
prefetch.

In this checkout, a foreground read entering the cache discards the result
of an in-flight prefetch for the same bucket and key. The network request
can still finish. Even a failed foreground read or a hit that skips
revalidation can cost a useful fill. Queued copies may run later, and an
unchanged scan need not schedule another fetch. A cache hit during an
upstream outage cannot establish freshness.

### Scheduling and memory

- The watcher runs on HTTP shard zero. A slow upstream can delay requests
  assigned to that shard, including requests on existing connections. With
  one shard this affects the whole server. Additional shards can serve other
  connections, but a particular request can still wait.
- Each allowed local bucket and configured prefix forms a scope. The watcher
  fetches at most **one** `ListObjectsV2` page per tick across all scopes.
  A page has at most 1,000 keys. Pending prefetches take priority, so eight
  body fetches can defer the next page to a later tick.
- An online scan accepts up to 100,000 rows per scope. The previous complete
  snapshot stays visible while the next one accumulates. Interrupted scans,
  duplicate keys and scans over the limit leave the old snapshot in place.
  On a disconnect before any response bytes, the HTTP client may retry a
  GET once with the same continuation token. A failed page ends the scan.
  The next scan starts at the first page after the configured interval.
- Budget separately for the index, pending rows, response buffers and the
  outbox. Overlapping scopes can each hold a copy of the same key. There is
  no aggregate watcher limit on scopes or metadata bytes. `watch_entries`
  counts completed rows, including overlaps; it excludes pending rows.
- Opening a run-through cache reads the entire saved index before applying
  watcher settings, even with watching disabled. Keep the cache directory
  under trusted local control. See [index recovery](#index-recovery) below.
- The prefetch queue holds at most 4,096 bucket/key pairs across all scopes.
  Stow starts up to eight serial body fetches per tick. The pending count
  excludes the active fetch. A full queue or an object larger than the byte
  budget can cause a skip. Stow checks the size again after receiving the
  body, so the cache budget cannot cap temporary response memory. An
  unchanged later scan need not retry a skipped or failed fill.

### Listings, persistence and reads

Some S3-compatible upstreams omit `LastModified`. This checkout leaves the
optional field out of both listing versions when absent. Live listings
and saved watch rows preserve supplied timestamps, including fractional
seconds. For a cache-only row after restart, Stow knows only the local
insertion time and omits the field. GET and HEAD keep their existing
validator behavior. Invalid nonempty timestamps can still break a client.
Prerelease `0.5.0-rc.5` could emit an empty XML element that made the AWS SDK for Go v2
reject a `200` response.

- Among completed scans covering a key, the one whose first page Stow
  accepted most recently determines its presence and metadata. A slow
  earlier scan cannot restore a deletion seen by a newer one. Local
  objects take precedence. A pending delete hides its upstream
  key, even if it was the only member of a delimiter group. Each visible key
  or group occupies one slot. A sequence of pages can span refreshes.
- When a new scan omits a previously watched key it supersedes, Stow evicts
  its cached copy. It leaves authoritative local objects intact. A local
  replacement or a cache invalidation can also discard a matching
  in-flight prefetch result. Prefetch preserves
  an existing upstream validator or recorded absence.
- The index lives at `<cache-dir>/upstream-index.json`. With watching enabled,
  Stow prunes obsolete scopes before the first request, including on offline
  restart, and at each online watcher tick. A saved scope must match a local
  bucket, an exact configured prefix and the active bucket filter
  (`STOW_BUCKET`, falling back to `S3_BUCKET`). A narrower prefix needs a
  new scan unless Stow retained that exact completed scope. Within retained
  scopes, Stow carries forward the latest visible rows and omissions from
  overlapping scans. If writing the index fails, the live listing can be
  newer than the saved one. Check
  `watch_last_error` before relying on a restart.
- Offline reads need a local or retained body. By default, an online cache
  hit revalidates with upstream `HEAD`. `STOW_REVALIDATE=false` disables this
  check. With revalidation enabled, `--upstream-watch-trust` can skip `HEAD`
  only for matching metadata in a fresh completed scope. A restored scope
  must finish a new scan first.
- `/_stow/inspect` reports `watch_enabled`, `watch_scanning`, `watch_scans`,
  `watch_entries`, `watch_changed`, `watch_deleted`, prefetch counters,
  `watch_trust_hits`, `watch_last_ok` and `watch_last_error`. `/_stow/metrics`
  exports matching `stow_upstream_watch_*` counters and gauges, including
  `stow_upstream_watch_trust_hits_total`.

### Index recovery

In this checkout Stow validates `<cache-dir>/upstream-index.json` as a
whole. Each bucket and prefix pair may appear once and must describe a
complete scope. A prefix must be a string; `""` means the whole bucket.
Each scope can contain up to 100,000 unique keys of 1–1,024
UTF-8 bytes within its prefix. Different scopes can overlap. Stow sorts
the rows within each scope and keeps the saved scope order. A missing
file means there is no saved index.

If startup reports `cannot reconcile upstream watch index`, restore the
previous exact watch prefixes and bucket filter. Combining overlapping
rows can exceed the per-scope limit or lose the evidence that hides a
cached key. In either case Stow leaves the saved scopes in place. Use a
separate cache for a new scan if you need to change the selection.

If startup reports `invalid or unreadable upstream watch index`, stop all
users of that cache and preserve it, including the index and outbox. Check
permissions and confirm the index is a regular file. An empty, malformed,
unsupported or symlinked index is refused. Restore a consistent, verified
backup or use a separate cache for a fresh scan. Keep the old cache until
pending work and recorded upstream observations have been reconciled.
An older server may silently accept part of a damaged index.

## Live writes

Before starting `serve`, check the environment and the arguments your
launcher actually passes. `STOW_ALLOW_LIVE_WRITES` sets the default.
`--allow-live-writes` overrides `STOW_ALLOW_LIVE_WRITES=false`.
The server applies `--read-only` last, clearing consent and disabling
upstream access. Check `write_policy` in `/_stow/status` after startup.
An eligible pending delivery can already have run by then.

Live writes require run-through mode, a filesystem store and a durable
coordinated outbox. For new writes, offline mode and buckets outside
the upstream scope keep changes local. For an online bucket in scope:

- Without consent, `STOW_POLICY=mirrorWrites` refuses the mutation;
  `readThroughCache` writes locally.
- With consent, either policy can propagate changes and resume due
  deliveries. The reported policy is `mirrorWrites` or `allowLiveWrites`,
  respectively.

A failed upstream request does not switch a write to local-only routing.
Check the delivery outcome separately.

### Check both copies after a mirrored PUT

For an ordinary native `PutObject` with `If-None-Match: *`, an existing local
object or a recorded or newly observed upstream ETag gives `412 PreconditionFailed`
before local publication. Stow keeps the upstream validator and queues no new
intent. A recorded ETag can be stale; check both copies before deciding to
replace an object. With confirmed absence, the initial upstream PUT and any
resend require `If-None-Match: *`. Protection against another writer depends
on the upstream enforcing that condition atomically. If the baseline is
unknown, the local commit can succeed, but Stow sends no PUT and reports
`500 InternalError` with “local mutation completed”.

This applies to newly prepared writes. Older pending entries retain their
original conditions: the journal cannot distinguish a create that captured
an ETag before the fix from an intentional replacement. Before enabling
delivery on an upgraded store, inspect and reconcile such entries offline.
An unresolved legacy write without a bound local version can read new bytes
on retry, so it blocks a new create-only PUT for the same key.

A local `200` does not guarantee remote delivery. A `500` can follow a
local commit. Check the local object, `/_stow/inspect` and the upstream
directly before resubmitting. These outcomes apply to an attempted
conditional PUT with a durable outbox:

| Upstream reply | Local reply | What to do |
| --- | --- | --- |
| `403 AccessDenied` | `500 InternalError` | Inspect the terminal entry. Resolve access and reconcile the copies. |
| `412 PreconditionFailed` | `500 InternalError` | Treat the conflict as terminal. Check the competing version before choosing a new write. |
| `429` or `503` | `500 InternalError` | Check the pending entry. A due retry can deliver the committed version after restart. |

Terminal entries do not retry automatically. Restarting or requesting a
retry does not clear a terminal refusal. Preserve the journal while
investigating. See the [outbox guide](outbox.md) for recovery.

<!-- repo-only:start -->
See [ADR 0005](../adr/0005-live-write-requires-explicit-consent.md).
<!-- repo-only:end -->
