# Agent task manifest

`stow-s3 workspace prepare` creates a directory, copies declared inputs, and returns a JSON launch descriptor.
Run the agent with the returned `working_directory` as its current directory.

```json
{
  "version": 1,
  "root": "../tasks/fix-parser",
  "working_directory": "repo",
  "inputs": [
    { "source": "./task-notes.md", "destination": "repo/TASK.md" },
    { "source": "./fixtures", "destination": "repo/testdata" }
  ],
  "max_bytes": 67108864,
  "max_objects": 10000,
  "max_checkpoint_bytes": 536870912,
  "max_checkpoints": 20,
  "max_workspaces": 100,
  "ttl_seconds": 604800,
  "registry_dir": "../stow-registry",
  "team": "platform",
  "include_sensitive_inputs": false,
  "sensitive_paths": "skip"
}
```

Save the manifest as `task.json` and prepare it:

```sh
stow-s3 workspace prepare --manifest task.json
```

The [workspace guide](../guides/portable-workspace-usage.md) covers S3 access, portable object checkpoints,
capture recovery, registry policy and MCP tools. Existing v1 file checkpoints remain supported.

## Paths and inputs

Use one JSON object with `version: 1`. The 0.5.1 Blood CLI checks the
whole manifest before creating a directory. It rejects unknown fields, duplicate
fields (including case variants), incorrect types and incomplete inputs.
The published RC5 binary can silently skip malformed inputs. On that binary,
check every staged file before handing the directory to an agent.

Relative `root`, `registry_dir` and source paths resolve from the manifest's directory.
The CLI returns absolute paths for `root` and `working_directory`. If you omit
`registry_dir`, subsequent commands can use the same user's default registry.
For CLI commands, use the manifest's registry base and team together. The returned `registry_dir` already includes the team. See [Preparation result and teams](#preparation-result-and-teams) before connecting a host.
Destinations and `working_directory` are relative to the new workspace. A regular
file requires a destination filename. A directory copies its contents beneath the
destination; omitting the destination or using `""`, `null` or `"."` copies them
into the workspace root. The Blood CLI also accepts an empty workspace: omit
`inputs` or use `[]`. For compatibility with 0.4.4, supply at least one input.

Omit `bucket` or use `""` for a generated name. An explicit bucket must pass the
same name checks as a resumed workspace. Invalid names are rejected before
creating the workspace or registry. The published RC5 CLI may accept an invalid
name and then fail on `resume`.

The root's parent must exist; the root itself must not exist.
Sources are copied without modification.

Use nonnegative integers for quotas and `ttl_seconds`. Zero disables idle expiry.
The largest accepted TTL is 9,223,372,036 seconds so readers can represent it in
signed nanoseconds. A v1 task cannot set `max_multipart_uploads`; the Blood CLI
rejects that field even when set to zero. New tasks use the default of 1,024
outstanding multipart uploads.

Preparation rejects duplicate file destinations, absolute destinations, parent traversal, `.stow` destinations,
symlinks and non-regular input files. Destination names must satisfy portable filesystem naming rules,
including restrictions on Windows device names and unsupported characters.

Preparation skips common credential paths such as `.env`, `.npmrc`, `.netrc`, SSH keys and cloud credentials by default,
and lists them in the result's `excluded_sensitive_paths`. Set `include_sensitive_inputs: true` to copy them, or
`sensitive_paths: "refuse"` to abort the prepare instead (the behaviour before this default was introduced).
This checks filenames, not file contents; it is not secret scanning.

## Git inputs

