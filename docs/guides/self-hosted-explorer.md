# Self-hosted Stow Explorer

Use this optional service to give people accounts for specific working
folders in one registered workspace. It runs as a separate Bun process on
the storage host. The local `stow-s3 ui` link still opens an entire registry
or a bucket. Keep that link private and never proxy the local viewer.

## What each role can do

| Role | Access |
| --- | --- |
| Administrator | Browse the workspace, choose folders, invite readers or editors, change roles and revoke grants. The administrator cannot edit through the hosted UI. |
| Reader | List assigned folders and their descendants, preview files and download current contents up to 64 KiB per file. |
| Editor | Reader access plus guarded changes to existing small text files in that folder, when editing is enabled on the host. |

Each invitation grants one existing subdirectory. Grant multiple folders by
inviting the same account to each. Access is additive: an editor grant on
`reports` still allows editing `reports/team` if a separate reader grant
covers that subfolder. To limit editing to one team, grant the parent as
reader and just that team as editor. The whole workspace cannot be invited.

Grants follow directory paths. Revoke grants and cancel pending invitations
before reusing a path for another customer. Stow's private-file exclusions
still apply. Checkpoint browsing, comparisons, S3, MCP administration, shell
access, file creation and deletion are outside this service. These roles
apply only to this HTTP service. Restrict OS access and other listeners
separately.

## Build

