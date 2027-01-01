# Usage guides

Choose a workflow for the application you are building. The
[API reference](../api/README.md) documents individual methods and parameters.

## Start here

- [Getting started](getting-started.md): install Stow and choose an API.
- [Running a server](../running-and-probing.md): credentials, startup and probes.
- [v0.5.1 release](../releases/v0.5.1.md): stable native release, offline cache key protection and upgrade guidance.
- [Public npm packages](getting-started.md#install-the-typescript-client): npm installation and compatibility notes.

## Native storage

| Guide | Covers |
| --- | --- |
| [Portable workspaces](portable-workspace-usage.md) | Preparation, checkpoints, guarded saves and handoff |
| [Workspace resources](workspace-resources.md) | Scoped MCP file reads, directory pages and optional workspace browser |
| [Managed workspace file saves](workspace-file-saves.md) | Opt-in editing, retained save results, recovery and explicit checkpoint continuation |
| [Checkpoint resources](checkpoint-resources.md) | Selected saved-file views, bounded verified ranges and attachment lifetime |
| [Filesystem store](filesystem-store.md) | Object records, data directories, ownership and locks |
| [Run-through cache](run-through.md) | Offline reads and explicit upstream selection |
| [Durable outbox](outbox.md) | Queued writes, retries and uncertain outcomes |

## Browser storage

| Guide | Covers |
| --- | --- |
| [File history](browser-file-history.md) | Local stages, undo/redo and explicit sync |
| [Project storage](browser-project-storage.md) | Atomic revisions and shared content |
| [Worker runtime](browser-worker-runtime.md) | Binary transport, streams and recovery |
| [IndexedDB persistence](browser-persistence.md) | Objects that survive page reloads |
| [Editor example](../../examples/browser-editor/README.md) | A runnable integration |

[All documentation](../README.md)
