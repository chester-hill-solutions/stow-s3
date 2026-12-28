# Browser file history and explicit sync

`BrowserFileHistory` retains file stages, supports undo/redo, and syncs to remote object storage.
It uses `BrowserEmbeddedStow` for WASM storage and durable commits.
A stage is a saved version of one file.
Your application supplies networking and credentials.
The browser API does not run an HTTP S3 server.

**Version scope:** The limits below apply to the SDK built from this checkout.
Check your SDK version before relying on them. The published 0.4.4 package
predates these changes, and the [RC5 native download](../releases/v0.5.0-rc.5.md)
does not update your JavaScript client.

## Opening and editing

Start with an open browser store and a host-configured AWS SDK `S3Client`:

```ts
import { BrowserFileHistory } from "@chester-hill-solutions/stow-s3/browser";
import { S3ObjectSyncRemote } from "@chester-hill-solutions/stow-s3/browser-s3";

const files = await BrowserFileHistory.open(store, {
  remoteBucket: "my-files",
  remote: new S3ObjectSyncRemote(s3Client),
  maxVersions: 50,
});

const original = await files.read("notes.md");
await files.save("notes.md", new TextEncoder().encode("Edited offline"), {
  label: "Before formatting",
  contentType: "text/markdown",
});
const previous = await files.undo("notes.md");
const next = await files.redo("notes.md");
const status = await files.sync("notes.md");
// status.pending is false only after the selected version is confirmed remotely.
```

When a history record exists, `read()` reads the selected local revision.
If the record is absent, even after earlier edits, `read()` tries to fetch
the remote object and start a new history with its bytes and ETag.
If you expected local history, preserve the store and your draft before
calling `read()`.
`save()` makes no network request. A new offline file expects the remote key to be absent.
Sync reports a conflict if that key already exists.

`read`, `save`, `undo`, `redo` and `adoptRemote` return `{ data, version, status }`.
`status` and `sync` return `FileHistoryStatus`, which includes:

- retained versions and the selected version ID;
- pending sync state and undo/redo availability;
- the confirmed remote ETag;
- whether an uncertain write needs reconciliation.

## Pacing saves

Wait for the save promise before marking that edit as saved. If the editor
has changed again, keep the newer draft marked as unsaved. Use the edit
sequence or request identity to match a completion. The user may have
typed the same text twice with a different edit in between. Disable Undo,
Redo, Sync and remote adoption while a draft is unsaved. Keep editing
disabled until the first read finishes.

