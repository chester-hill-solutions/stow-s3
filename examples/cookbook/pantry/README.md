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

## Shop specific editions offline

`shop KEY...` follows the current recipes. To keep an ordered selection
across restarts, record each `committed VERSION` from `save` or an explicit
`resolve`. Keep the original inputs independently of the Store until you
have verified the plan. Use the exact files you intended to save. A
fingerprint guards an edit; a version identifies the edition to shop.

From the repository root, start a fresh book and prepare dinner:

```sh
set -eu
umask 077
work=$(mktemp -d)
bash examples/cookbook/pantry/check.sh "$work/pantry"
book() { "$work/pantry" "$work/store" "$@"; }
seed=examples/cookbook/seed
book init
pasta=$(book save pasta "$seed/weeknight-tomato-pasta.v1.md" absent pasta-1)
cookies=$(book save cookies "$seed/chocolate-chip-cookies.md" absent cookies-1)
book plan pasta "${pasta#committed }" "$seed/weeknight-tomato-pasta.v1.md" \
  cookies "${cookies#committed }" "$seed/chocolate-chip-cookies.md" >"$work/first.json"
book ready "$(cat "$work/first.json")"
```

To edit, check that the guard is for the selected version. Record the
request and basis before saving. This example discards the reply on purpose.
Use `resolve` once with the original meaning; stop if it fails. Never
repeat `save` to discover the result.

```sh
status=$(book status pasta)
test "${status%% *}" = "${pasta#committed }"
basis=${status#* }
basis=${basis%% *}
book show pasta "$basis" >"$work/before.md"
printf '%s\n' "$basis" >"$work/pasta-2.basis"
book save pasta "$seed/weeknight-tomato-pasta.md" "$basis" pasta-2 >/dev/null
edited=$(book resolve pasta "$seed/weeknight-tomato-pasta.md" "$(cat "$work/pasta-2.basis")" pasta-2)
book plan pasta "${edited#committed }" "$seed/weeknight-tomato-pasta.md" \
  cookies "${cookies#committed }" "$seed/chocolate-chip-cookies.md" >"$work/dinner.json"
```

The old plan is now stale. For shopping you need only the executable,
the same book and the new plan. Each invocation reopens the Store.

```sh
meal=$(cat "$work/dinner.json")
book ready "$meal"
book shop-plan "$meal" >"$work/list.tmp" && mv "$work/list.tmp" "$work/list.txt"
cat "$work/list.txt"
```

### Plan custody and limits

- `plan KEY VERSION FILE [KEY VERSION FILE ...]` reads bounded regular
  files, computes lengths and SHA-256 from those inputs and checks the
  exact editions with `Store.offline_readiness`. It prints a compact JSON
  array in your order. Each entry contains `key`, `version`, `size` and
  `sha256` (standard padded base64). No recipe paths or bodies are saved
  in the plan. The expected bucket is `recipes`, type `text/markdown`,
  with no user metadata or stored checksum header.
- Keep that JSON outside the Store in caller-controlled private storage.
  Preserve the exact serialization and order. Pass it as one quoted
  argument without the final newline. Arguments may be visible locally.
  Pantry trusts the caller's choice: it does not sign plans or detect an
  attacker replacing a plan with another valid selection. Do not rebuild
  expectations from `show`, current Store metadata or an unchecked `status`.
- Choose 1–32 distinct keys, at most 65,536 recipe bytes in total and
  65,536 bytes of compact JSON. Use a dedicated trusted directory. `ready`
  prints `ready` only if every edition verifies now. `shop-plan` checks
  again and reads each exact edition under the same cooperative lock.
  It buffers the whole checklist, retaining order and duplicates.
- Invalid plans, missing or damaged data, contention and any replacement
  (even identical bytes) fail without a checklist. A committed receipt
  alone cannot restore an old edition. Keep source backups if needed.
  An interrupted output stream may contain a prefix: accept output only
  after exit zero, as with the temporary list above.

The [executable reproduction](meal_check.py) compares the original and
edited dinners against literal ingredient lists, forces a lost save reply
and removes the input copies before shopping. Run it separately with
`python3 -B examples/cookbook/pantry/meal_check.py "$work/pantry"`.

For the disposable acceptance run, use `bash examples/cookbook/pantry/check.sh`
with Python 3. It stages only the local core and this example, runs check,
lint and core tests, and builds both the ordinary CLI and a private copy
that pauses after PUT for a process-loss test. The normal build contains
no pause. The temporary directory from the manual example is yours to
remove after saving any recipes you want to keep.
