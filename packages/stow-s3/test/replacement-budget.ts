import { WasmStaging } from "../dist/wasm-staging.js";
import type { HostWriter } from "../dist/wasm-bridge.js";
import assert from "node:assert/strict";
import { test, type TestContext } from "node:test";
import { AsyncEmbeddedStow } from "../dist/async-embedded.js";
import { decodeEmbeddedResponse, EmbeddedStowError, type EmbeddedCapabilities } from "../dist/embedded.js";
import { loadNodeWasmHost, type NodeWasmHost } from "../dist/node-wasm-host.js";
import { workerMetadata } from "../dist/worker-protocol.js";
import { ContentObjectHost } from "../src/content-object-host.js";
import { ContentStore } from "../src/content-store.js";
import { MemoryContentAdapter } from "./content-fixtures.js";
import { hasCode, jspiSkip } from "./wasm-host-fixture.js";

type Backend = "memory" | "host";
const bucket = "assets";
const options = { maxBytes: 8, maxObjects: 4 };
const small = Uint8Array.of(1, 2, 3);
const large = Uint8Array.of(4, 5, 6, 7, 8);

async function fixture(t: TestContext, backend: Backend, maxStreams = 64) {
  const wasm = await loadNodeWasmHost();
  const adapters: MemoryContentAdapter[] = [];
  t.after(async () => {
    try { await wasm.close(); }
    finally { for (const adapter of adapters) await adapter.close(); }
  });

  async function open() {
    const host = { callBinary: wasm.callBinaryAsync };
    if (backend === "memory") return AsyncEmbeddedStow.open(host, options);
    const adapter = new MemoryContentAdapter();
    adapters.push(adapter);
    await adapter.open("replacement-budget");
    const storage = new ContentObjectHost(new ContentStore(adapter), { maxStreams });
    const reply = await wasm.openHost(JSON.stringify({ version: 2, op: "open", options }), storage);
    const { handle, capabilities } = decodeEmbeddedResponse<{ handle: number; capabilities: EmbeddedCapabilities }>(JSON.parse(reply.metadata), 2);
    return AsyncEmbeddedStow.attach(host, handle, capabilities);
  }

  async function seed() {
    const runtime = await open();
    assert.equal(runtime.capabilities().maxBytes, small.length + large.length);
    await runtime.createBucket(bucket);
    await runtime.putObject(bucket, "small", small);
    await runtime.putObject(bucket, "large", large);
    return runtime;
  }
  return { wasm, runtime: await seed(), seed, adapters };
}

function writers(wasm: NodeWasmHost, handle: number) {
  const send = wasm.callBinaryAsync;
  async function call<T>(request: Record<string, unknown>, data?: Uint8Array) {
    const reply = await send(JSON.stringify({ version: 2, handle, ...request }), data);
    return decodeEmbeddedResponse<T>(JSON.parse(reply.metadata), 2, reply.data, request.op);
  }
  return {
    async open(key: "small" | "large") {
      const size = key === "small" ? small.length : large.length;
      const { token } = await call<{ token: string }>({ op: "openObjectWrite", bucket, key, size });
      assert.ok(token);
      return token;
    },
    abort: (token: string) => call({ op: "abortObjectWrite", token }),
    write: (token: string, data: Uint8Array) => call({ op: "writeObjectChunk", token }, data),
    commit: (token: string) => call({ op: "commitObjectWrite", token }),
  };
}

