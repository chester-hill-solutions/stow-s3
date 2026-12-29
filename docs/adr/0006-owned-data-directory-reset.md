---
status: accepted
amended: 2026-12-28
decision_digest: 768c5c1a456d6bb2
---

# Reset requires a fresh data directory

This ADR records the ownership rule for the data-directory reset. It is
recorded alongside [ADR 0005](0005-live-write-requires-explicit-consent.md)
because it is the same class of defect: a destructive operation whose behavior
was broader than its name and documentation implied.

## Context

`Stow.start()` accepted `cleanSlate?: boolean`. Its implementation was:

```ts
if (options.cleanSlate) {
  await rm(dataDir, { recursive: true, force: true });
}
```

`dataDir` defaulted to `.stow`, but the option accepted any string the caller
supplied, and nothing checked what that string pointed at. So:

```ts
await Stow.start({ dataDir: homedir(), cleanSlate: true });
```

recursively deleted the developer's home directory. `dataDir: ".."` from a
project directory deleted the parent, and `dataDir: "."` deleted the working
tree. These are not contrived; `dataDir` is a required-looking string in
`StartOptions`, and passing a wrong value is the ordinary mistake a recursive
delete should be designed to survive. The behavior was also in the published
`dist/`, so it was reachable by any consumer of the package on 0.2.x.

The session API already got this right: `openStow` tracks whether it created the
directory and removes only in that case (`session.ts`), and its tests assert a
caller-supplied directory is left alone. The hazard was specific to the older
`Stow.start()` surface, which is why it survived alongside a correct
implementation of the same idea.

Nothing in the 0.2 documentation said a reset was restricted in any way. The
word "slate" implies a blank page, not a recursive delete of a path the caller
named.

## Decision

The TypeScript `resetOwnedData` option, deprecated `cleanSlate` alias and
direct `resetOwnedData()` helper in this checkout require an absent path.
They refuse existing stores, empty directories and links without deleting
anything. Choose a fresh path under a trusted parent. The check does not
reserve the name.

Older clients can recursively delete marked directories before the server
starts, even while another process holds the store lock. Upgrading only the
binary cannot protect those callers. Avoid reset flags with older clients.

A filesystem store can initialize a directory containing unrelated files.
`.stow-owner` records initialization. It establishes neither ownership of
individual files nor permission to remove the tree. Stopping a writer or
acquiring a lock cannot establish that permission either.

## Consequences

- The SDK checks the resolved path against the home and working directories
  and their ancestors. It uses `lstat` on the requested path so a dangling
  link is an existing entry. Only a missing path passes. Other failures
  raise `StowOwnershipError`.
- To retain a store, open it without either flag. For a new test, allocate
  a distinct path. Keep the old directory for independent recovery.
- Session cleanup still requires proof of creation, identity and shutdown.
  Managed reset remains restricted to synthetic tests.

## Considered Options

Trusting directory names, initialization markers or a free lock each
permits deletion of unrelated files. A directory-wide destructive operation
would need a separate ownership and recovery protocol.

## Amendments

- 2026-12-28: Replaced marker-based recursive deletion with a fresh-path
  check after reproducing data loss on active and stopped directories.
