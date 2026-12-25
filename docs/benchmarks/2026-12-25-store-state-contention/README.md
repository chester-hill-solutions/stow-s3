# StoreState lock contention — 2026-12-25

This report measures whether the Blood server's `Shared<Mutex<StoreState>>`
serialization is a bottleneck for concurrent read requests. It does not change
product code.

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

## Results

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

## Interpretation

The HTTP/health path scales from 9.4k to 58.9k requests/s (6.2x) as workers rise
from 1 to 8, so the server's HTTP layer is not already saturated at these levels.

Object GETs stop scaling much earlier:

- 1 KiB GET reaches 28.1k requests/s at 4 workers and stays at 28.4k at 8
  (2.3x over single-worker), while p50 latency rises from 0.077 ms to 0.217 ms.
- 1 MiB GET scales only from 3.1k to 3.9k requests/s (1.3x); p50 latency rises
  from 0.312 ms to 1.747 ms and p95 from 0.428 ms to 3.742 ms.

That plateau and latency growth is consistent with `Shared<Mutex<StoreState>>`
serializing read handlers while object bytes/metadata are read and copied under
the lock. It justifies pursuing an `RwLock<T>` read path (upstream Blood #2282,
or a local implementation if the upstream API remains unavailable), while keeping
mutating S3 operations exclusive.
