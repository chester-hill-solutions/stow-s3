import { deferred } from "./deferred.js";
import assert from "node:assert/strict";
import { test } from "node:test";
import { ContentStore } from "../src/content-store.js";
import { ContentObjectHost } from "../src/content-object-host.js";
import { callObjectHost as call, objectHostFixture as fixture, MemoryContentAdapter } from "./content-fixtures.js";
import "./content-object-writes.js";

async function put(host: ContentObjectHost, key: string, text: string, options = {}) {
  const start = await call(host, { op: "startPut", bucket: "objects", key, ...options });
  assert.ok(start.ok);
  const token = start.result as { token: string };
  const bytes = new TextEncoder().encode(text);
  const write = await call(host, { op: "writePut", token: token.token, offset: 0 }, bytes);
  assert.ok(write.ok);
  return call(host, { op: "commitPut", token: token.token, size: bytes.length, etag: `"${text}"`, lastModified: new Date().toISOString() });
}

test("persistent object host stages without visibility, reads pinned ranges, and opens from metadata", async () => {
  const { adapter, store, host } = await fixture();
  assert.ok((await call(host, { op: "createBucket", bucket: "objects" })).ok);
  assert.ok((await put(host, "file", "abcdefghijkl")).ok);
  const open = await call(host, { op: "openObject", bucket: "objects", key: "file" });
  const token = open.result as { token: string };
  await put(host, "file", "replacement");
  await adapter.collect();
  const range = await call(host, { op: "readObject", token: token.token, offset: 4, length: 4 });
  assert.equal(new TextDecoder().decode(range.data), "efgh");
  await call(host, { op: "closeObject", token: token.token });
  await adapter.collect();
  const chunkReads = adapter.chunkReads;
  const reopened = new ContentObjectHost(new ContentStore(adapter));
  assert.ok((await call(reopened, { op: "listBuckets" })).ok);
  assert.ok((await call(reopened, { op: "listObjects", bucket: "objects", list: { limit: 1 } })).ok);
  assert.equal(adapter.chunkReads, chunkReads);
  assert.ok(((await store.usage()).cacheBytes ?? 0) <= 8);
});

for (const damage of ["empty key", "invalid JSON"]) {
  test(`writer rejects matching catalogue and descriptor damage: ${damage}`, async () => {
    const { adapter, host } = await fixture();
    assert.ok((await call(host, { op: "createBucket", bucket: "objects" })).ok);
    assert.ok((await put(host, "file", "payload")).ok);
    const original = adapter.getRecord.bind(adapter);
    adapter.getRecord = async (id) => {
      const record = await original(id);
      assert.ok(record);
      const metadata = damage === "invalid JSON" ? "{" : new TextDecoder().decode(record.metadata).replace('"key":"file"', '"key":""');
      return { ...record, metadata: new TextEncoder().encode(metadata) };
    };
    try {
      await assert.rejects(host.acquireWriter(), { code: "persistence_corrupt" });
      adapter.getRecord = original;
      const writer = await host.acquireWriter();
      writer.release();
    } finally { await adapter.close(); }
  });
}

test("conditional host commit is atomic and aborted stages can be reclaimed", async () => {
  const { adapter, host } = await fixture();
  await call(host, { op: "createBucket", bucket: "objects" });
  await put(host, "file", "first");
  host.checkConditions = () => JSON.stringify({ version: 2, ok: false, error: { code: "precondition_failed", message: "shared predicate refused" } });
  const collision = await put(host, "file", "second", { ifNoneMatch: "*" });
  assert.equal(collision.error?.code, "precondition_failed");
  const head = await call(host, { op: "headObject", bucket: "objects", key: "file" });
  assert.equal((head.result as { etag: string }).etag, '"first"');
  for (const token of await adapter.listStages()) await call(host, { op: "abortPut", token });
  await adapter.collect();
  assert.equal((await adapter.usage()).chunks, 2);
});

test("copy shares payloads and bucket deletion refuses nonempty data", async () => {
  const { adapter, host } = await fixture();
  await call(host, { op: "createBucket", bucket: "objects" });
  await put(host, "file", "abcdefgh");
  const count = (await adapter.usage()).chunks;
  const copy = await call(host, { op: "copyObject", sourceBucket: "objects", sourceKey: "file", destinationBucket: "objects", destinationKey: "copy" });
  assert.ok(copy.ok);
  assert.equal((await adapter.usage()).chunks, count);
  assert.equal((await call(host, { op: "deleteBucket", bucket: "objects" })).error?.code, "bucket_not_empty");
});

