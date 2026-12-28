import assert from "node:assert/strict";
import { test } from "node:test";
import { ContentObjectHost } from "../src/content-object-host.js";
import { ContentStore, contentHash } from "../src/content-store.js";
import { BrowserProject } from "../src/project.js";
import { MemoryContentAdapter } from "./content-fixtures.js";
import { deferred } from "./deferred.js";

async function fixture(chunkBytes = 4) {
  const adapter = new MemoryContentAdapter();
  await adapter.open("lifetime");
  const store = new ContentStore(adapter, { chunkBytes, cacheBytes: 16 });
  const project = await BrowserProject.open(store, { projectId: "one" });
  return { adapter, store, project };
}

for (const closed of [false, true]) {
  test(`commit checks ${closed ? "closed" : "aborted"} before touching payload`, async () => {
    const { project } = await fixture();
    if (closed) await project.close();
    let accesses = 0;
    const change = { type: "put" as const, key: "a", get data() { accesses++; return Uint8Array.of(1); } };
    await assert.rejects(project.commit([change], { signal: AbortSignal.abort() }), closed ? { code: "closed" } : { name: "AbortError" });
    assert.equal(accesses, 0);
  });
}

test("queued commits and host writes own their inputs; rejected calls ignore bytes", async () => {
  const { adapter, store, project } = await fixture();
  const host = new ContentObjectHost(store, { maxStreams: 1 });
  async function call(op: string, data = new Uint8Array(), fields = {}) {
    const response = await host.call(JSON.stringify({ version: 2, op, ...fields }), data);
    return JSON.parse(response.metadata);
  }
  const { token } = (await call("startPut", undefined, { bucket: "b", key: "k" })).result;
  const gate = adapter.pauseHeadReads();
  const blocked = call("listBuckets");
  await gate.entered;
  const data = Uint8Array.of(1);
  const commit = project.commit([{ type: "put", key: "a", data }]);
  const first = call("writePut", data, { token, offset: 0 });
  data[0] = 2;
  const second = call("writePut", data, { token, offset: 1 });
  data[0] = 3;
  gate.resume();
  await Promise.all([commit, blocked]);
  assert.ok((await first).ok && (await second).ok);
  assert.deepEqual(await project.read("a"), Uint8Array.of(1));
  assert.equal((await adapter.usage()).chunks, 2);
  assert.equal((await call("writePut", new Uint8Array(262145), { token, offset: 2 })).error.code, "invalid_request");
  const ignored = new Uint8Array(1);
  structuredClone(ignored, { transfer: [ignored.buffer] });
  const closing = call("close");
  const rejected = call("writePut", ignored, { token, offset: 2 });
  assert.ok((await closing).ok);
  assert.equal((await rejected).error.code, "closed");
  assert.deepEqual(await adapter.listStages(), []);
});

test("tiny and empty snapshots never require a chunk-sized scratch buffer", async () => {
  const { store } = await fixture(Number.MAX_SAFE_INTEGER);
  for (const source of [new Uint8Array(), Uint8Array.of(1)]) {
    const { content } = await store.stage(source);
    assert.deepEqual(await store.readRange(content), source);
    async function* parts() { yield source; yield source; }
    const streamed = await store.stage(parts());
    assert.deepEqual(await store.readRange(streamed.content), Uint8Array.from([...source, ...source]));
  }
});

test("concurrent misses share validation but not caller output or descriptor size", async () => {
  const { adapter, store } = await fixture();
  const { content } = await store.stage(Uint8Array.of(1, 2, 3, 4));
  const chunk = content.chunks[0];
  assert.ok(chunk);
  const wrong = { size: 1, chunks: [{ hash: chunk.hash, size: 1 }] };
  const bad = assert.rejects(store.readRange(wrong), { code: "persistence_corrupt" });
  const [first, second] = await Promise.all([store.readRange(content), store.readRange(content)]);
  await bad;
  first[0] = 99;
  assert.equal(second[0], 1);
  assert.equal((await store.usage()).cacheBytes, 4);
  assert.equal(adapter.chunkReads, 1);
});

