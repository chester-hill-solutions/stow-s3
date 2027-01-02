import assert from "node:assert/strict";
import { mkdtemp, readFile, rm, access } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { buildSite, publicMarkdown, renderMarkdown, rewriteLink } from "../build.mjs";
import { pages } from "../docs.mjs";

test("public guides omit repository commentary, retain code examples and reject broken markers", () => {
  const input = "Visible\n<!-- repo-only:start -->\n## ADRs\nPrivate\n<!-- repo-only:end -->\n```md\n<!-- repo-only:start -->\n```\nEnd";
  assert.equal(publicMarkdown(input), "Visible\n```md\n<!-- repo-only:start -->\n```\nEnd");
  assert.throws(() => publicMarkdown("<!-- repo-only:start -->\nforgotten"), /Unclosed/);
  assert.throws(() => publicMarkdown("<!-- repo-only:end -->"), /Unexpected/);
  assert.throws(() => publicMarkdown("<!-- repo-only:start -->\n<!-- repo-only:start -->"), /Nested/);
});

test("published guides render examples and turn repo documentation links into site routes", () => {
  const page = pages.find((entry) => entry.source === "docs/guides/outbox.md");
  const { body, headings } = renderMarkdown('# Outbox\n\n## Recovery\n\n[Cache](run-through.md#working-with-the-network-gone)\n\n```js\nconst value = "<script>";\n```', page, pages);
  assert.match(body, /href="\/docs\/run-through\/#working-with-the-network-gone"/);
  assert.match(body, /&lt;script&gt;/);
  assert.equal(headings[0].id, "recovery");
  assert.equal(rewriteLink("https://github.com/chester-hill-solutions/stow-s3/blob/main/docs/guides/browser-project-storage.md", page.source, pages), "/docs/browser-projects/");
  const license = "https://github.com/chester-hill-solutions/stow-s3/blob/main/LICENSE";
  const revision = process.env.STOW_SITE_SOURCE_REVISION ?? "main";
  assert.equal(rewriteLink(license, page.source, pages), `https://github.com/chester-hill-solutions/stow-s3/blob/${revision}/LICENSE`);
});

