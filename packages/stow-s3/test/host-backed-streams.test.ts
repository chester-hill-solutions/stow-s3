import "./writer-cleanup.js";
import "./replacement-budget.js";
import "./terminal-streams.js";
import assert from "node:assert/strict";
import { access } from "node:fs/promises";
import { test, type TestContext } from "node:test";
import { setImmediate } from "node:timers/promises";
import { WorkerEmbeddedHost } from "../dist/worker-host.js";
import { serveEmbeddedWorker } from "../dist/worker-server.js";
import { isRecord, workerMetadata } from "../dist/worker-protocol.js";
import { AsyncEmbeddedStow } from "../dist/async-embedded.js";
import { EmbeddedStowError, type BridgeObject } from "../dist/embedded.js";
import { loadNodeWasmHost } from "../dist/node-wasm-host.js";
import { BrowserPersistenceError } from "../src/browser-types.js";
import { ContentStore } from "../src/content-store.js";
import { MemoryContentAdapter } from "./content-fixtures.js";
import { deferred } from "./deferred.js";
import { hasCode, jspiSkip, openHostStreams, response, workerConnection } from "./wasm-host-fixture.js";

const readObject = { bucket: "assets", key: "key", size: 1, etag: "etag" };

function streamRuntime(cleanup: () => Promise<void>, calls: unknown[] = [], object: Partial<BridgeObject> = readObject): AsyncEmbeddedStow {
  return AsyncEmbeddedStow.attach({
    callBinary: async (metadata: string) => {
      const request: Record<string, unknown> = JSON.parse(metadata);
      calls.push(request.op);
      if (request.op === "openObjectRead") return response({ token: "read", object });
      if (request.op === "openObjectWrite") return response({ token: "write" });
      if (request.op === "abortObjectWrite" || request.op === "closeObjectRead") {
        assert.equal(request.token, request.op === "abortObjectWrite" ? "write" : "read");
        await cleanup();
      }
      if (request.op === "readObjectChunk") return response({ eof: true }, new Uint8Array([7]));
      return response(null);
    },
  }, 1, { backend: "memory", maxBytes: 1024, maxObjects: 16, persistent: false, multipart: false, upstream: false });
}

test("cancelling during stream open aborts the granted token before pulling input", async () => {
  const abort = new AbortController();
  const calls: string[] = [];
  const runtime = AsyncEmbeddedStow.attach({
    async callBinary(metadata, _data, options) {
      assert.equal(options?.signal, undefined);
      const { op, token } = JSON.parse(metadata);
      calls.push(op);
      if (op === "openObjectWrite") { abort.abort(); return response({ token: "write" }); }
      if (op === "abortObjectWrite") assert.equal(token, "write");
      return response(null);
    },
  }, 1, { backend: "memory", maxBytes: 1, maxObjects: 1, persistent: false, multipart: false, upstream: false });
  async function* source() { calls.push("pull"); yield Uint8Array.of(7); }
  await assert.rejects(runtime.putObjectStream("assets", "key", source(), { size: 1, signal: abort.signal }), { name: "AbortError" });
  await runtime.close();
  assert.deepEqual(calls, ["openObjectWrite", "abortObjectWrite", "close"]);
});

test("direct write preserves both the source failure and refused abort", async () => {
  const failure = new Error("source failed");
  const refusal = new EmbeddedStowError("runtime_error", "abort refused");
  const runtime = streamRuntime(async () => { throw refusal; });
  async function* source() { yield Uint8Array.of(1); throw failure; }
  await assert.rejects(runtime.putObjectStream("assets", "key", source(), { size: 1 }), (error: unknown) => {
    assert.ok(error instanceof AggregateError);
    assert.ok(error.errors.includes(failure) && error.errors.includes(refusal));
    return true;
  });
  await runtime.close();
});

for (const [object, code] of [[{}, "protocol"], [{ ...readObject, data: "!!!!" }, "invalid_data"]] as const) {
  test(`direct read releases the malformed grant on ${code}`, async () => {
    const calls: unknown[] = [];
    const runtime = streamRuntime(async () => {}, calls, object);
    await assert.rejects(runtime.getObjectStream("assets", "key"), hasCode(code));
    assert.deepEqual(calls, ["openObjectRead", "closeObjectRead"]);
    await runtime.close();
  });
}

test("direct read dispatch precedes an immediate runtime close", async () => {
  const calls: unknown[] = [];
  const runtime = streamRuntime(async () => {}, calls);
  const opening = runtime.getObjectStream("assets", "key");
  await Promise.all([opening, runtime.close()]);
  assert.deepEqual(calls, ["openObjectRead", "close"]);
});