test("clear fences pending reads; failed reads can be retried", async () => {
  const { adapter, store } = await fixture();
  const { content } = await store.stage(Uint8Array.of(1));
  const read = adapter.getChunk.bind(adapter);
  const entered = deferred(), resume = deferred();
  adapter.getChunk = async hash => { entered.resolve(); await resume.promise; return read(hash); };
  const pending = store.readRange(content);
  await entered.promise;
  store.clearCache();
  resume.resolve();
  await pending;
  assert.equal((await store.usage()).cacheBytes, 0);
  adapter.getChunk = async () => { throw new Error("refused"); };
  await assert.rejects(store.readRange(content), /refused/);
  adapter.getChunk = read;
  assert.deepEqual(await store.readRange(content), Uint8Array.of(1));
});

test("abort releases a paused pin; close drains only this project's readers", async () => {
  const { adapter, store, project } = await fixture();
  const peer = await BrowserProject.open(store, { projectId: "one" });
  await project.commit([{ type: "put", key: "a", data: new Uint8Array(8) }]);
  const controller = new AbortController();
  const a = project.stream("a", { signal: controller.signal })[Symbol.asyncIterator]();
  const b = project.stream("a")[Symbol.asyncIterator]();
  const c = peer.stream("a")[Symbol.asyncIterator]();
  await Promise.all([a.next(), b.next(), c.next()]);
  assert.equal((await adapter.listProtections()).length, 3);
  controller.abort();
  await project.status();
  assert.equal((await adapter.listProtections()).length, 2);
  await project.close();
  assert.equal((await adapter.listProtections()).length, 1);
  await assert.rejects(a.next(), { name: "AbortError" });
  await assert.rejects(b.next(), { code: "closed" });
  assert.equal((await c.next()).done, false);
  await c.return?.();
  assert.deepEqual(await adapter.listProtections(), []);
});

test("close joins an opening reader and retries a refused release", async () => {
  const { adapter, project } = await fixture();
  await project.commit([{ type: "put", key: "a", data: Uint8Array.of(1) }]);
  const reader = project.stream("a")[Symbol.asyncIterator]();
  const gate = adapter.pauseHeadReads();
  const next = reader.next();
  await gate.entered;
  const protect = adapter.protect.bind(adapter);
  let failures = 1;
  adapter.protect = async (name, ids, options) => {
    if (!ids.length && failures-- > 0) throw new Error("release refused");
    await protect(name, ids, options);
  };
  const closed = project.close();
  gate.resume();
  const outcomes = await Promise.allSettled([closed, next]);
  assert.ok(outcomes.some(result => result.status === "rejected" && result.reason.message === "release refused"));
  await project.close();
  assert.deepEqual(await adapter.listProtections(), []);
});

test("abort while queued drops the write without publishing or affecting the next commit", async () => {
  const { project, adapter } = await fixture();
  const gate = adapter.pauseHeadReads();
  const blocked = project.status();
  await gate.entered;
  const controller = new AbortController();
  const write = project.commit([{ type: "put", key: "cancelled", data: Uint8Array.of(4) }], { signal: controller.signal });
  controller.abort();
  gate.resume();
  await blocked;
  await assert.rejects(write, { name: "AbortError" });
  await project.commit([{ type: "put", key: "kept", data: Uint8Array.of(5) }]);
  assert.deepEqual((await project.listFiles()).map(file => file.key), ["kept"]);
});

test("closed readers release all pins even if one release is refused", async () => {
  const { adapter, project } = await fixture();
  await project.commit([{ type: "put", key: "a", data: new Uint8Array(8) }]);
  const readers = [project.stream("a"), project.stream("a")].map(stream => stream[Symbol.asyncIterator]());
  await Promise.all(readers.map(reader => reader.next()));
  const protect = adapter.protect.bind(adapter);
  let refuse = true;
  adapter.protect = async (...args) => {
    if (refuse) { refuse = false; throw new Error("release refused"); }
    await protect(...args);
  };
  await assert.rejects(project.close(), /release refused/);
  assert.equal((await adapter.listProtections()).length, 1);
  await project.close();
  assert.deepEqual(await adapter.listProtections(), []);
  await Promise.all(readers.map(reader => reader.return?.()));
});