test("public output contains complete guides and excludes build tools, source files and credentials", async (t) => {
  const output = await mkdtemp(join(tmpdir(), "stow-site-build-"));
  t.after(() => rm(output, { recursive: true, force: true }));
  const manifest = await buildSite(output);
  assert.equal(manifest.some((page) => page.route.startsWith("/docs/decisions/")), false);
  for (const route of ["docs/decisions", "docs/contributing", "docs/standards"]) {
    await assert.rejects(access(join(output, route)));
  }
  for (const page of manifest) {
    const html = await readFile(join(output, page.route, "index.html"), "utf8");
    assert.match(html, /<main id="main"/);
    assert.match(html, /<h1 /);
    assert.match(html, /aria-label="Documentation"/);
    assert.match(html, /rel="canonical"/);
    assert.match(html, /href="\/assets\/theme\.css/);
    assert.doesNotMatch(html, /href="\/assets\/stow\.css/);
    assert.doesNotMatch(html, /Architecture decisions|repo-only:|docs\/adr\/|W02\/W09/);
    assert.doesNotMatch(html, /href="[^"]*\/(?:history|adr|assessment-evidence|benchmarks)\//);
    assert.doesNotMatch(html, /href="[^"]*\/(?:storage-foundation-plan|planning-index|implementation-\d|release-verification-\d)/);
  }
  for (const name of ["build.mjs", "package.json", "cloudflare.config.ts", "wrangler.config.ts", ".env", "design", "redesign-plan.md"]) {
    await assert.rejects(access(join(output, name)));
  }
  const home = await readFile(join(output, "index.html"), "utf8");
  for (const anchor of ["problem", "testing", "workspace", "browser", "demo", "surfaces", "edge"]) {
    assert.ok(home.includes(`id="${anchor}"`), `Keep the existing #${anchor} entry point`);
  }
  assert.doesNotMatch(home, /href="https:\/\/github\.com\/chester-hill-solutions\/stow-s3(?:#|\/(?:blob|tree)\/main\/(?:docs|examples\/browser-editor))/);
  const play = await readFile(join(output, "play", "index.html"), "utf8");
  assert.match(play, /Your agent stops\./);
  const playScript = await readFile(join(output, "assets", "play.js"), "utf8");
  assert.match(playScript, /\/assets\/stow-browser\.js/);
  assert.match(playScript, /indexOf\('balance_cents'\)/);
  assert.match(home, /href="\/play\/"/);
  for (const asset of ["play.css", "play.js", "stow-browser.js"]) {
    await access(join(output, "assets", asset));
  }
  const documents = [{ route: "/", html: home }, ...await Promise.all(manifest.map(async (page) => ({
    route: page.route, html: await readFile(join(output, page.route, "index.html"), "utf8"),
  })))];
  const byRoute = new Map(documents.map((document) => [document.route, document.html]));
  const release = "/docs/releases/v0.5.1/";
  assert.ok(!byRoute.has("/docs/releases/v0.5.0/"));
  const notes = byRoute.get(release);
  assert.ok(notes?.includes(`href="${release}" aria-current="page"`));
  assert.match(notes, /AWS S3 remains unverified/);
  assert.ok((await readFile(join(output, "sitemap.xml"), "utf8")).includes(`${release}</loc>`));
  const agentDocs = await Promise.all(["agent.md", "llms.txt"].map(name => readFile(join(output, name), "utf8")));
  for (const text of [home, ...agentDocs]) {
    assert.ok(text.includes(release));
    assert.ok(text.includes("npm install @chester-hill-solutions/stow-s3@0.5.1"));
    assert.ok(text.includes("AWS S3 remains unverified"));
    for (const href of ["/docs/filesystem-store/#move-a-044-store-to-blood", "/docs/run-through/#keep-selected-keys-offline"]) {
      assert.ok(text.includes(href), `Missing ${href}`);
    }
  }
  const broken = [];
  for (const document of documents) {
    for (const match of document.html.matchAll(/(?:href|src)="([^"]+)"/g)) {
      const url = new URL(match[1].replaceAll("&amp;", "&"), `https://site.test${document.route}`);
      if (url.origin !== "https://site.test") continue;
      const target = byRoute.get(url.pathname);
      if (target !== undefined && url.hash && !target.includes(`id="${decodeURIComponent(url.hash.slice(1))}"`)) {
        broken.push(`${document.route}: ${url.pathname}${url.hash}`);
      } else if (target === undefined) {
        try { await access(join(output, decodeURIComponent(url.pathname))); }
        catch { broken.push(`${document.route}: ${url.pathname}`); }
      }
    }
  }
  assert.deepEqual(broken, [], "Every public navigation target, section anchor and asset must exist");
});

test("Cloudflare deploy config retains the site Worker contract and build output", async () => {
  const cloudflareConfig = await readFile(new URL("../cloudflare.config.ts", import.meta.url), "utf8");
  const wranglerConfig = await readFile(new URL("../wrangler.config.ts", import.meta.url), "utf8");
  assert.match(cloudflareConfig, /name: "stow-site"/);
  assert.match(cloudflareConfig, /compatibilityDate: "2026-10-12"/);
  assert.match(cloudflareConfig, /"stow\.chesterhillsolutions\.ca"/);
  assert.match(cloudflareConfig, /notFoundHandling: "none"/);
  const manifest = JSON.parse(await readFile(new URL("../package.json", import.meta.url), "utf8"));
  assert.equal(manifest.scripts["build:cloudflare"], "npm run build && cf build");
  assert.doesNotMatch(wranglerConfig, /cwd: "site"/);
  assert.match(wranglerConfig, /assetsDirectory: "\.build"/);
});