test("direct read recovery admits one cancellable waiter and rejects concurrent streams", { timeout: 5000 }, async () => {
  const entered = deferred();
  const resume = deferred();
  const calls: unknown[] = [];
  let refusing = true;
  const runtime = streamRuntime(async () => {
    if (refusing) throw new EmbeddedStowError("runtime_error", "release refused");
    entered.resolve();
    await resume.promise;
  }, calls, {});
  try {
    await assert.rejects(runtime.getObjectStream("assets", "key"));
    refusing = false;
    calls.length = 0;
    const abort = new AbortController();
    const owner = runtime.getObjectStream("assets", "key", { signal: abort.signal });
    await Promise.race([entered.promise, owner]);
    const read = runtime.getObjectStream("assets", "key");
    abort.abort();
    const write = runtime.putObjectStream("assets", "key", Uint8Array.of(7), { size: 1 });
    const settled = Promise.all([
      assert.rejects(owner, { name: "AbortError" }),
      assert.rejects(read, hasCode("backpressure")),
      assert.rejects(write, hasCode("backpressure")),
    ]);
    assert.ok(await Promise.race([settled, setImmediate()]), "admission waited for the stalled release");
    resume.resolve();
    await setImmediate();
    assert.deepEqual(calls, ["closeObjectRead"]);
  } finally {
    resume.resolve();
    await runtime.close();
  }
});

test("failed stream cleanup remains visible and can be retried", async () => {
  let closes = 0;
  const runtime = streamRuntime(async () => {
    if (closes++ === 0) throw new EmbeddedStowError("backpressure", "busy");
  });
  const reader = await runtime.getObjectStream("assets", "key");
  await assert.rejects(reader.close(), hasCode("backpressure"));
  const chunks: Uint8Array[] = [];
  for await (const chunk of reader.chunks) chunks.push(chunk);
  assert.deepEqual(chunks, [new Uint8Array([7])]);
  await reader.close();
  assert.equal(closes, 2);
  await runtime.close();
});

test("stream close shares pending and completed cleanup and stops new reads", async () => {
  const gate = deferred();
  const calls: unknown[] = [];
  const runtime = streamRuntime(() => gate.promise, calls);
  const reader = await runtime.getObjectStream("assets", "key");
  const first = reader.close();
  assert.equal(reader.close(), first);
  const iterator = reader.chunks[Symbol.asyncIterator]();
  const next = iterator.next();
  gate.resolve();
  await first;
  assert.equal((await next).done, true);
  assert.equal(reader.close(), first);
  assert.deepEqual(calls, ["openObjectRead", "closeObjectRead"]);
  await runtime.close();
});

function blockedSource() {
  const blocked = deferred();
  const resume = deferred();
  const closed = deferred();
  const source: AsyncIterable<Uint8Array> = {
    [Symbol.asyncIterator]() {
      let first = true;
      return {
        async next(): Promise<IteratorResult<Uint8Array>> {
          if (first) {
            first = false;
            return { done: false, value: Uint8Array.of(1) };
          }
          blocked.resolve();
          await resume.promise;
          throw new Error("late pull failure");
        },
        async return() {
          closed.resolve();
          await resume.promise;
          throw new Error("late return failure");
        },
      };
    },
  };
  return { source, blocked: blocked.promise, closed: closed.promise, resume: resume.resolve };
}

test("blocked source cancellation frees the upload reservation before the source settles", { timeout: 5000 }, async () => {
  const wasm = await loadNodeWasmHost();
  const runtime = await AsyncEmbeddedStow.open({ callBinary: (request, data) => wasm.callBinaryAsync(request, data) }, { maxBytes: 2, maxObjects: 1 });
  const input = blockedSource();
  const abort = new AbortController();
  try {
    await runtime.createBucket("assets");
    const write = runtime.putObjectStream("assets", "key", input.source, { size: 2, signal: abort.signal });
    await input.blocked;
    const reason = new Error("stop uploading");
    abort.abort(reason);
    await assert.rejects(write, (error) => error === reason);
    await input.closed;
    assert.deepEqual(await runtime.usage(), { bytes: 0, objects: 0 });
    await runtime.putObjectStream("assets", "key", Uint8Array.of(3, 4), { size: 2 });
  } finally {
    input.resume();
    await runtime.close();
    await wasm.close();
  }
});

