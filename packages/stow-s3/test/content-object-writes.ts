import { deferred } from "./deferred.js";
import assert from "node:assert/strict";
import { test } from "node:test";
import { setImmediate } from "node:timers/promises";
import { ContentStore } from "../src/content-store.js";
import { ContentObjectHost } from "../src/content-object-host.js";
import { callObjectHost as call, objectHostFixture as fixture } from "./content-fixtures.js";

const writeChunk = new Uint8Array(256 * 1024);

async function startWrite(host: ContentObjectHost, key: string) {
  const start = await call(host, { op: "startPut", bucket: "objects", key });
  assert.ok(start.ok);
  const { token } = start.result as { token: string };
  const write = (offset: number, data = new Uint8Array()) => call(host, { op: "writePut", token, offset }, data);
  return { token, write };
}

type WriteReply = ReturnType<typeof call>;

async function expectBackpressure(pending: WriteReply) {
  const reply = await Promise.race([pending, setImmediate()]);
  assert.ok(reply, "backpressure must settle while the store queue is blocked");
  assert.equal(reply.version, 2);
  assert.equal(reply.ok, false);
  assert.equal(reply.error?.code, "backpressure");
  assert.equal(reply.data, undefined);
}

async function expectWrites(pending: WriteReply[]) {
  for (const reply of await Promise.all(pending)) assert.ok(reply.ok, reply.error?.code);
}

// Observe typed-array copies of this span, ignoring borrowed views. Restore the
// constructor before yielding so no other task runs with the probe installed.
function observeCopy(input: Uint8Array, submit: () => WriteReply) {
  const original = Uint8Array;
  let copied = false;
  globalThis.Uint8Array = new Proxy(original, {
    construct(target, args) {
      const source = args[0];
      if (source instanceof original && source.buffer === input.buffer) copied = true;
      return Reflect.construct(target, args);
    },
  });
  try {
    const reply = submit();
    return { reply, copied };
  } finally { globalThis.Uint8Array = original; }
}

test("writePut enforces 4 MiB before copying across hosts, stores and writer sessions on one adapter, including active writes", async () => {
  const { adapter } = await fixture();
  const host = new ContentObjectHost(new ContentStore(adapter));
  const peer = new ContentObjectHost(new ContentStore(adapter));
  const owner = await host.acquireWriter();
  owner.opened();
  const entered = deferred(), resume = deferred();
  try {
    const active = await startWrite(owner.session, "active");
    const queued = await startWrite(host, "queued");
    const probe = await startWrite(peer, "probe");
    const stage = adapter.stageChunk.bind(adapter);
    adapter.stageChunk = async () => {
      adapter.stageChunk = stage;
      entered.resolve();
      await resume.promise;
      throw new Error("injected stage failure");
    };
    const first = active.write(0, writeChunk);
    await entered.promise;
    const pending = Array.from({ length: 14 }, (_, i) => queued.write(i * writeChunk.length, writeChunk));
    const last = observeCopy(writeChunk, () => queued.write(14 * writeChunk.length, writeChunk));
    assert.ok(last.copied, "the copy probe must see an admitted snapshot");
    const one = Uint8Array.of(1);
    const excess = observeCopy(one, () => queued.write(15 * writeChunk.length, one));
    assert.equal(excess.copied, false);
    await expectBackpressure(excess.reply);
    await expectBackpressure(probe.write(0, one));
    const empty = Array.from({ length: 240 }, () => queued.write(15 * writeChunk.length));
    await expectBackpressure(active.write(0));

    const independent = await fixture();
    const other = await startWrite(independent.host, "independent");
    assert.ok((await other.write(0, one)).ok);
    assert.ok((await call(independent.host, { op: "close" })).ok);

    resume.resolve();
    assert.equal((await first).error?.code, "persistence_error");
    assert.ok((await active.write(0, writeChunk)).ok);
    await expectWrites([...pending, last.reply, ...empty]);
    assert.ok((await queued.write(15 * writeChunk.length, one)).ok);
    await expectWrites(Array.from({ length: 16 }, (_, i) => probe.write(i * writeChunk.length, writeChunk)));
    await owner.drain();
    for (const endpoint of [host, peer]) assert.ok((await call(endpoint, { op: "close" })).ok);
  } finally { resume.resolve(); owner.release(); }
});

test("writePut counts zero-byte snapshots toward 256 operations across tokens and restores every slot on settlement", async () => {
  const { host, adapter } = await fixture();
  const first = await startWrite(host, "first");
  const second = await startWrite(host, "second");
  const gate = adapter.pauseHeadReads();
  const blocked = call(host, { op: "listBuckets" });
  await gate.entered;
  try {
    const pending = Array.from({ length: 256 }, (_, i) => (i % 2 ? first : second).write(0));
    await expectBackpressure(first.write(0));
    const one = Uint8Array.of(1);
    const excess = observeCopy(one, () => second.write(0, one));
    assert.equal(excess.copied, false);
    await expectBackpressure(excess.reply);
    gate.resume();
    assert.ok((await blocked).ok);
    await expectWrites(pending);
    await expectWrites(Array.from({ length: 256 }, () => second.write(0)));
    assert.ok((await first.write(0, one)).ok);
    assert.ok((await call(host, { op: "close" })).ok);
  } finally { gate.resume(); }
});

