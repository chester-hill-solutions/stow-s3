import "./worker-read-limits.js";
import "./worker-buffers.js";
import "./worker-diagnostics.js";
import assert from "node:assert/strict";
import { test } from "node:test";
import { setTimeout as delay } from "node:timers/promises";
import { AsyncEmbeddedStow } from "../dist/async-embedded.js";
import { type EmbeddedBinaryResponse } from "../dist/embedded.js";
import { WorkerEmbeddedHost, type AsyncEmbeddedHost } from "../dist/worker-host.js";
import { serveEmbeddedWorker } from "../dist/worker-server.js";
import { isRecord, workerMetadata } from "../dist/worker-protocol.js";
import { loadNodeWasmHost } from "../dist/node-wasm-host.js";
import { response, hasCode, checkReaderSlots, pair, workerConnection } from "./wasm-host-fixture.js";
import { deferred } from "./deferred.js";

test("cancelled calls retain their admission lease until the worker finishes", async () => {
  const [client, server] = pair();
  let complete: (value: EmbeddedBinaryResponse) => void = () => undefined;
  const operation = new Promise<EmbeddedBinaryResponse>((resolve) => { complete = resolve; });
  const stop = serveEmbeddedWorker(server, Promise.resolve({ callBinary: () => operation }));
  const host = new WorkerEmbeddedHost(client, { maxInFlight: 1 });
  try {
    const controller = new AbortController();
    const pending = host.callBinary("{}", new Uint8Array(8), { signal: controller.signal });
    const rejected = assert.rejects(pending, hasCode("cancelled"));
    await delay(0);
    controller.abort();
    await rejected;
    await assert.rejects(host.callBinary("{}"), hasCode("backpressure"));
    complete(response({}));
    await delay(0);
    assert.equal((await host.callBinary("{}")).metadata, response({}).metadata);
  } finally {
    host.close();
    stop();
  }
});

test("worker rejects oversized admission and response and releases failed calls", async () => {
  const [client, server] = pair();
  const stop = serveEmbeddedWorker(server, Promise.resolve({ callBinary: async () => response({}, new Uint8Array(8)) }));
  const host = new WorkerEmbeddedHost(client, { maxInFlightBytes: 16, maxResponseBytes: 4 });
  try {
    await assert.rejects(host.callBinary("{}", new Uint8Array(15)), hasCode("backpressure"));
    await assert.rejects(host.callBinary("{}"), hasCode("payload_limit"));
    await assert.rejects(host.callBinary("{}"), hasCode("payload_limit"));
    const abort = new AbortController();
    abort.abort();
    await assert.rejects(host.callBinary("{}", undefined, { signal: abort.signal }), hasCode("cancelled"));
    host.close();
    await assert.rejects(host.callBinary("{}"), hasCode("closed"));
  } finally {
    host.close();
    stop();
  }
});

test("cancellation during initialization skips dispatch and close releases pending callers", async () => {
  const [client, server] = pair();
  let initialize: (host: AsyncEmbeddedHost) => void = () => undefined;
  const ready = new Promise<AsyncEmbeddedHost>((resolve) => { initialize = resolve; });
  let calls = 0;
  const stop = serveEmbeddedWorker(server, ready);
  const host = new WorkerEmbeddedHost(client);
  try {
    const controller = new AbortController();
    const pending = host.callBinary("{}", undefined, { signal: controller.signal });
    const rejected = assert.rejects(pending, hasCode("cancelled"));
    await delay(0);
    controller.abort();
    await rejected;
    initialize({ callBinary: async () => { calls += 1; return response({}); } });
    await delay(0);
    assert.equal(calls, 0);
    const active = host.callBinary("{}");
    const closed = assert.rejects(active, hasCode("closed"));
    host.close();
    await closed;
    assert.equal(client.listeners.size, 0);
  } finally {
    host.close();
    stop();
  }
});