test("blocked source cancellation releases the content stage before the source settles", { timeout: 5000 }, async () => {
  const adapter = new MemoryContentAdapter();
  await adapter.open("blocked");
  const store = new ContentStore(adapter, { chunkBytes: 1 });
  const input = blockedSource();
  const abort = new AbortController();
  try {
    const stage = store.stage(input.source, { signal: abort.signal });
    await input.blocked;
    assert.equal((await adapter.listStages()).length, 1);
    abort.abort();
    await assert.rejects(stage, { name: "AbortError" });
    await input.closed;
    assert.deepEqual(await adapter.listStages(), []);
    const retry = await store.stage(Uint8Array.of(2));
    await adapter.releaseStage(retry.stageId);
  } finally {
    input.resume();
    await adapter.close();
  }
});

test("real Blood host streams preserve snapshots, avoid lifetime locks, and free reservations on cancellation", { skip: jspiSkip }, async (t) => {
  try { await access(new URL("../dist/stow-runtime.wasm", import.meta.url)); } catch {
    if (process.env.CI) throw new Error("packaged WASM asset is missing in CI");
    t.skip("WASM asset is built by the WASM test target");
    return;
  }
  const adapter = new MemoryContentAdapter();
  const { wasm, content, runtime } = await openHostStreams(adapter);
  try {
    await runtime.createBucket("assets");
    await runtime.putObject("assets", "base", new Uint8Array([1, 2, 3, 4]));
    const base = await runtime.headObject("assets", "base");
    for (const conditions of [{ ifNoneMatch: base.etag }, { ifNoneMatch: `W/${base.etag}` }, { ifMatch: `W/${base.etag}` }]) {
      await assert.rejects(runtime.putObject("assets", "base", new Uint8Array([1, 2, 3, 4]), conditions), { code: "precondition_failed" });
    }
    // A tag is opaque: a case-changed one names a different representation, so
    // it does not satisfy If-Match.
    await assert.rejects(runtime.putObject("assets", "base", new Uint8Array([1, 2, 3, 4]), { ifMatch: base.etag.slice(1, -1).toUpperCase() }), { code: "precondition_failed" });
    for (const ifMatch of ["*", `"other", ${base.etag}`]) {
      await runtime.putObject("assets", "base", new Uint8Array([1, 2, 3, 4]), { ifMatch });
    }
    async function* data() {
      for (let index = 0; index < 20; index++) {
        if (index === 1) await runtime.headObject("assets", "base");
        yield new Uint8Array(262_144).fill(7);
      }
    }
    const saved = await runtime.putObjectStream("assets", "large", data(), { size: 20 * 262_144 });
    assert.equal(saved.size, 20 * 262_144);
    const pinned = await runtime.getObjectStream("assets", "large");
    await runtime.putObject("assets", "large", new Uint8Array([9]));
    let read = 0;
    for await (const chunk of pinned.chunks) { assert.equal(chunk[0], 7); read += chunk.byteLength; }
    assert.equal(read, 20 * 262_144);
    const signal = new AbortController();
    async function* interrupted() { yield new Uint8Array([5]); signal.abort(); yield new Uint8Array([6]); }
    await assert.rejects(runtime.putObjectStream("assets", "interrupted", interrupted(), { size: 2, signal: signal.signal }));
    await assert.rejects(runtime.headObject("assets", "interrupted"), { code: "object_not_found" });
    assert.deepEqual(await runtime.usage(), { bytes: 5, objects: 2 });
    assert.equal((await adapter.listStages()).length, 0);
    assert.ok(((await content.usage()).cacheBytes ?? 0) <= 262_144);
    const attempts = await Promise.allSettled(Array.from({ length: 20 }, () => runtime.getObjectStream("assets", "base")));
    const active = attempts.flatMap((attempt) => attempt.status === "fulfilled" ? [attempt.value] : []);
    assert.equal(active.length, 16);
    await Promise.all(active.map((stream) => stream.close()));
    const reopened = await runtime.getObjectStream("assets", "base");
    await reopened.close();
    assert.equal(adapter.database.get("stream-test")?.protections.size, 0);
  } finally {
    await runtime.close();
    await adapter.close();
    await wasm.close();
  }
});

class FailingReleaseAdapter extends MemoryContentAdapter {
  releaseFailures = 0;
  releaseAttempts = 0;
  onPin?: (active: number) => void;

  override async protect(name: string, ids: string[], options: { lifetime?: "handle" | "durable" } = {}): Promise<void> {
    if (options.lifetime === "handle" && ids.length === 0) {
      this.releaseAttempts++;
      if (this.releaseFailures > 0) {
        this.releaseFailures--;
        throw new BrowserPersistenceError("persistence_error", "injected protection release failure");
      }
    }
    await super.protect(name, ids, options);
    if (options.lifetime === "handle" && ids.length > 0) this.onPin?.((await this.listProtections()).length);
  }
}

