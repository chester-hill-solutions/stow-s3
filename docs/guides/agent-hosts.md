# Agent host setup

First-run configuration for the hosts agents use. The zero-configuration path is
the **object mode** server: one directory, one bucket, no workspace registry.
Workspace mode is the second step, once a workspace exists.

Verify the binary before wiring any host:

```sh
stow-s3 --version
stow-s3 doctor
```

## Claude Code

The plugin delivers the guidance (when to use Stow, the three verbs, the ask).
It does not auto-start a server, because a server needs a directory and bucket
that the plugin cannot choose for you.

```sh
claude plugin marketplace add chester-hill-solutions/stow-s3
claude plugin install stow@chester-hill-solutions
```

Add an object-mode server:

```sh
claude mcp add stow -- stow-s3 mcp \
  --object-dir "$HOME/.stow-objects" --bucket stow --create-bucket
```

The five object tools appear (`stow_object_read_for_save`, `stow_object_save`,
`stow_object_resolve_save`, `stow_object_release_observation`,
`stow_object_capabilities`). First prompt to prove it:

> Save "hello" to the key demo.txt with stow_object_save, then read it back with
> stow_object_read_for_save and show me the bytes.

## Codex CLI

Add the server to `~/.codex/config.toml`:

```toml
[mcp_servers.stow]
command = "stow-s3"
args = ["mcp", "--object-dir", "/absolute/path/.stow-objects", "--bucket", "stow", "--create-bucket"]
```

Restart the session and run the same first prompt. Codex sees the tools under
the `stow` server name.

## OpenCode

Add the server to `opencode.json`:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "stow": {
      "type": "local",
      "command": ["stow-s3", "mcp", "--object-dir", "/absolute/path/.stow-objects", "--bucket", "stow", "--create-bucket"],
      "enabled": true
    }
  }
}
```

The experimental controller in the repository is a narrower profile; ordinary
OpenCode sessions use the MCP entry above.

## Node and Python

Both clients start and stop a private server for you, so there is no host
configuration at all:

- TypeScript: [`withStow`](../../packages/stow-s3/README.md) starts a loopback endpoint, waits
  for readiness, and cleans up with the callback.
- Python: [`with_session`](../../packages/stow-s3-py/README.md) is the same shape as a context
  manager.

## Workspace mode

Use a [task manifest](../contracts/task-manifest.md) with a new root and the
files the agent needs. From the manifest directory, save the launch result
outside the workspace. Pass an absolute manifest path so a host launched
elsewhere can reuse the paths. The commands below use `jq`:

```sh
stow-s3 workspace prepare --manifest "$PWD/task.json" > task-ready.json
WORKSPACE_ID=$(jq -er .workspace_id task-ready.json)
REGISTRY=$(jq -er .registry_dir task-ready.json)
WORKDIR=$(jq -er .working_directory task-ready.json)
stow-s3 workspace list --registry-dir "$REGISTRY"
```

Check the ID, required files and `excluded_sensitive_paths` before starting
the agent in `"$WORKDIR"`. For `working_directory: "repo"`, this is the
`repo` subdirectory of the workspace. The returned registry already includes
the team. If the ID is absent, check the original registry and team before
preparing another workspace. A base registry can contain unrelated tasks.

For a read-only host, configure this command with the resolved values:

```sh
stow-s3 mcp --registry-dir "$REGISTRY" --workspace-id "$WORKSPACE_ID" \
  --timeout 30s --workspace-files --resources-only --read-root repo
```

On a checkout with Explorer, run `stow-s3 ui --registry-dir "$REGISTRY"`
and match the same workspace ID. Explorer can see the whole selected
registry. Keep its private link out of host settings and chat.

For editing, pause external writers. Set read and write roots relative to
the workspace root, even when the agent starts in a subdirectory:

```sh
claude mcp add stow-workspace -- stow-s3 mcp \
  --registry-dir "$REGISTRY" --workspace-id "$WORKSPACE_ID" --timeout 30s \
  --workspace-files --workspace-edit --read-root repo --write-root repo \
  --coordination host_quiesced
```

After an interrupted write, [resolve the original request](workspace-file-saves.md#resolve-an-interrupted-reply)
before continuing. `workspace resume` opens the latest working tree.
`workspace restore` reconstructs a saved checkpoint in a fresh directory.

## Version scope

These notes target **Stow 0.5.1**, available on GitHub Releases and npm. Python remains source-only; the retired Go SDK is not included.
The optional `ui` command requires a build with Explorer; check `stow-s3 --help`.

## Limits to know before promising anything

- Workspace saves: 64 KiB by default, `--max-file-bytes` up to 1 MiB.
- Multipart full-object checksums: CRC32, CRC32C, CRC64NVME, SHA-1, SHA-256;
  composite is refused.
- Streaming SigV4 (`STREAMING-AWS4-HMAC-SHA256-PAYLOAD`) is not supported.
- The supported S3 surface and its divergences are in the
  [compatibility contract](../contracts/compat-contract.md).
