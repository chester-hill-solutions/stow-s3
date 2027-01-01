# Retiring Go after RC6

## M37 checkout cut: `3710ba80485412a50d070edadaea808b73594474`

Tree `b922d1463855f969943943138865ffa298451cff` contains 1,751 tracked paths.
All 828 Go files present at `4035e391` are gone (718 in the first cut, 110
in this one). The recursive check found zero Go sources, modules, sums, work
files or toolchain pins. It includes the former nested SDK module.
`scripts/export-native.sh --checkout` checks the Git index and rejects a Go
compiler or formatter on PATH. The export has a separate artifact check.
Neither the checkout gates nor the build extract an earlier compiler or tree.

`cb9e5b55` retains the last mixed tests. The embedding implementation is at
`fe9af03627fe56d262c64b3631e30fc400f6355b`. The adapter, callback, runtime,
examples, fixture bridge, Go vet, formatting, race, quality and statement
coverage jobs retired with their implementations. Historical coverage figures
below apply only to those revisions. The TypeScript parser and baseline history,
file-size, generated output and client checks remain. Linux CI runs native
ThreadSanitizer separately. No new embedding implementation is planned.

| Shipping behavior | Passing case and failure control |
| --- | --- |
| Signed multipart and quotas | A valid part survives failed digest, size, upload and order checks. Concurrent completion returns one success and one missing upload. |
| Workspace policy | Resume preserves the persisted grant. Signed reads and listing succeed, writes fail without publication, and an unsupported policy version cannot resume. |
| Selective offline reads | Check body digests and metadata after restart at capacities two and one. Reject invalid credentials, mask pending deletes and remove stale bytes after a paginated watch, with zero offline origin calls. |
| Recovery, admission and concurrency | C ABI and lifecycle fixtures reopen state, exercise process death and editor recovery, and check reservation, drain and shared download limits. |
| Migration and rollback | Three contract checks, six admission checks and 21 migration/destination checks form an independent floor. Require authenticated readers, individual receipts and the precise Darwin filename waiver. |
| Provider consent | Loopback mirror and readback exercise conditional operations. Profile, HTTPS and disposable consent checks reject invalid requests. Live writes fail closed; dry runs emit no verified receipt. |

### Verification and remaining limits

On Darwin arm64, the actual checkout at `3710ba80` passed separate
`make build`, `make lint`, `make test` and `make test-conformance` runs
with Go unavailable and uv offline. Results: 278 Blood tests (34 cached),
95 native controls, 28 provider cases, 14 built-archive ABI probes plus
the lifecycle revision fixture, and 16 signed protocol checks across both
binaries. The separate SDK corpus passed all 220 case/backend/binary
combinations using cached dependencies. All 250 tooling and benchmark
controls passed, along with the TypeScript history and size ratchets,
12 API pages, 451 Markdown files and the ADR index.

Follow-up `6c1d59fdfa4e656a468626955aa7e0f262037adf` (tree
`e863e79f9600b360c74768447d6e4394c0573641`) moves the synthetic origin
into the probe's temporary directory. The initial run left a local fixture;
all three keys and SHA-256 digests matched the test before cleanup. Both
capacity checks and watched removal passed again without creating a store
in the checkout. This was the only code change after the four gates.

Linux x86-64 passed the full checkout at
`ef75de025d8964e9271bd86f2f86a1e67865536f` (testbox `job-idk64avw`).
All 1,751 files matched tree `87401c73ad933df2af42ebeb3e7318dafaac46d0`
before and after verification. The checkout guard found no Go inputs and
`go`, `gofmt` and `gccgo` were unavailable. Blood 0.0.26 passed separate
Build, Lint (20 advisories), Test and Conformance runs. Test executed
278 Blood tests, 95 native controls and 28 local provider shell cases.