`save()` and `saveReceipt()` share **64 MiB and 256 saves** in progress or
waiting across all histories and buckets on the same `BrowserEmbeddedStow`
object. The SDK counts the visible input bytes each time, even if two saves
use the same view. An empty save still needs one slot. A full queue rejects
with `EmbeddedStowError` code `backpressure` before copying the input.
Wait for outstanding work to settle before trying again. A single file over
64 MiB cannot fit this queue; consider a [streamed project put](browser-project-storage.md#sizing-a-commit).

Both methods copy admitted bytes and options at submission. Use
`saveReceipt()` when you already have the draft and need only the version
and status. It skips reading the committed file back:

```ts
const draftBytes = new TextEncoder().encode("Second draft");
const { version, status: saved } = await files.saveReceipt("notes.md", draftBytes);
```

`maxVersions` controls committed history. The underlying browser store and
IndexedDB adapter also check their own pending write limits. Their
`quota_exceeded` can mean pending work, a batch too large to fit, or a
storage quota. Allow room for both the stage and its state record.

For autosave, wait for the active save before encoding the next draft.
If only the latest draft matters, replace the pending draft as the user
types. If every edit must be retained for undo, bound the number of
pending drafts and their encoded bytes. When the queue fills, pause
editing at the end of composition or provide another bounded way to
preserve edits. Making a field read-only mid-composition can save part
of a word. Your application controls that pause.

## Retained stages

`maxVersions` defaults to 50 and must be at least 2.
A save after undo removes the redo branch. Stages beyond the retention limit are released.
Labels do not prevent removal. Undo/redo persists the selected stage and marks it pending
if it differs from the last confirmed remote stage.

## Commit and recovery contract

`BrowserEmbeddedStow.writeBatch()` commits the stage bytes, cursor, retention changes and state record in one transaction.
If quota or persistence prevents a commit, the store tries to restore its
last committed snapshot. If restoration fails, stop using that instance
and reopen the store.

Keep the draft when a save fails. A save resolves only after commit, but
`save()` can fail while reading back a version it already committed.
If the outcome is unclear, check the selected version and retained history
before submitting the draft again. Repeating a committed save creates a
new version and may displace an undo point.

A malformed record fails to load. If a record refers to missing revision
bytes, reading that revision fails. Neither error triggers a remote fetch.

Before uploading, sync persists the selected revision, remote condition and a random receipt.
It uses `If-Match` for existing files or `If-None-Match: *` for new files.
S3 writes include the receipt in reserved `stow-save-id` metadata.
After remote success, a separate local commit records the acknowledgement.

A lost remote reply or failed local acknowledgement leaves an uncertain attempt.
The next sync compares the remote receipt, bytes, content type and application metadata with that attempt.
If they match, it acknowledges the write without another upload.
Otherwise, it retries the original conditional write.
Unknown failures retain the attempt. A definitive precondition failure reports a conflict.

An attempted revision remains protected if retention removes it from ordinary history.
Sync resolves that attempt before uploading a later stage.
Sync skips intermediate stages that have not been attempted.

A `FileHistoryError` with code `conflict` preserves local stages.
Before calling `adoptRemote()`, export any redo versions and older edits
you need. Adoption appends the remote bytes after the selected version
as a confirmed stage. It drops the redo branch and can evict older versions
to meet the retention limit.
Undo can then select a retained local edit. Its next sync uses the newly observed remote ETag.
Resolve an uncertain attempt with `sync()` before adoption.
Remote deletions cannot currently be adopted; retain or export local data.

Instances sharing a store and history bucket serialize local edits.
Sync calls run in a separate queue. A local edit can finish during an
upload and remain pending. Await both editing and sync operations before
closing the store and WASM host through their own APIs.
Do not edit the dedicated history bucket outside this API.
Keep the namespace's remote endpoint and account configuration stable.

## Host integration

The core browser entry point has no AWS SDK dependency.
Implement `ObjectSyncRemote` for your proxy, or use `S3ObjectSyncRemote` with a configured `S3Client`.
Your application controls credentials, endpoint, expiration, timeouts and authorization.
The provider must enforce conditional PUT atomically.
A HEAD request followed by an unconditional PUT is insufficient.

For direct S3 access, configure CORS for GET/PUT and all SDK request headers.
Include conditional headers and receipt metadata.
Expose `ETag`, `x-amz-meta-stow-save-id` and the application metadata headers used for recovery.
Use scoped credentials. The demo keeps fixture credentials behind a local same-origin proxy.

The transport reserves `stow-save-id`, regardless of letter case.
A 403 is an access failure, not a missing object.
A 409 retains the uncertain attempt, rather than reporting a definitive conflict.

## Limits of this first slice

- Each stage retains the full file. The bridge buffers and replays the complete namespace in memory.
  Use this profile for small files. For shared assets and streams, use [project storage](browser-project-storage.md).
- History and receipts count toward byte/object quotas. Reserve space for stages, state records and one protected attempt per file.
  `maxVersions` limits stages per file, not the number of files.
- Sync uploads the current file. It does not provide background uploads, deletion sync, bucket mirroring,
  remote change feeds, automatic merge, cross-device history or atomic multi-file undo.
- Browser storage can be evicted. Applications must handle storage errors and provide export or backup as needed.

<!-- repo-only:start -->
Unit tests cover commit, retention, sync recovery and S3 request signing.
Chromium CI tests use real WASM, IndexedDB and Web Locks.
The large project workload and live Railway tests run separately.

## Repeatable browser and Railway tests

Build the source artifacts and run the local browser suite:

```sh
make build build-wasm
cd packages/stow-s3
npm ci --omit=optional
npx playwright install chromium
npm run test:browser
```

The tests use real Blood WASM, IndexedDB, transactions and Web Locks. They exercise
offline app reload, retained undo/redo, transaction aborts, quota rollback,
competing tabs, lost remote responses, failed acknowledgements, and conflicting
writers. The local suite uses a private native S3 fixture; the direct-provider
CORS case runs only in the live profile.

Run the live profile only with authorization for a dedicated disposable
bucket and exclusive control of its CORS configuration. Save the full
rule set first. Check the effective endpoint, account and bucket before
starting: `STOW_BROWSER_REMOTE_CONFIG` supplies credentials and the target
in place of the Railway CLI lookup, even if you pass project or bucket IDs.
The runner can change CORS before it prints the bucket name.

For CLI lookup, authenticate the Railway CLI and verify the default
`stow-conformance` bucket in `stow-conformance-scratch` or select
`--project`, `--environment` and `--bucket` IDs. Prepare the build artifacts
first, then run `bun run test:browser:railway` from the package directory.

The runner writes a temporary mode-0600 credentials file for the host.
The browser receives scoped 60-second presigned requests. The fresh
`stow-browser-tests/<UUID>/` prefix limits object cleanup only. Adding
the rule for `http://127.0.0.1:4180` replaces the bucket-wide CORS
configuration. Cleanup reads the current rules and may replace or delete
the configuration. Concurrent changes can be lost. Readback checks only
that the run's rule ID is absent.

Check the process exit and the run-specific receipt in
`.cache/browser-live-receipts/`. Even a `passed` test can have cleanup
errors. Require exit zero and `cleaned`, `corsRestored` and
`credentialsRemoved` all true. Compare the full rules with your saved
copy, verify the prefix is empty and confirm the temporary credentials
file is gone. After failure or interruption, reconcile all three even
if no receipt exists. The runner attempts to remove its temporary copy;
you remain responsible for any input credentials file.

Browser reports go to `.cache/browser-test-results/`. A filtered success
is a `partial-pass`. The live receipt covers the selected Chromium tests;
it does not certify the optional large workload or other browsers.

The normal CI workflow runs Chromium against a private fixture. The manual
`browser-live.yml` workflow targets a dedicated `railway-browser` GitHub Actions
environment, using encrypted `STOW_LIVE_ENDPOINT`, `STOW_LIVE_ACCESS_KEY_ID` and
`STOW_LIVE_SECRET_ACCESS_KEY` secrets, plus `STOW_LIVE_BUCKET` and optional
`STOW_LIVE_REGION` variables. The environment is configured with encrypted
Railway testing-bucket credentials and permits deployments only from `main`.
The manual workflow is available from `main`.
See the [recorded Railway run](https://github.com/chester-hill-solutions/stow-s3/blob/e549d047b3b5aa220563a486deb4e7aa8caa4a19/docs/assessment-evidence/2026-10-12/railway-browser.json) for local test results.
<!-- repo-only:end -->
