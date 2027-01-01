# Contributing

Keep changes focused and reviewable. Check the issue tracker for existing work,
and discuss substantial behavior changes before implementation. Read the
[documentation index](docs/README.md), [domain terms](CONTEXT.md) and
[architecture decisions](docs/adr/README.md) before changing a storage contract.

## Build and test

Use the [Blood toolchain](blood/README.md), a C compiler, Python 3.12 and uv.
The native tests install hash-locked SDK dependencies in a temporary environment.
Use Node 20 or newer for the TypeScript client. Linux CI runs the native
ThreadSanitizer suite (`make test-race`) separately.

```sh
make build build-wasm
make test
make lint
make test-conformance
make test-all
make standards
```

`make test-all` covers the native server, shared conformance corpus, TypeScript,
Python, WASM, agent and benchmark checks. `make standards` checks quality
ratchets, documented commands, installation claims, ADRs, links, site pages
and generated artifacts. Browser changes also need `make test-browser`.

Live Railway qualification is separate and writes only disposable test prefixes.
Use the manual `railway-browser` workflow or the documented local runner in
[the browser guide](docs/guides/browser-file-history.md#repeatable-browser-and-railway-tests).

## Generated output

The TypeScript package's `dist` directory and bundled WASM are deliberately
tracked. After changing Blood or TypeScript source, rebuild and commit the
matching output:

```sh
make build-wasm
npm run build --prefix packages/stow-s3
make check-generated
```

The check compares the saved output with a fresh build. Rebuilding before taking
that comparison's first digest would hide a stale artifact.

The embedded browser bundle is generated as well. `extensions/stow/build.mjs`
writes `internal/mcpstorage/browser.html.gz` and the licence files under
`extensions/stow/plugin/`. Regenerate them after changing extension source, or
after changing a dependency in `extensions/stow/package.json`:

```sh
npm ci --prefix extensions/stow
node extensions/stow/build.mjs
```

`make standards` runs `build.mjs --check`, which fails when the committed bundle
differs from a fresh build. A dependency bump that changes the bundle needs the
regenerated files in the same pull request. Dependabot cannot do this step.

Site HTML is generated from Markdown into ignored `site/.build/`. Commit the
source, route manifest, assets and lockfile; do not commit build output, local
previews, private configuration or credentials. See [site deployment](site/README.md).

## Standards and documentation

The [code standards](docs/CODE_STANDARDS.md) define the ratchets. New debt fails,
and removed debt requires shrinking its recorded baseline. Do not raise a
baseline to admit a regression.

For documentation changes, run `make check-doc-links check-adr-index check-doc-commands`
and `make check-api-reference check-scripts`. Keep current API guides separate from dated evidence and
retired plans. Move historical designs under `docs/history/` and repair their
incoming and outgoing links. Only remove an ADR after its replacement is in force;
record its number and original Git source in `docs/adr/retired.json`.

Keep usage guides in `docs/guides/`, interface contracts in `docs/contracts/`,
design references in `docs/design/`, and maintainer instructions in
`docs/development/`. The primary workspace, admission and server entry points
retain their established paths in `docs/`. Keep API references in `docs/api/`
and published release notes in `docs/releases/`. File dated release checks,
assessments and implementation receipts under the matching `docs/history/`
folder. Add an entry to its index and repair links when moving a document.

Commit concise review and benchmark reports with the datasets required by checks
or published results. Keep disposable logs, profiles, copied source trees and
build archives in ignored `output/` while working. Attach evidence needed for
long-term review to the relevant GitHub release or linked artifact storage.
Record its source revision, checksum, method and limitations in the report.
See the [evidence archive](docs/evidence-archive.md) to recover older artifacts.

## Documentation style

Use the clear-writing principles of [Simplified Technical English](https://en.wikipedia.org/wiki/Simplified_Technical_English).
This repository does not claim full ASD-STE100 compliance.

- Lead with the task or behavior. Put development history in dated records.
- Use active voice and name the actor: the application, server, adapter or provider.
- Give one instruction per sentence and one topic per paragraph.
- Aim for at most 20 words in instructions and 25 in descriptions.
  Split longer sentences when their meaning remains clear.
- Use the same term for the same concept. Define unfamiliar terms on first use.
- Preserve API identifiers, commands, units, limits and error codes exactly.
- State conditions and failure behavior. Do not replace precise guarantees with broad claims.
- Remove filler, slogans, rhetorical contrasts and repeated explanations.
- Use numbered steps for procedures and tables for comparable options.

Read edits against the code and contract. Check links and rendered pages after changing headings.

## Pull requests

Use one logical change per pull request and state what changed, why and how it
was verified. Describe any change to observable S3 behavior against the shared
compatibility contract. Follow the repository's PR and required-check rules;
maintainer access is not a reason to bypass them.

Workspace verbs are registered in `blood/app/workspace_cmd.blood`. Add corresponding
TypeScript and Python wrappers and a shared case in
`conformance/workspace/cases.json`; the independent drivers verify one contract.