`scripts/check-native-ci.sh` also passed. It checked 55 signed SDK cases
on two backends and two binaries (220 combinations), 278 uncached tests
under ThreadSanitizer, six sanitizer variants and 15 safety groups including
reader expiry. See `@blob:m37-checkout-linux` and `@blob:m37-checkout-darwin`
on the transition board. The [checkout removal](storage-foundation-plan.md#m37-remove-go-from-the-working-tree)
is complete. M37 removed 133,450 lines of Go without changing the Blood engine.

Publication is blocked. The 30-selector manifest is validated, but actual
archive qualification requires the checksum-pinned v0.4.4 and 0.5.0-rc.4
readers. No claim of complete equivalence to every retired mixed scenario,
live provider qualification, hosted CI or four-platform installation is made.
The legacy comparison image and disk and resume probes require historical
source; current selection fails before measurement. Historical evidence stays
in Git. Website and external consumer migration are separate work.

## Historical transition notes

The following notes describe earlier revisions and their then-current gates.
Use the [native conformance guide](../../conformance/CONFORMANCE.md) for current commands.

Base: `fe9af03627fe56d262c64b3631e30fc400f6355b`. Keep that revision and its
historical readers available. The engineering manager owns the transition on
`post-rc6/zero-go`. The release owner controls RC6 and the eventual retirement
decision. No replacement check can displace an existing gate until both have
been compared and the owner clears the change.

## M37 first cut: retire Go embedding

Local cut `8f56b0c5`, parent `4035e391`. The product owner discontinued the public Go SDK,
callbacks, external adapter API, Go runtime and example applications.
[ADR 0003](../adr/0003-embedded-runtime.md) keeps explicit capability
reporting, isolation and safe refusal. The historical record below describes
earlier gates and decisions; its Go installation instructions are obsolete.

This slice removes 718 of 828 tracked Go files. No `.go` implementation
remains under `pkg`, `internal` or `examples`. The Go filesystem/workspace
matrix and storage dogfood invocation belonged to the deleted implementations.
The retired resume example, its Go-only restart tests and its [cost harness](https://github.com/chester-hill-solutions/stow-s3/blob/fe9af03627fe56d262c64b3631e30fc400f6355b/conformance/resume_cost_linux_test.go)
remain together at the pinned revision. The native multipart paging and
migration suites still use the shared listing walk. The generator checks
archived Go headings against the inventory. Coverage floors: corpus 567/716,
quality 167/186, state-machine tooling 74/95 and listing walk 94/120. The
first mixed run missed the walk because it requires the native binary. Running
`TestBloodMultipartPagedReopen` explicitly restored coverage to 902/1117
(80.75%) with the original three package floors intact. The shared coverage,
quality, state-machine, size and history checks remain required.

The remaining 110 Go files are 85 conformance sources, 19 storage and
historical test files, and six analysis-tool sources. Mixed checks run in
a disposable module with the frozen implementations from `fe9af036` and
the current C library, tests and tools. The temporary fixture and its module dependencies were removed in the checkout cut. Direct SDK imports from this checkout are unsupported.

Darwin arm64, `8f56b0c5`: the clean export passed build, check, lint,
278 Blood tests, 15 ABI fixtures, 16 signed protocol checks across ordinary
and plain binaries, 94 native controls, 28 provider shell cases, guarded MCP
and concurrency/restart checks. The mixed fixture passed vet, direct storage
contracts, three release conformance and six admission selectors. All 30
selectors were discovered; the 21 historical cases still require verified
reader binaries. Independent review identified the site conflict and a stale
Go policy-matrix claim. The storage contract now marks that evidence historical.

**Release blocked.** The [30-selector mapping](m3-audit.md), archive
selectors, provider consent checks, historical readers, C fixtures and
rollback requirements remain in force. A shallow archive-consumer checkout
without the pinned object fails closed. The website still advertises the Go
SDK and includes its withdrawn recipe. The historical benchmark sources
and reports remain available; use the original revision for reproduction.
The filtered export verifies the native path only. M37 remains open until
the actual checkout and required checks run without Go or the fixture.

## Delivery order

1. **Clients.** Use the source package layout and Blood build markers for local
   discovery. Verify the platform package or wheel wins over an override,
   followed by `STOW_BIN`, the checkout and `PATH`. Preserve `SESSION_GOGC`
   for imports; stop setting the variable. Remove only redundant toolchain
   setup from the four isolated client jobs.
2. **Native archives.** Run the same explicit extracted executable through
   independent checks alongside the current release selectors. Reuse the
   workspace and object corpus JSON. Check CLI output channels, registry flags,
   signed requests, multipart operations, errors and conditional behavior.
   Cover all six admission selectors, including the original two upload rounds,
   one-slot plain/TLS/workspace listeners, drain, disconnect, sharding and
   download accounting. Record iteration and first response on failure. Never
   retry a PUT to turn a refusal into a pass.
3. **Storage compatibility.** Preserve all 21 required migration selectors,
   future migration and historical-reader discovery, four native targets,
   pinned reader checksums, interrupted publication, downgrade refusal and
   rollback. Retain the narrow macOS filename exception. Keep immutable
   historical executables as inputs, even when originally compiled with Go.
   Require positive evidence for every case; exercise missing, skipped and
   failing cases against each replacement runner.
4. **Embedding guarantees.** Run the existing C fixtures directly with regular,
   private trap and legacy libraries. Preserve quota and usage reconciliation,
   conditional revisions, uncertain writes, durable receipt replay, ownership
   and cross-layout refusal with tests against the existing Blood engine.
   Keep CLI, MCP, JS/WASM and Python contract tests independent.
5. **Consumer decision.** Verify the pin below with the consumer owner. Prove
   native migration or explicitly agree on the supported lifetime of the pin.
   Inventory any remaining users of custom adapters, policy callbacks, capacity
   namespaces, Git inputs and recovery holds. Record what will be discontinued.
6. **Tooling and cutover.** Replace the remaining Go-dependent version, ownership,
   API docs, quality, coverage, state-machine, provider test and packaging tools.
   Preserve meaningful failure conditions in the surviving code. Inventory the
   nested modules, examples and ancillary jobs before removing their Go inputs.
   Demonstrate a clean build, conformance and four-platform package rehearsal
   without a Go toolchain. Obtain clearance before deleting `pkg/stow`, its
   implementations, test gates, modules or toolchain pins.

## Consumer bridge

The owner accepts `fe9af036` as a reproducible local compatibility snapshot
for the duration of the FUSE spike’s migration. There is no maintained public
Go release line. Export the full base commit into a private, versioned directory
outside this repository. Verify the archive source, build `make blood-build`
there with Blood 0.0.26 for the consuming host, and keep the header and archive
together. The consumer owner can point its local module replacement at that
directory instead of the moving checkout. Keep the current cgo setting and data
layout. A module version alone does not supply the generated library.

Check the resolved `pkg/stow` directory and linked module replacement before
launching anything. An offline macOS arm64 build of the unchanged
`examples/storage-dogfood` consumer against this export succeeded with Go
1.25.6 and cgo enabled.

The consumer owner verified unchanged `stow-fuse-spike` sources against a
private export of `fe9af036` on Darwin arm64 with Go 1.25.6, cgo and Blood
0.0.26. All 13 tests passed, including request replay, concurrent writer
refusal and ENOSPC. All 21 Stow package paths resolved inside the export
and linked symbols were checked. The spike’s indirect graph was stale:
after redirecting the temporary replacement, offline
`go mod tidy -modfile=probe.mod` aligned 12 indirect AWS/Smithy versions.
Every `probe.sum` entry was in the frozen `go.sum`; `-mod=readonly` tests
then passed. The owner removed the scratch tree. The verified pin has **not**
been applied: the sibling and its moving replacement remain unchanged.
Primary receipt: `@blob:zero-go-fuse-compat-fe9af036`, SHA-256
`ced2f2af46dd37ba9aae903727f3f6c3e2e7f08e1551323e399683ce9ea88946`.

For migration, compare the native object MCP read-for-save, save and resolve
operations with the consumer's actual contract. Verify observed absence, stale
and changed-back writes, token lifetime, lost replies, quota exhaustion,
error mapping and revision visibility across reopen. MCP has a fixed bucket,
bounded payloads, expiring observations and mandatory request keys for saves.
The C ABI is a lower-level storage interface. Neither route has demonstrated
the full filesystem caller contract. An S3 ETag alone cannot replace a guarded
observation. WASM does not advertise durable save requests or recovery holds.
Do not switch a live data directory to another backend to work around a missing
binding. Preserve a stopped copy and exercise migration on disposable data.

## Local evidence and reproduction

These are parallel checks. The default release, API, state-machine and Go
coverage checks remain mandatory. Use an isolated checkout with the existing
TypeScript test dependencies, Node 24, Python with the project's boto3 extra,
and Blood 0.0.26. Set `candidate`, `previous`, and `rc4` to absolute paths to
the extracted candidate, 0.4.4 and 0.5.0-rc.4 executables. Authenticate reader
archives against the release workflow pins before extraction. A version
string check in the runner cannot establish provenance.

```sh
scripts/check-native-archive.sh "$candidate" "$previous" "$rc4"
python3 -B -m unittest discover -s conformance/native
python3 -B conformance/native/guarded.py "$candidate"
python3 -B conformance/native/readback.py "$candidate"
STOW_BLOOD_LEGACY_ARCHIVE="$rc5_archive" scripts/check-native-abi.sh
node scripts/generate-api-reference.mjs --native-only --check
node scripts/check-state-machines.mjs --typescript-only
```

`rc5_archive` is the matching host's RC5 static library. Set `BLOOD` to the
compiler path when it differs from the default. The ABI script builds private
normal and trap archives by default. Native Linux uses `--built` with the
existing archive and generated header in `blood/target`; the lifecycle check
owns the revisions executable. The filtered export includes a list of committed
Blood paths for the private trap build. Go tests select `--retaining` and
`--compatibility` against their existing build. Omitting the legacy input
skips real legacy linkage.
The independent documentation check carries forward the existing Go inventory
entry. The SDK state-machine check allows no findings and cannot write a baseline.

On macOS arm64 the Go and standalone archive runners reported the same 29
passing names and the same single exception: the filesystem rejected the
invalid UTF-8 filename during fixture creation. The 0.4.4, RC4 and RC5 inputs
were **local source builds**. This comparison covers selector results on one
host. It does not establish assertion-by-assertion equivalence, the provenance
of published archives, or results on other hosts. Keep the first failure of
any admission run, including mode, iteration, response status and body.

### Milestone 2: exact rehearsal inputs

The [RC6 rehearsal](https://github.com/chester-hill-solutions/stow-s3/actions/runs/52574945254)
produced the following binaries from `fe9af036`. The replacement drivers are
post-RC6 tooling. No executable was built for this comparison.

| Target | Rehearsal consumer job | Replacement result | Executable SHA-256 |
| --- | ---: | --- | --- |
| Linux amd64 | 162683338857 | 30 passed, including invalid filenames | `c4c8ab51b949b4854aaa0a9a72c55e37947981ff17c1664d63592063873e702c` |
| Darwin arm64 | 162683338777 | 29 passed, 1 filesystem waiver | `c9a60dcc6fda406340c0d69ccd631d17383503c8ae75fc65e3683bfbb7e6b6d1` |
| Darwin amd64 | 162683338821 | 29 passed under Rosetta, 1 filesystem waiver | `34094af57cf302fec1153629dc71f4f90a777493c7de3dd5cbf60933aa971b21` |
| Linux arm64 | 162683339812 | 30 passed, including invalid filenames (owner verification) | `ad65b3f86c0432c6875bcd1634bd1dd83b1edb9c186b89d99ccebd6f7c2633d0` |

The owner verified Linux arm64 at tooling commit
`7acfa56301d68d6ff62e5e51922738d8a1cf0876` against the exact RC6 binary and
published controls, without a Go toolchain. `identity.compare_log` matched
job 162683339812. The aarch64 Linux 6.4.16-linuxkit guest ran on Apple ARM64
via offline QEMU 8.0.2 HVF, UID 1000, RAM filesystem, no attached disks or
network. The first image omitted `workspace_contract.py`; the corrected
image used unchanged repository files. Owner VM scratch was removed.
Primary board: `@blob:zero-go-arm64-7acfa563`, SHA-256
`b8be8d0ba30939d8715c54e19cba7df1e85eed0afded4039eb63db855a5b6966`.
Combined M2: **118 passes and two approved Darwin waivers**. This result
covers neither hosted workflow execution nor later tooling changes.

For each executed target the set of passing names and exceptions exactly
matched `consumer-checks.json`. Only `TestBloodMigrationRefusesInvalidFilenames`
was waived on Darwin, when creating the invalid input failed. The receipt's
184 subtests and installed npm, Python and MCP attestations are evidence from
the rehearsal. The replacement runs compare the 30 top-level selectors.
The supplied summaries cannot establish individual subtest equivalence.
Keep these results separate from earlier source builds and from qualification
of a future release.

`conformance/native/identity.py` accepts three paths: the read-only evidence
directory, a directory containing the two published release directories, and a
new private output directory. Each release directory (`v0.4.4`, `0.5.0-rc.4`)
must contain its pinned `SHA256SUMS.txt` and all four `stow-<target>.tar.gz`
files. The script checks the two frozen receipt digests, nine ZIPs, inner
tarballs and wheels, SDK and WASM digests, member names and types, binary
formats, wheel byte equality, historical checksum chains and consumer paths.
It writes only the twelve verified executables to the new directory. The
published readers were downloaded from the release URLs in the workflow.
The SDK's packaged and tracked WASM bytes differ as recorded; a separate
WebAssembly import/export comparison matched 9 imports and 12 exports.

The worktree board receipt `@blob:m2-rc6-archive-parity` records all 12
binary digests, individual results and the Linux testbox job. The failure tests
reject absent, failed and skipped results for each selector. Injected failures
in each of the six runner stages propagate a nonzero status. Independent
tampering checks rejected modified candidate and reader executables, a
modified reader checksum file and a modified reader archive before execution.

For future releases the locally staged consumer matrix runs
`scripts/check-native-parity.sh` after the original checks. It uses the
downloaded archive, the runner's extracted candidate and both published
readers, verifies their identities and doctor report, and checks each digest
again after execution. The workflow version applies to that run. The RC6
manifest pins apply only to replaying this particular evidence set.

### Milestone 3: assertion and safety checks

The [assertion audit](m3-audit.md) maps each of the 30 release selectors to
its observed outputs and remaining differences. The exact RC6 binaries and
both historical controls were reauthenticated, including all nine input ZIPs.
The local staged consumer runs matched the original passing names and
exceptions: 30 on Linux amd64 and 29 plus one filename waiver on each Darwin
architecture (amd64 through Rosetta). Each included 55 S3 cases across 13
operations and 31 workspace steps. Darwin used Node 24; the Linux testbox
used Node 22. Both used Python 3.12. The hosted matrix remains untested here.

The owner's Linux arm64 run at `2f5f349d` matched consumer job 162683339812
with 30 passes and no skips. Combined M3: **118 passes and two approved
Darwin waivers** across four targets at different tooling revisions. Only
Darwin arm64 exercised the updated private-cache script at `3d40d4ac`.
See the [platform evidence](m3-audit.md#platform-evidence) for the exact scope.

Both Linux architectures and Darwin arm64 also passed the four conditional races, two
partial-upload signal cases, seven editor SIGKILL cuts, reader integrity
and lock lifecycle. Darwin arm64 additionally exercised five-minute idle
expiry with three stdio readers and one disconnected HTTP reader. These
extra probes have separate results and do not increase the selector count.
The worktree board holds the initial three-target comparison at
`@blob:m3-archive-assertions` and fresh install at `@blob:m3-private-cache`.

### Milestone 4: repeatable native qualification

Use the [native safety qualification](m4-qualification.md) to run the archive
and additional probes with one installation. The command requires the exact
archive, version, platform and extracted runner inputs. M6 adds a separate shipment
requirement after the original archive stage.

Linux amd64 testbox job `job-chr0rv6w` closed the M3 admission gap at
`35cd90ff`. It ran the private-cache script against the exact candidate and
published controls with a read-only SDK. All 30 names matched consumer
162683338857, including invalid filenames. The inherited cache path stayed
absent and staging was removed. In the same job three stdio readers and one
HTTP reader reached real idle expiry, released both leases, refused expired
reads and allowed fresh reads. See `@blob:m4-linux-cache-expiry`. This
execution is separate from the earlier queue timeouts.

**Empty PUT caveat.** The M4 quota refusal used a real boto3/botocore
1.45.8 client, within the Python extra’s `boto3>=1.34` range. With automatic
`Expect: 100-continue` and zero content length it raised `ConnectionClosedError`
after a `BadStatusLine` beginning with `Date:`. Omitting only `Expect` for
that empty PUT yielded HTTP 507 `InsufficientStorage`. The fixture checks
this adjusted request. The M6 shipment check below covers the default request
and successful empty writes separately.

### Milestone 5: filtered source and product rehearsal

At `d7590c98` the product build uses Blood 0.0.26, the locked Blood
packages, host compiler, Node/TypeScript and Python packaging tools. The
Darwin arm64 rehearsal used Node 24 and Python 3.12. Use a fresh directory
outside any checkout, unset Go environment overrides and check that `go`,
`gofmt` and `gccgo` cannot resolve on the build PATH. Export tracked files
without a Git checkout or installed dependencies. Keep the tracked SDK
`dist/` for archive qualification.

Run from the repository root with `export_dir` set to a new absolute path.
The exporter reads committed HEAD and refuses to overwrite a directory.

```sh
scripts/export-native.sh "$export_dir"
# In the isolated build environment, before building and after staging dependencies:
scripts/export-native.sh --check "$export_dir"
```

After M26 the mixed tree contains 828 tracked `.go` files. The 507 Go files
inside the historical disk baseline archive and the Go patch are separate
fixtures in `benchmark/variants/`. M27 excludes that directory from native
exports and rejects it after staging. Mixed-tree disk profiling and its race
gate still use the original inputs.

At the M5 base this excluded 862 source files and six module, checksum and
toolchain files from the export. Check the result again after dependency staging: the locked
SDK lint dependency `flatted` also ships `golang/pkg/flatted/flatted.go`.
Stage the frozen, script-disabled Bun install outside the export with a
private cache. Copy its dependencies through the same filename exclusions
and check that no published platform carrier is installed. Leave shared
caches, lockfiles and the original checkout intact.

**Product inputs.** A second export built from only these 257 tracked paths,
including the README needed to assemble the archive:

- `Makefile`, `LICENSE`, `README.md`, `blood/` (including workspace members,
  manifests and `package.lock`).
- `packages/stow-s3/`: `src/`, `bin/`, `package.json`, `package-lock.json`,
  `tsconfig.json`, `README.md`, `scripts/copy-wasm-assets.mjs`.
- `packages/stow-s3-darwin-arm64/` (substitute the matching host carrier),
  `packages/stow-s3-py/` excluding `tests/`, and
  `scripts/{pack-platform-package.mjs,build-python-wheel.py}`.

Start the product build without root `bin/` or SDK `dist/`. Use
`make build build-wasm` with `BLOOD` pointing to the pinned compiler.
Run `bin/stow-s3 doctor --json`, then `bun run build` and
`bun pm pack --ignore-scripts` in the SDK. Package `stow-s3`, `LICENSE` and `README.md` together as in
`release.yml`; the driver rejected a binary-only tarball. Use the platform
packer on that archive and the wheel builder on the same `bin/stow-s3`.
Both clean consumer smokes passed outside the build tree. The installed
wheel and carrier matched the built binary byte for byte. The installed
Node WASM resource matched the build and round-tripped binary and empty
objects. Generated JS and declarations matched the tracked tree.

**Qualification inputs.** Use the broader export with `conformance/`,
workflow selectors, SDK tests, docs and quality configuration. Run the
[M4 launcher](m4-qualification.md) before staging SDK dependencies. The
exact RC6 Darwin arm64 run passed 29 archive checks with the existing
filename waiver, 15 safety groups and 26 variant receipts including real
expiry. The fresh build separately passed the same archive set. The final
verifier rejected removal or duplication of each of 57 archive records on
both logs. The board receipt `@blob:m5-darwin-product` records hashes and
individual results. A missing workflow or a partial set of migration
declarations in a mixed tree fails. A filtered export retains the 14
migration and released-reader names within the 30 required selectors.
Future undeclared tests can only be discovered where their source exists;
promote new names into the independent minimum before retiring that source.

Linux amd64 testbox job `job-v9ofqj4d` ran the filtered export with Node 22
and Python 3.12. All 77 native tests passed. The frozen RC6 launcher run
matched consumer 162683338857: 30 archive passes, all 15 safety groups,
26 variants, real expiry and private-cache cleanup. The final verifier
rejected all 114 single-record mutations on this log too. That job used only
the frozen archive. See `@blob:m5-linux-qualification`.

**Linux amd64 source build.** Testbox `job-ibtee7f9` built the 257 product
inputs from `ff971a9d` without patches. Doctor, the manylinux 2.34 wheel
and installed JS carrier/SDK passed. Both installed executables matched
the new binary. All 12 WASM exports and nine imports matched the tracked
module by name and kind; the packaged module matched the new bytes.
The new archive passed 30 checks and 15 safety groups with all 26 variant
receipts, including four real idle expiries. Replaying the log rejected
all 226 single-record deletions and duplications. See `@blob:m5-linux-source`
for source and product inventory digests, compiler and artifact hashes, and
named results. The job included the export checker in addition to the
1,749 filtered files. The committed checker regenerated the same 1,749
files byte for byte when tested against that base.

Node 22 skipped seven host tests requiring WebAssembly JavaScript Promise
Integration. Rebuilding under Node 24.22.3 in `job-49fjrurh` produced
identical CLI, WASM, SDK and carrier hashes. All 18 runtime tests passed
without skips, as did the installed SDK and MCP resource, editing and
checkpoint checks. The first combined install (`job-jl497hbo`) hit three
registry 404s for newer AWS packages. The successful disposable consumer
used the 23 AWS and Smithy versions from the SDK lock and the existing
MCP SDK 1.32.1. Unconstrained resolution remains unverified. See
`@blob:m5-linux-node24`.

Use an isolated Ubuntu 24.04 directory.
Verify the Blood 0.0.26 `blood-0.0.26-linux-x86_64.tar.gz` SHA-256
`48d8559540831112ae35d5699db990eec5176566eee8e3ac29505fd34e62c1e6`
before extracting it with its standard library. For `clang-18`, `lld-18`
and `libclang-common-18-dev`, take Filename and SHA256 from the same
`apt-cache show` record. Verify each Ubuntu archive before extracting it
with `dpkg-deb -x` into one private prefix. Prepend its `usr/lib/llvm-18/bin`
and the compiler directory to the Go-free PATH. Use a private
`XDG_CACHE_HOME`, set `BLOOD` to the extracted executable, run
`(cd blood && blood pkg fetch)`, then
`BLOOD_CPU=generic BLOOD_NO_RELR=1 make build build-wasm`.
Use the wheel builder’s `--target linux-amd64` ABI check. Supply the
new archive and its own extracted executable to the launcher alongside
the pinned historical readers. Keep these receipts separate from the
frozen rehearsal comparison. The native tarball includes timestamps;
compare the executable and installed bytes separately from the archive
digest.

Native checks include `node scripts/check-version.mjs`,
`node scripts/check-state-machines.mjs --typescript-only` and
`node scripts/generate-api-reference.mjs --native-only --check`.
The archived Go inventory and page remain available; full generation still
requires the Go source. The file-size, lint, duplication and type-escape
ratchets used read-only Git history against `fe9af036` via `GIT_DIR`,
`GIT_WORK_TREE` and `STOW_BASELINE_REF`. A source archive alone cannot
establish historical debt. At M5 the full install-surface gate refused
the filtered tree because it still advertised `pkg/stow`. M6 separates the
missing source path from the published documentation claims.
`make test-blood` includes Go conformance, and `make standards` includes
race, Go quality, full API generation and coverage. Neither is a native-only
entry point. Keep the per-package and overall statement floors in force.

### Milestone 6: release and quality checks

**Shipment is blocked on [the default SDK refusal](https://github.com/chester-hill-solutions/stow-s3/issues/239#issuecomment-8197397036).**
Run the independent check with the M4 hash-pinned Python environment:

```sh
python3 -B conformance/native/empty_put.py "$candidate"
```

Each release consumer runs `scripts/check-native-parity.sh --shipment`.
After the archive stage the supervisor rechecks the candidate against the
downloaded archive, runs the probe with a two-minute bound and checks the
receipts and executable identities again. Both listeners must pass. Neither
archive-only nor `--qualify` supplies these shipment receipts.

On the authenticated Darwin arm64 RC6 binary, boto3/botocore 1.45.8 sent
automatic `Expect: 100-continue` with zero content length. Both listeners
accepted an empty object with capacity, returned its replacement bytes
and left the over-quota key absent. Both raised `ConnectionClosedError`
at capacity. A private control with the two HTTP 507 reason-phrase changes
passed both typed `507 InsufficientStorage` checks. No retries or header
edits are allowed. See `@blob:m6-empty-put-darwin`. Require a supported
upstream fix, rebuild and requalify the exact outputs before shipment.

**Shared commands.** After staging the M5 SDK dependencies, use these
commands in either checkout layout. The plan job runs the first two.

```sh
node scripts/check-version.mjs
RELEASE_VERSION=v0.5.0-rc.6 node scripts/release-plan.mjs
node scripts/check-install-surface.mjs
node scripts/check-state-machines.mjs
node scripts/generate-api-reference.mjs --check
```

The release plan and native build already use Node and Blood. Browser
qualification now omits Go setup: the build uses Blood for CLI and WASM,
and Node runs the editor and Playwright. Consent, credentials, cleanup
and provider checks are unchanged. A remaining Go source or module marker,
including a nested module, keeps compatibility checks active. A filtered
export checks all advertised install claims, omitting only the `pkg/stow`
source path. It checks the archived Go headings against the inventory,
regenerates other declarations in memory and allows no SDK state-machine
exemptions. Mixed trees retain Go version and ownership checks, full API
generation and the historical state-machine baseline.

**Cutover order.** Keep these gates until their consumers have evidence
or an explicit retirement decision. Remove each setup step last.

| Order | Current consumer | Existing comparison and remaining gap |
| --- | --- | --- |
| 1 | Release `consumer`: Go archive and migration selectors | Compare all 30 names and future additions on all four hosts, with authenticated historical readers, installed packages and only the approved Darwin waiver. Keep the separate shipment check. |
| 2 | CI `blood`, `conformance`, `filesystem-platforms` and Darwin | M3/M4 cover the object corpus, workspace CLI, leases and failure paths. Compare plain and embedded backends, storage dogfood, parent exit, filesystem locking and platform skips. Windows skips give no workspace assurance. |
| 3 | `live.yml` and `conformance/live-provider.sh` | The Go mirror drives upstream writes. Native readback and loopback controls do not establish safe conditional mirror writes. Preserve consent, exact refusals, receipts and verified cleanup before replacing the driver. |
| 4 | CI `lint`, Darwin, examples and benchmark module | Retain Go build/vet, cgo linkage, nested module and example compilation until consumers migrate. Direct C ABI checks cover storage contracts only. The manual performance workflow now builds with Blood. |
| 5 | CI `test`, `standards` and release `test` | `test-all` and `standards` still need Go race, format, vet, quality, full API and state scans. Native contention tests cannot detect every data race. Compare race and fault coverage before retiring these gates. |
| 6 | `check-coverage` and its pinned toolchain | Preserve the recorded 15,589/19,646 statements (79.35%), 27 package floors and `internal/embedded` ownership mapping to `pkg/stow`. Blood 0.0.26 lacks statement coverage. Agree on instrumentation, thresholds and ownership before changing the ratchet. |

### Milestone 7: parent exit and shared storage

In a fresh native export with the pinned parity Python environment, run
`make build blood-app-plain blood-build` then
`python3 -B conformance/native/lifecycle.py`. Require five RUN/PASS pairs.

- `blood_parent_watch_test.go`: each server watches a sibling PID while
  its actual parent stays alive. Both must answer before the sibling exits
  and stop within five seconds without a signal from the harness. A live
  workspace permits checkpoint but refuses serve, resume and destroy;
  reopening after exit must recover the seed.
- `fs_lock_test.go` and `fs_test.go`: check exclusion before publication,
  unchanged contents on refusal, competing processes, immediate reopen
  after SIGKILL and a second handle in one process. Legacy Go temporary
  file cleanup and refusal of Blood layouts still need the legacy store.
- `blood_test.go` and `reply_test.go`: plain HTTP and the C bridge exchange
  one store. Check raw bytes, metadata, conditional refusal, ranges and
  reopen in both directions. Reuse the memory/filesystem revision and
  replay fixture. Go decoder errors, cancellation, cgo lifetime, mixed
  Go/native locks, capacity namespaces and full corpus parity remain open.

For #239 the next request after typed 507 must replace an object on the
same client, followed by exact byte readback. The frozen failure precedes
that request. Keep `@blob:m7-239-frozen` separate from the diagnostic
`@blob:m7-239-positive`. The shipment hold and existing gates remain.

### Milestone 8: native race and object checks

From a Go-free export, `make build blood-app-plain` then
`scripts/check-native-parity.sh --corpus` runs the [shared cases](m3-corpus.md)
against both executables, each with filesystem and memory storage. Use a
clean SDK tree as for archive parity. Require the supplied binary, reported
backend and all 55 case IDs in order per variant: 220 completions, including
80 HTTP errors and four conditional 304s. The one-archive invocation still
runs its original filesystem selector. The shared JSON and operation adapters
remain authoritative. Go capability skips never excuse a native case.

On Linux x64 with Blood 0.0.26, clang and its TSAN runtime, `objdump`
and the pinned parity Python environment, run
`python3 -B conformance/native/tsan.py` after fetching locked Blood packages.
The private build must show instrumented reads and writes. The runner
requires a nonempty uncached native test run, six exact `safety.py`
results and no sanitizer reports, including from children killed by design.

- Linux x64: `job-0exwcd0b` passed 268/268 tests, four conditional/quota
  competitions and two partial-upload shutdowns. `job-far4yt2r` also
  checked runtime symbols. LLVM 18 packages including `libclang-rt-18-dev`
  were verified against Ubuntu package metadata and extracted privately.
  `job-ytk0fcdn` and Darwin arm64 each passed 220 corpus cases on separate
  normal builds. Local evidence: `@blob:m8-native`.
- Darwin arm64, maintainer evidence: Blood tree
  `eecf86f75eaee9b8c5022f34767fef64d8634657` from `954192b6` through
  `b0a21862`. Offline, uncached native TSAN tests passed 268/268.
  The separate dev build `b6f4efda7ac10a8ef212afa8b9b55558c6f6d474e1b3408b0b6cbb28b53020d9`
  linked the TSAN dylib with 12 hook references. The initial split log
  failed on interleaved expiry lines. With `b0a21862` the intact run passed
  15 groups / 26 variants including real expiry, rejected all 112 receipt
  mutations and produced no sanitizer reports. The maintainer checked the
  binary before and after, then removed it. Primary receipt:
  `@blob:native-tsan-darwin-b0a21862`, SHA-256
  `bf059c185c418b7d7dcd71bdec56102785006c9561d271be4c17aa0e5091fe7f`.

| When Go retires | What would be lost or must survive |
| --- | --- |
| Retire with the implementation | Go build, vet, format, structural metrics, race reports for Go code, SDK-specific error types, cgo cancellation and handle lifetime, Go adapter capability filtering and legacy implementation internals. Keep mixed gates until their callers retire. The Go loader also rejects unknown fields; the native fixture digest catches edits but cannot validate new schema. |
| Preserve for shipping surfaces | Keep native protocol, ABI, installed package, migration and platform checks. Milestone 9 adds the three targeted protocol probes and literal 416 header checks. |
| Require a decision or replacement | Statement coverage floors, filesystem consumer recovery and policy, provider mirror writes and cleanup, four-host release comparisons and the #239 shipment hold remain independent. Neither native contention checks nor TSAN establish unexecuted path coverage. |

### Milestone 9: S3 protocol checks

With the pinned parity environment, run:

```sh
python3 -B conformance/native/protocol.py bin/stow-s3
python3 -B conformance/native/protocol.py bin/stow-blood-plain
scripts/check-native-parity.sh --corpus
```

The protocol runner prints the
executable digest and checks six named RUN/PASS pairs against completed
operations. Empty, skipped, substituted, partial and duplicate observations
fail. The corpus command uses both builds.

| Original conformance assertions | Native scope |
| --- | --- |
| `copy_test.go` | Memory and filesystem. Ten rounds race two COPYs with replacement. Each fresh destination must match one source generation in bytes, length, type, metadata and COPY/HEAD/GET ETags. Check current and stale conditions, matching If-None-Match, deleted source and self-copy. Require typed 412/404 and GET `NoSuchKey` for unpublished targets (Go used HEAD for absence). A synchronized start cannot force a particular interleaving. |
| `multipart_paging_test.go`, `bloodapp/multipart_paging_test.go`, `internal/listingwalk` | Filesystem and managed workspace. Require successful SIGTERM after eight IDs, identical ordered listing on reopen, then 16 exact IDs. Four walks at sizes 1/2/3/8 plus a walk after abort check 158 pages per store, cursor echoes, last-entry markers, termination, removed-marker 400 `InvalidArgument` with restart advice, groups, XML keys and URL-encoded continuation. Memory cannot persist across restart. The Go harness’s `runtimefs` wrapper has no separate native server profile. |
| `multipart_checksum_test.go` | Memory and filesystem. The pinned JS SDK's `Crc64Nvme` gave `HYHG0E6U/L0=` for the Go payload and `b4bnuwQ4s4A=` for 5 MiB of `a` plus `tail`. Check FULL_OBJECT completion, HEAD, GET, bytes and stable validators. The Go negative required any error. Both its short digest and a wrong eight-byte digest must give 400 `BadDigest` and leave accepted bytes intact. |
| `corpus/range.go` and download admission | Compare both 416 cases against SDK response headers and independent HEAD. With a 12 MiB response paused against a 16 MiB budget, require a single literal `bytes */12582912` and `InvalidRange` on plain HTTP and TLS. Workspace retains the original 503 expectation under pressure. The plain build excludes TLS and outbound HTTP. |

**Verification at `8cdcaeed`.** Linux amd64 (`job-0x8_27tz`) and Darwin
arm64 Go-free builds each passed 89 Python tests, five lifecycle checks,
six protocol groups per binary and 220 ordered corpus cases across the
ordinary/plain × filesystem/memory matrix. Separately, the manifest-verified
`fe9af036` RC6 rehearsal executables passed six groups and the 55-case
filesystem archive selector on both hosts. The first Linux archive wrapper
(`job-i99qvcfv`) failed its final empty-directory check after passing the
probes. With isolated SDK scratch, `job-vidl5135` passed the same probes,
empty-directory and process checks. The 16 MiB selection comparison passed on all three executables per
host in supported modes (Linux `job-tenr9gsx`). See `@blob:m9-native` for
digests and scope. No new protocol discrepancy was observed.

### Milestone 10: cutover decision

**Stop adding protocol cases here.** `protocol.py` now requires eight groups
per executable, including the two `encoding_test.go` cases together on memory
and filesystem. For each, six signed PUT/GET/HEAD paths preserve bytes and
validators. Check distinct space/plus and percent spellings, missing aliases,
the SDK's `%2B` and Go's literal `+` in the signed COPY header, exact destination
bytes, stale-source 412 and an unpublished destination. The original COPY
test checked a substring. `historical.py` keeps `TestBloodReleasedStoreMigration`:
the `v0.4.4` fixture must expose its one upload through LIST after migration
and again after shutdown. Use the rediscovered ID and listed part to complete,
require an empty upload list immediately and after another restart, then read
the original bytes and metadata. RC4 remains a downgrade control.

**M10 evidence at `8cbcf3c1`** (`@blob:m10-native`). Each cell reports
protocol groups plus the separate released-store migration check. All used
the published `v0.4.4` and `0.5.0-rc.4` tarballs authenticated against
`identity.PINS` and their release checksums before extraction. The frozen
`fe9af036` executables were checked against both pinned rehearsal manifests.

| Host | Fresh ordinary | Fresh plain | Frozen RC6 | Python |
| --- | --- | --- | --- | --- |
| Darwin arm64 | 8/8 + 1/1 | 8/8 + 1/1 | 8/8 + 1/1 | 90/90 |
| Linux amd64 `job-eyhon5u3` | 8/8 + 1/1 | 8/8 + 1/1 | 8/8 + 1/1 | 90/90 |

All five executable hashes per host matched after execution. The verifier
rejected 54 receipt mutations per binary (remove, duplicate or skip each
RUN/PASS line). Darwin controls also rejected changed bytes, alias resolution,
wrong refusal code, missing literal-plus handling and a changed ETag. The
migration test uses durable stores. It completes the preserved four-byte
part; memory has no cross-process persistence.

**M9 only, maintainer evidence.** At `774f7eda`, exact RC6 Darwin amd64
(Rosetta) and Linux arm64 (HVF) passed six probes and 15 safety groups /
26 variants per host, rejecting 112 invalid receipts each. Both listeners
reproduced #239 on each host. Primary `@blob:m9-extra-platforms-774f7eda`,
SHA-256 `28e02e39206d3c65b7ab6de99556f530c699d7e6b986ffa7a3dfb55443d91f70`.
At `653d1206`, local exact RC6 runs confirmed M10 encoding and migration:
Linux arm64 passed eight protocol groups and 19 historical checks; macOS
Intel (Rosetta) passed eight and 18 with one approved waiver. Each rejected
81 invalid results. Primary `@blob:m10-extra-platforms-653d1206`, SHA-256
`6fe20ba5324899375f7b3cd347b1fea1ce484d4472265e6a0a6b4972eb769ad6`.

**Milestone 11.** Build runs the native build and Node tooling tests without
Go. Packaging copies Go sources as data. Lint runs `make lint` (static
library and pinned vet), then downloads, builds and test-compiles
`benchmark/go` against the local SDK. All four required jobs stay independent.
This nested benchmark compile was later removed by M25; the note is historical.

**Milestone 12.** The archive verifier requires ordered RUN, executable
SHA-256 and completion count, then PASS for registry (17 verbs), workspace
(26 CLI calls in 31 steps) and corpus (55 cases). Local RC6 Linux amd64
passed 30 checks; Darwin arm64 passed 29 with the filename waiver. Both
still fail `--shipment` on #239. Keep hosted Go selectors until final hosted
parity. Go 1.25.6 `ignore ./packages/stow-s3/node_modules` preserved wildcard
discovery with locked flatted 3.4.4 but admitted explicit dependency package
paths. Retain the nested module boundary.

**Source dependency graph** (tracked imports, Makefile and workflow calls;
no module resolution). The ordinary/plain binaries and WASM build directly
from Blood. The reverse dependency is Go → Blood static library through
`internal/storage/blood`.

| Root | What keeps it live |
| --- | --- |
| `pkg/stow` | Storage dogfood, start-small recipe, `conformance/bloodapp` and FUSE. The separate `benchmark/go` consumer was removed by M25. The SDK imports embedded/runtime, S3, storage, policy, capacity and persistence. |
| `internal` | S3 → auth, authority, capacity, runthrough, runtime, storage and version. Runtime → policy and Blood storage. Filesystem and workspace use atomic files; capacity uses workspace. Adapter bridge connects `pkg/stow/persistence` to storage. |
| `conformance` | Both Go test trees import internal packages. Corpus uses adapter bridge and S3; both suites share `internal/listingwalk` under conformance. Resume tests import `examples/resumable-transfer`. Release, live, race, platform and mixed-backend jobs still compile Go. |
| `tools/{quality,state-machines,api-reference}` | Node checks execute these Go programs for mixed trees. `packages/stow-s3/go.mod` is a discovery boundary protecting `node_modules`, with no SDK Go sources. Keep it while root Go discovery runs. |

**Removal boundary after approval.** Go-only subtrees include the three tool
directories, `conformance/bloodapp`, `conformance/internal/listingwalk`,
`examples/resumable-transfer`, `examples/stow-recipes/go/start-small` and
`pkg/stow` including persistence. Retire them with their callers or replacements.
M25 removed the entire `benchmark/go` subtree, its nine Go-host comparison/agent
rows, `BenchmarkManagedSave`, private `TestMemoryOwnership` and the nested CI
compile. The removal was frozen at
`944cb731dbfaeae38a334bb0747dd3a9b7abdd8d`. In mixed trees retain the shared corpus,
native runners, scripts, documentation, signature fixtures, protobuf schemas
and C ABI fixtures/headers. Retire root module files and pins last. No whole
tree is cleared for deletion by this comparison.

**Promises that still need an owner.** Preserve data recovery, guarded writes,
quotas, policy decisions, signed transport, migration, provider safety and
installed artifacts. There is no drop-in native replacement for Go embedding,
custom persistence adapters, in-process policy callbacks or the FUSE caller's
complete recovery and shared-capacity contract. Decide migration or explicit
retirement before removing these. `fe9af036` is the verified, unapplied FUSE
bridge. Go error types, cgo handle lifetime and Go-specific structural checks
retire with their implementation. Keep the coverage floors, platform and
provider gates, four-target release comparison and #239 hold independent.

### M28: Go embedding boundary at `7c64f0a3`

No remaining Go subsystem is cleared for outright deletion. The [API inventory](../api/inventory.json)
lists 242 Go symbols. The tracked tree has 73 direct `pkg/stow` importers:
63 package tests, eight mixed conformance files and two examples. No shipping
executable or Go tool imports it directly. The API generator reads its source
(`tools/api-reference/main.go:265`). The local receipt `@blob:m28-embedding`
lists individual sites, including same-package tests and persistence imports.
These counts cannot establish whether other projects use the API.

| Dependency | Decision before removal |
| --- | --- |
| FUSE and guarded saves | Have the owner apply and verify the [compatibility pin](#consumer-bridge) or qualify a replacement. Use the MCP evidence below for the object subset. Keep holds, shared capacity, revisions and error mapping open. |
| [Aboiteau](../design/aboiteau-native-consumer.md) | Keep registered Workspace prepare/resume, serve and readiness, plus separate R2 recovery. Its documented path requires neither Go embedding nor FUSE. Same-file and cold-recovery acceptance remains with the consumer. |
| Adapters, callbacks and Git | No downstream caller identified. Keep directory adapter conformance, per-decision policy and Git prepare/restore until replaced or explicitly discontinued. Native prepare refuses nonempty repositories (`blood_registry_admission_test.go:144–186`). |
| Mixed fixtures and examples | Retain Go/native journal replay, locks, registry admission, cleanup, portable and historical checkpoint checks. Keep the site-linked memory recipe until its public example is replaced or withdrawn. |

**Deferred by M29: storage dogfood** (`.github/workflows/ci.yml:201`).
It is the only example exercising durable guarded saves. Reuse
`conformance/native/guarded.py` and the Go replay and publication tests.
First preserve the two one-entry pages, independent verification output,
replay after a later write and metadata after index repair and reopen.
`pkg/stow/workspace_publication_test.go:14` checks committed bytes and usage
but stops at cleanup. Keep the CI caller until those assertions and the
standalone report have a replacement or explicit disposition. Removing
`examples/storage-dogfood/main.go` would save 199 Go lines gross; allow
roughly 20–50 lines for focused checks if existing fixtures suffice. Review
the 132-statement coverage entry separately. No API or gate removal follows
from this inventory.

### M29: filesystem snapshot finalization

The owner approved discontinuing public Go embedding after RC6, retaining
the frozen compatibility snapshot. Prioritize the shipping Blood engine
before removing callers. The [consumer bridge](#consumer-bridge) still needs
migration or an agreed pin lifetime. Keep the current SDK tests, examples
and CI gates through this work.

In `blood/core/snapshot.blood`, successful staging records the corresponding
object or part position while building the v3 document. Those positions
remain stable under the publication lock. After durable replacement and
body installation, `finish_snapshot` visits one row per staged body: three
of six rows in the mixed fixture, both inline bodies on v2 migration, zero
on a delete with no incoming bodies. Empty parts can require staging even
when their byte count is zero. No indices enter the journal or snapshot.

This removes one traversal. Planning, building and encoding the owned
metadata document still visit the store. Keep the derived encoder and
its byte representation; a borrowed replacement needs separate evidence.
See `@blob:m29-snapshot` for correctness checks. No timing claim.

### M30: native PUT and COPY quota admission

For a single target with no active uploads, `blood/core/usage.blood`
reads one private byte total and vector length per bucket and looks up
one destination key. Subtract the replaced size before adding bucket
totals with saturation. The existing limit comparison still decides
admission. Unlimited requests retain their early return.

The byte total follows the bucket through swaps. Insert, replace, removal
and migration maintain it; index rebuild recomputes it on open and rollback.
A bucket overflow disables this shortcut until rebuild. Multipart, startup
and other projections retain the reference scan. Workspace still checks
actual host files. Neither the aggregate nor the M29 positions are durable.

`store_tests.blood` compares exact projected bytes, slots and decisions with
the scan across mixed operations, including overflow and recovery. See
`@blob:m30-quota` for the signed loopback and native checks. The remaining
filesystem write path still constructs a complete snapshot on every commit.

### M31: bound body discovery on refusal

Keep discovery separate from snapshot construction. In `body_plan`, each
incoming append checks the existing 10,002-record ceiling before hashing
or storing that entry. An excess entry sets a flag; later resident size
errors still take precedence over `CapacityExceeded`. Empty parts without
owner entries still count. Descriptor-only retirements remain exempt.

The plan clones real retirements only into the remaining slots. This bounds
the number of retained records, not vector capacity or total process memory.
The store's existing retirement list and the set of distinct descriptor
upload IDs can still grow independently. The 16 GiB peak and 8 MiB encoded
intent checks, reservation order, M29 positions and v3 encoding are unchanged.
See `@blob:m31-refusal` for boundary, recovery and compatibility checks.
This is a refusal-safety change; no throughput claim.

### What a consumer can rely on so far

| Need | Demonstrated on disposable data | Remaining gap |
| --- | --- | --- |
| `ReadForSave` and `SaveObject` | MCP observed absence, rejected stale and changed-back writes with equal ETags, and rejected released and previous-process tokens. | Tokens are short-lived, scoped to a process and key. The host must handle expiry and obtain a new observation. |
| Uncertain results | On all four frozen RC6 targets, guarded saves passed on MCP 2025-11-25 and 2026-07-28 (8/8). After SIGKILL with stdout readable but before consuming the save reply, repeated resolution succeeded and a later write survived a second reopen. | This cut tests a lost reply. It establishes neither in-flight commit safety nor power-loss durability. Resolve the original key before considering another save. |
| Receipt capacity | On the same four targets with MCP 2026-07-28 (4/4), all 1,024 keyed receipts resolved exactly after reopen. First, middle and last requests replayed. Overflow returned `retention_full` / `not_committed`; the refused key resolved as `not_found` and `state.json` was unchanged. | This is frozen evidence. Routine checks cover replay and reopen without filling the receipt store. |
| Quotas and errors | Byte and object limits returned `quota_exceeded` with `not_committed`; stale observations returned `conflict`. Changed input under a reused request key returned `request_conflict` with `unknown`. Read-only denial returned `denied` with `unknown`. | Map both code and outcome into the consumer's typed errors. Verify shared capacity, usage reconciliation and policy callbacks separately. |
| Revisions | C `usage_revision` advanced once per successful PUT at all three metadata sizes; refused conditional writes and replay left it unchanged. Usage scans and durable receipts survived filesystem reopen. | A usage counter is distinct from a per-object generation. The MCP object schema exposes ETag and modification time but no durable revision or usage scan. No supported combined consumer binding has been verified. |

Frozen RC6 evidence (primary board, SHA-256):

- `@blob:rc6-mcp-crash-linux` — `fa07c43be730e64225052d5e3e7082b99338a710c7d8b15245f508cf012f47b2`
- `@blob:rc6-mcp-crash-darwin` — `29dd4e885b183818c0849ec27ea19a05da67159131a0fc85a9ee5f349030a37a`
- `@blob:rc6-mcp-retention-extra` — `5a7a7f7d29eb808d589e6ea87eb274d1e99eeb51d623db5f9c996233dd011dfd`

Keep the frozen pin for the external filesystem consumer pending owner review.
The C and MCP tests use separate stores. Opening a live store concurrently
through both interfaces is outside this evidence.

### M36: Pantry shopping lists

[Pantry](../../examples/cookbook/pantry/README.md) is a standalone in-repo
consumer of the [direct Blood Store](../../blood/core/api.blood). It saves
Crowdsource Cookbook Markdown and builds a checklist from reopened recipes.
It uses the browser example’s recipe format and keeps its own store.
`f81c68fe` stages just `stow_core` and the caller. No server, Go, ABI bridge
or network capability participates.

| Required by the caller | Evidence and boundary |
| --- | --- |
| Own the store and admit a replacement | Hold `lock_dir` from before filesystem open through last use; a second process failed while the writer was paused. Each invocation drops the Store and releases the advisory lock. `quota_target` and `over_quota` under the same lock credit the replaced body. The caller enforces 65,536 bytes and 32 objects. These are logical limits, separate from receipt space, input memory and disk capacity. No uncooperative writer or distributed admission guarantee. |
| Read and replace one edition | Guard creation by absence, then use `object_fingerprint` over generation, type, checksums, metadata and content. Identical bytes got a new version and fingerprint with the same ETag; the stale guard failed. This guard provides no remote guarantee, permanent history or authenticated writer identity. |
| Recover a missing reply | The staged writer verified `resolve_save_request` after PUT, then was killed before replying. The parent had no acknowledgement. After reopening, `resolve` used read-only `replay_save_request` to bind the request ID to the original key, bytes, options and guard. Wrong meaning conflicted; missing evidence stayed unknown. An old committed receipt survived a later edit; `show` returned the later bytes. The ordinary binary also recovered from failed stdout. Neither case interrupts publication or models power loss. |

Local filesystem access is the trust boundary. The caller supplies a dedicated
directory, original inputs and unique request IDs. There is no per-user policy,
automatic retry or outbound sync. Signed S3 access, run-through origin reads,
consented propagation and outbox recovery require the configured HTTP adapter.
Operator inspection and token-protected retry/discard remain outside Pantry.
A local receipt establishes no delivery. See [M35](blood-offline-sync.md).

This qualifies an example application only. W21 stays open for the actual
Aboiteau controller and image to select and verify a published artifact.
No external consumer, FUSE, provider, packaging or release qualification
follows. Receipts: `@blob:m36-verification`, `@blob:m36-linux`, `@blob:m36-darwin`.

### Provider safety

The provider harness accepts a binary path only. Each scenario starts a
disposable loopback origin and fresh local storage. Frozen RC6 can turn a
create-only PUT into a replacement using an upstream ETag. The current
source check in `conformance/native/ci.py` calls `check_mirror_create`
separately: it checks the 412 and exact journal on cold and warmed keys,
local conflicts, unknown baselines, the conditional wire request, a writer
racing that request, and successful and conflicting retries after reopen.
See the [run-through guide](../guides/run-through.md) for older pending entries.

The archive-compatible synthetic writer first probes with upstream writes disabled. Only a
`404 NoSuchKey` permits further checks. It stops the probe and verifies that
the private v4 outbox contains exactly one absent record for this bucket and
key, with no unknown flag, ETag or pending intent. It checks again before
and after reopening. An occupied object, unknown response, missing journal
or damaged record aborts before the local object PUT. Local bucket creation
is fixture setup. A loopback proxy also permits just one **upstream** PUT,
for the expected path and only with `If-None-Match: *`. The journal check
is deliberately specific to these short single-key fixtures; changes to
its format require review.

When another writer creates the key after observation, the native mirror
commits locally, reports `500 InternalError`, and preserves the competing
upstream bytes. This matches the [run-through guide](../guides/run-through.md).
The harness inspects both copies and never resubmits the PUT.

Cleanup uses a concrete matching ETag, one conditional DELETE at most, and
independent HEAD and paginated prefix LIST verification. A refusal fails.
After a lost reply, both views must confirm absence; losing the request
before deletion leaves the object present and fails. The native loopback
origin refuses conditional DELETE. A separate synthetic HTTP fixture covers
success, refusal, loss, stale listings and malformed pagination. No live
credentials, configuration or provider are needed. These loopback controls
give no authority to enable live writes or replace the provider gate. Live
qualification now runs only through the explicitly consented native driver in
the [live-provider matrix](../../conformance/CONFORMANCE.md#live-provider-matrix);
an unconfigured or uncleared provider remains unverified.

### Retired root benchmark

M21 removed the optional root Go API timing and allocation experiment.
The last complete source is `f3087ef944485b3a2b29131239692f6f6e262947`;
see [historical reproduction](performance-testing.md#historical-embedded-go-measurements).
Neither native profile supplies equivalent in-process Go measurements.
M25 also removed the separate `benchmark/go` module and its Go build/checks.
Keep historical inputs intact: legacy `run.version: 1` evidence requires its
exact prior Go evidence. Current `run.version: 2` plus
`build.evidenceVersion: 2` uses S3 and Node/WASM evidence, or S3-only for a
regression. The analyzer keeps its legacy report confined to legacy inputs;
offline `publish.mjs` remains a v2 S3-only export and requires complete matching
comparison evidence. No current result may masquerade as legacy. Root Go stages,
MinIO, first-write coverage, smoke checks and historical notes are unchanged.

### Outstanding clearance gates

- See the [milestone 3 assertion audit](m3-audit.md) for all 30 mappings,
  additional safety probes and residual cases. Hosted execution, installed
  package qualification and release decisions remain with the owner.
- Retain the Go coverage floor and quality checks until the surviving native
  code has appropriate regression checks. Blood 0.0.26 `test --help` lists
  no statement coverage mode. Passing scenario counts cannot establish the
  current covered-statement floor.
- Complete downstream consumer decisions, recovery and quota checks,
  remaining consumer migrations, provider harness and remaining packaging
  changes. Require explicit approval before retiring any API or gate.
