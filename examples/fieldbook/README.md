# Fieldbook: caller-defined offline collections (M54)

Run from the repository root with Blood 0.0.26, the pinned packages already
fetched and Python 3. The first command runs the synthetic demonstration
and regression suite. The second builds the application at a new output path.

```sh
bash examples/fieldbook/check.sh
bash examples/fieldbook/check.sh --build ./book
```

The [demonstration](collection_check.py) reads the tracked pancakes, cookies
and pasta Markdown files from [Cookbook](../cookbook/seed/), plus bytes
0–255 under a fresh key with new metadata. Expected values come from local
inputs before serving them. Each call starts a new process. Only a separate
test build enables `fixture-fill` against the temporary loopback origin.
The normal collection commands work offline on an **already prepared**
[Fieldbook data/cache pair](../../docs/development/blood-offline-sync.md#m42--synchronize-from-an-embedded-blood-application).
They cannot populate it from a network or import local files. The suite
removes its temporary roots when it exits.

## Use a trusted catalog

Supply `ROOT`, `ENDPOINT` (literal `http://127.0.0.1:PORT`) and the original
`DEST` (lowercase route digest) from setup. Start with a dedicated empty
`ROOT/kept` directory, mode 0700, owned by the application. Use trusted
parent directories. Here is a complete single-item manifest for a prepared
map cache; substitute your own keys and independently trusted expectations.
Never generate expectations from the cache, retained inventory or response
being checked. Command-line arguments can be visible to other processes.

```sh
cache='{"count":1,"bytes":3,"items":[{"key":"map.bin","size":3,"content_type":"application/octet-stream","metadata":[{"key":"edition","value":"atlas-1"}],"sha256":"YL6YYXUPrL+th1glSi92wM/njVRFmjvBh9SbFAH82Og=","source":"cache"}]}'
kept=$(printf '%s' "$cache" | sed 's/"source":"cache"/"source":"retained"/')
book() { manifest=$1; shift; ./book --collection "$manifest" "$ROOT" "$ENDPOINT" "$DEST" "$@"; }
book "$cache" readiness
book "$cache" init
# Generate a fresh 32-character lowercase hex ID and record it before capture.
ID=$(python3 -c 'import secrets; print(secrets.token_hex(16))')
printf '%s\n' "$ID"
book "$cache" capture map.bin "$ID"
book "$kept" inspect
version=$(book "$kept" resolve map.bin "$ID") || exit 1
book "$kept" readiness
book "$kept" read map.bin "$version" >map.copy
# Only when deliberately discarding this exact copy:
book "$kept" release map.bin "$version"
```

- Use compact JSON in the field order shown (including metadata pairs),
  at most 16,384 bytes. Re-encoding must match exactly. No extra fields,
  repeats, whitespace outside strings or alternative escape spellings.
- `items`: 1–8 distinct case-sensitive keys, each 1–96 ASCII characters.
  Start with a letter or digit; continue with letters, digits, `.`, `_`
  or `-`. No `..`, slash, percent escapes or query syntax. Keys go into
  signed requests for bucket `bucket`, never filesystem paths.
- `size`: positive integer bytes; total selected size at most 4,096.
  `sha256`: standard padded base64 of the full 32-byte SHA-256 digest.
  `content_type`: lowercase type/subtype (limits 32/64), each starting
  with a letter or digit and allowing digits, letters and `.+-`.
- `metadata`: all user metadata, including `[]` for none. Up to eight
  pairs in strictly increasing name order. Names omit `x-amz-meta-`,
  start with a lowercase letter or digit, allow lowercase letters, digits
  and hyphens, exclude `x-amz-` prefixes and have length 1–32. Values
  start with an ASCII alphanumeric, allow alphanumerics and ` ._+-`,
  have no trailing space and have length 1–96. Values are case-sensitive.
- `count` (1–8) and `bytes` (1–4,096) bound **current private objects**
  and their logical body bytes. A larger catalog can include cache-only
  entries. Capture is one object per command. Store checks projected
  usage before saving; `Full` leaves prior copies and receipts alone.
  There is no batch transaction, reservation, disk-space guarantee or
  private eviction. Journal, receipts, metadata and staging cost extra.

## Interpret the result

`readiness` checks all items in order during one cooperative ownership
interval (data, cache, then kept if needed). Only exit 0 with `ready:true`
means every item verified. Exit 1 reports individual failures alongside
successes: `unobserved`, `local_override`, `unverified` or an HTTP status
such as `http_404` (ambiguous offline). Shared failures can leave all
items `unchecked`; invalid syntax can fail before any report. Treat any
nonzero exit or missing output as insufficient evidence. Readiness says
nothing about future availability, current origin contents or delivery.

`cache` uses a signed offline GET. `retained` verifies the private Store
directly. No fallback. `capture` requires `cache` on its target; `resolve`,
`read` and `release` require `retained`. `inspect` lists verified private
metadata irrespective of source. These private operations require positive
prior observations and no local overrides across the catalog. They refuse
ordinary outbox work, including pending deletes. The sole private bucket
binds the unordered expectations, budget, route and three directory identities.
Reordering or explicitly switching sources is allowed. Changing expectations,
copying directories or switching legacy profiles requires separate setup.
Cache-only readiness does not consult private state. Legacy two-slot commands
can refuse a larger cache; the explicit `pressure` fixture reduces it to one.

Capture returns a version. After lost output, inspect and resolve the
original key and ID; a receipt must still match a verified live generation.
Never infer failure from silence. After lost initialization or release output,
inspect before deciding what to do. `read` emits raw bytes without a newline.
Check exit status before using redirected output. `release` verifies the
inventory and exact version under the same private lock before deletion.
Identical replacement bytes have a new version. Cooperative locks cannot
protect against bypassing writers, directory substitution by an attacker,
or a crash mid-write. No collection action publishes, retries delivery or
modifies working edits.