for (const limit of ["bytes", "slots"]) {
  test(`writer drain frees queued writePut ${limit} immediately and late settlement preserves another store's reservations`, async () => {
    const { host, adapter } = await fixture();
    const peer = new ContentObjectHost(new ContentStore(adapter));
    const owner = await host.acquireWriter();
    owner.opened();
    const gate = adapter.pauseHeadReads();
    let resumePeer: (() => void) | undefined;
    try {
      const old = await startWrite(owner.session, "old");
      const live = await startWrite(peer, "live");
      const blocked = call(host, { op: "listBuckets" });
      await gate.entered;
      const peerGate = adapter.pauseHeadReads();
      resumePeer = peerGate.resume;
      const peerBlocked = call(peer, { op: "listBuckets" });
      await peerGate.entered;
      const stale = old.write(0, writeChunk);
      await owner.drain();
      const data = limit === "bytes" ? writeChunk : new Uint8Array();
      const count = limit === "bytes" ? 16 : 256;
      const full = Array.from({ length: count }, (_, i) => live.write(i * data.length, data));
      gate.resume();
      assert.ok((await blocked).ok);
      assert.equal((await stale).error?.code, "closed");
      await expectBackpressure(live.write(count * data.length, data));
      peerGate.resume();
      assert.ok((await peerBlocked).ok);
      await expectWrites(full);
      assert.ok((await call(peer, { op: "close" })).ok);
    } finally { gate.resume(); resumePeer?.(); owner.release(); }
  });
}

for (const op of ["commitPut", "abortPut"]) {
  test(`captured writePut calls behind successful ${op} drain in order without disturbing another token`, async () => {
    const { host, adapter } = await fixture();
    assert.ok((await call(host, { op: "createBucket", bucket: "objects" })).ok);
    const retiring = await startWrite(host, "retiring");
    const live = await startWrite(host, "live");
    const entered = deferred(), resume = deferred();
    const stage = adapter.stageChunk.bind(adapter);
    adapter.stageChunk = async (...args) => {
      entered.resolve();
      await resume.promise;
      await stage(...args);
    };
    try {
      const order: string[] = [];
      const terminal = call(host, { op, token: retiring.token, size: 0, etag: '"empty"', lastModified: new Date().toISOString() })
        .then(reply => { order.push(op); return reply; });
      const blocked = live.write(0, Uint8Array.of(7));
      const writes = [0, 1].map(i => retiring.write(i, Uint8Array.of(i))
        .then(reply => { order.push(String(i)); return reply; }));
      const survivor = live.write(1, Uint8Array.of(8)).then(reply => { order.push("live"); return reply; });
      assert.ok((await terminal).ok);
      await entered.promise;
      // The active write, two stale captures and survivor still own four slots.
      const empty = Array.from({ length: 252 }, () => live.write(2));
      await expectBackpressure(live.write(2));
      assert.deepEqual(order, [op]);
      resume.resolve();
      assert.ok((await blocked).ok);
      for (const reply of await Promise.all(writes)) assert.equal(reply.error?.code, "invalid_request");
      assert.ok((await survivor).ok);
      await expectWrites(empty);
      assert.deepEqual(order, [op, "0", "1", "live"]);
      assert.deepEqual(await adapter.listStages(), [live.token]);
      assert.ok((await call(host, { op: "close" })).ok);
    } finally { resume.resolve(); }
  });
}

test("raw staging keeps failed aborts charged and frees only the confirmed token", async () => {
  const { adapter } = await fixture();
  const host = new ContentObjectHost(new ContentStore(adapter));
  const a = await startWrite(host, "a"), b = await startWrite(host, "b");
  const one = Uint8Array.of(1);
  try {
    // Reusing a single chunk keeps the physical store small. Logical staging
    // must account for each occurrence even when the adapter deduplicates.
    for (let i = 0; i < 256; i++) assert.ok((await a.write(i * writeChunk.length, writeChunk)).ok);
    assert.equal((await b.write(0, one)).error?.code, "quota_exceeded");
    const release = adapter.releaseStage.bind(adapter);
    adapter.releaseStage = async () => { throw new Error("release refused"); };
    const abort = () => call(host, { op: "abortPut", token: a.token });
    assert.equal((await abort()).error?.code, "persistence_error");
    adapter.releaseStage = release;
    assert.equal((await b.write(0, one)).error?.code, "quota_exceeded");
    assert.ok((await abort()).ok);
    assert.ok((await b.write(0, one)).ok);
    assert.deepEqual(await adapter.listStages(), [b.token]);
  } finally { await call(host, { op: "close" }); await adapter.close(); }
});

test("partially persisted chunks stay charged until abort is confirmed", async () => {
  const { adapter, host } = await fixture();
  const writer = await host.acquireWriter();
  writer.opened(8);
  const session = writer.session;
  const original = adapter.stageChunk.bind(adapter);
  const release = adapter.releaseStage.bind(adapter);
  try {
    const a = await startWrite(session, "a"), b = await startWrite(session, "b");
    let calls = 0;
    adapter.stageChunk = async (...args) => {
      if (++calls === 2) throw new Error("second chunk failed");
      await original(...args);
    };
    assert.equal((await a.write(0, new Uint8Array(8))).error?.code, "persistence_error");
    assert.equal((await adapter.usage()).physicalBytes, 4);
    assert.equal((await a.write(0, new Uint8Array(8).fill(1))).error?.code, "quota_exceeded");
    assert.equal((await b.write(0, Uint8Array.of(2))).error?.code, "quota_exceeded");
    assert.equal(calls, 2);
    adapter.releaseStage = async () => { throw new Error("release refused"); };
    const abort = () => call(session, { op: "abortPut", token: a.token });
    assert.equal((await abort()).error?.code, "persistence_error");
    assert.equal((await b.write(0, Uint8Array.of(3))).error?.code, "quota_exceeded");
    adapter.releaseStage = release;
    assert.ok((await abort()).ok);
    assert.ok((await b.write(0, new Uint8Array(8))).ok);
  } finally {
    adapter.releaseStage = release;
    await writer.drain();
    writer.release();
    await adapter.close();
  }
});
