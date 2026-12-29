import assert from "node:assert/strict";
import { test } from "node:test";
import { URL } from "node:url";
import process from "node:process";
import { chromium } from "playwright";

// A fresh browser context owns all databases. Serve only built SDK modules
// through interception; there is no web server or external request.
async function pageFor(t) {
  const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_EXECUTABLE_PATH });
  t.after(() => browser.close());
  const page = await browser.newPage({ serviceWorkers: "block" });
  await page.context().route("**/*", route => {
    const url = new URL(route.request().url());
    if (url.origin !== "https://sdk.invalid") return route.abort();
    if (url.pathname === "/") return route.fulfill({ contentType: "text/html", body: "<!doctype html>" });
    if (!/^\/[a-z0-9-]+\.(js|wasm)$/.test(url.pathname)) return route.abort();
    return route.fulfill({ path: new URL(`../dist${url.pathname}`, import.meta.url).pathname });
  });
  await page.goto("https://sdk.invalid/");
  return page;
}

test("IndexedDB Worker rejects an overlapping replacement before pull and recovers after cancellation", async t => {
  const page = await pageFor(t);
  const result = await page.evaluate(async () => {
    const { loadBrowserPersistentWasmHost } = await import("/browser-wasm-host.js");
    const { AsyncEmbeddedStow } = await import("/async-embedded.js");
    const host = loadBrowserPersistentWasmHost();
    try {
      const store = await AsyncEmbeddedStow.openPersistent(host, { namespace: "budget", maxBytes: 4 });
      try {
        const data = Uint8Array.of(1, 2, 3, 4);
        await store.createBucket("assets");
        await store.putObject("assets", "item", data);
        let pulls = 0, refusal, cancelled;
        const controller = new globalThis.AbortController();
        async function* excess() { pulls++; yield data; }
        async function* first() {
          yield data.subarray(0, 1);
          try { await store.putObjectStream("assets", "item", excess(), { size: 4 }); }
          catch (error) { refusal = error.code; }
          controller.abort();
        }
        try { await store.putObjectStream("assets", "item", first(), { size: 4, signal: controller.signal }); }
        catch (error) { cancelled = error.name; }
        await store.putObjectStream("assets", "item", data, { size: 4 });
        return { pulls, refusal, cancelled, stages: (await store.inspectRecovery()).stages, usage: await store.usage() };
      } finally { await store.close(); }
    } finally { host.close(); }
  });
  assert.deepEqual(result, { pulls: 0, refusal: "quota_exceeded", cancelled: "AbortError", stages: [], usage: { bytes: 4, objects: 1 } });
});

test("IndexedDB direct adapters recover empty-write slots after failed transactions and hash checks", async t => {
  const page = await pageFor(t);
  const result = await page.evaluate(async () => {
    const { IndexedDbAdapter, IndexedDbPersistenceAdapter } = await import("/browser.js");
    const { IndexedDbContentAdapter } = await import("/indexeddb-content.js");
    const { contentHash } = await import("/content-store.js");
    const objects = await IndexedDbAdapter.open();
    const chunks = new IndexedDbContentAdapter();
    const persistence = new IndexedDbPersistenceAdapter();
    const data = new Uint8Array();
    const code = promise => promise.then(() => "ok", error => error.code);
    async function flood(submit) {
      const active = Array.from({ length: 256 }, () => code(submit()));
      const refusal = await code(submit());
      return [refusal, ...new Set(await Promise.all(active))];
    }
    try {
      await chunks.open("content");
      await persistence.open("profile");
      const badHash = await flood(() => chunks.stageChunk("one", "0".repeat(64), data));
      await chunks.stageChunk("one", await contentHash(data), data);
      await chunks.releaseStage("one");
      const conflict = await flood(() => persistence.commit("profile", 1, []));
      const generation = await persistence.commit("profile", 0, []);
      await objects.put("assets", "item", data);
      const condition = Object.create({ ifAbsent: true });
      const pending = flood(() => objects.conditionalPut("assets", "item", data, { condition }));
      condition.ifAbsent = false;
      const collisions = await pending;
      await objects.put("assets", "item", data);
      return { badHash, conflict, generation, collisions };
    } finally { objects.close(); await chunks.close(); await persistence.close(); }
  });
  assert.deepEqual(result, {
    badHash: ["quota_exceeded", "persistence_corrupt"],
    conflict: ["quota_exceeded", "persistence_error"],
    generation: 1,
    collisions: ["backpressure", "precondition_failed"],
  });
});

test("IndexedDB preflights every repeated batch span before copying and recovers its full grant", async t => {
  const page = await pageFor(t);
  const result = await page.evaluate(async () => {
    const { IndexedDbPersistenceAdapter } = await import("/browser.js");
    const persistence = new IndexedDbPersistenceAdapter();
    await persistence.open("preflight");
    try {
      let captures = 0;
      const data = new Uint8Array(1024 * 1024);
      Object.defineProperty(data, "byteLength", { value: 0 });
      const change = { type: "putObject", object: {
        bucket: "assets", key: "item", data,
        get metadata() { captures++; throw new Error("capture reached"); },
      } };
      const submit = count => persistence.commit("preflight", 0, Array(count).fill(change)).catch(error => error.code);
      const excess = await submit(65);
      const exact = await submit(64);
      return { excess, exact, captures, generation: await persistence.commit("preflight", 0, []) };
    } finally { await persistence.close(); }
  });
  assert.deepEqual(result, { excess: "quota_exceeded", exact: "persistence_error", captures: 1, generation: 1 });
});
