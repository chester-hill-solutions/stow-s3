import assert from "node:assert/strict";
import { access, readFile } from "node:fs/promises";
import { test } from "node:test";

import { EmbeddedStow, EmbeddedStowError } from "../dist/index.js";
import { loadNodeWasmHost } from "../dist/node-wasm-host.js";
import { AsyncEmbeddedStow } from "../dist/async-embedded.js";
import { instantiateBloodWasm } from "../src/wasm-runtime.js";
import { loadBrowserWasmBridge } from "../src/browser-wasm-host.js";
import { ContentStore } from "../src/content-store.js";
import { ContentObjectHost } from "../src/content-object-host.js";
import { MemoryContentAdapter } from "./content-fixtures.js";
import "./wasm-scratch.js";
import { jspiSkip } from "./wasm-host-fixture.js";

test("loadNodeWasmHost starts the packaged memory runtime", async (t) => {
  try {
    await access(new URL("../dist/stow-runtime.wasm", import.meta.url));
  } catch {
    if (process.env.CI) {
      throw new Error("packaged WASM asset is missing in CI");
    }
    t.skip("WASM asset is built by the WASM test target");
    return;
  }

  const host = await loadNodeWasmHost();
  const runtime = EmbeddedStow.open(host, { maxBytes: 8, maxObjects: 2 });
  try {
    runtime.createBucket("package");
    runtime.putObject("package", "hello.txt", new TextEncoder().encode("hello"));
    assert.deepEqual(
      runtime.getObject("package", "hello.txt").data,
      new TextEncoder().encode("hello"),
    );
    assert.equal(typeof host.callBinary, "function");
    const metadata = JSON.stringify({ version: 2, op: "getObject", handle: runtime.handle, bucket: "package", key: "hello.txt" });
    const binary = host.callBinary?.(metadata);
    assert.ok(binary);
    assert.equal(JSON.parse(binary.metadata).result.data, undefined);
    assert.deepEqual(binary.data, new TextEncoder().encode("hello"));
    binary.data?.fill(0);
    assert.deepEqual(runtime.getObject("package", "hello.txt").data, new TextEncoder().encode("hello"));
    runtime.putObject("package", "empty", new Uint8Array());
    assert.deepEqual(runtime.getObject("package", "empty").data, new Uint8Array());
    const asynchronous = await AsyncEmbeddedStow.open({ callBinary: (request, data) => host.callBinaryAsync(request, data) }, { maxBytes: 8 });
    try {
      await asynchronous.createBucket("async");
      const bytes = new Uint8Array([0, 128, 255]);
      await asynchronous.putObject("async", "binary", bytes, { ifNoneMatch: "*" });
      bytes.fill(9);
      assert.deepEqual((await asynchronous.getObject("async", "binary")).data, new Uint8Array([0, 128, 255]));
      assert.deepEqual((await asynchronous.getObjectRange("async", "binary", { offset: 1, length: 2 })).data, new Uint8Array([128, 255]));
      await assert.rejects(asynchronous.putObject("async", "binary", bytes, { ifNoneMatch: "*" }), EmbeddedStowError);
    } finally {
      await asynchronous.close();
    }
    runtime.close();
    assert.throws(() => runtime.usage(), EmbeddedStowError);
  } finally {
    try {
      runtime.close();
    } catch {
      // The public close assertion may have completed already.
    }
    await host.close();
  }
});

