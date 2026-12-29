# Stow MCP browser and plugin

Stow’s Blood MCP server includes a read-only bucket browser.
It uses [MCP Apps](https://github.com/modelcontextprotocol/ext-apps)
and [OpenAI MCP Extensions](https://github.com/openai/mcp-extensions).

It lists 50 objects per page and previews at most 64 KiB per object, or the configured lower limit.
Select objects to attach up to ten resource references to composer context.
References resolve current bytes, not historical versions.

The same bundle also contains an opt-in workspace view. For an existing registered
workspace, start the native server with `--workspace-files --browser`, its
`--registry-dir` and `--workspace-id`, and optional repeated `--read-root` relative
directories. Call `stow_workspace_browser` in a compatible App host. The view
navigates directory resource pages and reads current file bytes; composer
attachment requires host support. The [workspace resource guide](../../docs/guides/workspace-resources.md)
documents setup, bounds and qualification. Use `--resources-only` without
`--browser` when the caller needs resources alone.

## Stow Explorer

For accounts and folder invitations, see the
[self-hosted Explorer guide](../../docs/guides/self-hosted-explorer.md).
The instructions below cover the private, read-only viewer.

Explorer runs in your local browser. Build this checkout with `make build`,
then start one of these profiles from the repository root:

```sh
# Browse the default registry, or pass --registry-dir /path/to/registry.
./bin/stow-s3 ui

# Browse one existing bucket in a stopped native object store.
./bin/stow-s3 ui --object-dir /path/to/store --bucket objects
```

Open the private link printed in the terminal. The server listens on
`127.0.0.1:7420`; `--port 0` selects an available port. Keep the link private:
it grants access to the selected registry or bucket. The page removes the
token from the address bar and keeps it in tab session storage. Use Ctrl+C
to stop the server and invalidate the link. No hosted service, external
assets, upstream credentials or Node runtime are required.

- **Workspace profile:** the selected registry is the trust boundary. Use a
  registry you control. For a team, point `--registry-dir` directly at its
  `teams/TEAM` directory. Select a workspace for working files, or a saved
  checkpoint for immutable files. Compare two checkpoints to see added,
  deleted and changed entries, with side-by-side text previews for files.
  Comparisons include portable object and bucket changes. History scans up to
  1,000 checkpoint manifests per registry and marks incomplete results.
  Open a saved text file and choose **Compare working file** to check
  the same path against current contents. **Copy checkpoint ID** preserves
  the full identity. **Before cleanup** explains the workspace's ownership,
  expiry, directory status and the consequences for retained checkpoints.
- **Bucket profile:** stop other processes using the store first. Explorer
  takes the store lock until shutdown. Search by key prefix. This profile
  uses the native object store format, separate from a workspace directory
  and the standalone S3 service's filesystem format.
- **Read limits:** file and object previews are limited to 64 KiB. Folder
  filters and sorting apply to the current page. Working files can change
  between listing and preview. Refresh reconnects to the working view.
  Copied working references follow the current bytes; checkpoint references
  identify a saved file. A reference itself grants no access.
  For saved files over 64 KiB through 4 MiB, **Download saved file**
  follows verified ranges and checks the final digest before download.
- **Read-only:** Explorer exposes no edit, capture, restore or delete action.
  Readers still use Stow's locks and temporary directory observations. See
  [working files](../../docs/guides/workspace-resources.md) and
  [checkpoint reads](../../docs/guides/checkpoint-resources.md) for scope
  and limits.

<!-- repo-only:start -->
### Rebuilding Explorer

The committed `blood/app/explorer_asset.blood` includes the compressed page,
its script integrity hash and dependency notices. Native builds use it directly.
Rebuilding the page uses this extension's existing esbuild, React, Tailwind
and Playwright dependencies, plus a sibling `chester-hill-solutions` checkout
beside `stow` (CHS source baseline `84255c49d2a1465b4cc8161628035a5e75f0230a`).
The paths in `explorer/tsconfig.json` resolve CHS sort, datetime, search-params,
encoding and datetime's validation import at build time. Only the browser
codecs are needed from encoding. The UI shares the workspace Button and
Breadcrumb, and vendors CHS UI Kit 0.9.2 Input, NativeSelect and Table in
`explorer/ui` alongside Dialog and Textarea for the hosted editor. Imports
share `cn`, Button and the i18n provider. The same MIT notice
covers these components. Branding comes from `site/assets`.

From `extensions/stow` with the build dependencies installed:

```sh
bun run tsc -p explorer/tsconfig.json
node build.mjs --explorer
node build.mjs --explorer --check
node build.mjs --check
make -C ../.. build
node --test explorer/test.mjs
```

Set `CHROME_BIN` if Chrome is outside the standard search paths. The test
uses a temporary registry, two real checkpoints and an isolated object store.
Run `bun run uat` for all [Explorer acceptance profiles](explorer/UAT.md)
or select a subset, for example `bun run uat history keyboard`.
<!-- repo-only:end -->

## Run the native server

Build this checkout with `make build`. Supply an existing native Stow object-store
directory and its exact bucket; this profile does not adopt arbitrary workspace
files. The process owns that store while connected, so close other Stow processes
using the same directory first.

```sh
/absolute/path/to/stow-s3 mcp \
  --object-dir /absolute/path/to/owned-stow-objects \
  --bucket objects --browser --read-only
```

The Blood executable includes the self-contained UI. Running the server requires no
Node process, hosted service, OpenAI API key, or provider credentials. The browser
never writes objects. The `--read-only` profile also refuses the existing save tool
and bucket creation. Deliberate writable configurations can use the existing
[guarded-save workflow](../../docs/guides/portable-workspace-usage.md#native-object-mcp);
the browser remains read-only in such a configuration.

## Codex and local ChatGPT Work

For Codex CLI, register the built executable with explicit scope:

```sh
codex mcp add stow -- /absolute/path/to/stow-s3 mcp \
  --object-dir /absolute/path/to/owned-stow-objects \
  --bucket objects --browser --read-only
```

Ordinary MCP clients can call `stow_browser` and read its returned resources.
Compatible MCP App hosts render the UI. OpenAI extension hosts can expose the
global and thread entrypoints. Composer mention search is a desktop extension
feature; support depends on the host. The UI disables attachment controls when
the host does not advertise model-context updates. Selecting an object reference
does not submit a message.

The `plugin/` directory uses the portable
[Agent Plugins format](https://developers.openai.com/plugins/build/plugins).
Its checked-in `mcp.json` is a template with absolute-path placeholders. Configure
a new copy before installing it from a supported local/repo plugin source:

```sh
node extensions/stow/configure-plugin.mjs \
  /absolute/path/to/stow-s3 /absolute/path/to/owned-stow-objects \
  objects /absolute/path/to/new-stow-plugin
```

This copies the manifest, scoped skill, and a read-only stdio server configuration.
It refuses an existing output directory and does not edit host MCP settings or
register a public plugin. Alternatively, edit a copy of `plugin/mcp.json` manually.
Remote classic ChatGPT integrations require a separately authorized transport
and server registration; this package does not deploy one.

<!-- repo-only:start -->
## Build and verify the UI

Use Node to build the UI or run the configuration helper.
Dependencies are pinned in the lockfile.
The Node build compresses the UI and embeds the same gzip bytes in the Blood
asset. Verification compares the decompressed HTML and checks both copies.
The MCP resource serves HTML without external assets.
The HTML and plugin include dependency license texts.

```sh
npm ci --ignore-scripts --prefix extensions/stow
npm run check --prefix extensions/stow
npm test --prefix extensions/stow
npm run build --prefix extensions/stow
node extensions/stow/build.mjs --check
```

Go integration tests cover opt-in registration, metadata, pagination, exact bucket
scope, Unicode keys, preview bounds and absence of save observations. UI host
fixtures cover initial-result handling, plain-text rendering, prefix/cursor
paging, explicit attachments, composer removals, unsupported capabilities and
late preview responses. They do not establish live ChatGPT host compatibility.

## Workspace view source

The opt-in workspace view vendors Button, Breadcrumb, Checkbox, `cn`, and the
small i18n provider from `@chester-hill-solutions/ui-kit` 0.9.1 (MIT). Sources
are under `src/workspace/ui/` and `src/workspace/lib/`; their provenance and
license are retained in `src/workspace/CHS_UI_KIT_LICENSE.txt`. Relative imports
were adjusted for this local layout. Tailwind 4.3.3 compiles only theme tokens
and utilities from the vendored source. It does not include preflight or the
kit's global base stylesheet, so the legacy bucket view keeps its existing CSS
and vanilla controls. Workspace-specific theme variables and layout rules are
scoped to `#workspace-root`.
<!-- repo-only:end -->