test("async runtime uses the binary envelope and propagates structured failures", async () => {
  const [client, server] = pair();
  const requests: Record<string, unknown>[] = [];
  const stop = serveEmbeddedWorker(server, Promise.resolve({
    callBinary: async (metadata: string, data?: Uint8Array) => {
      const request: Record<string, unknown> = JSON.parse(metadata);
      requests.push(request);
      if (request.op === "open") return response({ handle: 3, capabilities: { backend: "memory", conditionalWrites: true } });
      if (request.op === "putObject") return response({ bucket: request.bucket, key: request.key, size: data?.length, etag: "etag" });
      if (request.op === "getObject") return response({ bucket: request.bucket, key: request.key, size: 3, etag: "etag" }, new Uint8Array([0, 127, 255]));
      if (request.op === "headObject") return { metadata: JSON.stringify({ version: 2, ok: false, error: { code: "object_not_found", message: "missing" } }) };
      return response(undefined);
    },
  }));
  const host = new WorkerEmbeddedHost(client);
  try {
    const runtime = await AsyncEmbeddedStow.open(host);
    await assert.rejects(runtime.collectGarbage(), hasCode("unsupported_backend"));
    await assert.rejects(runtime.inspectRecovery(), hasCode("unsupported_backend"));
    await assert.rejects(runtime.discardAbandonedStage("stage"), hasCode("unsupported_backend"));
    await runtime.putObject("assets", "binary", new Uint8Array([0, 127, 255]), { ifNoneMatch: "*" });
    assert.equal(requests[1]?.data, undefined);
    assert.equal(requests[1]?.ifNoneMatch, "*");
    assert.deepEqual((await runtime.getObject("assets", "binary")).data, new Uint8Array([0, 127, 255]));
    await assert.rejects(runtime.headObject("assets", "missing"), hasCode("object_not_found"));
    await runtime.close();
    assert.throws(() => runtime.usage(), hasCode("closed"));
    assert.throws(() => runtime.inspectRecovery(), hasCode("closed"));
  } finally {
    host.close();
    stop();
  }
});

test("cleanup controls have a bounded reserved lane when normal admission is full", async () => {
  const [client, server] = pair();
  const stalled = new Promise<EmbeddedBinaryResponse>(() => undefined);
  const stop = serveEmbeddedWorker(server, Promise.resolve({
    callBinary: async (metadata: string) => {
      const request: Record<string, unknown> = JSON.parse(metadata);
      return request.op === "blocked" ? stalled : response(null);
    },
  }), { maxInFlight: 1, maxInFlightBytes: 32 });
  const host = new WorkerEmbeddedHost(client, { maxInFlight: 1, maxInFlightBytes: 32 });
  try {
    const blocked = host.callBinary(JSON.stringify({ op: "blocked" }));
    const closed = assert.rejects(blocked, hasCode("closed"));
    await delay(0);
    await assert.rejects(host.callBinary("{}"), hasCode("backpressure"));
    assert.equal((await host.callBinary(JSON.stringify({ op: "abortObjectWrite", token: "token" }))).metadata, response(null).metadata);
    assert.equal((await host.callBinary(JSON.stringify({ op: "releaseObservation", observationToken: "token" }))).metadata, response(null).metadata);
    host.close();
    await closed;
  } finally {
    host.close();
    stop();
  }
});

test("async streams split large input into bounded owned transfers and close readers early", async () => {
  const [client, server] = pair();
  const writes: number[] = [];
  const source = new Uint8Array(600_001).fill(7);
  let readOffset = 0;
  let closedRead = 0;
  const object = { bucket: "assets", key: "large", size: source.byteLength, etag: "etag" };
  const stop = serveEmbeddedWorker(server, Promise.resolve({
    callBinary: async (metadata: string, data?: Uint8Array) => {
      const request: Record<string, unknown> = JSON.parse(metadata);
      if (request.op === "open") return response({ handle: 9, capabilities: { backend: "host", conditionalWrites: true } });
      if (request.op === "openObjectWrite") return response({ token: "write" });
      if (request.op === "writeObjectChunk") { writes.push(data?.byteLength ?? 0); return response(null); }
      if (request.op === "commitObjectWrite") return response(object);
      if (request.op === "openObjectRead") return response({ token: "read", object });
      if (request.op === "closeObjectRead") { closedRead++; return response(null); }
      if (request.op === "readObjectChunk") {
        const length = Number(request.length);
        const chunk = source.slice(readOffset, readOffset + length);
        readOffset += chunk.byteLength;
        return response({ eof: readOffset === source.byteLength }, chunk);
      }
      return response(null);
    },
  }));
  const host = new WorkerEmbeddedHost(client, { maxInFlightBytes: 300_000, maxResponseBytes: 300_000 });
  try {
    const runtime = await AsyncEmbeddedStow.open(host);
    await assert.rejects(runtime.collectGarbage(), hasCode("unsupported_backend"));
    const saved = await runtime.putObjectStream("assets", "large", source, { size: source.byteLength });
    assert.equal(saved.size, source.byteLength);
    assert.equal(source.byteLength, 600_001);
    assert.deepEqual(writes, [262_144, 262_144, 75_713]);
    const read = await runtime.getObjectStream("assets", "large");
    for await (const chunk of read.chunks) { assert.equal(chunk.byteLength, 262_144); break; }
    assert.equal(closedRead, 1);
    assert.equal(readOffset, 262_144);
    await runtime.close();
  } finally {
    host.close();
    stop();
  }
});

