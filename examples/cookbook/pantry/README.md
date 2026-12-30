# Pantry: a local shopping list for Crowdsource Cookbook

Pantry stores UTF-8 Markdown recipes and prints a checklist for a meal. It takes
`- ` items under `## Ingredients` in recipe order, preserving quantities and
duplicates. It accepts the [Cookbook](../README.md) seed format. It has its own
local store; it cannot open a browser history or publish changes.

From the checkout root, with Blood 0.0.26 on PATH (or `BLOOD` set to its
absolute path), build into a fresh temporary directory:

```sh
work=$(mktemp -d)
bash examples/cookbook/pantry/check.sh "$work/pantry"
book() { "$work/pantry" "$work/store" "$@"; }
seed=examples/cookbook/seed
book init
book save cakes "$seed/buttermilk-pancakes.v1.md" absent breakfast-1
book save pasta "$seed/weeknight-tomato-pasta.md" absent dinner-1
book shop cakes pasta
```

`status` prints the current version ID, fingerprint and content ETag. Use the
fingerprint to read the edition you intend to replace. Stop on any error.

```sh
basis=$(book status cakes | cut -d ' ' -f 2)
book show cakes "$basis" > "$work/before.md" &&
  book save cakes "$seed/buttermilk-pancakes.md" "$basis" breakfast-2
book shop cakes
```

Use `absent` only for creation. A stale guard returns `SaveConflict`.
Keep the original file bytes, key, guard and a unique request ID **before**
saving. If the reply disappears, reopen the same directory and check:

```sh
book resolve cakes "$seed/buttermilk-pancakes.md" "$basis" breakfast-2
book status cakes
book show cakes
```

`resolve` makes a read-only request lookup. `committed VERSION` identifies
that operation, even after a newer edit. Only `show` supplies current bytes.
A changed request meaning yields `SaveRequestConflict`. Missing evidence is
`unknown`; a retained `SaveRequestNotCommitted` is a negative outcome. Stop
on uncertainty. Never resend a save to find out whether it worked. Keep any
input files you need: a receipt cannot restore a superseded recipe.

Use a dedicated, trusted directory and small regular input files. Each command
holds the cooperative directory lock from before open through its last use.
Pantry projects 65,536 stored body bytes and 32 objects under that lock before
a new PUT. `QuotaExceeded` refuses it. This budget excludes input buffering,
journal space and receipts. The core separately bounds keyed receipts by
count (1,024) and encoded size; `SaveRequestFull` stops new keyed writes.
The CLI provides no user authentication, background sync or remote access.

For the disposable acceptance run, use `bash examples/cookbook/pantry/check.sh`
with Python 3. It stages only the local core and this example, runs check,
lint and core tests, and builds both the ordinary CLI and a private copy
that pauses after PUT for a process-loss test. The normal build contains
no pause. The temporary directory from the manual example is yours to
remove after saving any recipes you want to keep.
