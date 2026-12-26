# RC4 and the last standalone Go server

On an eight-core M1 Pro, the two servers were within 6% on the four sequential
S3 operations. The largest difference was concurrent uploads. With 16 connections,
RC4 wrote **319 MiB/s** to Go's **469 MiB/s** (32% lower) and read **983 MiB/s**
to Go's **1,033 MiB/s** (5% lower). At 4, 8 and 16 connections, even the best
RC4 upload run fell below the slowest Go run at the same connection count.

The Go baseline is [the last revision containing the standalone Go CLI](https://github.com/chester-hill-solutions/stow-s3/commit/6914b1cbc75c9179b4e732dfe401be3f90271eb8).
RC3 already used Blood as its default native executable. This comparison
measures the change from the former Go server to RC4 and says nothing about
the speed of the public Go embedding API.

## Sequential requests

Median of nine trial means in **µs/request**; lower is faster. Each mean covers
1,000 signed operations over loopback. The numbers include client work.

| Operation | Go | RC4 | RC4 vs. Go |
| --- | ---: | ---: | ---: |
| PutObject, 1 KiB | 168.5 | 178.1 | +5.7% |
| GetObject, 1 KiB | 142.6 | 149.4 | +4.8% |
| HeadObject | 135.7 | 136.5 | +0.6% |
| ListObjectsV2, two keys | 165.9 | 158.9 | −4.2% |

## Concurrent transfers

Median **PUT / GET MiB/s** across nine trials; higher is faster. Each
connection transfers a 1 MiB object in each direction twice. Each column
uses one server process and one memory store per connection count.

| Connections | Go | RC4, one shard | RC4, default (four shards) |
| ---: | ---: | ---: | ---: |
| 1 | 165 / 359 | 173 / 327 | 171 / 328 |
| 4 | 378 / 735 | 252 / 672 | 266 / 733 |
| 8 | 438 / 887 | 290 / 838 | 316 / 922 |
| 16 | 469 / 1,033 | 296 / 960 | 319 / 983 |

At 16 connections, four shards improved median uploads by 7.8% and downloads by
2.4% over one shard. The upload gap to Go remains. The experiment doesn't
isolate time spent in the client, HTTP stack or storage engine. These short
in-memory batches exclude disk durability, TLS, upstream transfers and remote
network latency. Treat small differences cautiously: the sequential measurements
overlap across runs. [All 288 measurements](samples.csv) retain the precision
of the two clients; trial numbers start at one.

## Reproduction

- 2026-12-26 UTC, Darwin 27.2.0 arm64, Apple M1 Pro, 8 cores, 16 GiB.
  Both servers listened on loopback with the memory backend. The RC4 build
  used Blood 0.0.22 with `--release --opt z --lto full` on Apple Silicon.
- From the Go revision above, build `./cmd/stow-s3` and
  [tools/bloodperf](https://github.com/chester-hill-solutions/stow-s3/blob/6914b1cbc75c9179b4e732dfe401be3f90271eb8/tools/bloodperf/main.go)
  with Go 1.25.6, `CGO_ENABLED=0`, `-trimpath` and `-buildvcs=false`.
  Add `-ldflags="-s -w"` for the server. Both Go executables reproduced
  byte-for-byte from a clean checkout.
- For each trial, run `bloodperf --blood "$RC4" --go-binary "$GO" --ops 1000`.
  It starts RC4 first, then Go, using AWS SDK for Go v2 S3 v1.114.10. Each
  server gets 20 warm-up writes and a seed write, read and list before timing.
- Then run the [Node benchmark](../../../packages/stow-s3/scripts/benchmark-concurrency.mjs)
  with `--runs 1 --payload-bytes 1048576 --json "$OUTPUT"` once per configuration
  (Node 26.3.1, AWS SDK for JavaScript S3 3.1178.0). Set `STOW_BIN` to the
  absolute server path. Rotate the starting position in the order RC4 default,
  RC4 with `STOW_HTTP_SHARDS=1`, Go. Confirm the wrapper resolves that path.
  A separate probe counted four and one listening descriptors respectively.
- Use the `connections` results. The client uses one keep-alive agent per
  connection and verifies each download's length. Every run established
  exactly the requested socket count. Divide bytes transferred in a direction
  by total time in that direction's two batches. Take the median for each
  combination of operation, server and connection count.

Local executable sizes were 4,267,241 bytes for RC4 and 15,186,738 for Go.
These SHA-256 values identify the benchmark inputs. For release downloads,
use `SHA256SUMS.txt` attached to the prerelease.

| Input | SHA-256 |
| --- | --- |
| Local RC4 executable | `2e9641d8310b9b4fb2b958d250b4bbd97b0fa2bb99edb4a9f33972df4cb8fcd5` |
| Local Go executable | `28013ebf1e20a25fdad541d20f1239aa8d9dbf9dc67b3288aa1620bc0647aa70` |
| Go benchmark executable | `019e0bb3ef6a67a8b85a9951ed72a8b92e27e4d1fcdb65908331448bf0e75de7` |
| Node benchmark source | `35a85f86bff8b659ae5fe610d42b4c1f3b8c87f6e4d6969bbc025c037e77de06` |
