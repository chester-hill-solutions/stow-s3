# StoreState lock contention — 2026-12-25

This report measures whether the Blood server's `Shared<Mutex<StoreState>>`
serialization is a bottleneck for concurrent read requests. It also records the
follow-up `RwLock<T>` and worker-pool A/B tests that corrected the original
interpretation and added worker offload.

## Method

- Host: Apple M1 Pro, Darwin arm64; Go 1.25.6 client; Blood 0.0.22.
- Server: `bin/stow-blood serve --port 0 --backend memory`, built from main at
  `d24fef54`, serving local buckets through the Blood S3 HTTP surface.
- Client: presigned GET requests over loopback HTTP from a Go harness with
  keep-alive connections, 150 requests per worker for the health and 1 KiB
  measurements, 60 per worker for 1 MiB.
- Workloads: `/_stow/health` (15-byte response, briefly takes the same state
  lock), a cached local GET of a 1 KiB object, and a local GET of a 1 MiB object.
- Three fresh-server rounds per phase; values below are medians.

## Original results

| Workload | Workers | Requests/sec | p50 | p95 |
| --- | ---: | ---: | ---: | ---: |
| `/_stow/health` | 1 | 9,446 | 0.102 ms | 0.137 ms |
| `/_stow/health` | 2 | 22,491 | 0.084 ms | 0.125 ms |
| `/_stow/health` | 4 | 41,217 | 0.089 ms | 0.148 ms |
| `/_stow/health` | 8 | 58,876 | 0.121 ms | 0.206 ms |
| GET 1 KiB | 1 | 12,438 | 0.077 ms | 0.103 ms |
| GET 1 KiB | 2 | 19,632 | 0.098 ms | 0.139 ms |
| GET 1 KiB | 4 | 28,119 | 0.135 ms | 0.198 ms |
| GET 1 KiB | 8 | 28,351 | 0.217 ms | 0.443 ms |
| GET 1 MiB | 1 | 3,075 | 0.312 ms | 0.428 ms |
| GET 1 MiB | 2 | 3,698 | 0.550 ms | 0.662 ms |
| GET 1 MiB | 4 | 3,900 | 0.882 ms | 1.753 ms |
| GET 1 MiB | 8 | 3,930 | 1.747 ms | 3.742 ms |

## Follow-up: local RwLock read path A/B

A local `RwLock<T>` read path was built from public `std.sync` primitives
(`Mutex`, `Semaphore` and a `Shared<T>` snapshot): readers share an immutable
snapshot concurrently and a writer takes exclusive ownership and restores it.

The comparison used two development binaries that differed only in the
`StoreState` lock. Both included the same request-dispatch path. Runs alternated
between the two builds in three rounds per build, with the same presigned GET
harness. The table reports medians for workers 1 and 8; `bad_auth` is a control
that fails before taking the state lock.

| Workload | Workers | Mutex req/s | RwLock req/s | Mutex p50 | RwLock p50 |
| --- | ---: | ---: | ---: | ---: | ---: |
| `/_stow/health` | 1 | 15,153 | 14,534 | 0.063 ms | 0.062 ms |
| `/_stow/health` | 8 | 47,987 | 44,927 | 0.153 ms | 0.168 ms |
| inspect | 1 | 13,413 | 13,821 | 0.072 ms | 0.069 ms |
| inspect | 8 | 35,962 | 33,691 | 0.181 ms | 0.198 ms |
| bad_auth | 1 | 10,626 | 11,643 | 0.089 ms | 0.080 ms |
| bad_auth | 8 | 22,019 | 20,740 | 0.303 ms | 0.311 ms |
| GET 0 B | 1 | 7,019 | 7,438 | 0.137 ms | 0.129 ms |
| GET 0 B | 8 | 11,523 | 10,870 | 0.595 ms | 0.619 ms |
| GET 1 KiB | 1 | 7,206 | 6,798 | 0.137 ms | 0.135 ms |
| GET 1 KiB | 8 | 11,406 | 10,994 | 0.600 ms | 0.618 ms |
| GET 1 MiB | 1 | 2,562 | 2,383 | 0.369 ms | 0.373 ms |
| GET 1 MiB | 8 | 2,999 | 2,903 | 2.411 ms | 2.413 ms |

## Follow-up: WorkerPool offload

Blood's `pkg/http` docs provide `BodyPlan.Worker`,
`http.WorkerPool` / `WorkerLane.FromPool`, and the `http.Exchange` server seam.
Both server paths now use `BoundServer` + `Exchange`; the `GET`, `PUT`, `POST`,
`HEAD` and `DELETE` S3 routes are registered as `BodyPlan.Worker` and handled by
a `WorkerPool`, while `GET /_stow/health` and `OPTIONS` remain on the reactor.
With `WorkerConfig.workers = 0`, the pool picks up to four workers, bounded by
`--max-concurrent-requests` and the host carrier limit.

The table compares the previous single-reactor `Mutex` build with the
worker-pool `Mutex` build. The two development binaries differed only in the
server dispatch; runs alternated in three rounds per build and values are
medians.