for (const surface of ["sync", "async"] as const) {
  test(`${surface} binary managed saves retain observation bytes and commit metadata`, async () => {
    const host = await loadNodeWasmHost();
    const runtime = surface === "sync"
      ? EmbeddedStow.open(host, { maxBytes: 16 })
      : await AsyncEmbeddedStow.open({ callBinary: (request, data) => host.callBinaryAsync(request, data) }, { maxBytes: 16 });
    try {
      await runtime.createBucket("managed");
      const original = new Uint8Array([0, 128, 255]);
      await runtime.putObject("managed", "doc", original);
      const observed = await runtime.readForSave("managed", "doc");
      assert.deepEqual(observed.object.data, original);
      const replacement = new Uint8Array([255, 0, 129]);
      const saved = await runtime.saveObject("managed", "doc", replacement, { observationToken: observed.observationToken });
      assert.equal(saved.outcome, "committed");
      assert.equal(saved.object.size, replacement.length);
      assert.equal(saved.object.etag, (await runtime.headObject("managed", "doc")).etag);
      assert.deepEqual((await runtime.getObject("managed", "doc")).data, replacement);
    } finally {
      try { await runtime.close(); } finally { await host.close(); }
    }
  });
}

test("the raw save bridge distinguishes missing conditions from unknown tokens", async () => {
  const host = await loadNodeWasmHost();
  const runtime = EmbeddedStow.open(host);
  try {
    runtime.createBucket("raw-save");
    for (const [token, code] of [["", "invalid_save_condition"], ["unretained", "invalid_observation"]]) {
      const response = host.callBinary?.(JSON.stringify({ version: 2, op: "saveObject", handle: runtime.handle, bucket: "raw-save", key: "doc", observationToken: token }), new Uint8Array([1]));
      assert.ok(response);
      assert.equal(JSON.parse(response.metadata).error.code, code);
    }
  } finally {
    runtime.close();
    await host.close();
  }
});

test("save observations stay bound to their runtime and resource", async () => {
  const host = await loadNodeWasmHost();
  const first = EmbeddedStow.open(host);
  const second = EmbeddedStow.open(host);
  try {
    for (const runtime of [first, second]) runtime.createBucket("bindings");
    first.putObject("bindings", "doc", new Uint8Array([1]));
    second.putObject("bindings", "doc", new Uint8Array([2]));
    const observed = first.readForSave("bindings", "doc");
    assert.throws(() => second.saveObject("bindings", "doc", new Uint8Array([9]), { observationToken: observed.observationToken }), (error: unknown) => error instanceof EmbeddedStowError && error.code === "invalid_observation");
    assert.throws(() => first.saveObject("bindings", "other", new Uint8Array([9]), { observationToken: observed.observationToken }), (error: unknown) => error instanceof EmbeddedStowError && error.code === "invalid_save_condition");
    second.releaseObservation(observed.observationToken);
    assert.equal(first.saveObject("bindings", "doc", new Uint8Array([3]), { observationToken: observed.observationToken }).outcome, "committed");
    assert.deepEqual(second.getObject("bindings", "doc").data, new Uint8Array([2]));
    assert.throws(() => first.getObject("bindings", "other"), (error: unknown) => error instanceof EmbeddedStowError && error.code === "object_not_found");
  } finally {
    try { first.close(); second.close(); } finally { await host.close(); }
  }
});

const open = JSON.stringify({ version: 2, op: "open", options: { maxBytes: 10 } });
const request = (handle: number, op: string, version = 2) => JSON.stringify({ version, handle, op });

test("legacy WASM refuses host storage before writer acquisition but serves memory JSON v1 and binary v2", async () => {
  const bytes = await readFile(new URL("../dist/stow-runtime.wasm", import.meta.url));
  // Hide just the writer export, preserving close reporting and both wire protocols.
  const offset = bytes.indexOf("stow_host_writer_version");
  assert.notEqual(offset, -1);
  bytes.write("x", offset);
  const bridge = await loadBrowserWasmBridge({ wasmUrl: `data:application/wasm;base64,${bytes.toString("base64")}` });
  let acquisitions = 0;
  try {
    const reply = await bridge.openHost(open, {
      async acquireWriter(): Promise<never> { acquisitions++; throw new Error("unexpected writer acquisition"); },
      async call(): Promise<never> { throw new Error("unexpected host call"); },
    });
    assert.equal(acquisitions, 0);
    assert.equal(JSON.parse(reply.metadata).error.code, "persistence_unsupported");
    const json = EmbeddedStow.open({ call: bridge.call });
    json.createBucket("legacy");
    assert.equal(json.usage().bytes, 0);
    json.close();
    const binary = JSON.parse((await bridge.callBinaryAsync(open)).metadata);
    assert.equal(binary.version, 2);
    assert.equal(binary.ok, true);
    assert.equal(JSON.parse((await bridge.callBinaryAsync(request(binary.result.handle, "close"))).metadata).ok, true);
  } finally { await bridge.close(); }
});

