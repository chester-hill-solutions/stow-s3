# Getting started

Stow stores objects in a native S3 server, an embedded runtime, or a file workspace.
Browser APIs store editing history in IndexedDB and sync to remote storage.
Choose the API that matches your application.

## Use MCP workspace files

[Stow v0.4.0](../releases/v0.4.0.md) introduced opt-in
[MCP workspace file resources](workspace-resources.md),
[managed file saves](workspace-file-saves.md) and
[selected checkpoint reads](checkpoint-resources.md). The v0.5.1 GitHub downloads and npm package include these profiles on Linux and macOS, x64 and ARM64.

Follow the native installation steps below, run `stow-s3 --version`, then use
the guide for your chosen MCP profile. Existing object-store format and upgrade
requirements still apply when opening persistent data.

## Install the TypeScript client

```sh
npm install @chester-hill-solutions/stow-s3@0.5.1
```

The package includes the native carrier for your Linux or macOS host on x64 or ARM64.
Native sessions need no `STOW_BIN` setting.
The package also includes the WASM assets for its embedded and browser entry points.
Remove any old `@chester-hill-solutions` registry override to `npm.pkg.github.com`.

## Install the native server

Download the matching Linux or macOS archive from
[Stow v0.5.1](https://github.com/chester-hill-solutions/stow-s3/releases/tag/v0.5.1).
Choose x86_64 (`amd64`) or ARM64 (`arm64`) for Linux with glibc 2.34 or later
or macOS 15 or later. Check the archive against
`SHA256SUMS.txt` from that release, extract it and put `stow-s3` on your PATH.
Then run `stow-s3 --version`.

Before upgrading a persistent store, **stop every 0.4.4 reader and writer**.
Keep an untouched backup and the matching executable. Follow the
[filesystem migration guide](filesystem-store.md#move-a-044-store-to-blood)
to migrate a separate copy, verify the result and plan rollback.

## Build a checkout

Use [Blood 0.0.26](../../blood/README.md) and fetch the locked packages once.
The Python client is available from source only; 0.5.1 has no PyPI release.

```sh
git clone https://github.com/chester-hill-solutions/stow-s3
cd stow-s3
git checkout v0.5.1
make blood-pkg-fetch
make build build-wasm
```

For the TypeScript library and browser
examples, also install and build the package:

```sh
bun install --ignore-scripts --omit=optional --cwd packages/stow-s3
bun run --cwd packages/stow-s3 build
```

The Go embedding SDK is retired and is not part of 0.5.1. Existing consumers need historical source or a client migration.

## Choose your storage surface

| Workload | Start with |
| --- | --- |
| Runnable examples for tests, local apps and pipelines | [Examples](../../examples/stow-recipes/README.md) |
| Existing S3 SDKs or disposable integration tests | [Native server](../running-and-probing.md) and the [TypeScript client](../../packages/stow-s3/README.md) |
| An agent's working directory and checkpoints | [Workspace guide](portable-workspace-usage.md) |
| Small-file offline editing with undo and redo | [Browser file history](browser-file-history.md) |
| Several files, retained revisions or larger assets | [Browser project storage](browser-project-storage.md) |
| Bounded worker requests and streaming object payloads | [Browser worker runtime](browser-worker-runtime.md) |
| A local cache in front of a remote bucket | [Run-through guide](run-through.md) |

## Try the browser editor

```sh
make browser-editor
```

The [editor walkthrough](../../examples/browser-editor/README.md) uses real WASM,
IndexedDB and a private local S3 fixture. It demonstrates offline reload, retained
edits, undo/redo and conditional remote sync.

## Guarantees to check

Local mode is the default. Enable native upstream writes explicitly.
Browser applications supply the transport and choose when to sync.
A conflict preserves local work; the application decides how to resolve it.
Budget storage for retained history. The browser can evict local data.

Read the [compatibility contract](../contracts/compat-contract.md) for the native S3 subset,
and the relevant browser guide for host and persistence limits.