| Workload | Workers | Single reactor req/s | Worker pool req/s | Single p50 | Worker p50 |
| --- | ---: | ---: | ---: | ---: | ---: |
| `/_stow/health` | 1 | 7,366 | 7,036 | 0.123 ms | 0.125 ms |
| `/_stow/health` | 2 | 20,693 | 19,848 | 0.086 ms | 0.090 ms |
| `/_stow/health` | 4 | 38,256 | 34,188 | 0.097 ms | 0.108 ms |
| `/_stow/health` | 8 | 46,750 | 39,556 | 0.160 ms | 0.183 ms |
| GET 0 B | 1 | 7,172 | 5,322 | 0.135 ms | 0.182 ms |
| GET 0 B | 2 | 11,357 | 9,398 | 0.172 ms | 0.208 ms |
| GET 0 B | 4 | 11,309 | 16,573 | 0.255 ms | 0.234 ms |
| GET 0 B | 8 | 11,255 | 24,614 | 0.591 ms | 0.305 ms |
| GET 1 KiB | 1 | 7,113 | 5,420 | 0.136 ms | 0.179 ms |
| GET 1 KiB | 2 | 11,100 | 9,509 | 0.174 ms | 0.207 ms |
| GET 1 KiB | 4 | 11,145 | 16,409 | 0.258 ms | 0.238 ms |
| GET 1 KiB | 8 | 11,552 | 24,591 | 0.592 ms | 0.309 ms |
| GET 1 MiB | 1 | 2,466 | 1,974 | 0.382 ms | 0.490 ms |
| GET 1 MiB | 2 | 2,817 | 2,650 | 0.711 ms | 0.749 ms |
| GET 1 MiB | 4 | 2,885 | 2,993 | 1.051 ms | 1.351 ms |
| GET 1 MiB | 8 | 3,021 | 3,206 | 2.381 ms | 2.492 ms |

The local `RwLock<T>` was also A/B-tested on the worker-pool build. It made no
meaningful difference at 8 workers (for example GET 1 KiB 24,573 vs 24,929 req/s,
GET 1 MiB 3,302 vs 3,285 req/s), so it was not retained.

## Follow-up: multi-reactor sharding

To address the remaining single-reactor response copy/write limit, the plain and
TLS servers now run multiple reactor shards over one listening socket. On POSIX,
the socket descriptor is duplicated for each shard because macOS
`SO_REUSEPORT` does not distribute loopback connections across sockets; each
shard owns its own `WorkerPool` (two workers per shard when sharded),
`Exchange`, `SseHub`, and `Ticker`. The default selects up to four shards
from `Tasks.width()`; `--http-shards N` overrides it. Only shard 0 runs the
upstream-watch tick, and a shared stop flag makes all shards drain together.

The table compares `--http-shards 1` with the auto-sharded default (four shards
on this host). The two configurations used the same binary and harness;
alternating rounds were run three times per configuration and values are
medians. The default connection limit is 16, so the 1 MiB rows use 8 workers.

| Workload | Workers | 1 shard req/s | Auto shards req/s | 1 shard p50 | Auto p50 |
| --- | ---: | ---: | ---: | ---: | ---: |
| `/_stow/health` | 1 | 7,212 | 6,953 | 0.139 ms | 0.131 ms |
| `/_stow/health` | 8 | 40,065 | 50,596 | 0.180 ms | 0.140 ms |
| GET 0 B | 1 | 5,305 | 5,387 | 0.183 ms | 0.182 ms |
| GET 0 B | 8 | 23,983 | 25,105 | 0.307 ms | 0.293 ms |
| GET 1 KiB | 1 | 5,337 | 5,392 | 0.182 ms | 0.183 ms |
| GET 1 KiB | 8 | 24,480 | 24,987 | 0.311 ms | 0.295 ms |
| GET 1 MiB | 8 | 3,042 | 4,200 | 2.605 ms | 1.749 ms |

The RwLock prototype was also re-tested against the four-shard build and still
made no meaningful difference (for example GET 1 KiB 25,301 vs 25,614 req/s,
GET 1 MiB 4,325 vs 4,454 req/s), so `StoreState` stays under a mutex.

## Interpretation

The original object GET plateau did **not** identify
`Shared<Mutex<StoreState>>` as the bottleneck. The Blood application server
served through `http.serve_on`, which runs a single reactor loop in one thread:
handlers executed sequentially, so an internal read lock could not add
request-level parallelism. The health path scaling reflected one connection
idling through client round-trip latency versus several keep-alive connections
keeping the reactor busy; it did not demonstrate concurrent critical sections.

Worker offload changes the result for small objects: GET 0 B and 1 KiB scale
from about 11.3k to 24.6k req/s at 8 workers (2.1x), with 25% lower single-worker
throughput from worker/queue overhead. Multi-reactor sharding then lifts GET
1 MiB from about 3.0k to 4.2k req/s at 8 workers and health from 40k to 51k
req/s; small GET throughput is already client/loopback bound near 25k req/s.
`StoreState` mutex contention did not limit the read workloads tested here.
The RwLock prototype gave no gain in the A/B tests, so the store keeps
`Shared<Mutex<StoreState>>`. The [concurrent PUT investigation](../2026-12-26-blood-put/README.md)
covers the cost of hashing uploads under this lock.
