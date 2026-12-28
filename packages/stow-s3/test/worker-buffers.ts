/// <reference lib="es2024.sharedmemory" />
/// <reference lib="es2024.arraybuffer" />
import assert from "node:assert/strict";
import { test, type TestContext } from "node:test";
import { loadBrowserWasmHost, loadBrowserPersistentWasmHost } from "../dist/browser-wasm-host.js";
import { WorkerEmbeddedHost } from "../dist/worker-host.js";
import { isWorkerRequest, workerPayloadBytes } from "../dist/worker-protocol.js";
import { serveEmbeddedWorker } from "../dist/worker-server.js";
import { hasCode, pair, response } from "./wasm-host-fixture.js";
import { deferred } from "./deferred.js";

for (const action of ["nested", "abort", "close"]) {
  test(`worker admission rechecks after transfer getter: ${action}`, async () => {
    const [client] = pair();
    let posts = 0;
    client.postMessage = () => { posts++; };
    const host = new WorkerEmbeddedHost(client, { maxInFlight: 1, maxInFlightBytes: 6 });
    const controller = new AbortController();
    let nested: Promise<void> | undefined;
    const data = new Uint8Array(4);
    const outer = host.callBinary("{}", data, {
      signal: controller.signal,
      get transfer() {
        if (action === "nested") nested = assert.rejects(host.callBinary("{}", data), hasCode("closed"));
        else if (action === "abort") controller.abort();
        else host.close();
        return false;
      },
    });
    const result = assert.rejects(outer, hasCode(action === "nested" ? "backpressure" : action === "abort" ? "cancelled" : "closed"));
    const sent = posts;
    host.close();
    assert.equal(sent, action === "nested" ? 1 : 0);
    await Promise.all([result, nested]);
  });
}

test("worker binary transport preserves default buffers and explicitly transfers whole buffers", async () => {
  const [client, server] = pair();
  const stop = serveEmbeddedWorker(server, Promise.resolve({ callBinary: async (_metadata: string, data?: Uint8Array) => response({}, data) }));
  const host = new WorkerEmbeddedHost(client);
  try {
    const retained = new Uint8Array([0, 255, 7]);
    assert.deepEqual((await host.callBinary("{}", retained)).data, retained);
    assert.equal(retained.byteLength, 3);
    const transferred = new Uint8Array([1, 2, 3]);
    const result = await host.callBinary("{}", transferred, { transfer: true });
    assert.equal(transferred.byteLength, 0);
    assert.deepEqual(result.data, new Uint8Array([1, 2, 3]));
    await assert.rejects(host.callBinary("{}", retained.subarray(1), { transfer: true }), hasCode("invalid_transfer"));
  } finally {
    host.close();
    stop();
  }
});

function transport(t: TestContext, maxInFlightBytes?: number, reply?: Uint8Array) {
  const { port1, port2 } = new MessageChannel();
  const host = new WorkerEmbeddedHost(port1, { maxInFlightBytes, maxResponseBytes: response(null).metadata.length + 2 });
  const gate = deferred();
  const received: Uint8Array[] = [];
  const stop = serveEmbeddedWorker(port2, Promise.resolve({
    async callBinary(_metadata: string, data?: Uint8Array) {
      if (data) received.push(data);
      else await gate.promise;
      return response(null, reply);
    },
  }));
  t.after(() => {
    gate.resolve();
    host.close();
    stop();
    port1.close();
    port2.close();
  });
  return { host, received, release: gate.resolve };
}

for (const [name, data] of [
  ["Node slab", Buffer.from([1, 2, 3])],
  ["partial ArrayBuffer", new Uint8Array(new ArrayBuffer(4096), 7, 3)],
  ["partial SharedArrayBuffer", new Uint8Array(new SharedArrayBuffer(4096), 7, 3)],
  ["whole SharedArrayBuffer", new Uint8Array(new SharedArrayBuffer(3))],
] satisfies [string, Uint8Array][]) {
  test(`default Worker copy isolates exactly the admitted bytes: ${name}`, async (t) => {
    const { host, received } = transport(t, 5);
    data.set([1, 2, 3]);
    const pending = host.callBinary("{}", data);
    data.fill(9);
    await pending;
    const [copy] = received;
    assert.ok(copy);
    assert.equal(copy.buffer.byteLength, 3);
    assert.ok(copy.buffer instanceof ArrayBuffer);
    assert.deepEqual(copy, new Uint8Array([1, 2, 3]));
    await assert.rejects(host.callBinary("{}", data, { transfer: true }), hasCode("invalid_transfer"));
    assert.equal(data.byteLength, 3);
  });
}