From a Stow checkout with the [Explorer build dependencies](../../extensions/stow/README.md#rebuilding-explorer),
including a sibling `chester-hill-solutions` checkout with its Bun dependencies
installed:

```sh
make build
(cd extensions/stow && bun run build:host)
```

Run `bin/stow-host.mjs` with Bun (tested on 1.4.4) beside the matching
`bin/stow-s3` for your operating system. The build bundles the service and
browser assets. The host needs neither the CHS checkout nor a remote database.

## Configure one host

1. Choose a dedicated service account and an existing workspace. Use the
   `registry_dir` and `workspace_id` from the [preparation result](../contracts/task-manifest.md#preparation-result-and-teams).
   Confirm the working directory contains only data intended for this
   service. Prefer a workspace without automatic expiry. A hosted login
   does not hold a permanent native lease or suspend collection.
2. Choose a dedicated HTTPS origin. Route it to `127.0.0.1:7421` on the same
   machine through a TLS reverse proxy. Preserve the public `Host` and
   browser `Origin`. Disable response caching and request-body logging.
   Keep this origin separate from other applications. A minimal Caddy
   configuration, if you use Caddy:

   ```caddyfile
   files.example.org {
       reverse_proxy 127.0.0.1:7421
   }
   ```

3. Set these variables for initialization and each start. Substitute the
   actual origin and a private persistent directory **outside** the registry
   and all served workspaces. The service checks mode `0700` on that directory.
   The example uses `jq` to read the saved preparation result.

   ```sh
   export STOW_ORIGIN=https://files.example.org
   export STOW_REGISTRY="$(jq -er .registry_dir task-ready.json)"
   export STOW_WORKSPACE="$(jq -er .workspace_id task-ready.json)"
   export STOW_STATE="$HOME/.local/state/stow-host"
   ```

   For a local trial, choose `STOW_ORIGIN=http://127.0.0.1:7421` before
   initialization. Only loopback supports HTTP. Set `STOW_PORT` to change
   the listening port. Use a new state directory for a different origin,
   registry, workspace ID or workspace root. The SQLite database records
   this binding to keep grants from following a configuration change.

4. Create the single administrator once. In Bash, enter a new password
   (12–100 characters) without writing it into the command line:

   ```bash
   read -rs -p 'Administrator password: ' secret
   printf '\n'
   printf '%s\n' "$secret" | bun bin/stow-host.mjs --init owner@example.org
   unset secret
   ```

5. Start the service in the foreground or under your process supervisor:

   ```sh
   bun bin/stow-host.mjs
   ```

   Use one instance per database. Visit the configured origin and sign in.
   Restarting preserves accounts, grants, pending invitations and unexpired
   sessions. Protect the state directory and back it up with the service
   stopped. Restoring an older copy can restore previously revoked access.
   There is no password-reset or second-administrator flow in this version.

## Invite and manage a person

1. Open a folder and choose **Share folder**, or choose **Manage access**
   and enter a path such as `reports/team` relative to the workspace root.
2. Enter the recipient's email, select a role and choose **Create invitation**.
3. Choose **Open email draft** and send it with your email client, or
   **Copy invitation** and deliver the link privately to the named recipient.
   The service does not send email on its own. First enrollment trusts your
   delivery channel: anyone with the link and email address can claim a new
   account. There is no separate mailbox verification. Never publish the link.
4. The recipient opens the link within 24 hours and enters the invited email.
   They choose a password for a new account or enter their existing password
   to add a folder. After acceptance they can sign in at the plain origin.
   The link works once. Creating another for the same email and folder
   replaces the pending link. **Cancel invitation** stops a pending grant.
5. Choose **Refresh access** to see accepted members. Change a role in
   **Members** or choose **Remove access** and confirm. Every new file
   request checks the current grant. Removing a grant signs the person out
   on all devices. Other grants remain available after signing in again.
   Revocation cannot retract previously delivered bytes or screenshots.

Sessions expire after eight hours. Use **Sign out** on shared devices. The
service limits login attempts to 20 per minute across the instance and
serializes requests. It targets small installations. Apply appropriate
traffic limits at the proxy before exposing it publicly.

## Enable editing deliberately

The default host accepts reader invitations only. To permit editor grants,
stop other writers to the workspace, including CLI, agent, S3 and filesystem
writers. Keep them stopped while running:

```sh
STOW_COORDINATION=host_quiesced bun bin/stow-host.mjs
```

**Edit text** takes a fresh observation. **Save changes** checks that basis
through Stow's managed save tools. The editor supports UTF-8 text up to
64 KiB and may normalize line endings. Copy the draft before reopening
after a conflict. If a reply is lost, keep the request key, path and draft
and choose **Resolve save**. If resolution fails, stop and follow the
[managed save recovery guide](workspace-file-saves.md#resolve-an-interrupted-reply).
The browser does not persist drafts. Committed edits update working files;
capture checkpoints separately. Restart without the variable to disable
editing for all grants.

The host keeps one native editor open for a single granted folder while
drafts are active. Up to 16 drafts can share that editor. Each draft belongs
to the login session, path and request key that opened it. If two people
edit the same version, the first successful save changes the file and the
other person must reopen it to compare their changes.

Finish drafts in one folder before editing another. The editor closes when
the last draft is released or after at most five minutes. Opening another
draft does not extend that deadline. Losing the editor connection invalidates
its draft tokens. Copy any unsaved text before reconnecting and resolve any
save whose reply was lost before submitting another edit.

## Implementation and acceptance

The service uses CHS `auth` roles, capabilities and token helpers,
`auth-d1` invitation and membership logic with Drizzle and local Bun SQLite,
`validation`, `security-headers` and the shared Explorer UI. Each folder is
a separate CHS membership scope. The service passes that grant's path to
native `--read-root` and, for an authorized edit, `--write-root`.
Passwords use Bun's Argon2id implementation. Invitation and session secrets
are stored as digests. Browser sessions use HttpOnly, SameSite=Strict
cookies with Secure on HTTPS.

Run `bun run test:host` in `extensions/stow` after building the native
binary. It rebuilds the host and uses synthetic accounts, temporary
workspaces and Chrome (set `CHROME_BIN` if needed). Coverage includes
invitation expiry, cancellation and replacement, role changes, separate
folders, stale writes, restart and revocation. The tests use loopback;
public TLS, email delivery and provider infrastructure require separate
qualification.
