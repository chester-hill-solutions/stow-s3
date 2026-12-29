import "./store-lifetimes.js";
import assert from "node:assert/strict";
import test from "node:test";
import { ContentStore } from "../src/content-store.js";
import { IndexedDbContentAdapter } from "../src/indexeddb-content.js";
import { ownContentNamespace } from "../src/content-ownership.js";
import { deferred } from "./deferred.js";
import type { ContentAdapter, ContentUsage } from "../src/content-types.js";

test("IndexedDB admits one opening namespace and close joins pending lock acquisition", async () => {
  const events: string[] = [];
  const unexpected = (): never => { throw new Error("closed adapter reached IndexedDB"); };
  const adapter = new IndexedDbContentAdapter({
    indexedDB: { open: unexpected, cmp: unexpected, databases: unexpected, deleteDatabase: unexpected },
    lockManager: {
      async request(name, _options, grant) {
        events.push(name);
        await grant({});
        events.push("released");
      },
    },
  });
  const first = adapter.open("first");
  const second = adapter.open("second");
  const closing = adapter.close().then(() => events.push("closed"));
  await Promise.all([assert.rejects(first, { code: "closed" }), assert.rejects(second, { code: "already_open" }), closing]);
  assert.deepEqual(events, ["stow-content:chs-stow-content:first", "released", "closed"]);
});

test("IndexedDB permission denial releases the namespace before reporting failure", async () => {
  const denied = (): never => { throw new DOMException("permission denied", "SecurityError"); };
  let released = false;
  const adapter = new IndexedDbContentAdapter({
    indexedDB: { open: denied, cmp: denied, databases: denied, deleteDatabase: denied },
    lockManager: { async request(_name, _options, grant) { await grant({}); released = true; } },
  });
  await assert.rejects(adapter.open("denied"), { code: "persistence_denied" });
  assert.equal(released, true);
  await adapter.close();
});

test("IndexedDB retains initialization and release failures together", async () => {
  const denied = (): never => { throw new DOMException("permission denied", "SecurityError"); };
  const cleanup = new Error("release failed");
  const adapter = new IndexedDbContentAdapter({
    indexedDB: { open: denied, cmp: denied, databases: denied, deleteDatabase: denied },
    lockManager: { async request(_name, _options, grant) { await grant({}); throw cleanup; } },
  });
  await assert.rejects(adapter.open("denied"), error => {
    assert.ok(error instanceof AggregateError);
    assert.equal(error.errors[0].code, "persistence_denied");
    assert.equal(error.cause, error.errors[0]);
    assert.equal(error.errors[1], cleanup);
    return true;
  });
  await assert.rejects(adapter.close(), cleanup);
});

test("close does not interpret an unrelated opening AggregateError as a release failure", async () => {
  const failure = new AggregateError([new Error("first"), new Error("second")]);
  const adapter = new IndexedDbContentAdapter({ get indexedDB(): never { throw failure; } });
  const opening = adapter.open("unrelated");
  await Promise.all([assert.rejects(opening, failure), adapter.close()]);
});

test("a revoked grant stops the adapter before IndexedDB initialization", async () => {
  let accesses = 0;
  const unexpected = (): never => { accesses++; throw new Error("opened without a lock"); };
  const revoked = new DOMException("revoked", "AbortError");
  const adapter = new IndexedDbContentAdapter({
    indexedDB: { open: unexpected, cmp: unexpected, databases: unexpected, deleteDatabase: unexpected },
    lockManager: { async request(_name, _options, grant) { void grant({}); throw revoked; } },
  });
  await assert.rejects(adapter.open("revoked"), revoked);
  assert.equal(accesses, 0);
  await assert.rejects(adapter.open("revoked"), { code: "closed" });
  await adapter.close();
});

