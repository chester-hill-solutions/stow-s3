# Concurrent PUTs in the Blood server

Moving ETag and checksum computation outside the store lock raised median
signed PUT throughput from **579.0 to 935.6 MiB/s** in the
[final sustained test](#verification-after-the-startup-fix). The change
beat RC4 in all eight rounds. Median p95 latency fell from 45.86 to 29.75 ms.

We used 16 connections and 1 MiB objects on one M1 Pro. The client and
server communicated over loopback, with the server storing data in memory.
The first build improved short-batch uploads by 21.9%, but short-batch
downloads fell 7%. The [worker experiments](#would-four-workers-per-shard-help)
gave mixed results. We kept the default worker count.

## What serialized the uploads

The [RC4 comparison](../2026-12-26-blood-rc4/README.md) showed slower signed
1 MiB uploads than Go at 4, 8 and 16 connections. Each HTTP worker authenticated
its own request, then took the same `StoreState` mutex. While holding it, the worker
walked the entire body to check its S3 checksum and compute its ETag. Even
unrelated keys and buckets waited for those passes.

Two four-second macOS `sample` traces during signed replay found 9,375
thread samples waiting on the mutex in `dispatch_local` on RC4 and 78
on the prepared build. All 2,010 samples in RC4's MD5 block routine came
through `put_object_owned → etag_for`. The prepared build had 6,644
MD5 samples, all outside the store commit. CRC32 also moved outside the
commit. Authentication's SHA-256 already ran before dispatch. These traces
sample multiple threads, including parked workers. Counts identify call
paths and cannot be read as percentages of wall time.

The [HTTP PUT handler](../../../blood/app/s3.blood) now prepares the owned
bytes and options before taking that mutex. The [store](../../../blood/core/store.blood)
keeps them together with their digests. For `Content-MD5`, the worker reuses
the ETag digest to check the header. The store reports checksum
errors at the same step as RC4 to preserve the order of S3 errors.

Quota, bucket state, `If-Match`, `If-None-Match`, publication and persistence
still run together under the lock. A rejected write can now spend CPU on
hashing before it learns that the quota is full or a condition failed.
CopyObject, multipart operations and workspace writes keep their existing
paths. Direct and wire writes retain on-demand hashing.

## Signed uploads and downloads in short batches

At 16 connections, the prepared build reached **375.8 MiB/s** on PUT
versus 308.3 for the local RC4 build and 310.4 for the published binary.
It beat local RC4 in 11 of 14 rounds. The historical Go server still led at
419.9 MiB/s. At four and eight connections, PUT throughput rose 20.3% and
30.7% over local RC4. At one connection each build won seven rounds.

The tables give median **PUT / GET** throughput in MiB/s.

| Connections | RC4, local | Prepared | Locked control | RC4, release | Go |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | 152.1 / 291.6 | 157.0 / 295.5 | 150.0 / 280.2 | 140.6 / 279.9 | 144.9 / 321.8 |
| 4 | 252.1 / 642.5 | 303.1 / 586.8 | 252.8 / 614.7 | 239.9 / 540.5 | 342.6 / 658.3 |
| 8 | 283.0 / 765.2 | 369.9 / 785.4 | 277.8 / 796.7 | 280.8 / 748.6 | 386.8 / 783.6 |
| 16 | 308.3 / 827.8 | 375.8 / 770.2 | 305.5 / 826.0 | 310.4 / 743.7 | 419.9 / 868.2 |

| Connections | RC4, one shard | Prepared, one shard |
| ---: | ---: | ---: |
| 1 | 145.3 / 249.9 | 152.7 / 293.6 |
| 4 | 249.4 / 645.2 | 274.0 / 619.8 |
| 8 | 264.1 / 769.8 | 396.8 / 771.5 |
| 16 | 290.8 / 828.4 | 421.6 / 856.9 |

The locked control ran the same preparation inside the mutex. At 16
connections, this cut the upload median from 375.8 to 305.5 MiB/s. The prepared
build won 10 of 14 comparisons with this control. With one shard, the gain over
single-shard RC4 was 45.0%. With default settings, median resident memory
went from 70.3 to 70.8 MiB.

[All 392 observations](samples.csv) include the reported PUT, GET and resident
memory values. Results varied substantially: at 16 connections, the prepared
build ranged from 164 to 483 MiB/s on PUT and its median GET rate fell 7%
relative to local RC4. At this concurrency, using one shard also beat four
shards for both operations.

## Replaying signed requests

To isolate the server, each of 16 clients replayed a signed 1 MiB PUT on a
keep-alive connection. This removes repeated SDK request construction,
signing and checksum generation from the client. The server still authenticates
the payload and checks its CRC32. Medians across [eight rounds](replay.csv):

| Server | PUT MiB/s | Server CPU cores | CPU ms/PUT | p50 ms | p95 ms |
| --- | ---: | ---: | ---: | ---: | ---: |
| RC4, local | 575.9 | 1.49 | 2.58 | 13.59 | 36.60 |
| Prepared | 2,026.5 | 5.37 | 2.64 | 7.56 | 13.56 |
| Locked control | 587.2 | 1.50 | 2.56 | 16.01 | 41.93 |
| Go | 1,739.9 | 4.80 | 2.76 | 8.17 | 17.96 |

With the same preparation inside the mutex, throughput fell back to the
RC4 range. Moving it out let the server use more cores at roughly the same
CPU cost per request. The 3.5× replay speedup is specific to this workload.
An application signing each upload also pays the SDK costs in the first table.

### Other checksum headers

In [six more rounds per case](checksums.csv), clients either requested
a SHA-256 checksum or sent `Content-MD5` with CRC32. Values are median
MiB/s and server CPU milliseconds per PUT. The signed payload hash is
present in both cases.

| Headers | RC4, local | Prepared | Locked control |
| --- | ---: | ---: | ---: |
| SHA-256 | 335.7 / 3.30 | 743.0 / 3.23 | 295.8 / 3.33 |
| CRC32 and Content-MD5 | 257.5 / 4.50 | 1,499.5 / 2.63 | 532.6 / 2.62 |

The locked control also reused the MD5 digest. That accounts for the drop in
CPU time from 4.50 to about 2.6 ms with `Content-MD5`. Moving preparation
out of the lock let different workers do those passes concurrently.

## Sustained transfers

A separate test kept 16 connections open and sent the next operation as soon
as each response arrived. For PUT, the SDK signed every request. Each client
overwrote its own key. For GET, the client compared every byte. Each row
shows medians across [eight rounds](sustained.csv).

| Server | PUT MiB/s | PUT p95 ms | GET MiB/s | Replayed PUT MiB/s |
| --- | ---: | ---: | ---: | ---: |
| RC4, local | 345.8 | 94.3 | 495.3 | 370.3 |
| Prepared | 605.2 | 53.4 | 547.6 | 974.5 |
| Prepared, one shard | 700.0 | 39.6 | 683.2 | 1,076.2 |
| Go | 612.3 | 50.4 | 586.4 | 1,099.7 |

The prepared server handled 75% more signed uploads per second than
local RC4. It was faster in seven of eight rounds. The median p95 PUT
latency fell from 94.3 to 53.4 ms. The short-batch GET decline did not
repeat here. Both tests showed wide variation, including for the unchanged
Go server. Host load and connection setup differed from the replay test.

One shard was faster on signed PUT in all eight rounds. Replay work was
also more evenly distributed. With four shards, the least busy socket completed
49% as many requests as the busiest, taking the median across rounds.
With one shard that ratio rose to 93%.

### Which shard accepts each connection matters

Each of the four HTTP shards has its own queue and two workers. A keep-alive
connection stays with the shard that accepted it. In a separate instrumented
build, the busiest shard took between 6 and 12 of the first 16 connections
(median 7.5). With 12 connections on one shard, two workers serve most
of the traffic while another shard can sit idle.

To test the effect, we kept the same server and socket pool for each pair
of measurements. We picked 16 sockets in two ways: spread them across
available shards, or take as many as possible from the busiest shard first.
The busiest shard handled a median of 6 and 14 active sockets respectively.

| Workload, 1 MiB PUT | Spread, MiB/s | Concentrated, MiB/s | Spread faster |
| --- | ---: | ---: | ---: |
| SDK, synchronized batches | 710.8 | 571.9 | 11/12 |
| Replay, synchronized batches | 1,498.2 | 870.2 | 12/12 |
| Replay, per-connection loop | 1,788.9 | 1,184.0 | 12/12 |

[These pairs](shards.csv) show the cost of concentrating requests. We chose
an unusually uneven distribution on purpose. The results cannot predict how
often a client will see that distribution. We kept the default because
multiple shards also [improve read throughput](../2026-12-25-store-state-contention/README.md#follow-up-multi-reactor-sharding)
in other workloads.

### Would four workers per shard help?

We kept two workers per shard. Doubling the count used more memory, and
the large gains under heavy host load did not recur in the
[lower-load repeat](#repeat-under-lower-host-load).

We compared two builds of the same prepared code. `prepared` used two
workers per shard and `wide` used four. Both used four shards and the same
limit of 16 admitted requests. In [16 paired short-batch trials](worker-short.csv)
at 16 connections, median 1 MiB PUT throughput rose from 354.8 to 409.9 MiB/s
(+15.5%, faster in 11 pairs). GET rose from 706.1 to 724.8 MiB/s. Median
resident memory rose from 71.1 to 75.5 MiB. At eight connections PUT fell
0.7% and GET fell 5.0%.

The [sustained comparison](workers.csv) timed 591,935 requests in 12
paired trials per size. The host's one-minute load average, sampled after
each trial, ranged from 30.24 to 111.54 on eight cores. With that much
variation, the median rate for each configuration can give a different
picture from the median percentage change **within a pair**. The two
1 MiB PUT medians differ by 54.9%, while the paired changes ranged from
−15.8% to +103.7% with a median of +26.1%.

| Operation | Two workers | Four workers | Paired change | Four faster |
| --- | ---: | ---: | ---: | ---: |
| 1 MiB PUT, MiB/s | 359.8 | 557.3 | +26.1% | 9/12 |
| 1 MiB GET, MiB/s | 535.2 | 532.8 | −8.6% | 5/12 |
| 1 MiB replay, MiB/s | 584.6 | 958.2 | +9.8% | 7/12 |
| 1 KiB PUT, requests/s | 1,633.8 | 2,143.7 | +8.3% | 7/12 |
| 1 KiB GET, requests/s | 1,767.4 | 2,415.2 | +3.5% | 7/12 |
| 1 KiB replay, requests/s | 8,854.1 | 9,231.2 | −5.8% | 5/12 |

For sustained 1 MiB PUT, the median p95 fell from 96.9 to 61.5 ms as
server CPU use rose from 1.04 to 1.62 cores. During 1 MiB replay, the
least busy socket completed 45% as many requests as the busiest with two
workers and 31% with four. Adding workers leaves each connection on the
same shard.

### Repeat under lower host load

We added local RC4 to the comparison and ran all six server orders twice
per size. The one-minute load sampled before and after each server ranged
from 5.36 to 26.59, with a median of 10.03. [These 12 rounds](repeat.csv)
timed 1,732,802 requests. Each rate is the median across rounds. The last
column counts rounds in which the prepared build using two workers beat RC4.

| Operation | RC4 | Prepared, two workers | Prepared, four workers | Two faster than RC4 |
| --- | ---: | ---: | ---: | ---: |
| 1 MiB PUT, MiB/s | 573.4 | 911.4 | 910.7 | 12/12 |
| 1 MiB GET, MiB/s | 988.5 | 988.4 | 997.0 | 7/12 |
| 1 MiB replay, MiB/s | 591.1 | 1,757.3 | 1,861.6 | 12/12 |
| 1 KiB PUT, requests/s | 4,118.9 | 4,005.1 | 4,069.3 | 7/12 |
| 1 KiB GET, requests/s | 4,297.5 | 4,318.4 | 4,149.0 | 7/12 |
| 1 KiB replay, requests/s | 21,269.0 | 21,054.5 | 21,307.0 | 5/12 |

At two workers, moving hashing outside the mutex improved median signed
1 MiB PUT throughput by 58.9% and cut median p95 latency from 48.76 to
29.95 ms. Median 1 MiB GET throughput stayed within 0.1% of RC4. The
1 KiB PUT median was 2.8% lower despite winning seven pairs.

Four workers added little on signed 1 MiB PUT. They increased median replay
throughput by 5.9%, but replay p95 rose from 16.27 to 20.54 ms. The larger
worker pool also lost eight of 12 paired 1 KiB PUT trials to the smaller
pool. We saw no consistent reason to double the worker count.

## Sequential requests

[Sequential measurements](serial.csv) used the same Go client as the RC4
comparison. Median time per operation across nine rounds stayed within 2%
of local RC4.

| Operation | RC4, µs | Prepared, µs | Change |
| --- | ---: | ---: | ---: |
| PUT, 1 KiB | 157.9 | 155.3 | −1.6% |
| GET, 1 KiB | 139.8 | 138.7 | −0.8% |
| HEAD | 133.1 | 132.7 | −0.3% |
| ListObjectsV2 | 156.2 | 157.2 | +0.6% |

## Verification after the startup fix

The original measurements used `b6692db3`. That revision skipped quota
accounting on unlimited PUTs, but startup still called `native_over_quota`
directly. Without the old early return, opening a store scanned its contents
even when both limits were zero. Revision `990f30e0` restores that return
and adds a regression test. With an unfinished multipart upload, the test
exceeded its zero-allocation budget before the fix and passed afterward.

We repeated the sustained comparison with the corrected binary and the
[client included here](sustained.mjs). Each server used 16 connections
and 1 MiB objects. [Eight rounds](confirmation.csv) covered 149,957 timed
requests. The one-minute host load before each server launch ranged from
5.53 to 9.96, with a median of 6.18. These phases start after warm-up and
do not measure startup time.

| Server | PUT MiB/s | PUT p95 ms | GET MiB/s | Replayed PUT MiB/s |
| --- | ---: | ---: | ---: | ---: |
| RC4, local | 579.0 | 45.86 | 970.7 | 569.9 |
| Corrected | 935.6 | 29.75 | 987.8 | 1,976.6 |
| Corrected, one shard | 937.2 | 29.35 | 987.2 | 1,673.8 |
| Go | 865.4 | 32.17 | 974.5 | 1,522.3 |

With the default four shards, signed PUT improved by **61.6%** over local
RC4. The gain in individual rounds ranged from 55.3% to 66.0%. The median
p95 fell by 35.1%. Median GET throughput rose 1.8%.

The corrected server and Go each won four signed PUT rounds. The median
within-round difference was 0.1% in favor of Blood. This comparison does
not establish a consistent lead over Go. One shard and four also produced
similar median signed PUT rates here, despite the larger gap in the
[first sustained run](#sustained-transfers).

## Reproduction

We repeated the [RC4 client workload](../2026-12-26-blood-rc4/README.md#reproduction)
on the same eight-core Apple M1 Pro. We used macOS arm64 (Darwin 27.2.0),
Node 26.3.1 and AWS SDK for JavaScript S3 3.1178.0. Each test used the
memory backend over loopback. These measurements exclude disk durability,
TLS, remote networks and upstream copies.

Host load varied between tests. Compare servers within a table. Unless
a table labels a paired change, we compare the medians of the trial rates
and calculate changes before rounding.

### Running a sustained trial

The [sustained client](sustained.mjs) uses the existing SDK dependencies
in `packages/stow-s3` and the checked-in client build. From the repository
root, set `OUT` to the absolute path of a local server executable and run:

```sh
node docs/benchmarks/2026-12-26-blood-put/sustained.mjs "$OUT" 1048576 forward auto
```

This starts a fresh in-memory server, checks 16 distinct sockets, signs
each upload, verifies downloads and replays captured PUTs. It writes one
JSON record per timed phase (`send`, `verify`, `replay`). Set the size to
`1024` for small objects, use `reverse` to run replay first, or replace
`auto` with `1` for one Blood shard. Server CPU readings use macOS `ps`.
The client checks each PUT response ETag, compares every downloaded byte
and reads back all keys after each phase. It keeps signed headers in memory.

### Trial order and controls

- Build `0.5.0-rc.4` (`e4e021fa`) and the prepared revision (`b6692db3`)
  with Blood 0.0.22. From `blood/`, run
  `blood build stow_blood.main --release --opt z --lto full -o "$OUT"`.
  These are `rc4` and `prepared` in the [samples](samples.csv).
- For `locked`, build `b6692db3` with one line moved. In `op_put_object`,
  put `let put = prepare_put(move info.body, move opts)` first inside
  `state.with_mutex`. Leave all other code unchanged.
- `rc4-release` is the [public Darwin arm64 executable](https://github.com/chester-hill-solutions/stow-s3/releases/tag/0.5.0-rc.4).
  `go` is the historical standalone Go executable at `6914b1cb` built with
  Go 1.25.6. The public Go embedding API is outside this comparison.
- Set `STOW_BIN` to the absolute executable path and confirm the wrapper
  selected it. `-1` means `STOW_HTTP_SHARDS=1`. Otherwise unset that variable.
  Verify the executable, memory backend and listening descriptors before
  testing: four for default Blood and one for single-shard Blood and Go.
- From the repository root, run
  `node packages/stow-s3/scripts/benchmark-concurrency.mjs --runs 1 --payload-bytes 1048576 --json "$OUTPUT"`
  once per configuration per round. Each point starts a fresh server. Use
  the `connections` results, with two PUT batches and two GET batches, each
  using one 1 MiB object per connection. Verify the socket count and both
  batch durations. RSS is a single reading after the objects are resident.
- Rotate the starting position through `rc4`, `prepared`, `go`, `rc4-1`,
  `prepared-1`, `rc4-release`, `locked`. Traverse forward for the first
  seven rounds and backward for the next seven. Run one workload at a time.
- For replay, use a separate AWS SDK v3 S3 client per key with retries
  disabled and one keep-alive socket. In sequence, upload 1 MiB filled with
  byte `0x61 + index` to `chunk-0` through `chunk-15`. Capture each request
  path and headers in the HTTP agent, including the SHA-256 payload hash
  and `x-amz-checksum-crc32`. Verify the ETag against the body's MD5.
  Warm up with two parallel rounds. Then use Node HTTP to resubmit each
  request as soon as its response completes, for two seconds plus the final
  responses. Check status 200 and ETag for each PUT, 16 sockets at the end,
  and each key's complete bytes via GET. All 79,089 timed PUTs passed.
- Rotate `locked`, `prepared`, `rc4`, `go` forward for four rounds and
  backward for four. Divide completed MiB by elapsed time. CPU cores are
  process CPU seconds divided by elapsed seconds, using `ps` for the server
  and `process.cpuUsage()` for Node. Latencies are the medians of each
  trial's client-side percentiles. Profile separate builds with `--symbols`
  during five-second replays, sampling all threads at 1 ms intervals.
- Repeat replay with `ChecksumAlgorithm: "SHA256"`, then with a base64
  `ContentMD5` and the default CRC32. Rotate `locked`, `prepared`, `rc4`
  forward for three rounds and backward for three. All 41,810 timed PUTs
  passed the same checks.
- For sustained transfers, open the clients in parallel after bucket setup.
  Warm them up with two signed PUT and GET rounds. Give each phase 1.5 seconds
  plus the last responses. Alternate **signed PUT → GET → replay** and
  **replay → GET → signed PUT**. Check that each client uses one distinct
  socket throughout and read back all objects after each phase. Rotate
  `rc4`, `prepared`, `prepared-1`, `go` forward for four rounds and backward
  for four.
- For the final comparison, build `990f30e0` with the same flags. Use
  `sustained.mjs` for all four servers. Follow the eight-round order
  above, substituting `990f30e0` for `b6692db3` in both prepared builds.
  `confirmation.csv` uses the same `prepared` and `prepared-1` labels.
- For the shard test only, pass `shard_id` to `StowWorkerConfigured` and
  return it in an `x-stow-probe-shard` response header. Each round starts
  a new server. Open the bucket socket, then 15 and 12 more in parallel
  groups. Record the first 16 and the full pool of 28. Sort shards by
  pool size. Take one socket per shard in turns or exhaust each shard in
  order. Keep 16 active for each test. Alternate which selection goes first.
  After two warm-up batches, run at least 750 ms per measurement. In
  synchronized batches, wait for all 16 responses before starting the next
  batch. Check socket identity, shard, ETag and stored bytes. In `shards.csv`,
  `signed`, `fixed` and `stream` correspond to the three table rows.
  The four request counts use the same shard order as the socket counts.
- For the worker comparison, build a separate copy of `b6692db3`. In
  [`open_worker_pool`](../../../blood/app/main.blood), select four workers
  only for multiple shards when `WorkerPool.max_workers() / shards >= 4`,
  `config.max_concurrent_requests / shards >= 4` and `Tasks.width() / shards >= 2`.
  Otherwise keep the original count. Blood 0.0.22 enforces its worker cap
  per pool. Divide the budget across all pools: this host reported a carrier
  limit of 254, a per-pool cap of 190 and a task width of eight. Each pool
  accepts work from one reactor at a time.
- Alternate `prepared` and `wide` as the first server in each pair. Run
  16 short-batch pairs, then 12 sustained pairs per size using the same
  16 clients and 1.5-second phases as above. Reverse phase order every
  two trials. Start with 1 MiB in trials 1 and 4 of each group of four,
  and 1 KiB in trials 2 and 3. Divide completed requests by elapsed seconds
  for the small objects. Record the one-minute load after both sizes.
- For the repeat, let A be local RC4, B the prepared build and C the
  four-worker build. Visit `ABC`, `CBA`, `BCA`, `ACB`, `CAB`, `BAC` for
  each size. Start with 1 MiB on odd trials and 1 KiB on even trials.
  Start with PUT in trials 1, 4 and 5, and replay in trials 2, 3 and 6.
  Repeat all six orders with the payload and phase orders reversed. Use a
  fresh server for each size and configuration, with the same warm-up,
  checks and timed phases as the sustained comparison.
- For sequential tests, run the [historical driver](../2026-12-26-blood-rc4/README.md#reproduction)
  with `--ops 1000` for each Blood build in turn, alternating the starting
  build each round. Keep the Blood results from each invocation.

## Input fingerprints

| Input | SHA-256 |
| --- | --- |
| RC4 release executable | `b032f0889e7aeb6c598db5b34431756a66a780f84b66440def8a1d403f1915fa` |
| RC4 local executable | `9d6c2f87a0bd6c7735553464fe29841e4c8547e3251931ec24df5a83d3d629ab` |
| Corrected executable (`990f30e0`) | `8cdf6feb9bc134b42fa26587f865e6d2e0209b5c06c7f25946fc91523aaf7948` |
| Prepared executable (`b6692db3`) | `2c17949c798bbaf3124691bc7f55d722c2a3eeeb9dc67a8687c3208ddd0ae62a` |
| Locked control | `457cc9ad6be31c9c93ac6d6907e70e1e7cfc5593a8357781ab326b7c0604ea54` |
| Shard test executable | `fa62a62d81e10f464b09152549faa187e4e2c48c5a326aa2073d009cb8a0ca36` |
| Four workers per shard | `4fd16097edf49977ec2a51c3d34568f2697bbd29f2bf6ded5ed40e26812700b0` |
| Go executable | `28013ebf1e20a25fdad541d20f1239aa8d9dbf9dc67b3288aa1620bc0647aa70` |
| Go sequential client | `019e0bb3ef6a67a8b85a9951ed72a8b92e27e4d1fcdb65908331448bf0e75de7` |
| Node benchmark source | `35a85f86bff8b659ae5fe610d42b4c1f3b8c87f6e4d6969bbc025c037e77de06` |
| Sustained client source | `6e162ae6cefe04740bb9582654ea7dc282c12a44789ba32d1b43f32d37ab6c15` |
