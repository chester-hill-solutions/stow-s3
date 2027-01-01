# Measure Stow performance

Run performance benchmarks only on the dedicated [Railway benchmark environment](railway-performance.md).
Local correctness and race tests remain permitted. Build both comparison variants
on Railway before measurement and record their source identities and resource limits.

Run reproducible storage workloads before publishing capacity claims.
The native suite measures the S3 endpoint and a simulated quarantine workflow.
It does not run a DPI engine or block network traffic.
The [October 12 local evidence](../benchmarks/2026-10-12-performance/README.md) records the first complete exploratory run.
The [October 13 memory rerun](../benchmarks/2026-10-13-memory-performance/README.md) adds longer capacity windows, a quarantine arrival-rate sweep and a five-minute run.
The [Railway benchmark setup](railway-performance.md) records the isolated cloud environment and the work needed for matched implementation comparisons.
The [November 14 transfer report](../benchmarks/2026-11-14-resumable-transfers/README.md)
records bounded SDK upload/download continuation costs across four profiles;
its [dedicated probe](../../benchmark/README.md#resumable-transfer-cost-probe)
uses fresh combined client/server processes and remains separate from capacity testing.

## Quick checks

For the native S3 harness, use a Git checkout, Node.js 24 and the installed
TypeScript package dependencies. The Make targets build the server with
Blood 0.0.26 and its locked packages. A direct `--binary` run uses an existing
executable. The harness records its `--version` output in `binaryBuild` and
hashes the executable with SHA-256. Neither path requires Go.
If dependencies are missing, run `npm ci --ignore-scripts --prefix packages/stow-s3`.
The harness starts `bin/stow-s3` by default. Installed platform binaries
cannot override the selected executable.

```sh
make benchmark-performance-smoke
```

This command checks measurement accounting and runs short memory and filesystem workloads.
It also verifies eight acknowledged files after killing and restarting a filesystem server.
Temporary servers bind only to loopback.
The runner requires at least 1 GiB of free disk space, plus filesystem fixture headroom.
It checks free space before each scenario and samples it during load.
Ambient upstream credentials are removed from their environments.
The suite uses private temporary directories and removes them on normal completion or errors.
Interrupted benchmark processes can leave temporary directories behind.

## Baseline profile on Railway

```sh
make benchmark-performance
```

The default configuration uses 1 MiB files and four workers.
It tests PUT, GET and quarantine against both storage backends.
Each scenario has three repetitions, one second of warm-up and five seconds of measurement.
It tests closed-loop capacity and 100 scheduled file arrivals per second.
The exploratory queue holds at most eight waiting files.
Each backend also gets one 30-second quarantine soak.
Queued work drains after each measurement window, so overload increases runtime.
These short results are exploratory.

The command saves results under a new `.cache/performance/` directory.
Set an explicit output directory when retaining evidence:

```sh
make benchmark-performance PERF_OUT=.cache/performance/release-candidate
```

An existing `config.json` causes refusal rather than replacement of earlier evidence.
Output includes:

| File | Contents |
|---|---|
| `config.json` | Effective workload and resource limits |
| `suite.json` | Machine, binary, source identity, run summaries and recovery result |
| Each scenario JSON | Latency, counters, per-second completions, queue peaks and resource samples |
| `summary.json` | Median results, variation, failures and completed sample counts |
| `report.md` | Results with measurement boundaries |
| `throughput-latency.svg` | Throughput versus response latency; point details appear on hover |

Failed file operations, failed integrity checks and leftover quarantine files produce a nonzero exit status.
Dropped arrivals are expected during overload exploration and remain explicit in the report.
They disqualify a rate from a zero-loss capacity claim.

## Sustained qualification

Use the dedicated Railway runner for publishable measurements:

```sh
make benchmark-performance PERF_CONFIG=docs/benchmarks/performance-qualification.json
```

This profile uses 30 seconds of warm-up, five-minute windows and five repetitions.
It adds a 30-minute quarantine soak for each backend.
Budget approximately 6.5 hours, plus fixture preparation and overload drain time.
This is a loopback, warmed-cache profile.
It does not qualify TLS, cold disk reads or separate-host network capacity.

Copy the configuration to select workloads and extend the matrix:

| Setting | Suggested coverage |
|---|---|
| `sizes` | 4096, 65536, 1048576, 8388608 bytes |
| `concurrency` | 1, 4, 16, 64 workers |
| `rates` | 0 for closed loop; increasing scheduled file arrival rates |
| `retainedObjects` | Small and large retained sets |
| `scannerDelayMs` | Named simulated scan delay |
| `maxQueue` | Maximum waiting files; excludes active workers |
| `maxBytes`, `maxObjects` | Explicit server quotas |
| `serverConcurrency` | Maximum active HTTP requests accepted by Stow |
| `minFreeDiskBytes` | Reserved free disk headroom; default 1 GiB |

The runner takes the Cartesian product of sizes, workers, rates, workloads and backends.
Large matrices can take days.
Start with focused comparisons, then qualify the configurations intended for publication.
Fixture and concurrent-transfer budgets must fit the configured quotas.

For direct control, invoke the runner:

```sh
node packages/stow-s3/scripts/benchmark-performance.mjs --config docs/benchmarks/performance-local.json --out .cache/performance/local --binary bin/stow-s3 --data-root /tmp
```

`--data-root` selects the volume used for private test directories.
Its parent directory must exist.
The runner raises the HTTP body limit to fit the configured object size.
This profile uses single PUT requests; multipart uploads are not measured.
Payloads are random fixtures with a changing sequence prefix on writes.
PUTs overwrite worker keys; quarantine deletes and reuses worker keys.
This bounds retention and does not simulate unlimited new-key ingestion.

## Historical embedded Go measurements

The root `BenchmarkStorage` experiment ended after RC6. It recorded
in-process time, decimal MB/s, bytes allocated and allocations per operation
for memory and filesystem PUT, verified GET and simulated quarantine at
4 KiB, 1 MiB and 8 MiB. The native S3 profiles include HTTP and SDK costs
and cannot reproduce those measurements.

For historical reproduction, use the complete source at
`f3087ef944485b3a2b29131239692f6f6e262947` in an isolated checkout on the
approved benchmark environment. Use that revision's `.go-version`, Blood
toolchain and locked packages, build its static library with `make blood-build`,
then follow its `benchmark-embedded` target and wrapper. The target used ten
repetitions at 2s; the manual workflow used three at 300ms. Preserve
`embedded.txt` and `embedded-metadata.json` together. To reproduce an older
result, use the revision and settings recorded with that result.

M25 removed the separate `benchmark/go` module and `embedded.test` binary from
the active harness. Legacy `run.version: 1` evidence remains readable only with
its exact Go evidence; current `run.version: 2` / `build.evidenceVersion: 2`
evidence contains S3 and Node/WASM results (S3 only for regression runs).
The analyzer emits the legacy Go report only when the input is legacy. The
frozen last source for the removal is
`944cb731dbfaeae38a334bb0747dd3a9b7abdd8d`.

## Understand the metrics

**Files/s** counts completed file transfers or quarantine workflows during the measurement window.
**Payload MiB/s** multiplies that count by the configured file size.
**Successful RPS** counts completed individual API requests during the window.
A successful quarantine file needs five requests: PUT, GET, verdict PUT and two DELETEs.
Window boundaries and incomplete workflows can change the observed requests-per-file ratio.
Raw operation metrics also report completed failed attempts and their status codes.

**Service latency** starts when a worker begins a file.
**Response latency** starts at its scheduled arrival and includes queue wait.
Latency distributions include all admitted work, including work completed after the window.
Drain completions do not increase measured throughput.
`timeoutMs` limits each file from its scheduled arrival, including queue wait.
Queued files that expire fail without issuing API requests.
Service latency excludes these unstarted files.
Timed-out writes can have unknown outcomes and do not establish corruption.
The report preserves unknown outcomes separately from verified objects.
Dropped arrivals have no latency sample.
Always publish their count beside latency results.

Rate-controlled tests continue scheduling arrivals when the server slows.
The harness bounds the queue and records scheduling delay and rejected arrivals.
This avoids silently reducing offered load during slow service.
The [wrk2 documentation](https://github.com/giltene/wrk2) explains this measurement problem, called coordinated omission.
Inspect generator CPU, scheduling delay and event-loop delay before accepting a capacity result.

Histograms retain bounded bins with about 1% resolution.
Repeated-run reports show the median of each run's p99, not a pooled request percentile.
Collect at least 10,000 completed samples per run before emphasizing p99.
Longer tests are needed for low file arrival rates.

Server RSS is sampled separately from generator RSS.
The reported peak can miss brief memory spikes.
CPU time can exceed one core's wall time; 100% means one CPU core.
The sampler itself adds overhead.
Linux process I/O counters report disk bytes when available.
macOS reports these fields as unavailable.
Retained apparent and allocated bytes describe final footprint, not cumulative writes.
Embedded benchmarks report allocation costs; the S3 sampler does not measure them.

## Publish supported claims

Keep workload-specific claims alongside the effective configuration and raw results.
Include hardware, disk, OS, compiler, source commit, binary hash and GC settings.
The suite records binary, harness and dependency-lock hashes.
It saves a measurement harness snapshot under `harness/`.
A dirty source checkout must be archived or committed for reproducibility.

Use the median across repetitions and publish the observed range.
Require zero failed operations, zero dropped arrivals, verified content and stable queueing for a sustainable-rate claim.
Require maintained disk headroom and a quiet host.
Publish operation mix, object size, retained count and test duration.
Report warmed-cache results as warmed-cache results.
Do not convert loopback object throughput into DPI line-rate capacity.

The SIGKILL probe checks completed writes after process termination.
It does not simulate power loss, lost disk caches or interrupted writes.
Encryption, real malware scanners, disk-full handling and separate-host TLS qualification remain separate tests.
Timing checks stay outside `make standards` because shared CI does not provide stable performance measurements.
Measurement-accounting tests run in `make check-scripts`.

The manual **Performance evidence** GitHub Actions workflow runs on Linux and macOS.
Choose `smoke` or `local` and download its raw measurements and reports.
Both profiles use the pinned Blood setup and the native S3 harness.
Shared-runner results remain exploratory; dedicated-machine qualification stays a separate command.