test("refused binary close preserves its handle and JSON close retires each handle", async () => {
  const host = await loadNodeWasmHost();
  try {
    for (let i = 0; i < 256; i++) {
      const runtime = EmbeddedStow.open({ call: (metadata) => host.call(metadata) });
      const rejected = await host.callBinaryAsync(request(runtime.handle, "close", 3));
      assert.equal(JSON.parse(rejected.metadata).ok, false);
      assert.equal(runtime.usage().bytes, 0);
      runtime.close();
      assert.match(JSON.parse(host.call(request(runtime.handle, "usage", 1))).error.message, /is not open/);
    }
  } finally { await host.close(); }
});

for (const method of ["close", "exit"]) {
  test(`${method} rejects admission and drains active and queued opens before disposal`, { skip: jspiSkip }, async () => {
    const bridge = await instantiateBloodWasm(await readFile(new URL("../dist/stow-runtime.wasm", import.meta.url)));
    const adapter = new MemoryContentAdapter();
    await adapter.open("drain");
    const storage = new ContentObjectHost(new ContentStore(adapter));
    const { entered, resume } = adapter.pauseHeadReads();
    const first = bridge.openHost(open, storage);
    try {
      await Promise.race([entered, first.then(() => { throw new Error("open did not reach storage"); })]);
      const queued = bridge.callBinaryAsync(open);
      if (method === "exit") bridge.exit();
      let done = false;
      const closing = bridge.close().then(() => { done = true; });
      assert.equal(JSON.parse((await bridge.callBinaryAsync(open)).metadata).error.code, "closed");
      assert.equal(JSON.parse(bridge.callBinary(open).metadata).error.code, "closed");
      assert.equal(done, false);
      await assert.rejects(storage.acquireWriter(), { code: "already_open" });
      resume();
      for (const reply of await Promise.all([first, queued])) assert.equal(JSON.parse(reply.metadata).ok, true);
      await closing;
      assert.equal(done, true);
      const owner = await storage.acquireWriter();
      owner.release();
    } finally { resume(); await bridge.close(); await adapter.close(); }
  });
}

test("host open checks the v2 operation before ownership and refuses malformed sessions", { skip: jspiSkip }, async () => {
  const bridge = await instantiateBloodWasm(await readFile(new URL("../dist/stow-runtime.wasm", import.meta.url)));
  const events: string[] = [];
  const store = {
    async acquireWriter() {
      events.push("acquire");
      return Object.defineProperty({ release() { events.push("release"); } }, "drain", { value: true });
    },
    async call(): Promise<never> { throw new Error("unexpected catalogue read"); },
  };
  try {
    for (const [version, op, code] of [[1, "open", "unsupported_protocol"], [2, "close", "invalid_request"]]) {
      const reply = await bridge.openHost(JSON.stringify({ version, op }), store);
      assert.equal(JSON.parse(reply.metadata).error.code, code);
    }
    assert.deepEqual(events, []);
    assert.equal(JSON.parse((await bridge.openHost(open, store)).metadata).error.code, "persistence_unsupported");
    assert.deepEqual(events, ["acquire", "release"]);
  } finally { await bridge.close(); }
});

