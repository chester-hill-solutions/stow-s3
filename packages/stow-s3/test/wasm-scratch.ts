import { AsyncEmbeddedStow } from "../src/async-embedded.js";
import { WorkerEmbeddedHost } from "../src/worker-host.js";
import { serveEmbeddedWorker } from "../src/worker-server.js";
import { EmbeddedStow, EmbeddedStowError } from "../src/embedded.js";
import assert from "node:assert/strict";
import { test } from "node:test";
import { ContentObjectHost } from "../src/content-object-host.js";
import { ContentStore } from "../src/content-store.js";
import { MemoryContentAdapter } from "./content-fixtures.js";
import { jspiSkip } from "./wasm-host-fixture.js";
import { fixture, open } from "./wasm-scratch-fixture.js";

const payload = () => Uint8Array.of(1, 2, 3);

for (const fault of ["zero", "throw", "copy", "missing", "noFree", "free"] as const) {
  for (const at of fault === "zero" || fault === "throw" ? [1, 2] : [2]) {
    test(`scratch: ${fault} at ${at}`, async () => {
      const f = await fixture(fault, at);
      if (fault === "noFree") await assert.rejects(f.create(), /deallocator/);
      else {
        const bridge = await f.create();
        const expected = { zero: /allocation failed/, throw: /allocator threw/, copy: /memory export/, missing: /stow_open/, free: /free threw/ };
        assert.throws(() => bridge.callBinary(open, payload()), (error: unknown) => {
          if (fault !== "free") return error instanceof Error && expected[fault].test(error.message);
          assert.ok(error instanceof AggregateError && error.cause === error.errors[0]);
          assert.deepEqual(error.errors.map((e) => e.message), ["unexpected entry", "free threw"]);
          return true;
        });
        await bridge.close();
      }
      f.balanced();
      assert.equal(f.allocated.length, fault === "noFree" || fault === "missing" ? 0 : fault === "zero" || fault === "throw" ? at - 1 : 2);
    });
  }
}

for (const fault of ["wrap", "invoke", "reject"] as const) {
  test(`scratch: JSPI ${fault}`, { skip: jspiSkip }, async () => {
    const f = await fixture(fault);
    const bridge = await f.create();
    await assert.rejects(bridge.callBinaryAsync(open, payload()), /wrapper threw|invoke threw|invoke rejected/);
    f.balanced();
    await bridge.close();
  });
}

for (const fault of ["detach", "resize", "fallback"] as const) {
  test(`scratch: ${fault} keeps original lengths`, { skip: fault === "fallback" ? false : jspiSkip }, async () => {
    const f = await fixture(fault);
    const bridge = await f.create();
    const bytes = fault === "resize" ? new Uint8Array(Reflect.construct(ArrayBuffer, [3, { maxByteLength: 6 }])) : payload();
    f.intercept(() => {
      if (fault === "detach") structuredClone(bytes.buffer, { transfer: [bytes.buffer] });
      if (fault === "resize") Reflect.apply(Reflect.get(bytes.buffer, "resize"), bytes.buffer, [6]);
    });
    const result = await bridge.callBinaryAsync(open, bytes);
    assert.equal(JSON.parse(result.metadata).ok, true);
    assert.equal(bytes.byteLength, fault === "detach" ? 0 : fault === "resize" ? 6 : 3);
    assert.deepEqual(f.allocated.map(([, n]) => n), [Buffer.byteLength(open), 3]);
    f.balanced();
    await bridge.close();
    f.balanced();
  });
}

test("scratch: failed nested dispatch restores the suspended response frame", { skip: jspiSkip }, async () => {
  const f = await fixture("nested");
  const bridge = await f.create();
  const { handle } = JSON.parse(bridge.callBinary(open).metadata).result;
  const usage = JSON.stringify({ version: 2, op: "usage", handle });
  f.intercept(() => assert.throws(() => bridge.callBinary(usage, payload()), /stow_dispatch/));
  const outer = await bridge.callBinaryAsync(open);
  assert.equal(JSON.parse(outer.metadata).result.handle, handle + 1);
  assert.equal(JSON.parse(bridge.callBinary(usage).metadata).ok, true);
  await bridge.close();
  f.balanced();
});

async function persistentFixture() {
  const f = await fixture("host");
  const bridge = await f.create();
  const adapter = new MemoryContentAdapter();
  await adapter.open("scratch");
  return { f, bridge, adapter, storage: new ContentObjectHost(new ContentStore(adapter)) };
}