const close = JSON.stringify({ op: "close", handle: 1 });

for (const transfer of [false, true]) {
  test(`queued cleanup cannot grow beyond admission (transfer: ${transfer})`, async (t) => {
    const { host, received, release } = transport(t);
    const first = host.callBinary(close);
    const buffer = new ArrayBuffer(0, { maxByteLength: 4096 });
    const queued = host.callBinary(close, new Uint8Array(buffer), { transfer });
    buffer.resize(4096);
    release();
    await first;
    if (transfer) {
      await assert.rejects(queued, hasCode("invalid_transfer"));
      assert.equal(received.length, 0);
    } else {
      await queued;
      assert.equal(received[0]?.buffer.byteLength, 0);
    }
    assert.equal(buffer.byteLength, 4096);
  });
}

test("queued Worker transfer detaches only on dispatch and survives cancellation", async (t) => {
  const { host, received, release } = transport(t);
  const first = host.callBinary(close);
  const controller = new AbortController();
  const cancelled = new ArrayBuffer(0);
  const sent = new ArrayBuffer(0);
  const pending = host.callBinary(close, new Uint8Array(cancelled), { transfer: true, signal: controller.signal });
  const queued = host.callBinary(close, new Uint8Array(sent), { transfer: true });
  controller.abort();
  await assert.rejects(pending, hasCode("cancelled"));
  assert.equal(new Uint8Array(sent).length, 0);
  release();
  await Promise.all([first, queued]);
  assert.throws(() => new Uint8Array(sent), TypeError);
  assert.equal(new Uint8Array(cancelled).length, 0);
  assert.equal(received.length, 1);
});

for (const [name, source] of [
  ["Node slab", Buffer.from([3, 5])],
  ["partial ArrayBuffer", new Uint8Array(new ArrayBuffer(4096), 100, 2)],
  ["SharedArrayBuffer", new Uint8Array(new SharedArrayBuffer(4096), 100, 2)],
  ["whole ArrayBuffer", new Uint8Array(2)],
] satisfies [string, Uint8Array][]) {
  test(`Worker replies transfer only the budgeted range: ${name}`, async (t) => {
    source.set([3, 5]);
    const size = source.buffer.byteLength;
    const { host } = transport(t, undefined, source);
    const { data } = await host.callBinary("{}", new Uint8Array());
    assert.ok(data);
    assert.equal(data.buffer.byteLength, 2);
    assert.ok(data.buffer instanceof ArrayBuffer);
    assert.equal(source.buffer.byteLength, size === 2 ? 0 : size);
    source[0] = 9;
    assert.deepEqual(data, new Uint8Array([3, 5]));
  });
}

