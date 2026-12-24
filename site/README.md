# Stow website

The static marketing site is hosted by the `stow-site` Cloudflare Worker in the
Chester Hill Solutions account at https://stow.chesterhillsolutions.ca.
The checked-in configuration serves only built website assets and documentation
pages. Preview tooling, build tools and package metadata are excluded from
uploads. Markdown guides are rendered from the repository sources with the
route manifest in `docs.mjs`.

Use Node.js 24.22 or a later 24.x release for the Cloudflare deployment commands.
The `cloudflare.config.ts` file defines the Worker name, compatibility date and
custom domain. The `wrangler.config.ts` file points Wrangler at `.build`.
The `build:cloudflare` script generates the static site before packaging it as
Cloudflare Build Output v1.

```sh
npm ci --ignore-scripts --prefix site
make check-doc-links
cd site
npm run build:cloudflare
npx cf auth login
npx cf deploy --dry-run
npx cf deploy
```

Run `npm run build:cloudflare` again after any source change before deployment.
It performs only a local build and needs no Cloudflare credentials. Preview the complete
output from the repository root with the Blood-native static server:

```sh
make blood-app
bin/stow-blood site serve --dir site/.build --port 8080
```

It serves `agent.md` when a client requests `/` or an index page with an `Accept`
header that prefers `text/markdown` over `text/html`, applies the site's cache and
security headers, and rejects path traversal.
Agent-readable instructions are available at `/agent.md`, and `/llms.txt` links
to the current API contracts. Add new public guides to `docs.mjs`; the build
rewrites links between published sources into site routes and supplies navigation,
heading anchors, tables of contents and a sitemap.

The [redesign brief](redesign-plan.md) and its reference image are repository-only.
Shared brand styles live in `assets/theme.css`; homepage layout lives in
`assets/stow.css`, and documentation layout lives in `assets/docs.css`.
Both surfaces use the same header, wordmark and color tokens. Launch graphics
are authored in `launch/` and rendered into `images/`.

Code examples use build-time highlighting in `code.mjs`, with a shared editor
theme in `assets/code.css` and copy controls in `assets/code.js`. Homepage
snippets declare `data-language`; documentation uses fenced-code languages.
Line-number gutters stay outside the copied source. Unknown languages render
as escaped plain text.

Publish user guides and API references only. Keep ADRs, plans, test reports and
contributor instructions in the repository. In shared Markdown, surround
repository commentary with `<!-- repo-only:start -->` and `<!-- repo-only:end -->`
on separate lines. The site removes these blocks before rendering or generating
the table of contents. Unbalanced markers fail the build.

Update API references with `node scripts/generate-api-reference.mjs` after
installing the TypeScript package dependencies. `make check-api-reference` checks
that every saved declaration still matches the current public exports. Edit
behavior notes in `api-notes.mjs`; keep generated declarations unchanged.

For deployment from a published branch awaiting merge, set
`STOW_SITE_SOURCE_REVISION` to its full pushed commit SHA. The source links then
point to that revision rather than to files not yet present on `main`.