test("concurrent stream closes release every real WASM reader slot after undelivered acquisitions", async () => {
  const wasm = await loadNodeWasmHost();
  const [client, server] = pair();
  const bridge = Promise.resolve({
    callBinary: (metadata: string, data?: Uint8Array) => wasm.callBinaryAsync(metadata, data),
  });
  const stop = serveEmbeddedWorker(server, bridge);
  const [limitedClient, limitedServer] = pair();
  const stopLimited = serveEmbeddedWorker(limitedServer, bridge);
  const limited = new WorkerEmbeddedHost(limitedClient, { maxResponseBytes: 1 });
  const abort = new AbortController();
  let decline = false;
  const rollback = new Promise<void>((resolve) => client.addEventListener("message", ({ data }) => {
    if (!decline || typeof data !== "object" || !data || !("type" in data)) return;
    if (data.type === "stow-result") abort.abort();
    if (data.type === "stow-error") resolve();
  }));
  const host = new WorkerEmbeddedHost(client);
  const runtime = await AsyncEmbeddedStow.open(host);
  try {
    await runtime.createBucket("assets");
    await runtime.putObject("assets", "key", new Uint8Array([1, 2, 3]));
    const request = (op: string) => JSON.stringify({ version: 2, handle: runtime.handle, op, bucket: "assets", key: "key", size: 3 });
    for (const op of ["openObjectRead", "openObjectWrite"]) {
      await assert.rejects(limited.callBinary(request(op)), hasCode("payload_limit"));
    }
    // Abort after the worker posted a valid token but before the client accepts it.
    decline = true;
    await assert.rejects(host.callBinary(request("openObjectRead"), undefined, { signal: abort.signal }), hasCode("cancelled"));
    await rollback;
    decline = false;
    for (let round = 0; round < 2; round++) {
      await checkReaderSlots(runtime, "key");
    }
  } finally {
    limited.close();
    stopLimited();
    await runtime.close();
    host.close();
    stop();
    await wasm.close();
  }
});

function cleanupQueue(afterFirst: () => Promise<EmbeddedBinaryResponse>) {
  const [client, server] = pair();
  let finish: (value: EmbeddedBinaryResponse) => void = () => undefined;
  const gate = new Promise<EmbeddedBinaryResponse>((resolve) => { finish = resolve; });
  const calls: string[] = [];
  const stop = serveEmbeddedWorker(server, Promise.resolve({
    callBinary: async (metadata: string) => {
      calls.push(metadata);
      return calls.length === 1 ? gate : afterFirst();
    },
  }));
  const host = new WorkerEmbeddedHost(client);
  const metadata = JSON.stringify({ op: "closeObjectRead", token: "read" });
  return { host, metadata, calls, finish, stop };
}

test("queued cleanup is bounded, skips cancelled calls, and closes pending callers", async () => {
  const { host, metadata, calls, finish, stop } = cleanupQueue(() => new Promise<EmbeddedBinaryResponse>(() => undefined));
  try {
    const first = host.callBinary(metadata);
    const controller = new AbortController();
    const cancelledMetadata = JSON.stringify({ op: "closeObjectRead", token: "cancelled" });
    const cancelled = host.callBinary(cancelledMetadata, undefined, { signal: controller.signal });
    const rejected = assert.rejects(cancelled, hasCode("cancelled"));
    const queued = Array.from({ length: 30 }, () => assert.rejects(host.callBinary(metadata), hasCode("closed")));
    await assert.rejects(host.callBinary(metadata), hasCode("backpressure"));
    await delay(0);
    controller.abort();
    await rejected;
    finish(response(null));
    await first;
    host.close();
    await Promise.all(queued);
    assert.equal(calls.includes(cancelledMetadata), false);
    assert.ok(calls.length <= 2);
  } finally {
    host.close();
    stop();
  }
});

