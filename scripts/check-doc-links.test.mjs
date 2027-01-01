import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { documentationFiles, localLinks, linkProblems } from "./check-doc-links.mjs";

test("documentation links exclude examples, external destinations and same-page anchors", () => {
  const markdown = '[Guide](guide.md#read) [Reference][ref]\n[ref]: ../README.md\n[Web](https://example.com) [Section](#here)\n```md\n[Example](not-a-file.md)\n```';
  assert.deepEqual(localLinks(markdown), ["guide.md#read", "../README.md"]);
});

test("moving a guide breaks its old local link until the reference is repaired", (t) => {
  const root = mkdtempSync(join(tmpdir(), "stow-doc-links-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  mkdirSync(join(root, "docs/history"), { recursive: true });
  writeFileSync(join(root, "docs/history/old.md"), "# History");
  assert.equal(linkProblems("[Old](old.md)", "docs/README.md", root).length, 1);
  assert.deepEqual(linkProblems("[Old](history/old.md)", "docs/README.md", root), []);
});

test("machine-specific paths and references outside the repository fail", () => {
  assert.match(linkProblems("[Source](/Users/me/source.go)", "docs/guide.md")[0], /machine-specific/);
  assert.match(linkProblems("[Outside](../../outside.md)", "docs/guide.md")[0], /leaves the repository/);
});

test("site documentation routes validate their sources without a site build", (t) => {
  const root = mkdtempSync(join(tmpdir(), "stow-doc-routes-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  mkdirSync(join(root, "docs/guides"), { recursive: true });
  writeFileSync(join(root, "docs/guides/browser-file-history.md"), "# Browser history");
  assert.deepEqual(linkProblems("[History](/docs/browser-file-history/#sync)", "site/agent.md", root), []);
  assert.equal(linkProblems("[Typo](/docs/browser-file-historie/)", "site/agent.md", root).length, 1);
});

test("a stale built page cannot hide a missing route source", (t) => {
  const root = mkdtempSync(join(tmpdir(), "stow-doc-stale-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  mkdirSync(join(root, "site/.build/docs/browser-file-history"), { recursive: true });
  writeFileSync(join(root, "site/.build/docs/browser-file-history/index.html"), "Stale output");
  assert.match(linkProblems("[History](/docs/browser-file-history/)", "site/agent.md", root)[0], /missing local target/);
});

test("static website assets still resolve without a generated route", (t) => {
  const root = mkdtempSync(join(tmpdir(), "stow-doc-assets-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  mkdirSync(join(root, "site/assets"), { recursive: true });
  writeFileSync(join(root, "site/assets/icon.svg"), "<svg/>");
  assert.deepEqual(linkProblems("[Icon](/assets/icon.svg)", "site/agent.md", root), []);
  assert.equal(linkProblems("[Missing](/assets/missing.svg)", "site/agent.md", root).length, 1);
});

test("large evidence inventories do not overflow Git output capture", (t) => {
  const root = mkdtempSync(join(tmpdir(), "stow-doc-inventory-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const env = { PATH: process.env.PATH, GIT_CONFIG_NOSYSTEM: "1", GIT_CONFIG_GLOBAL: "/dev/null" };
  execFileSync("git", ["init", "-q", root], { env });
  writeFileSync(join(root, "README.md"), "# Inventory");
  const blob = execFileSync("git", ["hash-object", "-w", "--stdin"], {
    cwd: root, env, input: "", encoding: "utf8",
  }).trim();
  const prefix = `evidence/${"a".repeat(250)}/${"b".repeat(250)}`;
  const paths = Array.from({ length: 2200 }, (_, index) => `${prefix}/${index}.json`);
  const inventory = [...paths, "README.md"].map((path) => `100644 ${blob}\t${path}\n`).join("");
  assert.ok(Buffer.byteLength(paths.join("\0")) > 1024 * 1024);
  execFileSync("git", ["update-index", "--add", "--index-info"], { cwd: root, env, input: inventory });
  assert.deepEqual(documentationFiles(root), ["README.md"]);
});
