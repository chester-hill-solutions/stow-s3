# Upstream watcher trust window — 2026-12-25

This report measures the effect of `--upstream-watch-trust` on online cached
`GET` and `HEAD` requests in run-through mode with Blood 0.0.22.

## Method

- Host: Apple M1 Pro, Darwin arm64; Go 1.25.6; Blood 0.0.22.
- Upstream: in-process Go S3 server on loopback behind a counting HTTP reverse
  proxy, seeded with one 5-byte object (`bucket/a.txt` = `alpha`).
- Servers: standalone `bin/stow-blood serve --mode run-through` with
  `--upstream-watch --upstream-watch-interval 30s --upstream-watch-prefetch`;
  the trusted variant adds `--upstream-watch-trust 10s`. Each run used fresh data
  and cache directories and waited for the watcher index and prefetch to complete.
- Workload: after warm-up, 100 `GetObject` calls followed by 100 `HeadObject`
  calls through the S3 client. Three alternating pairs of untrusted/trusted
  servers were run; values below are medians per phase.

## Results

| Observation | No trust | Trust (10s) | Change |
| --- | ---: | ---: | ---: |
| Upstream `HEAD` requests per 200 cached reads | 200 | 0 | -100% |
| `watch_trust_hits` delta per run | 0 | 200 | — |
| GET p50 | 0.66 ms | 0.23 ms | 64.6% faster |
| GET p95 | 2.11 ms | 0.45 ms | 78.6% faster |
| GET mean | 1.02 ms | 0.25 ms | 75.6% faster |
| HEAD p50 | 0.48 ms | 0.15 ms | 69.7% faster |
| HEAD p95 | 0.93 ms | 0.32 ms | 65.8% faster |
| HEAD mean | 0.54 ms | 0.17 ms | 68.6% faster |

Every trusted run issued zero upstream `HEAD` requests for 200 cached reads and
reported 200 trust hits; every untrusted run issued 200 upstream `HEAD` requests
and reported zero trust hits.

The upstream here is loopback, so each avoided `HEAD` is cheap. Against a remote
S3-compatible upstream, the same skip removes one upstream round trip from every
cached `GET`/`HEAD` inside the fresh completed scan window. `/_stow/inspect`
(`watch_trust_hits`) and `/_stow/metrics`
(`stow_upstream_watch_trust_hits_total`) expose the skip count in production.
