import assert from "node:assert/strict";
import { test } from "node:test";
import { AsyncEmbeddedStow } from "../dist/async-embedded.js";
import { EmbeddedStowError } from "../dist/embedded.js";
import { loadNodeWasmHost } from "../dist/node-wasm-host.js";
import { WorkerEmbeddedHost } from "../dist/worker-host.js";
import { workerMetadata } from "../dist/worker-protocol.js";
import { serveEmbeddedWorker } from "../dist/worker-server.js";
import { ContentObjectHost } from "../src/content-object-host.js";
import { ContentStore } from "../src/content-store.js";
import { MemoryContentAdapter } from "./content-fixtures.js";
import { deferred } from "./deferred.js";
import { checkReaderSlots, jspiSkip, response } from "./wasm-host-fixture.js";

test("control saturation retains only the failed writers on their own handle", { skip: jspiSkip }, async () => {
  const wasm = await loadNodeWasmHost();
  const { port1, port2 } = new MessageChannel();
  const client = new WorkerEmbeddedHost(port1);
  const aborts: string[] = [];
  const grants: string[] = [];
  const stop = serveEmbeddedWorker(port2, Promise.resolve({
    async callBinary(metadata: string, data?: Uint8Array) {
      const { op, handle, token } = workerMetadata(metadata);
      if (op === "abortObjectWrite") aborts.push(`${handle}:${token}`);
      const result = await wasm.callBinaryAsync(metadata, data);
      if (op === "openObjectWrite") grants.push(`${handle}:${JSON.parse(result.metadata).result.token}`);
      return result;
    },
  }));
  const gate = deferred();
  const adapters: MemoryContentAdapter[] = [];
  const clients: AsyncEmbeddedStow[] = [];
  const jobs: Promise<unknown>[] = [];
  const sourceError = new Error("source failed");
  const bytes = new Uint8Array(256 * 1024);
  try {
    for (let i = 0; i < 3; i++) {
      const adapter = new MemoryContentAdapter();
      await adapter.open(`saturation-${i}`);
      adapters.push(adapter);
      const host = new ContentObjectHost(new ContentStore(adapter, { chunkBytes: bytes.length }));
      const reply = await wasm.openHost(JSON.stringify({ version: 2, op: "open", options: {} }), host);
      const { handle, capabilities } = JSON.parse(reply.metadata).result;
      const runtime = AsyncEmbeddedStow.attach(client, handle, capabilities);
      clients.push(runtime);
      await runtime.createBucket("assets");
      await runtime.putObject("assets", "base", new Uint8Array(bytes.length).fill(7));
      for (let j = 0; j < 16; j++) {
        const ready = deferred();
        async function* source() {
          yield bytes;
          ready.resolve();
          await gate.promise;
          throw sourceError;
        }
        const job = runtime.putObjectStream("assets", "base", source(), { size: bytes.length }).catch((error: unknown) => error);
        jobs.push(job);
        await Promise.race([ready.promise, job.then(error => { throw error; })]);
      }
    }
    gate.resolve();
    const results = await Promise.all(jobs);
    assert.equal(aborts.length, 32);
    const [first, second, last] = clients;
    assert(first && second && last);
    const held = adapters[2];
    assert(held);
    assert.equal((await held.listStages()).length, 16);
    for (const other of [first, second]) await (await other.getObjectStream("assets", "base")).close();
    assert.equal(aborts.length, 32);
    await checkReaderSlots(last, "base");
    assert.deepEqual(aborts.sort(), grants.sort());
    assert.equal(new Set(aborts).size, 48);
    assert.deepEqual(await held.listStages(), []);
    assert.deepEqual((await last.getObject("assets", "base")).data, new Uint8Array(bytes.length).fill(7));
    for (const result of results) assert.equal(result, sourceError);
  } finally {
    gate.resolve();
    await Promise.allSettled(jobs);
    client.close();
    stop();
    port1.close();
    port2.close();
    await wasm.close();
    for (const adapter of adapters) await adapter.close();
  }
});