async function seededStreams(t: TestContext, maxStreams = 64) {
  const adapter = new FailingReleaseAdapter();
  const { wasm, runtime } = await openHostStreams(adapter, maxStreams);
  t.after(async () => {
    adapter.releaseFailures = 0;
    await runtime.close();
    await adapter.close();
    await wasm.close();
  });
  await runtime.createBucket("assets");
  await runtime.putObject("assets", "base", Uint8Array.of(1));
  return { adapter, runtime, wasm };
}

test("direct read cancellation retries a failed unpin before handoff without consuming capacity", { skip: jspiSkip }, async (t) => {
  const { adapter, runtime } = await seededStreams(t);
  for (let i = 0; i < 16; i++) {
    const abort = new AbortController();
    adapter.onPin = () => abort.abort();
    adapter.releaseFailures = 1;
    await assert.rejects(runtime.getObjectStream("assets", "base", { signal: abort.signal }), { name: "AbortError" });
    assert.equal(adapter.releaseFailures, 0);
    assert.deepEqual(await adapter.listProtections(), []);
  }
  delete adapter.onPin;
  await runtime.putObjectStream("assets", "base", Uint8Array.of(2), { size: 1 });
  const reader = await runtime.getObjectStream("assets", "base");
  const bytes: number[] = [];
  for await (const chunk of reader.chunks) bytes.push(...chunk);
  assert.deepEqual(bytes, [2]);
  assert.deepEqual(await adapter.listProtections(), []);
});

test("direct read surfaces persistent unpin failure and drains it before another acquisition", { skip: jspiSkip }, async (t) => {
  const { adapter, runtime } = await seededStreams(t);
  const abort = new AbortController();
  const pinCounts: number[] = [];
  adapter.onPin = (active) => {
    pinCounts.push(active);
    abort.abort();
  };
  // A finite fault budget makes an unbounded retry loop fail the test instead of hanging.
  adapter.releaseFailures = 32;
  await assert.rejects(
    runtime.getObjectStream("assets", "base", { signal: abort.signal }),
    (error: unknown) => error instanceof Error && error.name !== "AbortError",
  );
  assert.ok(adapter.releaseAttempts > 0 && adapter.releaseFailures > 0);
  assert.equal((await adapter.listProtections()).length, 1);
  await assert.rejects(runtime.getObjectStream("assets", "base"));
  assert.deepEqual(pinCounts, [1]);
  adapter.releaseFailures = 0;
  const reader = await runtime.getObjectStream("assets", "base");
  assert.deepEqual(pinCounts, [1, 1]);
  await reader.close();
  assert.deepEqual(await adapter.listProtections(), []);
});

test("real Blood host retains failed read releases until storage acknowledges cleanup", { skip: jspiSkip }, async () => {
  const adapter = new FailingReleaseAdapter();
  const { wasm, runtime } = await openHostStreams(adapter);
  try {
    await runtime.createBucket("assets");
    await runtime.putObject("assets", "base", new Uint8Array([1, 2, 3, 4]));
    const readers = await Promise.all(Array.from({ length: 16 }, () => runtime.getObjectStream("assets", "base")));
    const reader = readers[0];
    assert.ok(reader);
    adapter.releaseFailures = 1;
    await assert.rejects(reader.close(), { code: "runtime_error", message: /injected protection release failure/ });
    assert.equal((await adapter.listProtections()).length, 16);
    await assert.rejects(runtime.getObjectStream("assets", "base"), { code: "quota_exceeded" });
    await Promise.all([reader.close(), reader.close()]);
    assert.equal(adapter.releaseAttempts, 2);
    assert.equal((await adapter.listProtections()).length, 15);
    const reopened = await runtime.getObjectStream("assets", "base");
    await reopened.close();
    await Promise.all(readers.map((stream) => stream.close()));
    assert.equal((await adapter.listProtections()).length, 0);
  } finally {
    await runtime.close();
    await adapter.close();
    await wasm.close();
  }
});