Stow 0.5.1 rejects a nonempty `repositories` list before creating the
workspace. Use the [file staging recipe](#from-a-github-url) and pass
the staged files as `inputs`. The earlier RC5 CLI could silently omit
repository entries.

### Legacy 0.4.4 checkouts

The 0.4.4 CLI and its Go API supported entries such as
`{"source":"./source-repo","destination":"repo","ref":"HEAD"}`.

Each repository needs an explicit `ref` resolving to a local commit.
Preparation creates a detached shallow checkout of that commit inside the workspace.
It does not modify the source repository or create a linked worktree.
The task copy has no source remote.

Uncommitted files, untracked files, older history, submodules and Git LFS payloads are not included.
Repository checkouts accept regular files only. Symbolic links are rejected.
Sensitive paths in the selected tree follow the same policy: skipped and reported by default, copied with
`include_sensitive_inputs: true`, refused with `sensitive_paths: "refuse"`. A skipped Git path is removed from the
checkout, so it is not left in the workspace.

### From a GitHub URL

Use a fresh clone to stage the tracked files without copying `.git`, remotes
or untracked files into the workspace. The agent receives files, not a Git
repository. Record the selected commit separately if you need its provenance.

In a fresh working directory, replace the GitHub URL and branch with your own:

```sh
set -eu
git clone --depth 1 --branch main https://github.com/your-org/your-repo.git source-repo
mkdir seed tasks
git -C source-repo checkout-index --all --prefix="$PWD/seed/"
```

Save this as `task.json` beside `source-repo` and `seed`:

```json
{
  "version": 1,
  "root": "./tasks/task-42",
  "working_directory": "repo",
  "inputs": [{ "source": "./seed", "destination": "repo" }],
  "registry_dir": "./stow-registry"
}
```

Prepare it, then run your agent in the returned `working_directory`:

```sh
stow-s3 workspace prepare --manifest "$PWD/task.json" > task-ready.json
jq -e '.working_directory, .registry_dir, .workspace_id' task-ready.json
```

For this manifest, that directory is `tasks/task-42/repo`. Your host chooses the
agent command and its process permissions. Replace `<workspace-id>` below with
the ID returned by preparation, and pause writers before checkpointing:

```sh
stow-s3 workspace checkpoint --id <workspace-id> --registry-dir ./stow-registry
```

### Workspace cleanup

Keep the workspace until you have [exported and inspected the archive](#transfer-archives),
imported it into a separate registry and restored it into a fresh directory.
Compare the required files with the paused source. If any step fails or a save is
unresolved, stop and keep the original, its journal and its checkpoints.

Only after verification and explicit approval, confirm the ID and registry.
This separate command deletes an owned workspace **and its retained checkpoints**:

```sh
stow-s3 workspace destroy --id <workspace-id> --registry-dir ./stow-registry
```

If you configured a TTL, collection can remove eligible expired
workspaces. Expiry alone does not delete them, and collection preserves active
or otherwise ineligible workspaces:

```sh
stow-s3 workspace collect --registry-dir ./stow-registry
```

The original `source-repo` clone remains available for the next task. Stow's
workspace cleanup does not remove it.

## Preparation result and teams

Preparation checks seeded bytes and file count, including shallow Git metadata, against workspace limits.
The result includes:

- workspace ID, bucket, root and working directory;
- `base_identity` on builds that report it;
- effective capabilities and authority;
- resolved commits when using a build with Git repository support;
- checkpoint limits and registry headroom.

Prepared tasks default to local `ReadWrite` authority, with no upstream access or S3 credentials.

`team` selects `<registry_dir>/teams/<team>`. Commands list, resume and collect within that partition.
Use up to 64 ASCII letters, digits, hyphens, underscores or periods. A name cannot start with a period.
It is a directory partition, not an authorization identity.
Without `team`, records use the registry root.
For a manifest under `/work` with `registry_dir: "./registry"` and `team: "platform"`,
`workspace list --registry-dir /work/registry --team platform` selects
`/work/registry/teams/platform`. The returned `registry_dir` already names that
partition. Pass it directly to MCP and Explorer. Adding `--team` again would
select a second nested partition. See [agent host setup](../guides/agent-hosts.md#workspace-mode).

Create and resume a same-machine handoff:

```sh
stow-s3 workspace handoff --id <workspace-id> --output handoff.json
stow-s3 workspace resume --handoff handoff.json
```

## Capture, compare and restore

Pause writers before capture. A live owner can keep its workspace claim during capture or handoff.
`resume` takes ownership; capture and handoff read the registered directory.

```sh
stow-s3 workspace checkpoint --id <id>
stow-s3 workspace diff --from <checkpoint-id> --to <checkpoint-id>
stow-s3 workspace restore --checkpoint-id <checkpoint-id> --root <new-root>
```

Capture scans before and after copying and rejects detected changes.
This does not provide a snapshot of an actively changing filesystem.
Capture excludes the workspace's `.stow` directory and all `.git` directories.
Use `--include-sensitive` to include files filtered by the sensitive-path policy.
For a portable checkpoint, choose a `working_directory` outside `.git` (including
case variants). A local workspace can use such a directory, but portable capture
cannot preserve it and will refuse the request.
Checkpoints are stored outside the workspace, on the same machine.
A handoff can include `--checkpoint-id` to name a checkpoint alongside the mutable workspace.

## Transfer archives

```sh
stow-s3 workspace export --checkpoint-id <id> --output checkpoint.tar.gz
stow-s3 workspace preview --archive checkpoint.tar.gz
stow-s3 workspace import --archive checkpoint.tar.gz
```

The gzip tar archive contains checkpoint files and manifest metadata, without credentials or registry state.
Export and import require `--include-sensitive` for sensitive-looking paths.
Preview validates paths, types, sizes, digests and trailer without extracting files.
It reports included and sensitive-looking paths for review.

Preview and import default to 1 GiB and 100,000 files.
Set `--max-bytes` and `--max-files` to change those limits.
Import validates in private staging before publication.
It rejects traversal, symlinks, special files, corruption and an existing checkpoint ID.
Integrity checks do not encrypt data or scan for secrets.

For a portable handoff, use `handoff --archive <path>`.
The document records archive SHA-256, size and file count.
Move it with the archive; relative archive paths resolve from the document's directory.
On the destination, `adopt --handoff <reference> --root <new-root>` verifies, imports and restores the checkpoint.
A digest mismatch fails before directory creation.

A version-1 handoff contains an ID and registry directory, without an archive.
`resume` accepts it for local use. `adopt` requires a portable archive.

## Deltas

`delta --from <base> --to <target> --output <path>` records changed paths and payloads.
`apply --delta <path> --base <checkpoint-id>` verifies the named base and creates a new checkpoint.
The base remains unchanged.

A base mismatch returns `ErrDeltaConflict`, without modifying the target.
Payload digests are verified before writing. Documents over `MaxDeltaBytes` fail at decode.
Delta bounds match archive bounds. Deltas between different workspaces are rejected.
Deltas do not merge independent edits.

## Retention limits

Destroying a workspace or successful TTL collection removes its checkpoint directories.
Adopted, locked and otherwise ineligible workspaces retain their checkpoints.

`max_checkpoint_bytes` and `max_checkpoints` limit retained payload bytes and checkpoint count per workspace.
Bytes count captured file sizes, without manifest or filesystem overhead.
Zero or omitted values mean unlimited.
Capture fails if either limit would be exceeded; older checkpoints are not automatically evicted.
These limits are separate from per-capture `--max-bytes` and `--max-files`.
The preparation result reports them in `capabilities.checkpoint_limits`.

`max_workspaces` limits registry record count, within the selected team partition.
It is checked before preparation creates anything.
Zero or omitted values mean unlimited. At capacity, use `workspace prune` for missing directories
or `workspace collect` for eligible expired workspaces.
Stow does not remove another workspace automatically to make room.

This manifest limit applies to one preparation request; it is not stored as registry policy.
Supply it on every request that needs the bound.
`capabilities.registry_bound` reports the limit, current count and remaining capacity.
For standing registry policy, see the [workspace guide](../guides/portable-workspace-usage.md#retention).
Retention limits exclude filesystem overhead and files written directly into the registry.

## Client wrappers and isolation

TypeScript exports workspace helpers from `@chester-hill-solutions/stow-s3/workspace`.
Python exports snake_case helpers from `stow_s3`.
Both wrap the native CLI and return its JSON results.

A workspace is a separate copy for task editing. It is not an OS sandbox.
An agent can access other paths and network resources permitted to its process.
Limits apply during preparation and Stow API operations; they do not prevent direct filesystem writes.
<!-- repo-only:start -->
See the [Agent Isolate proposal](../history/plans/agent-isolate-exploration.md) for a possible execution boundary.
<!-- repo-only:end -->