test("WASM refuses missing adapter ownership and non-symbol grants before catalogue access", { skip: jspiSkip }, async () => {
  const wasm = await loadNodeWasmHost();
  const adapter = new MemoryContentAdapter();
  await adapter.open("grants");
  const host = new ContentObjectHost(new ContentStore(adapter));
  let reads = 0;
  let releases = 0;
  adapter.getHead = async () => { reads++; throw new Error("unexpected catalogue read"); };
  try {
    for (const value of [undefined, () => ({ token: "invalid", release() { releases++; } })]) {
      Object.defineProperty(adapter, "acquireWriter", { configurable: true, value });
      const reply = await wasm.openHost(open, host);
      assert.equal(JSON.parse(reply.metadata).error.code, "persistence_unsupported");
      assert.equal(host.hasWriter, false);
    }
    assert.equal(reads, 0);
    assert.equal(releases, 1);
  } finally { await wasm.close(); await adapter.close(); }
});

test("independent bridges exclude a second writer until the first retires", { skip: jspiSkip }, async () => {
  const a = await loadNodeWasmHost();
  const b = await loadNodeWasmHost();
  const adapter = new MemoryContentAdapter();
  const peer = new MemoryContentAdapter(adapter.database);
  await adapter.open("shared");
  await peer.open("shared");
  const storage = new ContentObjectHost(new ContentStore(adapter));
  const other = new ContentObjectHost(new ContentStore(peer));
  try {
    const first = JSON.parse((await a.openHost(open, storage)).metadata).result;
    const runtime = AsyncEmbeddedStow.attach({ callBinary: (m, d) => a.callBinaryAsync(m, d) }, first.handle, first.capabilities);
    await runtime.createBucket("assets");
    await runtime.putObject("assets", "a", new Uint8Array(7));
    async function* paused() {
      yield Uint8Array.of(1);
      for (const candidate of [storage, new ContentObjectHost(new ContentStore(adapter)), other]) {
        assert.equal(JSON.parse((await b.openHost(open, candidate)).metadata).error?.code, "already_open");
      }
      yield new Uint8Array(6);
    }
    await runtime.putObjectStream("assets", "a", paused(), { size: 7 });
    await runtime.close();
    const second = JSON.parse((await b.openHost(open, other)).metadata).result;
    const reopened = AsyncEmbeddedStow.attach({ callBinary: (m, d) => b.callBinaryAsync(m, d) }, second.handle, second.capabilities);
    assert.deepEqual(await reopened.usage(), { bytes: 7, objects: 1 });
    assert.equal((await reopened.getObject("assets", "a")).data?.[0], 1);
    await assert.rejects(reopened.putObject("assets", "b", new Uint8Array(7)), { code: "quota_exceeded" });
    await reopened.close();
  } finally { await a.close(); await b.close(); await adapter.close(); await peer.close(); }
});
test("open pins one catalogue and drops the view before live reads", { skip: jspiSkip }, async () => {
  const wasm = await loadNodeWasmHost();
  const adapter = new MemoryContentAdapter();
  await adapter.open("views");
  const store = new ContentStore(adapter);
  const host = new ContentObjectHost(store);
  const seed = JSON.parse((await wasm.openHost(open, host)).metadata).result;
  const runtime = AsyncEmbeddedStow.attach({ callBinary: (m, d) => wasm.callBinaryAsync(m, d) }, seed.handle, seed.capabilities);
  try {
    await runtime.createBucket("first");
    await runtime.putObject("first", "key", new Uint8Array(7));
    const head = await adapter.getHead("embedded-object-catalog");
    await runtime.createBucket("second");
    await runtime.close();
    const live = adapter.getHead.bind(adapter);
    for (const scenario of ["old", "new", "switch"]) {
      let loads = 0;
      adapter.getHead = async (name) => {
        loads++;
        return scenario === "old" || (scenario === "switch" && loads === 1) ? head : live(name);
      };
      const result = JSON.parse((await wasm.openHost(open, new ContentObjectHost(store))).metadata).result;
      assert.equal(loads, 1);
      const list = await wasm.callBinaryAsync(request(result.handle, "listBuckets"));
      assert.equal(JSON.parse(list.metadata).result.buckets.length, scenario === "old" ? 1 : 2);
      await wasm.callBinaryAsync(request(result.handle, "close"));
    }
    assert.ok(head.recordId);
    const record = await adapter.getRecord(head.recordId);
    assert.ok(record);
    const catalog = JSON.parse(new TextDecoder().decode(record.metadata));
    catalog.buckets = [];
    adapter.getHead = async () => head;
    adapter.getRecord = async () => ({ ...record, metadata: new TextEncoder().encode(JSON.stringify(catalog)) });
    assert.equal(JSON.parse((await wasm.openHost(open, new ContentObjectHost(store))).metadata).ok, false);
  } finally { await wasm.close(); await adapter.close(); }
});

