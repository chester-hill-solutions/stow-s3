# Blood WASM runtime — 2026-12-24

The browser and Node embedded runtime moved from Go WASM to Blood WASM. The
Blood runtime lives in `blood/wasm` and is instantiated by
`packages/stow-s3/src/wasm-runtime.ts`; no Go code is compiled to WASM.

## Size

The Go baseline is the pre-port package artifact at commit `fd0e0689`
(`packages/stow-s3/dist/stow-runtime.wasm`). The Blood artifact is built with
the pinned Blood 0.0.19 toolchain:

```sh
cd blood
blood build stow_wasm --target wasm32-unknown-unknown --emit cdylib --release --opt z -o ../bin/stow-runtime.wasm
```

| Encoding | Go WASM | Blood WASM | Reduction |
| --- | ---: | ---: | ---: |
| Raw WASM | 4,721,540 bytes | 508,026 bytes | 89.24% (9.29x smaller) |
| gzip, level 9 | 1,270,050 bytes | 210,933 bytes | 83.39% (6.02x smaller) |
| Brotli, quality 11 | 944,654 bytes | 171,981 bytes | 81.79% (5.49x smaller) |

## Startup and steady workload

Both runtimes ran the same binary-protocol workload through
`benchmark/embedded-startup.mjs` in fresh Node 26.3.1 processes on Darwin arm64,
alternating Go and Blood runs for six pairs and reporting the median. The Go run
used the archived baseline artifact with Go's `wasm_exec.js`; the Blood run used
the packaged loader and artifact.

| Median observation | Go WASM | Blood WASM | Change |
| --- | ---: | ---: | ---: |
| Read, compile, instantiate and initialize bridge | 27.50 ms | 2.68 ms | 90.3% faster (10.3x) |
| Above, then open bucket and first 4 KiB write | 46.55 ms | 13.16 ms | 71.7% faster (3.5x) |
| Verified 1 MiB PUT/GET pairs per second | 253.18 | 332.50 | 31.3% faster (1.31x) |

Each steady pass used five warmup pairs followed by 40 checked pairs. These are
host-specific observations, not a capacity guarantee.

## Isolate and host cost

`scripts/wasm-isolate-probe.mjs` and `scripts/wasm-agent-workload.mjs` run the
Blood runtime in a V8 isolate with only Web-standard globals. The WASM imports
only the nine `env` bridge functions; boot linear memory is about 1.13 MiB and
the 24-file agent working set reports stable repeated reads with no page growth.
The 1 MiB object still costs a multiple of its payload across the JSON/base64
v1 bridge, while the binary v2 bridge used by `EmbeddedStow` avoids base64 in
the measured workload above.

## Blood 0.0.22 refresh — 2026-12-25

Rebuilt `packages/stow-s3/dist/stow-runtime.wasm` with the pinned Blood 0.0.22
toolchain:

```sh
cd blood
blood build stow_wasm --target wasm32-unknown-unknown --emit cdylib --release --opt z -o ../bin/stow-runtime.wasm
```

The table compares the committed 0.0.19 artifact with the 0.0.22 rebuild on the
same Darwin arm64 host (Node 26.3.1):

| Size | Blood 0.0.19 | Blood 0.0.22 | Change |
| --- | ---: | ---: | ---: |
| Raw WASM | 508,026 bytes | 520,568 bytes | +2.47% |
| gzip, level 9 | 210,915 bytes | 209,029 bytes | -0.89% |
| Brotli, quality 11 | 171,981 bytes | 170,882 bytes | -0.64% |

Six alternating fresh-process runs of `benchmark/embedded-startup.mjs` per
artifact report medians:

| Median observation | Blood 0.0.19 | Blood 0.0.22 | Change |
| --- | ---: | ---: | ---: |
| Read, compile, instantiate and initialize bridge | 2.25 ms | 2.14 ms | 4.9% faster |
| Above, then open bucket and first 4 KiB write | 12.27 ms | 11.37 ms | 7.3% faster |
| Verified 1 MiB PUT/GET pairs per second | 342.50 | 345.62 | 0.9% faster |

The uncompressed artifact is modestly larger, while both compressed forms are
smaller and the measured startup and steady workload show no regression.