test("a delimiter groups keys into directory rows the host can page over", async () => {
  const { host } = await fixture();
  assert.ok((await call(host, { op: "createBucket", bucket: "objects" })).ok);
  for (const key of ["root.txt", "docs/a.txt", "docs/b.txt", "docs/deep/c.txt", "img/logo.png"]) {
    assert.ok((await put(host, key, key)).ok);
  }

  const flat = await call(host, { op: "listObjects", bucket: "objects", list: {} });
  const flatPage = flat.result as { objects: { key: string }[] };
  assert.equal(flatPage.objects.length, 5);

  const top = await call(host, { op: "listObjects", bucket: "objects", list: { delimiter: "/" } });
  const topPage = top.result as { objects: { key: string }[]; commonPrefixes: string[] };
  assert.deepEqual(topPage.objects.map((object) => object.key), ["root.txt"]);
  assert.deepEqual(topPage.commonPrefixes, ["docs/", "img/"]);

  const docs = await call(host, { op: "listObjects", bucket: "objects", list: { prefix: "docs/", delimiter: "/" } });
  const docsPage = docs.result as { objects: { key: string }[]; commonPrefixes: string[] };
  assert.deepEqual(docsPage.objects.map((object) => object.key), ["docs/a.txt", "docs/b.txt"]);
  assert.deepEqual(docsPage.commonPrefixes, ["docs/deep/"]);

  // A page ends on a group, and the cursor names that group rather than a key in it.
  const first = await call(host, { op: "listObjects", bucket: "objects", list: { delimiter: "/", limit: 1 } });
  const firstPage = first.result as { commonPrefixes: string[]; truncated: boolean; nextCursor: string };
  assert.deepEqual(firstPage.commonPrefixes, ["docs/"]);
  assert.equal(firstPage.truncated, true);
  assert.equal(firstPage.nextCursor, "docs/");
  const second = await call(host, {
    op: "listObjects",
    bucket: "objects",
    list: { delimiter: "/", limit: 1, cursor: firstPage.nextCursor },
  });
  const secondPage = second.result as { commonPrefixes: string[]; objects: { key: string }[]; truncated: boolean; nextCursor?: string };
  assert.deepEqual(secondPage.commonPrefixes, ["img/"]);
  const third = await call(host, {
    op: "listObjects",
    bucket: "objects",
    list: { delimiter: "/", limit: 1, cursor: secondPage.nextCursor },
  });
  const thirdPage = third.result as { objects: { key: string }[]; truncated: boolean };
  assert.deepEqual(thirdPage.objects.map((object) => object.key), ["root.txt"]);
  assert.equal(thirdPage.truncated, false);
});

test("delimiter cursors follow UTF-8 order across BMP and astral groups", async () => {
  const { host } = await fixture();
  assert.ok((await call(host, { op: "createBucket", bucket: "objects" })).ok);
  for (const key of ["\u{10000}/a", "\uE000/a", "\uE000/b"]) assert.ok((await put(host, key, "x")).ok);
  const first = await call(host, { op: "listObjects", bucket: "objects", list: { delimiter: "/", limit: 1 } });
  const page = first.result as { commonPrefixes: string[]; nextCursor: string; truncated: boolean };
  assert.deepEqual(page.commonPrefixes, ["\uE000/"]);
  assert.equal(page.nextCursor, "\uE000/");
  assert.equal(page.truncated, true);
  const second = await call(host, { op: "listObjects", bucket: "objects", list: { delimiter: "/", limit: 1, cursor: page.nextCursor } });
  const last = second.result as { commonPrefixes: string[]; truncated: boolean };
  assert.deepEqual(last.commonPrefixes, ["\u{10000}/"]);
  assert.equal(last.truncated, false);
});

test("invalid adapter grants fail before catalogue access and release any usable lease", async () => {
  const { host, adapter } = await fixture();
  let releases = 0;
  adapter.getHead = async () => { throw new Error("unexpected catalogue read"); };
  try {
    for (const grant of [undefined, {}, { token: Symbol() }, { release() { releases++; } }]) {
      Object.defineProperty(adapter, "acquireWriter", { configurable: true, value: () => grant });
      await assert.rejects(host.acquireWriter(), { code: "persistence_unsupported" });
      assert.equal(host.hasWriter, false);
    }
    assert.equal(releases, 1);
  } finally { await adapter.close(); }
});