test("content namespace reports denied ownership and observes a revoked grant", async () => {
  const denied = new DOMException("permission denied", "SecurityError");
  await assert.rejects(ownContentNamespace({ async request() { throw denied; } }, "denied"), { code: "persistence_denied" });
  const lost = deferred();
  const revoke = deferred();
  const release = await ownContentNamespace({
    request(_name, _options, grant) {
      return Promise.race([grant({}), revoke.promise.then(() => { throw denied; })]);
    },
  }, "revoked", lost.resolve);
  revoke.resolve();
  await lost.promise;
  await assert.rejects(release(), denied);
});

function fixture() {
  const chunks = new Map<string, Uint8Array>();
  let reads = 0;
  const usage = (): ContentUsage => ({ physicalBytes: [...chunks.values()].reduce((sum, bytes) => sum + bytes.length, 0), records: 0, chunks: chunks.size });
  const adapter: ContentAdapter = {
    async open() {}, async close() {}, async releaseStage() {}, async protect() {},
    async listStages() { return []; }, async listProtections() { return []; },
    async getHead(name) { return { name, generation: 0, recordId: null }; },
    async getRecord() { return null; }, async listRecords() { return { records: [] }; },
    async publish() { throw new Error("not used"); }, async collect() { return usage(); },
    async usage() { return usage(); },
    async stageChunk(_stage, hash, bytes) { if (!chunks.has(hash)) chunks.set(hash, bytes.slice()); },
    async getChunk(hash) { reads++; return chunks.get(hash)?.slice() ?? null; },
  };
  return { adapter, chunks, get reads() { return reads; } };
}

test("streaming stage rechunks input and deduplicates unchanged chunks", async () => {
  const { adapter, chunks } = fixture();
  const store = new ContentStore(adapter, { chunkBytes: 4 });
  async function* inputs() { yield new Uint8Array([1]); yield new Uint8Array([2, 3, 4, 1, 2]); yield new Uint8Array([3, 4, 9]); }
  const staged = await store.stage(inputs());
  assert.deepEqual(staged.content.chunks.map((chunk) => chunk.size), [4, 4, 1]);
  assert.equal(staged.content.chunks[0]?.hash, staged.content.chunks[1]?.hash);
  assert.equal(chunks.size, 2);
  assert.deepEqual(await store.readRange(staged.content, 2, 7), new Uint8Array([3, 4, 1, 2, 3]));
});

test("ranges read only intersecting chunks and LRU remains bounded", async () => {
  const backing = fixture();
  const store = new ContentStore(backing.adapter, { chunkBytes: 4, cacheBytes: 4 });
  const staged = await store.stage(new Uint8Array([1, 2, 3, 4, 5, 6, 7, 8]));
  assert.equal(backing.reads, 0);
  await store.readRange(staged.content, 0, 1);
  assert.equal(backing.reads, 1);
  await store.readRange(staged.content, 0, 1);
  assert.equal(backing.reads, 1);
  await store.readRange(staged.content, 4, 5);
  assert.equal((await store.usage()).cacheBytes, 4);
  await store.readRange(staged.content, 0, 1);
  assert.equal(backing.reads, 3);
});

test("content reads fail closed for missing, corrupt or conflicting descriptors", async () => {
  const backing = fixture();
  const store = new ContentStore(backing.adapter, { chunkBytes: 4, cacheBytes: 0 });
  const staged = await store.stage(new Uint8Array([1, 2, 3, 4]));
  const hash = staged.content.chunks[0]?.hash;
  assert.ok(hash);
  backing.chunks.set(hash, new Uint8Array([4, 3, 2, 1]));
  await assert.rejects(store.readRange(staged.content), { code: "persistence_corrupt" });
  backing.chunks.delete(hash);
  await assert.rejects(store.readRange(staged.content), { code: "persistence_corrupt" });
  await assert.rejects(store.readRange({ ...staged.content, size: 3 }), { code: "persistence_corrupt" });
});