test("cancelling undispatched cleanup immediately frees every reserved slot", async () => {
  const { host, metadata, calls, finish, stop } = cleanupQueue(async () => response(null));
  try {
    const first = host.callBinary(metadata);
    await delay(0);
    const controllers = Array.from({ length: 31 }, () => new AbortController());
    const cancelled = controllers.map((controller) => assert.rejects(
      host.callBinary(JSON.stringify({ op: "closeObjectRead", token: "cancelled" }), undefined, { signal: controller.signal }),
      hasCode("cancelled"),
    ));
    await assert.rejects(host.callBinary(metadata), hasCode("backpressure"));
    controllers.forEach((controller) => controller.abort());
    await Promise.all(cancelled);
    const replacements = assert.doesNotReject(Promise.all(Array.from({ length: 31 }, () => host.callBinary(metadata))));
    await assert.rejects(host.callBinary(metadata), hasCode("backpressure"));
    assert.equal(calls.length, 1);
    finish(response(null));
    await first;
    await replacements;
    assert.equal(calls.length, 32);
    assert.equal(calls.every((call) => call === metadata), true);
  } finally {
    finish(response(null));
    host.close();
    stop();
  }
});

async function withWorker(maxBytes: number, run: (runtime: AsyncEmbeddedStow) => Promise<void>) {
  const wasm = await loadNodeWasmHost();
  const { host, close } = workerConnection(wasm);
  try {
    const runtime = await AsyncEmbeddedStow.open(host, { maxBytes });
    await runtime.createBucket("assets");
    await run(runtime);
    await runtime.close();
  } finally {
    close();
    await wasm.close();
  }
}

test("Worker rechecks replacement quota and retires read and write streams on reset", async () => {
  await withWorker(10, async (runtime) => {
    const seven = new Uint8Array(7).fill(7);
    await runtime.putObject("assets", "a", seven);
    async function* replacement() {
      yield seven.subarray(0, 1);
      await runtime.deleteObject("assets", "a");
      await runtime.putObject("assets", "b", seven);
      yield seven.subarray(1);
    }
    await assert.rejects(runtime.putObjectStream("assets", "a", replacement(), { size: 7 }), { code: "quota_exceeded" });
    assert.deepEqual((await runtime.listObjects("assets")).objects.map(({ key }) => key), ["b"]);
    assert.deepEqual((await runtime.getObject("assets", "b")).data, seven);
    assert.deepEqual(await runtime.usage(), { bytes: 7, objects: 1 });
    const reader = await runtime.getObjectStream("assets", "b");
    async function* interrupted() {
      yield Uint8Array.of(1);
      await runtime.reset();
      await runtime.createBucket("assets");
    }
    await assert.rejects(runtime.putObjectStream("assets", "c", interrupted(), { size: 1 }), { code: "runtime_error" });
    await assert.rejects(reader.chunks[Symbol.asyncIterator]().next(), { code: "runtime_error" });
    assert.deepEqual(await runtime.usage(), { bytes: 0, objects: 0 });
  });
});

for (const size of [1024, 262_144, 262_145, 524_288, 524_289, 1_048_583]) {
  for (const kind of ["buffer", "buffer-view", "array", "array-view", "iterable", "pooled", "cancel"]) {
    test(`Worker stream retains ${kind} input at ${size} bytes`, async () => {
      await withWorker(size, async (runtime) => {
        const offset = kind.endsWith("-view") ? 13 : 0;
        const length = size + 2 * offset;
        const backing = kind.startsWith("array") ? new Uint8Array(length)
          : kind === "pooled" ? Buffer.allocUnsafe(length) : Buffer.alloc(length);
        for (let i = 0; i < length; i++) backing[i] = i % 251;
        const original = new Uint8Array(backing);
        const part = backing.subarray(offset, offset + size);
        const abort = new AbortController();
        async function* parts() {
          yield part.subarray(0, 127);
          if (kind === "cancel") abort.abort();
          yield part.subarray(127);
        }
        const source = kind === "cancel" || kind === "iterable" ? parts() : part;
        const write = runtime.putObjectStream("assets", "key", source, { size, signal: abort.signal });
        if (kind === "cancel") {
          await assert.rejects(write, { name: "AbortError" });
          assert.deepEqual(await runtime.usage(), { bytes: 0, objects: 0 });
        } else {
          await write;
          assert.deepEqual((await runtime.getObject("assets", "key")).data, original.subarray(offset, offset + size));
        }
        assert.deepEqual(new Uint8Array(backing), original);
        await runtime.putObjectStream("assets", "key", Uint8Array.of(7), { size: 1 });
        assert.deepEqual((await runtime.getObject("assets", "key")).data, Uint8Array.of(7));
      });
    });
  }
}