for (const backend of ["memory", "host"] as const) {
  const skip = backend === "host" && jspiSkip;

  test(`${backend}: replacement checks strong, weak and missing validators at publication`, { skip }, async t => {
    const { runtime } = await fixture(t, backend);
    const { etag } = await runtime.headObject(bucket, "small");
    await assert.rejects(runtime.putObject(bucket, "missing", new Uint8Array(), { ifMatch: "*" }), hasCode("precondition_failed"));
    for (const options of [{ ifMatch: `W/${etag}` }, { ifNoneMatch: `w/${etag}` }, { ifMatch: "*", ifNoneMatch: "*" }]) {
      await assert.rejects(runtime.putObject(bucket, "small", small, options), hasCode("precondition_failed"));
    }
    await runtime.putObject(bucket, "small", small, { ifMatch: `"other", ${etag}` });
    await runtime.putObject(bucket, "missing", new Uint8Array(), { ifNoneMatch: "*" });
  });

  test(`${backend}: raw replacements reserve declared bytes per handle and release only the aborted or committed token`, { skip }, async (t) => {
    const { wasm, runtime, seed } = await fixture(t, backend);
    const raw = writers(wasm, runtime.handle);
    const peer = writers(wasm, runtime.handle);
    const first = await raw.open("small");
    const second = await peer.open("small");
    assert.notEqual(first, second);
    // Three declarations would cost nine bytes even before the first chunk.
    await assert.rejects(peer.open("small"), hasCode("quota_exceeded"));
    const other = writers(wasm, (await seed()).handle);
    const independent = await other.open("large");
    await other.abort(independent);
    await assert.rejects(raw.open("small"), hasCode("quota_exceeded"));

    await peer.abort(first);
    const third = await raw.open("large");
    await assert.rejects(peer.open("small"), hasCode("quota_exceeded"));
    const replacement = Uint8Array.of(9, 9, 9);
    await raw.write(second, replacement);
    await assert.rejects(raw.open("small"), hasCode("quota_exceeded"));
    await peer.commit(second);
    const fourth = await raw.open("small");
    await assert.rejects(raw.open("small"), hasCode("quota_exceeded"));
    await raw.abort(third);
    await peer.abort(fourth);
    assert.deepEqual((await runtime.getObject(bucket, "small")).data, replacement);
    assert.deepEqual((await runtime.getObject(bucket, "large")).data, large);
    assert.deepEqual(await runtime.usage(), { bytes: 8, objects: 2 });
  });

  test(`${backend}: overlapping SDK replacements reject before pulling and restore capacity after mid-stream cancellation`, { skip }, async (t) => {
    const { runtime } = await fixture(t, backend);
    const controller = new AbortController();
    let pulls = 0;
    async function* excess() { pulls++; yield small; }
    async function* interrupted() {
      yield large.subarray(0, 1);
      await assert.rejects(runtime.putObjectStream(bucket, "small", excess(), { size: small.length }), hasCode("quota_exceeded"));
      controller.abort();
    }
    async function* outer() {
      yield small;
      await assert.rejects(runtime.putObjectStream(bucket, "large", interrupted(), {
        size: large.length, signal: controller.signal,
      }), { name: "AbortError" });
      assert.equal(pulls, 0);
      assert.deepEqual((await runtime.getObject(bucket, "large")).data, large);
      await runtime.putObjectStream(bucket, "large", large, { size: large.length });
    }
    await runtime.putObjectStream(bucket, "small", outer(), { size: small.length });
    assert.deepEqual(await runtime.usage(), { bytes: 8, objects: 2 });
  });

  test(`${backend}: a cancelled late grant stays charged until the SDK retries its refused abort`, { skip }, async (t) => {
    const { wasm, runtime } = await fixture(t, backend);
    const raw = writers(wasm, runtime.handle);
    const held = await raw.open("small");
    const controller = new AbortController();
    const aborts: string[] = [];
    let pulls = 0;
    const client = AsyncEmbeddedStow.attach({
      async callBinary(metadata, data) {
        const request = workerMetadata(metadata);
        if (request.op === "abortObjectWrite") {
          assert.ok(typeof request.token === "string");
          aborts.push(request.token);
          if (aborts.length === 1) throw new EmbeddedStowError("backpressure", "control lane full");
        }
        const reply = await wasm.callBinaryAsync(metadata, data);
        if (request.op === "openObjectWrite" && !controller.signal.aborted) controller.abort();
        return reply;
      },
    }, runtime.handle, runtime.capabilities());
    async function* source() { pulls++; yield large; }
    await assert.rejects(client.putObjectStream(bucket, "large", source(), {
      size: large.length, signal: controller.signal,
    }), { name: "AbortError" });
    assert.equal(pulls, 0);
    assert.equal(aborts.length, 1);
    await assert.rejects(raw.open("small"), hasCode("quota_exceeded"));
    await client.putObjectStream(bucket, "large", source(), { size: large.length });
    assert.equal(pulls, 1);
    assert.equal(aborts.length, 2);
    assert.equal(aborts[1], aborts[0]);
    const retry = await raw.open("large");
    await assert.rejects(raw.open("small"), hasCode("quota_exceeded"));
    await raw.abort(retry);
    await raw.abort(held);
  });
}