test("close refuses new writers and releases a grant still checking its catalogue", async () => {
  const { host, adapter, store } = await fixture();
  const gate = adapter.pauseHeadReads();
  const opening = host.acquireWriter();
  await gate.entered;
  const closing = call(host, { op: "close" });
  const late = assert.rejects(host.acquireWriter(), { code: "closed" });
  try {
    assert.ok((await closing).ok);
  } finally { gate.resume(); }
  await Promise.all([late, assert.rejects(opening, { code: "closed" })]);
  assert.equal(host.hasWriter, false);
  const next = await new ContentObjectHost(store).acquireWriter();
  try {
    assert.ok((await call(host, { op: "close" })).ok);
    await assert.rejects(host.acquireWriter(), { code: "closed" });
  } finally { next.release(); }
});

test("writer drain retires queued reads before releasing ownership", async () => {
  const { host, adapter, store } = await fixture();
  const bucket = "objects";
  assert.ok((await call(host, { op: "createBucket", bucket })).ok);
  assert.ok((await put(host, "file", "data")).ok);
  const owner = await host.acquireWriter();
  owner.opened();
  try {
    const pending = call(owner.session, { op: "openObject", bucket, key: "file" });
    await Promise.all([owner.drain(), owner.drain()]);
    assert.equal(host.hasWriter, true);
    await assert.rejects(new ContentObjectHost(store).acquireWriter(), { code: "already_open" });
    assert.equal((await pending).error?.code, "closed");
    assert.equal((await call(owner.session, { op: "listBuckets" })).error?.code, "closed");
    assert.deepEqual(await adapter.listProtections(), []);
  } finally { owner.release(); }
  assert.equal(host.hasWriter, false);
  assert.ok((await call(host, { op: "listBuckets" })).ok);
});

for (const resource of ["stage", "read pin"]) {
  test(`writer drain waits for a pending ${resource} on its own session`, async () => {
    const { host, adapter } = await fixture();
    const target = { bucket: "objects", key: "file" };
    assert.ok((await call(host, { op: "createBucket", bucket: target.bucket })).ok);
    assert.ok((await put(host, target.key, "data")).ok);
    const owner = await host.acquireWriter();
    owner.opened();
    const entered = deferred();
    const resume = deferred();
    try {
      const start = await call(owner.session, { op: "startPut", ...target });
      const { token } = start.result as { token: string };
      const stage = adapter.stageChunk.bind(adapter);
      const protect = adapter.protect.bind(adapter);
      const pause = () => { entered.resolve(); return resume.promise; };
      adapter.stageChunk = async (...args) => { await pause(); await stage(...args); };
      adapter.protect = async (...args) => { await pause(); await protect(...args); };
      const pending = resource === "stage"
        ? call(owner.session, { op: "writePut", token }, Uint8Array.of(7))
        : call(owner.session, { op: "openObject", ...target });
      await entered.promise;
      const draining = owner.drain();
      resume.resolve();
      assert.ok((await pending).ok);
      await draining;
      assert.deepEqual(await adapter.listStages(), []);
      assert.deepEqual(await adapter.listProtections(), []);
    } finally { resume.resolve(); owner.release(); }
  });
}

test("a released session cannot resume a paused mutation as an unowned direct write", async () => {
  const { host, adapter } = await fixture();
  const owner = await host.acquireWriter();
  owner.opened();
  const { entered, resume } = adapter.pauseHeadReads();
  const pending = call(owner.session, { op: "createBucket", bucket: "stale" });
  try {
    await entered;
    owner.release();
    resume();
    assert.equal((await pending).error?.code, "closed");
    assert.equal((await adapter.getHead("embedded-object-catalog")).generation, 0);
  } finally { resume(); owner.release(); await adapter.close(); }
});