test("scratch: live JSPI host suspension permits a nested memory call", { skip: jspiSkip }, async () => {
  const { f, bridge, adapter, storage } = await persistentFixture();
  const { handle } = JSON.parse((await bridge.openHost(open, storage)).metadata).result;
  const gate = adapter.pauseHeadReads();
  const bytes = payload();
  const listing = bridge.callBinaryAsync(JSON.stringify({ version: 2, op: "listBuckets", handle }), bytes);
  try {
    await Promise.race([gate.entered, listing.then(() => { throw new Error("expected host suspension"); })]);
    structuredClone(bytes.buffer, { transfer: [bytes.buffer] });
    const nested = JSON.parse(bridge.callBinary(open).metadata);
    assert.equal(nested.result.handle, handle + 1);
    assert.equal(f.allocated.length - f.freed.length, 2);
    gate.resume();
    assert.deepEqual(JSON.parse((await listing).metadata).result.buckets, []);
    f.balanced();
  } finally {
    gate.resume();
    await bridge.close();
    await adapter.close();
  }
  f.balanced();
});

test("scratch: detached and unavailable input never replaces an existing value", async () => {
  const f = await fixture("host");
  const bridge = await f.create();
  const { handle } = JSON.parse(bridge.callBinary(open).metadata).result;
  const command = (op: string) => JSON.stringify({ version: 2, handle, op, bucket: "assets", key: "article" });
  const put = command("putObject");
  assert.ok(JSON.parse(bridge.callBinary(command("createBucket")).metadata).ok);
  assert.ok(JSON.parse(bridge.callBinary(put, payload()).metadata).ok);
  const initial = f.allocated.length;
  const moved = payload();
  structuredClone(moved, { transfer: [moved.buffer] });
  assert.throws(() => bridge.callBinary(put, moved), TypeError);
  await assert.rejects(bridge.callBinaryAsync(put, moved), TypeError);
  const queued = payload();
  const submitted = bridge.callBinaryAsync(put, queued);
  structuredClone(queued, { transfer: [queued.buffer] });
  await assert.rejects(submitted, TypeError);
  if ("resize" in ArrayBuffer.prototype) {
    const buffer = Reflect.construct(ArrayBuffer, [12, { maxByteLength: 24 }]);
    const view = new Uint8Array(buffer, 3, 3);
    const pending = bridge.callBinaryAsync(put, view);
    Reflect.apply(Reflect.get(buffer, "resize"), buffer, [4]);
    await assert.rejects(pending, TypeError);
    assert.throws(() => bridge.callBinary(put, view), TypeError);
  }
  assert.equal(f.allocated.length, initial);
  assert.deepEqual(bridge.callBinary(command("getObject")).data, payload());
  assert.ok(JSON.parse(bridge.callBinary(put, new Uint8Array()).metadata).ok);
  assert.equal(bridge.callBinary(command("getObject")).data?.byteLength, 0);
  await bridge.close();
  f.balanced();
});

test("scratch: queued input keeps its original extent when the buffer grows", { skip: !("resize" in ArrayBuffer.prototype) }, async () => {
  const { bridge, verify } = await (await fixture("host")).checkedSpan();
  const buffer = Reflect.construct(ArrayBuffer, [3, { maxByteLength: 12 }]);
  const pending = bridge.callBinaryAsync(open, new Uint8Array(buffer));
  Reflect.apply(Reflect.get(buffer, "resize"), buffer, [12]);
  await verify(pending);
});

test("scratch: a caller's byteLength property cannot change the typed-array span", async () => {
  const { bridge, verify } = await (await fixture("host")).checkedSpan();
  const input = payload();
  Object.defineProperty(input, "byteLength", { value: 6 });
  await verify(bridge.callBinary(open, input));
});

for (const asyncMode of [false, true]) {
  test(`scratch: cleanup after consumed close retires exactly once (async=${asyncMode})`, async () => {
    const f = await fixture("host");
    const bridge = await f.create();
    const { handle } = JSON.parse(bridge.callBinary(open).metadata).result;
    const close = JSON.stringify({ version: 2, op: "close", handle });
    f.failFree(true);
    if (asyncMode) await assert.rejects(bridge.callBinaryAsync(close), /free threw/);
    else assert.throws(() => bridge.callBinary(close), /free threw/);
    const usage = bridge.callBinary(JSON.stringify({ version: 2, op: "usage", handle }));
    assert.match(JSON.parse(usage.metadata).error.message, /not open/);
    await bridge.close();
    f.balanced();
  });
}