test("host: a refused storage open leaves the full replacement budget available", { skip: jspiSkip }, async (t) => {
  const { wasm, runtime } = await fixture(t, "host", 2);
  const raw = writers(wasm, runtime.handle);
  const held = await raw.open("small");
  const reader = await runtime.getObjectStream(bucket, "large");
  await assert.rejects(raw.open("large"), hasCode("quota_exceeded"));
  await reader.close();
  const retry = await raw.open("large");
  await raw.abort(held);
  await raw.abort(retry);
});

test("raw async dispatch bounds empty calls, admits cleanup and recovers after settlement", async (t) => {
  const { wasm, runtime } = await fixture(t, "memory");
  const raw = writers(wasm, runtime.handle);
  const token = await raw.open("large");
  const read = () => wasm.callBinaryAsync(JSON.stringify({ version: 2, handle: runtime.handle, op: "listBuckets" }), new Uint8Array());
  const pending = Array.from({ length: 256 }, read);
  const refused = read();
  const cleanup = raw.abort(token);
  assert.equal(JSON.parse((await refused).metadata).error.code, "backpressure");
  for (const reply of await Promise.all(pending)) assert.equal(JSON.parse(reply.metadata).ok, true);
  await cleanup;
  await raw.abort(await raw.open("large"));
});

for (const backend of ["memory", "host"] as const) {
  test(`${backend}: oversized chunks and confirmed aborts free only the consumed writer`, { skip: backend === "host" && jspiSkip }, async t => {
    const { wasm, runtime } = await fixture(t, backend);
    const raw = writers(wasm, runtime.handle);
    const live = await raw.open("small");
    const short = await raw.open("large");
    await raw.write(short, small);
    await assert.rejects(raw.commit(short), hasCode("runtime_error"));
    if (backend === "memory") await raw.abort(short);
    const oversized = await raw.open("large");
    await assert.rejects(raw.write(oversized, new Uint8Array(6)), hasCode("runtime_error"));
    const next = await raw.open("large");
    await raw.abort(short);
    await raw.abort(oversized);
    await assert.rejects(raw.open("small"), hasCode("quota_exceeded"));
    await raw.abort(next);
    await raw.write(live, small);
    await raw.commit(live);
  });
}

test("memory: a rejected protocol request leaves the writer live and charged", async t => {
  const { wasm, runtime } = await fixture(t, "memory");
  const raw = writers(wasm, runtime.handle);
  const token = await raw.open("large");
  const reply = await wasm.callBinaryAsync(JSON.stringify({
    version: 1, handle: runtime.handle, op: "commitObjectWrite", token,
  }));
  assert.equal(JSON.parse(reply.metadata).error.code, "unsupported_protocol");
  await assert.rejects(raw.open("large"), hasCode("quota_exceeded"));
  await raw.write(token, large);
  await raw.commit(token);
});

