import assert from "node:assert/strict";
import { test, type TestContext } from "node:test";
import { AsyncEmbeddedStow } from "../dist/async-embedded.js";
import { decodeEmbeddedResponse } from "../dist/embedded.js";
import { loadNodeWasmHost, type NodeWasmHost } from "../dist/node-wasm-host.js";
import { WorkerEmbeddedHost } from "../dist/worker-host.js";
import { isRecord } from "../dist/worker-protocol.js";
import { serveEmbeddedWorker } from "../dist/worker-server.js";
import { MemoryContentAdapter } from "./content-fixtures.js";
import { deferred } from "./deferred.js";
import { hasCode, jspiSkip, openHostStreams, pair, response, workerConnection } from "./wasm-host-fixture.js";

const bucket = "assets";
const key = "notes/é";
const chunk = 262_144;
const size = chunk * 2 + 31;
const js = { skip: jspiSkip, timeout: 5000 };

function connect(t: TestContext, wasm: NodeWasmHost, runtime: AsyncEmbeddedStow, limits: { client?: number; server?: number }) {
  const { port1, port2 } = new MessageChannel();
  const host = new WorkerEmbeddedHost(port1, { maxResponseBytes: limits.client });
  const stop = serveEmbeddedWorker(port2, Promise.resolve({ callBinary: wasm.callBinaryAsync }), { maxResponseBytes: limits.server });
  t.after(() => { host.close(); stop(); port1.close(); port2.close(); });
  const api = AsyncEmbeddedStow.attach(host, runtime.handle, runtime.capabilities());
  return { api, host, port1, port2 };
}

async function fixture(t: TestContext) {
  const adapter = new MemoryContentAdapter();
  const { wasm, runtime, content } = await openHostStreams(adapter);
  t.after(async () => { await wasm.close(); await adapter.close(); });
  const body = new Uint8Array(size).fill(17);
  body[0] = 255;
  await runtime.createBucket(bucket);
  await runtime.putObjectStream(bucket, key, body, { size, metadata: { note: "café <一> & 🌎" } });
  const windows: number[] = [];
  const read = content.readRange.bind(content);
  content.readRange = (ref, start = 0, end = ref.size) => {
    windows.push(end - start);
    return read(ref, start, end);
  };
  return { wasm, runtime, content, adapter, body, windows };
}

for (const side of ["client", "server"] as const) {
  test(`Worker admits a pinned GET against the exact ${side} UTF-8 reply limit before reading`, js, async (t) => {
    const { wasm, runtime, adapter, body, windows } = await fixture(t);
    const reply = await wasm.callBinaryAsync(JSON.stringify({ version: 2, op: "getObject", handle: runtime.handle, bucket, key }));
    const budget = size + Buffer.byteLength(reply.metadata);
    assert.ok(budget > size + reply.metadata.length);
    windows.length = 0;
    const low = connect(t, wasm, runtime, { [side]: budget - 1 }).api;
    await assert.rejects(low.getObject(bucket, key), hasCode("payload_limit"));
    assert.deepEqual(windows, []);
    assert.deepEqual(await adapter.listProtections(), []);
    const exact = connect(t, wasm, runtime, { [side]: budget }).api;
    assert.deepEqual((await exact.getObject(bucket, key)).data, body);
    assert.deepEqual(windows, [chunk, chunk, 31]);
    assert.deepEqual(await adapter.listProtections(), []);
  });
}

test("Worker rejects large ranges and chunks before reading or advancing the pinned cursor", js, async (t) => {
  const { wasm, runtime, adapter, body, windows } = await fixture(t);
  const { api, host } = connect(t, wasm, runtime, { client: 4096 });
  const range = (offset: number, length: number) => api.getObjectRange(bucket, key, { offset, length });
  await assert.rejects(range(0, chunk), hasCode("payload_limit"));
  await assert.rejects(range(size, 1), hasCode("runtime_error"));
  await assert.rejects(api.getObject(bucket, "absent"), hasCode("object_not_found"));
  assert.deepEqual(windows, []);
  assert.deepEqual((await range(chunk * 2, 31)).data, body.subarray(chunk * 2));
  assert.deepEqual(windows.splice(0), [31]);
  const send = (op: string, fields = {}) => host.callBinary(JSON.stringify({ version: 2, op, handle: runtime.handle, ...fields }));
  const grant = await send("openObjectRead", { bucket, key });
  const { token } = decodeEmbeddedResponse<{ token: string }>(JSON.parse(grant.metadata), 2);
  await assert.rejects(send("readObjectChunk", { token, length: chunk }), hasCode("payload_limit"));
  assert.deepEqual(windows, []);
  assert.deepEqual((await send("readObjectChunk", { token, length: 1 })).data, Uint8Array.of(body[0] ?? 0));
  await send("closeObjectRead", { token });
  assert.deepEqual(await adapter.listProtections(), []);
});