test("scratch: a failed memory open releases the undelivered handle", async () => {
  const f = await fixture("host");
  const bridge = await f.create();
  f.failFree();
  await assert.rejects(bridge.callBinaryAsync(open), /free threw/);
  assert.equal(f.freed.length, 2);
  await bridge.close();
  f.balanced();
});

test("scratch: a failed persistent open drains the native handle and returns the lease", { skip: jspiSkip }, async () => {
  const { f, bridge, adapter, storage } = await persistentFixture();
  f.failFree();
  await assert.rejects(bridge.openHost(open, storage), /free threw/);
  assert.equal(storage.hasWriter, false);
  assert.equal(f.freed.length, 2);
  await bridge.close();
  await adapter.close();
  f.balanced();
});

test("scratch: a successful operation keeps its receipt and reports cleanup at retirement", async () => {
  const f = await fixture("host");
  const bridge = await f.create();
  const { handle } = JSON.parse(bridge.callBinary(open).metadata).result;
  const command = (op: string) => JSON.stringify({ version: 2, op, handle, bucket: "assets" });
  f.failFree();
  assert.ok(JSON.parse(bridge.callBinary(command("createBucket")).metadata).ok);
  assert.equal(JSON.parse(bridge.callBinary(command("listBuckets")).metadata).result.buckets.length, 1);
  await assert.rejects(bridge.callBinaryAsync(command("close")), /free threw/);
  await bridge.close();
  f.balanced();
});

test("scratch: a JSPI close excludes only its own handle until consumption settles", { skip: jspiSkip }, async () => {
  const f = await fixture("closing");
  const bridge = await f.create();
  const a = EmbeddedStow.open(bridge);
  const b = EmbeddedStow.open(bridge);
  for (const version of [3, 2]) {
    let denied: unknown;
    let other: unknown;
    f.intercept(() => {
      try { a.usage(); } catch (error) { denied = error; }
      other = b.usage().bytes;
    });
    const result = await bridge.callBinaryAsync(JSON.stringify({ version, handle: a.handle, op: "close" }));
    assert.equal(JSON.parse(result.metadata).ok, version === 2);
    assert.ok(denied instanceof EmbeddedStowError && denied.code === "runtime_error");
    assert.equal(other, 0);
    if (version === 3) assert.equal(a.usage().bytes, 0);
  }
  await bridge.close();
  f.balanced();
});

test("scratch: a consumed synchronous close retires the public handle even when free fails", async () => {
  const f = await fixture("host");
  const bridge = await f.create();
  const api = EmbeddedStow.open(bridge);
  f.failFree(true);
  assert.throws(() => api.close(), /free threw/);
  assert.throws(() => api.usage(), { code: "closed" });
  api.close();
  await bridge.close();
  f.balanced();
});

function bothFaults(error: unknown) {
  assert.ok(error instanceof AggregateError && error.errors.length === 2);
  const [operation, cleanup] = error.errors;
  assert.ok(operation instanceof EmbeddedStowError && operation.code === "runtime_error");
  assert.equal(error.cause, operation);
  assert.equal(cleanup.message, "free threw");
  return true;
}

test("scratch: native refusals remain primary across open and close cleanup failures", { skip: jspiSkip }, async () => {
  const { f, bridge, adapter, storage } = await persistentFixture();
  const rejected = JSON.stringify({ version: 2, op: "open", options: { maxBytes: -1 } });
  try {
    for (const invoke of [() => bridge.callBinary(rejected), () => bridge.callBinaryAsync(rejected), () => bridge.openHost(rejected, storage)]) {
      f.failFree();
      await assert.rejects(async () => invoke(), bothFaults);
      assert.equal(storage.hasWriter, false);
    }
    const acquire = storage.acquireWriter.bind(storage);
    storage.acquireWriter = async () => {
      const writer = await acquire();
      const call = writer.session.call.bind(writer.session);
      writer.session.call = async (metadata, data) => {
        if (JSON.parse(metadata).op === "close") throw new Error("close refused");
        return call(metadata, data);
      };
      return writer;
    };
    const { handle, capabilities } = JSON.parse((await bridge.openHost(open, storage)).metadata).result;
    const api = AsyncEmbeddedStow.attach({ callBinary: bridge.callBinaryAsync }, handle, capabilities);
    f.failFree();
    await assert.rejects(api.close(), bothFaults);
    assert.equal(storage.hasWriter, false);
    await api.close();
    f.balanced();
  } finally {
    await bridge.close();
    await adapter.close();
  }
});