test("a consumed host error frees the handle and writer; unsupported writers fail before use", { skip: jspiSkip }, async () => {
  const wasm = await loadNodeWasmHost();
  const adapter = new MemoryContentAdapter();
  await adapter.open("close");
  const store = new ContentStore(adapter);
  const host = new ContentObjectHost(store);
  const acquire = host.acquireWriter.bind(host);
  host.acquireWriter = async () => {
    const writer = await acquire();
    const call = writer.session.call.bind(writer.session);
    writer.session.call = async (metadata, data) => {
      if (JSON.parse(metadata).op === "close") throw new Error("injected close failure");
      return call(metadata, data);
    };
    return writer;
  };
  try {
    const handle = JSON.parse((await wasm.openHost(open, host)).metadata).result.handle;
    const closed = await wasm.callBinaryAsync(request(handle, "close"));
    assert.match(JSON.parse(closed.metadata).error.message, /injected close failure/);
    assert.match(JSON.parse((await wasm.callBinaryAsync(request(handle, "usage"))).metadata).error.message, /is not open/);
    assert.equal(JSON.parse((await wasm.openHost(open, new ContentObjectHost(store))).metadata).ok, true);
    const denied = await wasm.openHost(open, { call: host.call.bind(host) });
    assert.equal(JSON.parse(denied.metadata).error.code, "persistence_unsupported");
  } finally { await wasm.close(); await adapter.close(); }
});

test("failed writer activation retires native boxes and preserves the caller's store", { skip: jspiSkip }, async () => {
  const bridge = await instantiateBloodWasm(await readFile(new URL("../dist/stow-runtime.wasm", import.meta.url)));
  const activation = new Error("activation failed");
  const drain = new Error("drain failed");
  const release = new Error("release failed");
  let failCleanup = true;
  let activate = false;
  let held = false;
  let drains = 0;
  let releases = 0;
  const calls = new Set<string>();
  const store = {
    async acquireWriter() {
      assert.equal(held, false);
      held = true;
      return {
        opened() { if (!activate) throw activation; },
        async drain() { drains++; if (failCleanup) throw drain; },
        release() { held = false; releases++; if (failCleanup) throw release; },
      };
    },
    async call(metadata: string) {
      calls.add(JSON.parse(metadata).op);
      return { metadata: JSON.stringify({ version: 2, ok: true, result: { buckets: [] } }) };
    },
  };
  try {
    await assert.rejects(bridge.openHost(open, store), (error: unknown) => {
      assert.ok(error instanceof AggregateError);
      assert.equal(error.cause, activation);
      assert.deepEqual(error.errors, [activation, drain, release]);
      return true;
    });
    failCleanup = false;
    // Exceed the packaged runtime's 1,023 usable native slots.
    for (let i = 0; i < 1024; i++) {
      await assert.rejects(bridge.openHost(open, store), (error: unknown) => error === activation);
    }
    assert.equal(drains, 1025);
    assert.equal(releases, drains);
    activate = true;
    assert.equal(JSON.parse((await bridge.openHost(open, store)).metadata).ok, true);
  } finally { await bridge.close(); }
  assert.deepEqual([...calls], ["listBuckets"]);
  assert.equal(held, false);
});