test("Worker cancellation between host windows releases the pin without reading ahead", js, async (t) => {
  const { wasm, runtime, content, adapter, windows } = await fixture(t);
  const { api, port1, port2 } = connect(t, wasm, runtime, {});
  const entered = deferred(), resume = deferred(), observed = deferred(), settled = deferred();
  const read = content.readRange.bind(content);
  content.readRange = async (...args) => { entered.resolve(); await resume.promise; return read(...args); };
  const controller = new AbortController();
  port2.addEventListener("message", ({ data }) => { if (isRecord(data) && data.type === "stow-cancel") observed.resolve(); });
  port1.addEventListener("message", ({ data }) => { if (isRecord(data) && data.type === "stow-error") settled.resolve(); });
  const result = assert.rejects(api.getObject(bucket, key, { signal: controller.signal }), hasCode("cancelled"));
  try {
    await entered.promise;
    controller.abort();
    await observed.promise;
    assert.equal((await adapter.listProtections()).length, 1);
  } finally { resume.resolve(); }
  await Promise.all([result, settled.promise]);
  assert.deepEqual(windows, [chunk]);
  assert.deepEqual(await adapter.listProtections(), []);
  assert.equal((await api.getObjectRange(bucket, key, { offset: 0, length: 1 })).size, size);
});

test("refusing a Worker read for save does not evict the oldest live observation", { timeout: 5000 }, async (t) => {
  const wasm = await loadNodeWasmHost();
  const direct = await AsyncEmbeddedStow.open({ callBinary: wasm.callBinaryAsync });
  const connection = workerConnection(wasm, { maxResponseBytes: 256 });
  t.after(async () => { connection.close(); await wasm.close(); });
  await direct.createBucket(bucket);
  await direct.putObject(bucket, key, new Uint8Array(4096));
  const { observationToken } = await direct.readForSave(bucket, key);
  for (let i = 1; i < 256; i++) await direct.readForSave(bucket, "absent");
  const api = AsyncEmbeddedStow.attach(connection.host, direct.handle, direct.capabilities());
  await assert.rejects(api.readForSave(bucket, key), hasCode("payload_limit"));
  await direct.saveObject(bucket, key, Uint8Array.of(3), { observationToken });
  assert.deepEqual((await direct.getObject(bucket, key)).data, Uint8Array.of(3));
});

test("custom Worker bridges keep two arguments and independent delivery checks", async (t) => {
  const [client, server] = pair();
  const host = new WorkerEmbeddedHost(client, { maxResponseBytes: 256 });
  const stop = serveEmbeddedWorker(server, Promise.resolve({
    async callBinary(...args: [string, Uint8Array?]) {
      assert.equal(args.length, 2);
      const { op } = JSON.parse(args[0]);
      return response(null, op === "getObject" ? new Uint8Array(256) : undefined);
    },
  }));
  t.after(() => { host.close(); stop(); });
  const send = (op: string) => host.callBinary(JSON.stringify({ version: 2, op, handle: 1 }));
  await send("createBucket");
  await assert.rejects(send("getObject"), hasCode("payload_limit"));
});

test("host reply lengths cannot truncate oversized bodies or hide a visible byte", js, async (t) => {
  const { adapter, runtime, body, content } = await fixture(t);
  const range = () => runtime.getObjectRange(bucket, key, { offset: 0, length: 1 });
  const oversized = new Uint8Array(chunk + 1);
  Object.defineProperty(oversized, "byteLength", { value: 1 });
  content.readRange = async () => oversized;
  await assert.rejects(range(), hasCode("runtime_error"));
  assert.deepEqual(await adapter.listProtections(), []);
  const visible = body.subarray(0, 1);
  Object.defineProperty(visible, "byteLength", { value: chunk + 1 });
  content.readRange = async () => visible;
  assert.deepEqual((await range()).data, Uint8Array.of(255));
  assert.deepEqual(await adapter.listProtections(), []);
});

test("user-defined subarray cannot substitute bytes at the host boundary", js, async (t) => {
  const { adapter, runtime, content } = await fixture(t);
  const view = Uint8Array.of(0, 255, 0).subarray(1, 2);
  Object.defineProperty(view, "subarray", { value: () => Uint8Array.of(9) });
  content.readRange = async () => view;
  assert.deepEqual((await runtime.getObjectRange(bucket, key, { offset: 0, length: 1 })).data, Uint8Array.of(255));
  assert.deepEqual(await adapter.listProtections(), []);
});

test("host reply metadata is encoded once per receipt", js, async (t) => {
  const { runtime } = await fixture(t);
  const encode = t.mock.method(TextEncoder.prototype, "encode");
  await runtime.getObjectRange(bucket, key, { offset: 0, length: 1 });
  const receipts = encode.mock.calls.map(call => call.arguments[0]).filter(value => value?.includes('"result":{"token":'));
  assert.equal(receipts.length, 1);
});