for (const fault of ["free", "earlier", "writer", "getter", "payload", "reply"]) {
  test(`scratch: Worker retires deferred aborts after a consumed ${fault} failure`, { skip: jspiSkip }, async () => {
    const { f, bridge, adapter, storage } = await persistentFixture();
    const acquire = storage.acquireWriter.bind(storage);
    storage.acquireWriter = async () => {
      const owner = await acquire();
      const call = owner.session.call.bind(owner.session);
      owner.session.call = async (metadata, data) => {
        if (fault === "reply" && JSON.parse(metadata).op === "close") throw new Error("failed closing storage");
        return call(metadata, data);
      };
      return { ...owner, release() {
        owner.release();
        if (fault === "writer") throw new Error("release failed");
        if (fault === "getter") throw Object.defineProperty(new Error(), "message", {
          get() { throw new Error("unreadable diagnostic"); },
        });
      } };
    };
    const { handle, capabilities } = JSON.parse((await bridge.openHost(open, storage)).metadata).result;
    const { port1, port2 } = new MessageChannel();
    let host = new WorkerEmbeddedHost(port1);
    const stop = serveEmbeddedWorker(port2, Promise.resolve({ callBinary: bridge.callBinaryAsync }));
    let attempts = 0;
    const api = AsyncEmbeddedStow.attach({
      async callBinary(metadata, data, options) {
        const { op } = JSON.parse(metadata);
        if (op === "abortObjectWrite") {
          attempts++;
          throw new EmbeddedStowError("backpressure", "busy");
        }
        return host.callBinary(metadata, data, options);
      },
    }, handle, capabilities);
    try {
      if (fault === "earlier") f.failFree();
      await api.createBucket("assets");
      async function* failing() { yield payload(); throw new Error("source broke"); }
      await assert.rejects(api.putObjectStream("assets", "draft", failing(), { size: 3 }), /source broke/);
      assert.equal(attempts, 1);
      if (fault === "free") f.failFree();
      if (fault === "payload") {
        host.close();
        host = new WorkerEmbeddedHost(port1, { maxResponseBytes: 1 });
      }
      const code = fault === "reply" ? "runtime_error" : fault === "payload" ? "payload_limit" : "worker_error";
      await assert.rejects(api.close(), { code });
      assert.equal(storage.hasWriter, false);
      await assert.rejects(api.getObjectStream("assets", "draft"), { code: "closed" });
      assert.equal(attempts, 1);
      await api.close();
      f.balanced();
    } finally {
      host.close();
      stop();
      port1.close();
      port2.close();
      await bridge.close();
      await adapter.close();
    }
  });
}

test("scratch: writer release cannot mask refusal of a persistent open", { skip: jspiSkip }, async () => {
  const { bridge, adapter, storage } = await persistentFixture();
  const acquire = storage.acquireWriter.bind(storage);
  let releases = 0;
  storage.acquireWriter = async () => {
    const owner = await acquire();
    return { ...owner, release() { owner.release(); releases++; throw new Error("release failed"); } };
  };
  try {
    const denied = JSON.stringify({ version: 2, op: "open", options: { maxObjects: -1 } });
    await assert.rejects(bridge.openHost(denied, storage), (error: unknown) => {
      assert.ok(error instanceof AggregateError && error.cause === error.errors[0]);
      assert.equal(error.errors[0].code, "runtime_error");
      assert.equal(error.errors[1].message, "release failed");
      return true;
    });
    assert.equal(storage.hasWriter, false);
    assert.equal(releases, 1);
  } finally { await bridge.close(); await adapter.close(); }
});

test("scratch: a nested reset retires an async grant before its JSPI continuation", { skip: jspiSkip }, async () => {
  const f = await fixture("host");
  const bridge = await f.create();
  try {
    const { handle } = JSON.parse(bridge.callBinary(JSON.stringify({ version: 2, op: "open", options: { maxBytes: 4 } })).metadata).result;
    const request = (op: string) => JSON.stringify({ version: 2, op, handle, bucket: "assets", key: "key", size: 4 });
    const sync = (op: string) => assert.ok(JSON.parse(bridge.callBinary(request(op)).metadata).ok);
    sync("createBucket");
    f.intercept(() => sync("reset"));
    const grant = () => bridge.callBinaryAsync(request("openObjectWrite"));
    assert.ok(JSON.parse((await grant()).metadata).ok);
    sync("createBucket");
    assert.ok(JSON.parse((await grant()).metadata).ok);
  } finally { await bridge.close(); }
  f.balanced();
});