test("bridge disposal reports drain and release failures without closing the caller", { skip: jspiSkip }, async () => {
  const bridge = await instantiateBloodWasm(await readFile(new URL("../dist/stow-runtime.wasm", import.meta.url)));
  const adapter = new MemoryContentAdapter();
  await adapter.open("disposal");
  const storage = new ContentObjectHost(new ContentStore(adapter));
  const drainError = new Error("stage cleanup failed");
  const releaseError = new Error("lease release failed");
  const events: string[] = [];
  const acquire = storage.acquireWriter.bind(storage);
  storage.acquireWriter = async () => {
    const writer = await acquire();
    return {
      ...writer,
      async drain() { events.push("drain"); throw drainError; },
      release() { events.push("release"); writer.release(); throw releaseError; },
    };
  };
  try {
    assert.equal(JSON.parse((await bridge.openHost(open, storage)).metadata).ok, true);
    bridge.exit();
    await assert.rejects(bridge.close(), (error: unknown) => {
      assert.ok(error instanceof AggregateError);
      assert.deepEqual(error.errors, [drainError, releaseError]);
      return true;
    });
    assert.deepEqual(events, ["drain", "release"]);
    const owner = await acquire();
    owner.release();
  } finally { await adapter.close(); }
});

test("synchronous opens between JSPI delivery and completion keep independent replies", async () => {
  const host = await loadNodeWasmHost();
  try {
    const pending = host.callBinaryAsync(open);
    const sync = await Promise.resolve().then(() => EmbeddedStow.open(host));
    const asyncHandle = JSON.parse((await pending).metadata).result.handle;
    assert.notEqual(sync.handle, asyncHandle);
    sync.createBucket("sync");
    assert.deepEqual(JSON.parse((await host.callBinaryAsync(request(asyncHandle, "listBuckets"))).metadata).result.buckets, []);
    sync.close();
    assert.equal(JSON.parse((await host.callBinaryAsync(request(asyncHandle, "close"))).metadata).ok, true);
  } finally { await host.close(); }
});

for (const action of ["copy", "close", "dispose"]) {
  test(`host session isolates caller publication and stages: ${action}`, { skip: jspiSkip }, async () => {
    const wasm = await loadNodeWasmHost();
    const adapter = new MemoryContentAdapter();
    await adapter.open("caller");
    const storage = new ContentObjectHost(new ContentStore(adapter));
    const direct = async (op: string, fields = {}, data = new Uint8Array()) =>
      JSON.parse((await storage.call(JSON.stringify({ version: 2, op, ...fields }), data)).metadata);
    try {
      const bucket = "assets";
      await direct("createBucket", { bucket });
      const { token } = (await direct("startPut", { bucket, key: "pending" })).result;
      await direct("writePut", { token, offset: 0 }, Uint8Array.of(9));
      const first = JSON.parse((await wasm.openHost(open, storage)).metadata).result;
      const runtime = AsyncEmbeddedStow.attach({ callBinary: (m, d) => wasm.callBinaryAsync(m, d) }, first.handle, first.capabilities);
      await runtime.putObject(bucket, "a", new Uint8Array(7));
      if (action === "copy") {
        const copied = await direct("copyObject", { sourceBucket: bucket, sourceKey: "a", destinationBucket: bucket, destinationKey: "b" });
        assert.equal(copied.error?.code, "already_open");
        assert.deepEqual(await runtime.usage(), { bytes: 7, objects: 1 });
      }
      if (action === "close") await runtime.close();
      else await wasm.close();
      assert.deepEqual(await adapter.listStages(), [token]);
      assert.equal((await direct("commitPut", { token, size: 1, etag: "saved", lastModified: new Date().toISOString() })).ok, true);
    } finally { await wasm.close(); await adapter.close(); }
  });
}