for (const [name, input] of [
  ["growable shared", new Uint8Array(new SharedArrayBuffer(2, { maxByteLength: 4096 }))],
  ["partial", new Uint8Array(new ArrayBuffer(4096), 100, 2)],
  ["resizable", new Uint8Array(new ArrayBuffer(2, { maxByteLength: 4096 }))],
  ["exact", new Uint8Array(2)],
] satisfies [string, Uint8Array][]) {
  test(`direct Worker admission pins ${name} bytes before bridge initialization`, async (t) => {
    const { port1, port2 } = new MessageChannel();
    const gate = deferred();
    const admitted = deferred();
    const reply = deferred();
    let original: Uint8Array | undefined;
    let dispatched: Uint8Array | undefined;
    port2.addEventListener("message", (event: MessageEvent<unknown>) => {
      if (isWorkerRequest(event.data)) original = event.data.data;
      admitted.resolve();
    });
    const stop = serveEmbeddedWorker(port2, gate.promise.then(() => ({
      async callBinary(_metadata: string, data?: Uint8Array) {
        dispatched = data;
        return response(null);
      },
    })), { maxInFlightBytes: 4 });
    t.after(() => {
      gate.resolve();
      stop();
      port1.close();
      port2.close();
    });
    port1.onmessage = reply.resolve;
    input.set([3, 5]);
    port1.postMessage({ type: "stow-call", id: 1, metadata: "{}", data: input });
    await admitted.promise;
    assert.ok(original);
    if (input.buffer instanceof SharedArrayBuffer) input.buffer.grow(4096);
    if (original.buffer instanceof ArrayBuffer && original.buffer.resizable) original.buffer.resize(4096);
    if (name !== "exact") original.fill(9);
    gate.resolve();
    await reply.promise;
    assert.ok(dispatched);
    assert.equal(dispatched.byteLength, 2);
    assert.equal(dispatched.buffer.byteLength, 2);
    assert.deepEqual(dispatched, new Uint8Array([3, 5]));
    if (name === "exact") assert.equal(dispatched, original);
    else assert.equal(original.buffer.byteLength, 4096);
  });
}

test("Worker admission measures the typed array range before copying or transferring", async (t) => {
  const { host, received } = transport(t, 5);
  const bytes = Uint8Array.of(1, 2, 3, 4);
  Object.defineProperty(bytes, "byteLength", { value: 0 });
  for (const transfer of [false, true]) {
    await assert.rejects(host.callBinary("{}", bytes, { transfer }), hasCode("backpressure"));
  }
  const partial = bytes.subarray(1);
  Object.defineProperty(partial, "byteOffset", { value: 0 });
  Object.defineProperty(bytes.buffer, "byteLength", { value: 3 });
  await assert.rejects(host.callBinary("{}", partial, { transfer: true }), hasCode("invalid_transfer"));
  await host.callBinary("{}", partial);
  assert.deepEqual(received, [Uint8Array.of(2, 3, 4)]);
  assert.equal(bytes.length, 4);
});

test("Worker clients and servers require the same finite positive limits", async () => {
  const [client, server] = pair();
  for (const name of ["maxInFlight", "maxInFlightBytes", "maxResponseBytes"]) {
    for (const value of [0, -1, 0.5, NaN, Infinity, Number.MAX_SAFE_INTEGER + 1]) {
      const options = { [name]: value };
      assert.throws(() => new WorkerEmbeddedHost(client, options), RangeError);
      const bridge = Promise.resolve({ async callBinary() { return response(null); } });
      assert.throws(() => serveEmbeddedWorker(server, bridge, options), RangeError);
    }
  }
  assert.equal(server.listeners.size + client.listeners.size, 0);
});

test("Worker metadata counts UTF-8 correctly across bounded encoding windows", (t) => {
  const controls: string[] = ["", "a", "é", "一", "🌎", "\ud800", "\udc00", "😀".repeat(30_000)];
  for (const n of [4093, 4094, 4095, 4096, 8191, 8192]) {
    for (const tail of ["🌊", "é", "一", "\ud800🛰"]) controls.push("x".repeat(n) + tail);
  }
  const allocation = t.mock.method(TextEncoder.prototype, "encode");
  for (const json of controls) assert.equal(workerPayloadBytes(json, Uint8Array.of(3)), Buffer.byteLength(json) + 1);
  assert.equal(allocation.mock.callCount(), 0);
});

test("browser host construction releases only the worker it created on failure", () => {
  const previous = Object.getOwnPropertyDescriptor(globalThis, "Worker");
  let workers = 0;
  class Stub {
    constructor() { workers++; }
    terminate() { workers--; }
  }
  Object.defineProperty(globalThis, "Worker", { configurable: true, value: Stub });
  try {
    for (const start of [loadBrowserWasmHost, loadBrowserPersistentWasmHost]) {
      assert.throws(() => start({ maxResponseBytes: NaN }), RangeError);
      assert.equal(workers, 0);
    }
  } finally {
    if (previous) Object.defineProperty(globalThis, "Worker", previous);
    else Reflect.deleteProperty(globalThis, "Worker");
  }
});