test("a catalogue grant covers exactly its head and rejects a misdirected snapshot", async () => {
  const { host, store, adapter } = await fixture();
  const alternate = new ContentObjectHost(store, { name: "other" });
  const owner = await host.acquireWriter();
  try {
    const peer = await alternate.acquireWriter();
    peer.opened();
    try {
      assert.ok((await call(peer.session, { op: "createBucket", bucket: "objects" })).ok);
    } finally { peer.release(); }
    const getHead = adapter.getHead.bind(adapter);
    adapter.getHead = () => getHead("embedded-object-catalog");
    await assert.rejects(alternate.acquireWriter(), { code: "persistence_corrupt" });
    adapter.getHead = getHead;
    const next = await alternate.acquireWriter();
    next.release();
  } finally { owner.release(); await adapter.close(); }
});

test("a writer fences unowned publication at the adapter, including through another store", async () => {
  const { host, adapter } = await fixture();
  const competing = new ContentObjectHost(new ContentStore(adapter));
  const owner = await host.acquireWriter();
  owner.opened();
  const request = { op: "createBucket", bucket: "objects" };
  assert.equal((await call(competing, request)).error?.code, "already_open");
  owner.release();
  assert.ok((await call(competing, request)).ok);
});

test("direct cleanup cannot release a session's stage or read pin", async () => {
  const { host, adapter } = await fixture();
  const bucket = "objects";
  await call(host, { op: "createBucket", bucket });
  await put(host, "key", "original");
  const owner = await host.acquireWriter();
  owner.opened();
  try {
    const read = await call(owner.session, { op: "openObject", bucket, key: "key" });
    const start = await call(owner.session, { op: "startPut", bucket, key: "pending" });
    const { token } = start.result as { token: string };
    await call(owner.session, { op: "writePut", token, offset: 0 }, Uint8Array.of(1));
    await call(host, { op: "abortPut", token });
    await call(host, { op: "closeObject", token: (read.result as { token: string }).token });
    assert.deepEqual(await adapter.listStages(), [token]);
    assert.equal((await adapter.listProtections()).length, 1);
    assert.ok((await call(host, { op: "close" })).ok);
    assert.equal(host.hasWriter, true);
    assert.equal(host.hasActiveStage(token), true);
    await owner.drain();
    assert.deepEqual(await adapter.listStages(), []);
    assert.deepEqual(await adapter.listProtections(), []);
  } finally { owner.release(); }
});

test("close attempts all stages and pins and allows retry after a failed release", async () => {
  const { host, adapter } = await fixture();
  await call(host, { op: "createBucket", bucket: "objects" });
  await put(host, "key", "original");
  await call(host, { op: "openObject", bucket: "objects", key: "key" });
  for (const key of ["one", "two"]) {
    const start = await call(host, { op: "startPut", bucket: "objects", key });
    const { token } = start.result as { token: string };
    await call(host, { op: "writePut", token, offset: 0 }, Uint8Array.of(1));
  }
  let fail = true;
  const release = adapter.releaseStage.bind(adapter);
  adapter.releaseStage = async (token) => {
    if (fail) { fail = false; throw new Error("release failed"); }
    return release(token);
  };
  assert.equal((await call(host, { op: "close" })).error?.code, "persistence_error");
  assert.equal((await adapter.listStages()).length, 1);
  assert.equal((await adapter.listProtections()).length, 0);
  assert.ok((await call(host, { op: "close" })).ok);
  assert.deepEqual(await adapter.listStages(), []);
});
for (const conflict of ["writer", "generation"]) {
  test(`publication checks ${conflict} after its last await`, async () => {
    const { host, adapter } = await fixture();
    const peer = new MemoryContentAdapter(adapter.database);
    await peer.open("objects");
    const entered = deferred();
    const resume = deferred();
    const usage = adapter.usage.bind(adapter);
    adapter.usage = async () => { entered.resolve(); await resume.promise; return usage(); };
    const pending = call(host, { op: "createBucket", bucket: "stale" });
    await entered.promise;
    const writer = peer.acquireWriter("embedded-object-catalog");
    try {
      if (conflict === "generation") {
        writer.release();
        const competing = new ContentObjectHost(new ContentStore(peer));
        assert.ok((await call(competing, { op: "createBucket", bucket: "current" })).ok);
      }
      resume.resolve();
      assert.equal((await pending).error?.code, conflict === "writer" ? "already_open" : "persistence_error");
      const buckets = (await call(host, { op: "listBuckets" })).result as { buckets: { name: string }[] };
      assert.deepEqual(buckets.buckets.map(({ name }) => name), conflict === "writer" ? [] : ["current"]);
    } finally { resume.resolve(); writer.release(); await peer.close(); }
  });
}