test("revoking a writer drops snapshots behind a blocked caller without draining its queue", async () => {
  const { adapter, store } = await fixture();
  const host = new ContentObjectHost(store);
  const writer = await host.acquireWriter();
  writer.opened();
  const session = writer.session;
  const call = (op: string, fields = {}, data = new Uint8Array()) =>
    session.call(JSON.stringify({ version: 2, op, ...fields }), data);
  const { token } = JSON.parse((await call("startPut", { bucket: "b", key: "k" })).metadata).result;
  const gate = adapter.pauseHeadReads();
  const blocked = host.call(JSON.stringify({ version: 2, op: "listBuckets" }), new Uint8Array());
  await gate.entered;
  try {
    const input = new Uint8Array(256 * 1024);
    const writes = Array.from({ length: 4 }, (_, i) => call("writePut", { token, offset: i * input.length }, input));
    const oversized = call("writePut", { token }, new Uint8Array(input.length + 1));
    const invalid = call("writePut", { token: "missing" }, input);
    assert.equal(session["queuedWrites"].size, 4);
    await writer.drain();
    writer.release();
    assert.equal(session["queuedWrites"].size, 0);
    gate.resume();
    for (const response of await Promise.all([...writes, oversized, invalid])) {
      assert.equal(JSON.parse(response.metadata).error.code, "closed");
    }
    assert.deepEqual(await adapter.listStages(), []);
  } finally {
    gate.resume();
    await blocked;
  }
});

test("immediate abort rejects empty and one-byte stages and releases only owned stages", async () => {
  const { store, adapter } = await fixture();
  const release = adapter.releaseStage.bind(adapter);
  const released: string[] = [];
  adapter.releaseStage = async id => { released.push(id); await release(id); };
  for (const length of [0, 1]) {
    for (const stageId of [undefined, "caller"]) {
      const controller = new AbortController();
      const pending = store.stage(new Uint8Array(length), { signal: controller.signal, stageId });
      controller.abort();
      await assert.rejects(pending, { name: "AbortError" });
      assert.deepEqual(await adapter.listStages(), []);
    }
  }
  assert.equal(released.length, 2);
  assert.ok(!released.includes("caller"));
  assert.equal((await adapter.usage()).chunks, 0);
});

test("content hash uses the visible view and snapshots shared or resizable inputs", async (t) => {
  const expected = await contentHash(Uint8Array.of(1, 2, 3));
  const digest = crypto.subtle.digest.bind(crypto.subtle);
  const seen: BufferSource[] = [];
  t.mock.method(crypto.subtle, "digest", (algorithm: AlgorithmIdentifier, data: BufferSource) => {
    seen.push(data);
    return digest(algorithm, data);
  });
  for (const buffer of [new ArrayBuffer(5), new SharedArrayBuffer(5), Reflect.construct(ArrayBuffer, [5, { maxByteLength: 8 }])]) {
    const bytes = new Uint8Array(buffer, 1, 3);
    bytes.set([1, 2, 3]);
    const result = contentHash(bytes);
    bytes.fill(9);
    assert.equal(await result, expected);
    const input = seen.shift();
    assert.ok(input instanceof Uint8Array && input.buffer instanceof ArrayBuffer);
    assert.equal(input === bytes, buffer instanceof ArrayBuffer && !("resizable" in buffer && buffer.resizable));
  }
  const detached = Uint8Array.of(1);
  structuredClone(detached.buffer, { transfer: [detached.buffer] });
  await assert.rejects(contentHash(detached), TypeError);
});

