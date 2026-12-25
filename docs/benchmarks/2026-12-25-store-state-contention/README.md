# StoreState lock contention — 2026-12-25

This report measures whether the Blood server's `Shared<Mutex<StoreState>>`
serialization is a bottleneck for concurrent read requests. It also records a
follow-up A/B test of a local `RwLock<T>` read path that corrects the original
interpretation.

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

## Interpretation

The original object GET plateau does **not** identify
`Shared<Mutex<StoreState>>` as the bottleneck. The Blood application server
serves through `http.serve_on`, which runs a single reactor loop in one thread:
handlers execute sequentially, so an internal read lock cannot add request-level
parallelism. The health path scaling reflects one connection idling through
client round-trip latency versus several keep-alive connections keeping the
reactor busy; it does not demonstrate concurrent critical sections.

The A/B confirms that attribution: the RwLock read path gives no throughput
improvement on any workload, and the medians are mixed but generally slightly
lower for GET requests. The prototype was therefore not retained. Object GET
throughput is limited by per-request handling and body copying/response work on
the single reactor thread, not by mutex serialization of `StoreState`.