test("Worker retains declined readers across failed WASM releases", { skip: jspiSkip }, async (t) => {
  const { adapter, wasm, runtime } = await seededStreams(t);
  const { host, close } = workerConnection(wasm, { maxResponseBytes: 1 });
  const request = JSON.stringify({ version: 2, op: "openObjectRead", handle: runtime.handle, bucket: "assets", key: "base" });
  try {
    adapter.releaseFailures = 1;
    await assert.rejects(host.callBinary(request), { code: "payload_limit" });
    assert.equal(adapter.releaseAttempts, 2);
    assert.deepEqual(await adapter.listProtections(), []);

    adapter.releaseFailures = 3;
    await assert.rejects(host.callBinary(request), { code: "runtime_error" });
    assert.equal(adapter.releaseAttempts, 4);
    assert.equal((await adapter.listProtections()).length, 1);
    // Further opens must retry the orphan before taking another slot.
    await assert.rejects(host.callBinary(request), { code: "runtime_error" });
    assert.equal(adapter.releaseAttempts, 5);
    assert.equal((await adapter.listProtections()).length, 1);
    await assert.rejects(host.callBinary(request), { code: "payload_limit" });
    assert.equal(adapter.releaseAttempts, 7);
    assert.deepEqual(await adapter.listProtections(), []);
    const readers = await Promise.all(Array.from({ length: 16 }, () => runtime.getObjectStream("assets", "base")));
    await Promise.all(readers.map((reader) => reader.close()));
    assert.deepEqual(await adapter.listProtections(), []);
  } finally {
    close();
  }
});

for (const declined of ["reader", "writer"]) {
  const next = declined === "reader" ? "writer" : "reader";
  test(`Worker recovers a declined ${declined} before opening a ${next}`, { skip: jspiSkip, timeout: 5000 }, async (t) => {
    const { adapter, wasm, runtime } = await seededStreams(t, 1);
    const { port1, port2 } = new MessageChannel();
    const host = new WorkerEmbeddedHost(port1, { maxInFlight: 1 });
    let aborts = 0;
    const stop = serveEmbeddedWorker(port2, Promise.resolve({
      async callBinary(metadata: string, data?: Uint8Array) {
        // Refuse abort before WASM consumes the writer. Reader unpins fail in storage.
        if (workerMetadata(metadata).op === "abortObjectWrite" && ++aborts <= 2) throw new Error("abort refused");
        return wasm.callBinaryAsync(metadata, data);
      },
    }));
    const worker = AsyncEmbeddedStow.attach(host, runtime.handle, runtime.capabilities());
    const abort = new AbortController();
    const rollback = deferred();
    port1.addEventListener("message", ({ data }) => {
      if (isRecord(data) && data.requiresAck) abort.abort();
      if (isRecord(data) && data.type === "stow-error") rollback.resolve();
    });
    try {
      if (declined === "reader") adapter.releaseFailures = 2;
      const attempts = () => declined === "reader" ? adapter.releaseAttempts : aborts;
      const opening = declined === "reader"
        ? worker.getObjectStream("assets", "base", { signal: abort.signal })
        : worker.putObjectStream("assets", "new", Uint8Array.of(2), { size: 1, signal: abort.signal });
      await assert.rejects(opening, (error) => error === abort.signal.reason);
      await rollback.promise;
      assert.equal(attempts(), 2);
      assert.deepEqual(await runtime.usage(), { bytes: 1, objects: 1 });

      if (next === "writer") await worker.putObjectStream("assets", "new", Uint8Array.of(2), { size: 1 });
      const reader = await worker.getObjectStream("assets", next === "writer" ? "new" : "base");
      assert.equal(attempts(), 3);
      const bytes: number[] = [];
      for await (const chunk of reader.chunks) bytes.push(...chunk);
      assert.deepEqual(bytes, [next === "writer" ? 2 : 1]);
      assert.deepEqual(await adapter.listProtections(), []);
    } finally {
      host.close();
      stop();
      port1.close();
      port2.close();
    }
  });
}

for (const transport of ["direct", "Worker"]) test(`${transport} recovers a consumed writer before reading from a one-slot host`, { skip: jspiSkip }, async (t) => {
  const { adapter, runtime, wasm } = await seededStreams(t, 1);
  const connection = transport === "Worker" ? workerConnection(wasm) : undefined;
  if (connection) t.after(connection.close);
  const client = connection ? AsyncEmbeddedStow.attach(connection.host, runtime.handle, runtime.capabilities()) : runtime;
  const release = adapter.releaseStage.bind(adapter);
  const attempts: string[] = [];
  adapter.releaseStage = async (id) => {
    if (attempts.push(id) <= 2) throw new Error("stage release refused");
    await release(id);
  };
  await assert.rejects(client.putObjectStream("assets", "base", Uint8Array.of(2), { size: 1, ifNoneMatch: "*" }), hasCode("precondition_failed"));
  assert.equal(attempts.length, 2);
  assert.deepEqual((await client.getObject("assets", "base")).data, Uint8Array.of(1));
  assert.deepEqual(attempts, [attempts[0], attempts[0], attempts[0]]);
  assert.deepEqual(await adapter.listStages(), []);
});