test("queued byte puts hand off one private snapshot; public stage still copies", async () => {
  const { adapter, store, project } = await fixture();
  const input = Buffer.from([0, 1, 2, 3, 4, 5]).subarray(1, 5);
  const expected = Uint8Array.of(1, 2, 3, 4);
  const stage = store.stage.bind(store);
  const handoffs: Parameters<ContentStore["stage"]>[0][] = [];
  store.stage = (source, options) => {
    handoffs.push(source);
    return stage(source, options);
  };
  const host = new ContentObjectHost(store);
  const send = async (op: string, fields = {}, data: Uint8Array = new Uint8Array()) =>
    JSON.parse((await host.call(JSON.stringify({ version: 2, op, ...fields }), data)).metadata);
  const { token } = (await send("startPut", { bucket: "b", key: "k" })).result;
  const write = send("writePut", { token, offset: 0 }, input);
  const commit = project.commit([{ type: "put", key: "a", data: input }]);
  const direct = stage(input);
  input.fill(9);
  assert.ok((await write).ok);
  await commit;
  assert.deepEqual(await project.read("a"), expected);
  assert.deepEqual(await store.readRange((await direct).content), expected);
  assert.equal((await adapter.usage()).chunks, 1);
  assert.equal(handoffs.length, 2);
  for (const source of handoffs) await assert.rejects(stage(source), /already consumed/);
  assert.ok((await send("abortPut", { token })).ok);
  await adapter.releaseStage((await direct).stageId);
  await project.close();
  await send("close");
  await adapter.close();
});

test("adapter handoff keeps exact chunk lengths if the adapter transfers its bytes", async () => {
  const { adapter, project } = await fixture(3);
  const save = adapter.stageChunk.bind(adapter);
  adapter.stageChunk = (id, hash, bytes) => {
    const moved = structuredClone(bytes, { transfer: [bytes.buffer] });
    return save(id, hash, moved);
  };
  const data = Uint8Array.of(1, 2, 3, 4, 5);
  await project.commit([{ type: "put", key: "a", data }]);
  assert.deepEqual(await project.read("a"), Uint8Array.of(1, 2, 3, 4, 5));
  assert.equal(data.byteLength, 5);
  await project.close();
  await adapter.close();
});

test("host writes check the intrinsic size and preserve the next legal offset", async () => {
  const { store, adapter } = await fixture(262144);
  const host = new ContentObjectHost(store);
  const start = { version: 2, op: "startPut", bucket: "b", key: "k" };
  const { token } = JSON.parse((await host.call(JSON.stringify(start), new Uint8Array())).metadata).result;
  const put = JSON.stringify({ version: 2, op: "writePut", token, offset: 0 });
  const large = new Uint8Array(262145);
  Object.defineProperty(large, "byteLength", { value: 1 });
  const small = Uint8Array.of(2, 3);
  Object.defineProperty(small, "byteLength", { value: 262145 });
  try {
    assert.equal(JSON.parse((await host.call(put, large)).metadata).error.code, "invalid_request");
    assert.deepEqual(await adapter.listStages(), []);
    const gone = Uint8Array.of(1);
    structuredClone(gone, { transfer: [gone.buffer] });
    assert.equal(JSON.parse((await host.call(put, gone)).metadata).error.code, "invalid_request");
    assert.ok(JSON.parse((await host.call(put, small)).metadata).ok);
    assert.equal((await adapter.usage()).chunks, 1);
  } finally {
    await host.call(JSON.stringify({ version: 2, op: "close" }), new Uint8Array());
  }
});

test("stream staging preserves genuine empty parts and rejects unavailable spans", async () => {
  const { store, adapter } = await fixture();
  const input = Uint8Array.of(1, 2, 3);
  Object.defineProperty(input, "byteLength", { value: 0 });
  async function* stream() { yield new Uint8Array(); yield input; }
  const ref = await store.stage(stream());
  assert.deepEqual(await store.readRange(ref.content), Uint8Array.of(1, 2, 3));
  await adapter.releaseStage(ref.stageId);
  structuredClone(input, { transfer: [input.buffer] });
  await assert.rejects(store.stage(stream()), TypeError);
  assert.deepEqual(await adapter.listStages(), []);
});