for (const action of ["recover", "reset", "close"] as const) {
  test(`busy abort: ${action} preserves the original failure and retires the exact token`, async () => {
    let attempts = 0;
    let opens = 0;
    const busy = new EmbeddedStowError("backpressure", "control lane full");
    const runtime = AsyncEmbeddedStow.attach({
      async callBinary(metadata) {
        const { op, token, handle } = workerMetadata(metadata);
        assert.equal(handle, 7);
        if (op === "openObjectWrite") return response({ token: `writer-${++opens}` });
        if (op === "openObjectRead") return response({ token: "reader", object: { bucket: "assets", key: "base", size: 0, etag: "ok" } });
        if (op === "abortObjectWrite") {
          assert.equal(token, "writer-1");
          if (++attempts <= 2) throw busy;
        }
        return response(null);
      },
    }, 7, { backend: "memory", maxBytes: 1, maxObjects: 1, persistent: false, multipart: false, upstream: false });
    const failure = new Error("source stopped");
    async function* fail() { yield Uint8Array.of(1); throw failure; }
    const put = () => runtime.putObjectStream("assets", "base", fail(), { size: 1 });
    await assert.rejects(put(), error => error === failure);
    if (action === "close") {
      await runtime.close();
      await assert.rejects(put(), { code: "closed" });
    } else {
      if (action === "reset") await runtime.reset();
      else await assert.rejects(put(), error => error === busy);
      assert.equal(opens, 1);
      const controller = new AbortController();
      controller.abort();
      await assert.rejects(runtime.getObjectStream("assets", "base", { signal: controller.signal }), { name: "AbortError" });
      await (await runtime.getObjectStream("assets", "base")).close();
      await (await runtime.getObjectStream("assets", "base")).close();
      await runtime.close();
    }
    assert.equal(attempts, action === "recover" ? 3 : 1);
  });
}

test("retirement during a busy abort cannot re-register a stale writer", async () => {
  const entered = deferred();
  const resume = deferred();
  const failure = new Error("source stopped");
  const busy = new EmbeddedStowError("backpressure", "control lane full");
  let attempts = 0;
  const runtime = AsyncEmbeddedStow.attach({
    async callBinary(metadata) {
      const { op } = workerMetadata(metadata);
      if (op === "openObjectWrite") return response({ token: "retired" });
      if (op === "abortObjectWrite") {
        attempts++;
        entered.resolve();
        await resume.promise;
        throw busy;
      }
      if (op === "openObjectRead") return response({ token: "new", object: { bucket: "assets", key: "base", size: 0, etag: "ok" } });
      return response(null);
    },
  }, 7, { backend: "memory", maxBytes: 1, maxObjects: 1, persistent: false, multipart: false, upstream: false });
  async function* fail() { yield Uint8Array.of(1); throw failure; }
  const rejected = assert.rejects(runtime.putObjectStream("assets", "base", fail(), { size: 1 }), error => error === failure);
  await entered.promise;
  try { await runtime.reset(); } finally { resume.resolve(); }
  await rejected;
  await (await runtime.getObjectStream("assets", "base")).close();
  assert.equal(attempts, 1);
  await runtime.close();
});

test("a writer granted after reset owns its own abort", async () => {
  const entered = deferred();
  const resume = deferred();
  const failure = new Error("source stopped");
  const aborts: unknown[] = [];
  let opens = 0;
  const runtime = AsyncEmbeddedStow.attach({
    async callBinary(metadata) {
      const { op, token } = workerMetadata(metadata);
      if (op === "openObjectWrite") return response({ token: `writer-${++opens}` });
      if (op === "abortObjectWrite") {
        aborts.push(token);
        if (aborts.length === 1) throw new EmbeddedStowError("backpressure", "busy");
        if (aborts.length === 2) {
          entered.resolve();
          await resume.promise;
        }
      }
      return response(null);
    },
  }, 7, { backend: "memory", maxBytes: 1, maxObjects: 1, persistent: false, multipart: false, upstream: false });
  async function* fail() { yield Uint8Array.of(1); throw failure; }
  const put = () => assert.rejects(runtime.putObjectStream("assets", "base", fail(), { size: 1 }), error => error === failure);
  await put();
  const next = put();
  await Promise.race([entered.promise, next]);
  try { await runtime.reset(); } finally { resume.resolve(); }
  await next;
  assert.deepEqual(aborts, ["writer-1", "writer-1", "writer-2"]);
  await runtime.close();
});