async function withGrant(
  run: (runtime: AsyncEmbeddedStow, ...endpoints: ReturnType<typeof pair>) => Promise<void>,
  onClose?: () => void,
) {
  const wasm = await loadNodeWasmHost();
  const [client, server] = pair();
  const host = new WorkerEmbeddedHost(client, { maxInFlight: 1 });
  const stop = serveEmbeddedWorker(server, Promise.resolve({
    callBinary: async (metadata: string, data?: Uint8Array) => {
      const { op } = workerMetadata(metadata);
      if (op === "closeObjectRead" || op === "abortObjectWrite") onClose?.();
      return wasm.callBinaryAsync(metadata, data);
    },
  }));
  const runtime = await AsyncEmbeddedStow.open(host, { maxBytes: 2 });
  try {
    await runtime.createBucket("assets");
    await runtime.putObject("assets", "base", Uint8Array.of(1));
    await run(runtime, client, server);
  } finally {
    await runtime.close();
    host.close();
    stop();
    await wasm.close();
  }
}

for (const operation of ["get", "put"]) {
  const open = (runtime: AsyncEmbeddedStow, signal: AbortSignal) => operation === "get"
    ? runtime.getObjectStream("assets", "base", { signal })
    : runtime.putObjectStream("assets", "new", Uint8Array.of(2), { size: 1, signal });
  test(`public ${operation} cancels a held Worker grant before delivery`, { timeout: 5000 }, async () => {
    await withGrant(async (runtime, client, server) => {
      const held = deferred();
      const rolledBack = deferred();
      const acknowledge = deferred();
      const post = server.postMessage.bind(server);
      let forward: (() => void) | undefined;
      let cancels = 0;
      server.addEventListener("message", ({ data }) => {
        if (isRecord(data) && data.type === "stow-cancel") cancels++;
      });
      server.postMessage = (message, transfer) => {
        if (isRecord(message) && message.type === "stow-result" && message.requiresAck && !forward) {
          forward = () => post(message, transfer);
          held.resolve();
          return;
        }
        if (isRecord(message) && message.type === "stow-error") {
          rolledBack.resolve();
          void acknowledge.promise.then(() => post(message, transfer));
          return;
        }
        post(message, transfer);
      };
      const abort = new AbortController();
      const opening = open(runtime, abort.signal);
      await held.promise;
      abort.abort();
      await assert.rejects(opening, (error) => error === abort.signal.reason);
      await rolledBack.promise;
      assert.equal(cancels, 1);
      assert.ok(forward);
      forward();
      await assert.rejects(runtime.usage(), hasCode("backpressure"));
      acknowledge.resolve();
      await new Promise<void>((resolve) => client.addEventListener("message", () => resolve()));
      await runtime.putObjectStream("assets", "new", Uint8Array.of(2), { size: 1 });
      await checkReaderSlots(runtime, "base");
    });
  });

  for (const late of [false, true]) {
    test(`${operation}: ${late ? "late decline after runtime close" : "abort after host receipt survives refused cleanup"}`, { timeout: 5000 }, async () => {
      let closes = 0;
      await withGrant(async (runtime, client, server) => {
        const abort = new AbortController();
        const held = deferred();
        const rollback = deferred();
        const post = server.postMessage.bind(server);
        server.postMessage = (message, transfer) => {
          if (late && isRecord(message) && message.requiresAck) return held.resolve();
          post(message, transfer);
        };
        client.addEventListener("message", ({ data }) => {
          if (isRecord(data) && data.requiresAck) abort.abort(new Error("cancel stream"));
          if (isRecord(data) && data.type === "stow-error") rollback.resolve();
        });
        const opening = open(runtime, abort.signal);
        if (late) {
          await held.promise;
          await runtime.close();
          abort.abort();
        }
        await assert.rejects(opening, (error) => error === abort.signal.reason);
        await rollback.promise;
        assert.equal(closes, late ? 0 : 2);
        if (!late) {
          await runtime.putObjectStream("assets", "new", Uint8Array.of(2), { size: 1 });
          await checkReaderSlots(runtime, "base");
        }
      }, () => {
        if (++closes === 1 && !late) throw new Error("one refused cleanup");
      });
    });
  }
}