test("host: retired native writer leaves partially persisted bytes charged at storage until cleanup succeeds", { skip: jspiSkip }, async t => {
  const { wasm, runtime, adapters } = await fixture(t, "host");
  const adapter = adapters[0];
  assert.ok(adapter);
  const raw = writers(wasm, runtime.handle);
  const token = await raw.open("large");
  const stage = adapter.stageChunk.bind(adapter);
  const release = adapter.releaseStage.bind(adapter);
  adapter.stageChunk = async (...args) => { await stage(...args); throw new Error("lost stage receipt"); };
  adapter.releaseStage = async () => { throw new Error("release refused"); };
  await assert.rejects(raw.write(token, large), hasCode("runtime_error"));
  adapter.stageChunk = stage;
  const next = await raw.open("large");
  await assert.rejects(raw.write(next, large), hasCode("quota_exceeded"));
  assert.equal((await adapter.listStages()).length, 1);
  adapter.releaseStage = release;
  await runtime.getObject(bucket, "small"); // Blood retries the original abort.
  assert.deepEqual(await adapter.listStages(), []);
  const retry = await raw.open("large");
  await raw.write(retry, large);
  await raw.commit(retry);
});

test("memory: failed commit retains only its writer until abort, reset reclaims all", async (t) => {
  const { wasm, runtime } = await fixture(t, "memory");
  const raw = writers(wasm, runtime.handle);
  const first = await raw.open("large");
  await assert.rejects(raw.commit(first), hasCode("runtime_error"));
  await assert.rejects(raw.open("large"), hasCode("quota_exceeded"));
  await raw.abort(first);
  await raw.open("large");
  await runtime.reset();
  await runtime.createBucket(bucket);
  await raw.abort(await raw.open("large"));
});

test("raw queue bounds borrowed bytes by intrinsic extent and returns capacity on refusal", async (t) => {
  const { wasm } = await fixture(t, "memory");
  const data = new Uint8Array(1024 * 1024);
  Object.defineProperty(data, "byteLength", { value: 0 });
  // A missing handle exercises the normal queue without sending any payload
  // into WASM. Each reservation also accounts for its encoded metadata.
  const submit = () => wasm.callBinaryAsync('{"version":2,"op":"putObject","handle":9999}', data)
    .then(reply => JSON.parse(reply.metadata).error.code);
  const pending = Array.from({ length: 63 }, submit);
  assert.equal(await submit(), "backpressure");
  assert.deepEqual(new Set(await Promise.all(pending)), new Set(["runtime_error"]));
  assert.equal(await submit(), "runtime_error");
});

test("host: the dedicated endpoint uses the runtime grant across SDK module instances", { skip: jspiSkip }, async (t) => {
  const wasm = await loadNodeWasmHost();
  const adapter = new MemoryContentAdapter();
  t.after(async () => { try { await wasm.close(); } finally { await adapter.close(); } });
  await adapter.open("negotiation");
  const storage = new ContentObjectHost(new ContentStore(adapter));
  const acquire = storage.acquireWriter.bind(storage);
  let session: ContentObjectHost | undefined;
  storage.acquireWriter = async () => {
    const writer = await acquire();
    session = writer.session;
    return { ...writer, opened(maxBytes) {
      writer.opened(maxBytes);
      writer.opened(1024); // A repeated activation cannot widen the grant.
    } };
  };
  const reply = await wasm.openHost(JSON.stringify({ version: 2, op: "open", options }), storage);
  assert.equal(JSON.parse(reply.metadata).ok, true);
  assert.ok(session);
  const start = await session.call(JSON.stringify({ version: 2, op: "startPut", bucket, key: "test" }), new Uint8Array());
  const { token } = JSON.parse(start.metadata).result;
  const write = JSON.stringify({ version: 2, op: "writePut", token, offset: 0 });
  assert.equal(JSON.parse((await session.call(write, new Uint8Array(9))).metadata).error.code, "quota_exceeded");
  assert.equal(JSON.parse((await session.call(write, new Uint8Array(8))).metadata).ok, true);
  await session.call(JSON.stringify({ version: 2, op: "abortPut", token }), new Uint8Array());
});