for (const mode of ["range", "stream"]) {
  test(`${mode} keeps the validated chunk identities while the first read is pending`, async () => {
    const { store, adapter } = await fixture();
    const { content } = await store.stage(Uint8Array.of(1, 2, 3, 4, 5, 6, 7, 8));
    const entered = deferred(), resume = deferred();
    const get = adapter.getChunk.bind(adapter);
    adapter.getChunk = async hash => { entered.resolve(); await resume.promise; return get(hash); };
    const stream = async () => {
      const output: number[] = [];
      for await (const chunk of store.stream(content, { start: 2, end: 6 })) output.push(...chunk);
      return Uint8Array.from(output);
    };
    const pending = mode === "range" ? store.readRange(content, 2, 6) : stream();
    await entered.promise;
    const [first, second] = content.chunks;
    assert.ok(first && second);
    second.hash = first.hash;
    resume.resolve();
    assert.deepEqual(await pending, Uint8Array.of(3, 4, 5, 6));
  });
}

test("range returns a caller-owned buffer without intermediary copies of cached chunks", async (t) => {
  const { store } = await fixture();
  const input = Uint8Array.of(1, 2, 3, 4, 5, 6);
  const { content } = await store.stage(input);
  await store.readRange(content);
  const slice = t.mock.method(Uint8Array.prototype, "slice");
  const selected = await store.readRange(content, 1, 5);
  assert.equal(slice.mock.callCount(), 0);
  assert.deepEqual(selected, Uint8Array.of(2, 3, 4, 5));
  selected.fill(9);
  for await (const bytes of store.stream(content)) bytes.fill(7);
  assert.deepEqual(await store.readRange(content), input);
});

test("admit only actual adapter spans of the requested size into hashing and cache", async (t) => {
  const { store, adapter } = await fixture();
  const real = Uint8Array.of(1, 2, 3, 4);
  const hash = await contentHash(real);
  const digest = t.mock.method(crypto.subtle, "digest");
  Object.defineProperty(real, "byteLength", { value: 1 });
  adapter.getChunk = async () => real;
  const read = (size: number) => store.readRange({ size, chunks: [{ hash, size }] });
  await assert.rejects(read(1), { code: "persistence_corrupt" });
  assert.equal(digest.mock.callCount(), 0);
  assert.equal((await store.usage()).cacheBytes, 0);
  assert.deepEqual(await read(4), Uint8Array.of(1, 2, 3, 4));
  assert.equal(digest.mock.callCount(), 1);
  store.clearCache();
  structuredClone(real, { transfer: [real.buffer] });
  await assert.rejects(read(4), { code: "persistence_corrupt" });
});

test("empty ranges perform no reads and still validate descriptors outside the window", async () => {
  const { adapter, store } = await fixture();
  const { content } = await store.stage(Uint8Array.of(1, 2, 3, 4, 5));
  assert.equal((await store.readRange(content, 2, 2)).length, 0);
  const stream = store.stream(content, { start: 3, end: 3 })[Symbol.asyncIterator]();
  assert.equal((await stream.next()).done, true);
  const second = content.chunks[1];
  assert.ok(second);
  second.hash = "invalid";
  await assert.rejects(store.readRange(content, 0, 1), { code: "persistence_corrupt" });
  await assert.rejects(store.readRange(content, 2, 2), { code: "persistence_corrupt" });
  assert.equal(adapter.chunkReads, 0);
});

test("empty windows of populated content observe cancellation after validating the selection", async () => {
  const { store, adapter } = await fixture();
  const { content } = await store.stage(Uint8Array.of(1, 2, 3, 4, 5));
  const reason = new Error("stop before reading");
  const signal = AbortSignal.abort(reason);
  const read = (value: typeof content, start: number, end = start) =>
    store.stream(value, { start, end, signal })[Symbol.asyncIterator]().next();
  for (const at of [0, 2, content.size]) await assert.rejects(read(content, at), error => error === reason);
  await assert.rejects(read(content, 1, 0), RangeError);
  await assert.rejects(read({ ...content, size: 1 }, 0), { code: "persistence_corrupt" });
  assert.equal((await read({ size: 0, chunks: [] }, 0)).done, true);
  assert.equal(adapter.chunkReads, 0);
});
