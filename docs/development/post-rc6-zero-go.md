# Retiring Go after RC6

Base: `fe9af03627fe56d262c64b3631e30fc400f6355b`. Keep that revision and its
historical readers available. The engineering manager owns the transition on
`post-rc6/zero-go`. The release owner controls RC6 and the eventual retirement
decision. No replacement check can displace an existing gate until both have
been compared and the owner clears the change.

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

The known development checkout replacement points at a moving tree. For an
interim pin, export the full base commit into a new private, versioned directory
outside this repository. Verify the archive source, build `make blood-build`
there with Blood 0.0.26 for the consuming host, and keep the header and archive
together. The consumer owner can point its local module replacement at that
directory instead of the moving checkout. Keep the current cgo setting and data
layout. A module version alone does not supply the generated library.

Check the resolved `pkg/stow` directory and linked module replacement before
launching anything. An offline macOS arm64 build of the unchanged
`examples/storage-dogfood` consumer against this export succeeded with Go
1.25.6 and cgo enabled. This establishes the pin mechanism only. The separate
FUSE project has not been changed or qualified by this work.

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