for (const maxBytes of [0, 128 * 1024 * 1024, 2 ** 32 + 1, Number.MAX_SAFE_INTEGER]) {
  test(`memory: granted staging quota for maxBytes=${maxBytes}`, async t => {
    const wasm = await loadNodeWasmHost();
    t.after(() => wasm.close());
    const reply = await wasm.callBinaryAsync(JSON.stringify({ version: 2, op: "open", options: { maxBytes } }));
    const grant = maxBytes || 64 * 1024 * 1024;
    assert.equal(JSON.parse(reply.metadata).result.capabilities.maxBytes, grant);
    const staging = new WasmStaging(reply.metadata);
    assert.equal(staging.limit, grant);
    const begin = (size: number) => staging.begin({ op: "openObjectWrite", size }, true);
    for (const size of [-1, 0.5, Infinity, Number.MAX_SAFE_INTEGER + 1]) assert.equal(begin(size), false);
    const reserve = begin(grant - 1);
    assert.ok(reserve);
    reserve('{"ok":true,"result":{"token":"one"}}');
    assert.equal(begin(2), false);
    assert.ok(begin(1));
  });
}

test("writer receipts override diagnostics and host callbacks only on negotiated modules", () => {
  const rejection = '{"version":2,"ok":false,"error":{"code":"runtime_error","message":"stream chunk exceeds bound or declared size"}}';
  for (const hosted of [false, true]) {
    for (const modern of [false, true]) {
      const stage = new WasmStaging('{"result":{"capabilities":{"maxBytes":8}}}', hosted, modern);
      const acquire = () => stage.begin({ op: "openObjectWrite", size: 8 }, true);
      const grant = acquire();
      assert.ok(grant);
      grant('{"ok":true,"result":{"token":"one"}}');
      const settle = stage.begin({ op: "writeObjectChunk", token: "one" }, true);
      assert.ok(settle);
      if (hosted) stage.observeHostCall('{"op":"abortPut"}');
      settle(rejection, 0n);
      if (modern) {
        assert.equal(acquire(), false);
        const retired = stage.begin({ op: "commitObjectWrite", token: "one" }, true);
        assert.ok(retired);
        retired('{"ok":false}', 2n);
      }
      assert.ok(acquire());
    }
  }
});

test("unsafe, absent and zero receipts use a finite staging fallback", () => {
  for (const maxBytes of [undefined, -1, 0, Number.MAX_SAFE_INTEGER + 1]) {
    const staging = new WasmStaging(JSON.stringify({ result: { capabilities: { maxBytes } } }));
    assert.equal(staging.limit, 64 * 1024 * 1024);
  }
});

test("a legacy zero-argument writer remains callable by both consumers", () => {
  let count = 0;
  const legacy: { opened(): void; release(): void } = { opened() { count++; }, release() {} };
  const writer: HostWriter = legacy;
  writer.opened?.(8);
  const oldConsumer: { opened?(): void } = writer;
  oldConsumer.opened?.();
  assert.equal(count, 2);
});

test("idle raw queue permits only whole-object puts and saves above its ordinary budget", async t => {
  const wasm = await loadNodeWasmHost();
  t.after(() => wasm.close());
  assert.ok(wasm.callBinary);
  const data = new Uint8Array(65 * 1024 * 1024);
  for (const op of ["putObject", "saveObject"]) {
    const open = JSON.stringify({ version: 2, op: "open", options: { maxBytes: 128 * 1024 * 1024 } });
    const handle: number = JSON.parse(wasm.callBinary(open).metadata).result.handle;
    const send = (operation: string, key = "key") => wasm.callBinaryAsync(
      JSON.stringify({ version: 2, handle, op: operation, bucket, key }), data,
    ).then(reply => JSON.parse(reply.metadata).error.code);
    assert.equal(await send("usage"), "backpressure");
    assert.equal(await send("writeObjectChunk"), "backpressure");
    assert.equal(await send(op, "é".repeat(524288)), "backpressure");
    const admitted = send(op);
    const concurrent = send(op);
    // Retire before the queued call runs so no large object reaches WASM.
    assert.ok(JSON.parse(wasm.callBinary(JSON.stringify({ version: 2, op: "close", handle })).metadata).ok);
    assert.equal(await concurrent, "backpressure");
    assert.equal(await admitted, "runtime_error");
  }
});