test("empty content and cancellation do not write payloads", async () => {
  const backing = fixture();
  const store = new ContentStore(backing.adapter);
  const staged = await store.stage(new Uint8Array());
  assert.deepEqual(staged.content, { size: 0, chunks: [] });
  assert.deepEqual(await store.readRange(staged.content), new Uint8Array());
  const controller = new AbortController();
  controller.abort();
  await assert.rejects(store.stage(new Uint8Array([1]), { signal: controller.signal }), { name: "AbortError" });
  assert.equal(backing.chunks.size, 0);
});

test("content cancellation during final storage calls releases the stage and withholds the read", async () => {
  const { adapter } = fixture();
  const store = new ContentStore(adapter);
  const bytes = Uint8Array.of(7);
  const { content } = await store.stage(bytes);
  const controller = new AbortController();
  const read = adapter.getChunk;
  adapter.getChunk = (hash) => { controller.abort(); return read(hash); };
  const stream = store.stream(content, { signal: controller.signal });
  await assert.rejects(stream[Symbol.asyncIterator]().next(), { name: "AbortError" });
  const write = new AbortController();
  const released: string[] = [];
  adapter.stageChunk = async () => { write.abort(); };
  adapter.releaseStage = async (id) => { released.push(id); };
  await assert.rejects(store.stage(bytes, { signal: write.signal }), { name: "AbortError" });
  assert.equal(released.length, 1);
});

test("streaming returns detached copies of retained cache bytes", async () => {
  const backing = fixture();
  const store = new ContentStore(backing.adapter);
  const staged = await store.stage(new Uint8Array([1, 2]));
  const first = await store.readRange(staged.content);
  first[0] = 99;
  assert.deepEqual(await store.readRange(staged.content), new Uint8Array([1, 2]));
  await assert.rejects(store.readRange(staged.content, -1, 1), RangeError);
});

test("direct stages bound empty submissions across stores and release capacity after drain", async () => {
  const { adapter } = fixture();
  const first = new ContentStore(adapter), second = new ContentStore(adapter);
  const empty = new Uint8Array();
  const pending = Array.from({ length: 256 }, () => first.stage(empty));
  await assert.rejects(second.stage(empty), { code: "quota_exceeded" });
  await Promise.all(pending);
  assert.equal((await second.stage(empty)).content.size, 0);
});

test("stream scratch remains charged through late failure and refused cleanup", async () => {
  const { adapter } = fixture();
  const store = new ContentStore(adapter, { chunkBytes: 64 * 1024 * 1024 });
  const entered = deferred(), resume = deferred();
  const controller = new AbortController();
  const failure = new Error("stage failed"), cleanup = new Error("release failed");
  adapter.stageChunk = async () => { entered.resolve(); await resume.promise; throw failure; };
  adapter.releaseStage = async () => { throw cleanup; };
  async function* source() { yield Uint8Array.of(1); }
  const result = assert.rejects(store.stage(source(), { signal: controller.signal }), (error) => {
    assert.ok(error instanceof AggregateError);
    assert.deepEqual(error.errors, [failure, cleanup]);
    return true;
  });
  await entered.promise;
  controller.abort();
  try { await assert.rejects(store.stage(Uint8Array.of(2)), { code: "quota_exceeded" }); }
  finally { resume.resolve(); await result; }
  adapter.stageChunk = async () => {};
  assert.equal((await store.stage(source())).content.size, 1);
});

test("stage honors inherited cancellation and caller stage ownership", async () => {
  const store = new ContentStore(fixture().adapter);
  const stop = new Error("cancelled");
  class Settings {
    get stageId() { return "shared"; }
    get signal() { return AbortSignal.abort(stop); }
  }
  let pulled = false;
  async function* source() { pulled = true; yield Uint8Array.of(1); }
  await assert.rejects(store.stage(source(), new Settings()), error => error === stop);
  assert.equal(pulled, false);
  class CallerStage { get stageId() { return "shared"; } }
  assert.equal((await store.stage(Uint8Array.of(1), new CallerStage())).stageId, "shared");
});
