# Stow Code Standards

Stow records existing code-quality debt in checked-in baselines.
New violations fail CI. Remove baseline entries when their debt is removed.
Do not raise a baseline to make a regression pass.

Use the [native conformance gates](../conformance/CONFORMANCE.md) for shipping behavior.

## Commands

Run the complete gate:

```sh
make standards
```

Run individual checks:

```sh
make lint
make check-state-machines
make check-ts-quality
make check-type-escapes
make check-dry
make check-file-size
make check-version
make check-generated
```

From `packages/stow-s3`, use the package checks:

```sh
npm run lint
npm run check:lint-ratchet
npm run check:type-escapes
npm run check:dry
```

## Ratchet policy

| Baseline | Records |
| --- | --- |
| `scripts/baselines/state-machines.json` | Implicit lifecycle state identities |
| `scripts/baselines/lint-ratchet.json` | TypeScript warning counts |
| `scripts/baselines/type-escapes.json` | TypeScript type escapes |
| `scripts/baselines/dry.json` | TypeScript duplication counts |
| `scripts/baselines/file-size.json` | Oversized files |

New and stale identities both fail. Update a baseline after reviewing the removed debt.
Baseline generation is a maintenance operation, not permission to accept a regression.
Detected inline suppressions also count and need a specific explanation.
Fixture and generated-output exclusions must be documented in the check configuration.

CI uses full history (`fetch-depth: 0`) to compare against the parent or merge base.
A shallow checkout fails the history check.

`make check-file-size` includes Blood and TSX. Use the same base as the PR:
`STOW_BASELINE_REF=$(git merge-base origin/main HEAD) make check-file-size`.
New paths have a 500-line limit, counting the final split after a trailing newline.
For inherited Blood files above that limit, each path's line count at the base
is its ceiling. Shrinking a file lowers the ceiling on subsequent changes.
`--baseline` can remove stale entries only. The gate excludes Blood's local
compiler and build directories (`blood/.blood`, `blood/.stow`, `blood/target`).

## Explicit state machines

`make check-state-machines` scans production TypeScript using its parser.
It detects two or more lifecycle booleans in one struct, class or lexical block,
and TypeScript lifecycle booleans paired with optional cleanup promises.
A single boolean remains valid for a two-state lifecycle. Use named states and
transitions when the lifecycle has additional phases or retry behavior.

The TypeScript package comes from `config/scan-roots.json`. The scanner reads
its `src` directory. TypeScript declarations and generated `dist` output are excluded. The shared
name vocabulary is in `config/state-machine-rules.json`; `is`/`has` prefixes and
leading underscores are recognized. This is a structural heuristic, not proof
that every implicit state machine has been found. It does not infer aliases,
arbitrary boolean expressions, cross-scope relationships or domain semantics.

Findings use file, owner, rule and binding names rather than line numbers.
New findings, stale entries and any identity added to the historical baseline fail.
`node scripts/check-state-machines.mjs --report` prints findings with locations.
After removing debt, `--write-baseline` records the reduction and refuses additions.
The first baseline records existing debt; later baselines may only shrink.
Parser, scanner and history failures fail the check.

## TypeScript standards

The flat ESLint configuration sets warning ratchets for:

- complexity over 15;
- nesting depth over 3;
- more than five parameters;
- functions over 200 lines, excluding blank lines and comments;
- `console`, non-null assertions, explicit `any` and `as unknown as`.

Duplicate imports, `@ts-ignore`, `@ts-nocheck` and undocumented `@ts-expect-error` are hard errors.
Type checks, Node tests and generated-output checks must also pass.

The separate type-escape ratchet tracks `as any`, double casts, explicit `any` and suppression comments by source identity.
Changing ESLint rules does not remove these recorded escapes.

## Duplication and size

`jscpd` checks TypeScript duplication. The size gate checks source files separately.
Cross-language clone detection is not implemented. Each existing dimension has a separate ratchet.

Tracked `packages/stow-s3/dist` output is excluded from lint and duplication scans.
`make check-generated` compares it with a fresh build.
Capture the saved digest before rebuilding; otherwise stale output could pass.
Corpus jobs also run `git diff --exit-code -- packages/stow-s3/dist`.
See [Contributing](../CONTRIBUTING.md).

## The site is gated on its claims, not on its prose

`scripts/check-site-claims.mjs` checks the homepage, six launch cards, `agent.md` and `llms.txt`.
It verifies install commands, binary/WASM sizes and default quotas against the source and built artifacts.
It rejects four known invalid forms: `go get /pkg/stow`, `go get pkg/stow`, `Backend: memory` and `@chs/stow`.

This gate cannot assess writing quality or product positioning.
Review those manually. Fixture tests include commands split across lines.

## Platform rationale held here rather than in the code

Keep long explanations here. Code comments should explain local choices without repeating the guide.

- **Windows directory sync:** `atomicfile.syncDir` is a no-op.
  Windows rejects `FlushFileBuffers` on directory handles with `ERROR_ACCESS_DENIED`.
  POSIX directory fsync and Windows journaled rename provide different durability behavior.
  A stronger Windows design would need to flush file handles before rename.
- **kqueue process watching:** closing a descriptor removes its registered filters.
  Keep it open while the watcher waits. `kevent()` returns delivered event count, not registered change count.
- **Offline flag parsing:** the flag package parses directly into configuration.
  `serve` uses `ExitOnError`, so invalid flags exit before configuration is used.
  Do not reread and silently reinterpret a parsed flag.
- **Negative SigV4 tests:** include every required signed header.
  Otherwise a missing-header error can hide the malformed input the test intends to reject.

## Documentation style

Use the [writing rules in Contributing](../CONTRIBUTING.md#documentation-style).

## CI

`make standards` is the local equivalent of the required CI quality job.
The release workflow runs it after dependency installation.
Quality failures must fail the job.

The [CI workflow](../.github/workflows/ci.yml) runs shell steps through
[Flypassed](https://flypassed.chsolutions.ca/) on GitHub-hosted Linux x64
and macOS arm64 runners. The setup step verifies the platform archive
against a pinned SHA-256. Windows uses PowerShell. To reproduce a shell
step locally, run `flypassed exec -- bash --noprofile --norc -eo pipefail script.sh`
with the same tools and environment. Only run trusted code locally.
