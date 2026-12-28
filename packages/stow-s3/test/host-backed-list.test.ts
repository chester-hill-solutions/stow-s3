import assert from "node:assert/strict";
import { test } from "node:test";
import { AsyncEmbeddedStow } from "../dist/async-embedded.js";
import { decodeEmbeddedResponse, type EmbeddedCapabilities } from "../dist/embedded.js";
import type { HostObjectStoreBridge } from "../dist/wasm-bridge.js";
import { ContentObjectHost } from "../src/content-object-host.js";
import { ContentStore } from "../src/content-store.js";
import { MemoryContentAdapter } from "./content-fixtures.js";
import { hasCode, jspiSkip, response, sharedWasmHost } from "./wasm-host-fixture.js";

const host = sharedWasmHost();

async function openCatalogue(storage: HostObjectStoreBridge, maxBytes?: number) {
  const wasm = host();
  const reply = await wasm.openHost(JSON.stringify({ version: 2, op: "open", options: { maxBytes } }), storage);
  const { handle, capabilities } = decodeEmbeddedResponse<{ handle: number; capabilities: EmbeddedCapabilities }>(JSON.parse(reply.metadata), 2);
  return AsyncEmbeddedStow.attach({ callBinary: (m, d) => wasm.callBinaryAsync(m, d) }, handle, capabilities);
}

function openFixture(call: HostObjectStoreBridge["call"], maxBytes?: number) {
  return openCatalogue({ call, async acquireWriter() { return { release() {} }; } }, maxBytes);
}

test("one typed request governs the operation, target, bytes and read range", async (t) => {
  const wasm = host();
  const json = (request: string) => JSON.parse(wasm.call(request));
  const { handle } = json('{"version":1,"op":"open"}').result;
  t.after(() => { json(JSON.stringify({ version: 1, handle, op: "close" })); });
  const call = (fields: string) => json(`{"version":1,"handle":${handle},"bucket":"assets","key":"a",${fields}}`);
  assert.equal(call('"op":"createBucket"').ok, true);
  assert.equal(call('"op":"putObject","data":"AQI="').ok, true);
  const rejected = [
    '"op":"deleteObject","op":"headObject"', '"op":"putObject","k\\u0065y":"b"',
    '"op":"putObject","data":null', '"op":"putObject","data":"AA==","data":"Ag=="',
    '"op":"putObject","metadata":{"author":true}', '"op":"putObject","contentType":0',
    '"op":"getObjectRange","range":{"offset":0.5,"length":1}',
    '"op":"getObjectRange","range":{"offset":0,"offset":1,"length":1}',
    '"op":"listObjects","list":{"prefix":false}',
  ];
  for (const fields of rejected) {
    assert.equal(call(fields).error?.code, "invalid_request", fields);
    assert.equal(call('"op":"getObject"').result.data, "AQI=");
  }
  const metadata = { 'a"b': "value", "日本語": "✓", "a\\b": "other" };
  const put = call(`"op":"putObject","data":"Aw==","metadata":${JSON.stringify(metadata)}`);
  assert.deepEqual(put.result.metadata, metadata);
  assert.deepEqual(call('"op":"headObject"').result.metadata, metadata);
});

test("invalid quota declarations cannot silently select default limits", async () => {
  const wasm = host();
  const invalid = [
    '"options":null', '"options":[]', '"options":{"maxBytes":1.5}', '"options":{"maxObjects":"1"}',
    '"options":{"maxMultipartUploads":null}', '"options":{"maxBytes":1,"maxBytes":50}',
    '"options":{"maxBytes":1},"options":{}',
  ];
  for (const fields of invalid) {
    const request = (version: number) => `{"version":${version},"op":"open",${fields}}`;
    const one = JSON.parse(wasm.call(request(1)));
    assert.equal(one.error?.code, "invalid_request", fields);
    const two = JSON.parse((await wasm.callBinaryAsync(request(2))).metadata);
    assert.equal(two.error?.code, "invalid_request", fields);
  }
});

test("host reads release inadmissible snapshots before requesting their bytes", { skip: jspiSkip }, async (t) => {
  let size = 5, reads = 0, releases = 0;
  const runtime = await openFixture(async (metadata) => {
    const { op, bucket, key, length } = JSON.parse(metadata);
    if (op === "listBuckets") return response({ buckets: [{ name: "assets" }], usage: { bytes: 4, objects: 1 } });
    if (op === "openObject") return response({ token: "pin", object: { bucket, key, size } });
    if (op === "closeObject") releases++;
    if (op === "readObject") {
      reads++;
      return response(null, new Uint8Array(length).fill(17));
    }
    return response(null);
  }, 4);
  t.after(() => runtime.close());
  await assert.rejects(runtime.getObject("assets", "a"), hasCode("runtime_error"));
  await assert.rejects(runtime.getObjectStream("assets", "a"), hasCode("runtime_error"));
  assert.deepEqual([reads, releases], [0, 2]);
  size = 4;
  assert.deepEqual((await runtime.getObject("assets", "a")).data, new Uint8Array(4).fill(17));
  assert.deepEqual([reads, releases], [1, 3]);
});

test("host COPY requires a complete source identity before invoking publication", { skip: jspiSkip }, async (t) => {
  const source = { bucket: "assets", key: "source", size: 1, etag: "original" };
  let head: unknown;
  let copies = 0;
  const runtime = await openFixture(async (metadata) => {
    const { op, key } = JSON.parse(metadata);
    if (op === "listBuckets") return response({ buckets: [{ name: source.bucket }], usage: { bytes: 1, objects: 1 } });
    if (op === "headObject" && key === source.key) return response(head);
    if (op === "headObject") return { metadata: JSON.stringify({ version: 2, ok: false, error: { code: "object_not_found" } }) };
    if (op === "copyObject") copies++;
    return response(null);
  });
  t.after(() => runtime.close());
  for (head of [{ size: 1 }, { ...source, key: null }, { ...source, bucket: 42 }, { ...source, etag: "" }, { ...source, size: -1 }]) {
    await assert.rejects(runtime.copyObject("assets", "source", "assets", "copy"), hasCode("runtime_error"));
    assert.equal(copies, 0);
  }
});

test("paged host accounting refuses ambiguous membership and releases the writer", { skip: jspiSkip }, async () => {
  const row = { bucket: "assets", key: "a", size: 2 };
  for (const page of [
    { objects: [{ ...row, bucket: 1 }] },
    { objects: [row, row] },
    { objects: [row], truncated: true, nextCursor: "z" },
    { objects: [{ ...row, key: "" }] },
  ]) {
    let releases = 0;
    const storage = {
      async acquireWriter() { return { release() { releases++; } }; },
      async call(metadata: string) {
        const { op, list } = JSON.parse(metadata);
        if (op === "listBuckets") return response({ buckets: [{ name: "assets" }] });
        if (op === "listObjects") return response(list.cursor ? { objects: [row] } : page);
        return response(null);
      },
    };
    await assert.rejects(openCatalogue(storage), hasCode("runtime_error"));
    assert.equal(releases, 1);
  }
});

test("paged accounting follows opaque cursors while checking key order across pages", { skip: jspiSkip }, async () => {
  for (const second of ["1", "z"]) {
    const cursors: string[] = [];
    const open = (quota: number) => openFixture(async (metadata) => {
      const { op, list } = JSON.parse(metadata);
      if (op === "listBuckets") return response({ buckets: [{ name: "assets" }] });
      if (op !== "listObjects") return response(null);
      const page = cursors.length % 3;
      cursors.push(list.cursor);
      const row = { key: ["a", "b", "c"][page], size: page + 1 };
      return response({ objects: [row], truncated: page < 2, nextCursor: ["z", second][page] });
    }, quota);
    const runtime = await open(6);
    try {
      assert.deepEqual(await runtime.usage(), { bytes: 6, objects: 3 });
    } finally {
      await runtime.close();
    }
    await assert.rejects(open(5), hasCode("quota_exceeded"));
    assert.deepEqual(cursors, Array(3).fill(["", "z", second]).flat());
  }
});

test("host object pages validate before exposing rows or delimiter groups", { skip: jspiSkip }, async (t) => {
  const row = { bucket: "assets", key: "dir/a", size: 2, etag: "tag" };
  const good = { objects: [row], commonPrefixes: ["dir/b/"], truncated: true, nextCursor: "opaque" };
  let page: unknown;
  const runtime = await openFixture(async (metadata) => {
    const { op } = JSON.parse(metadata);
    if (op === "listBuckets") return response({ buckets: [{ name: "assets" }], usage: { bytes: 2, objects: 1 } });
    return response(op === "listObjects" ? page : null);
  });
  t.after(() => runtime.close());
  const list = () => runtime.listObjects("assets", { prefix: "dir/", delimiter: "/", limit: 2 });
  for (page of [
    { objects: "bad" }, { objects: [] }, { objects: [], truncated: true, nextCursor: "opaque" },
    { ...good, objects: [row, row] }, { ...good, objects: [{ ...row, bucket: "other" }] },
    { ...good, objects: [{ ...row, key: "outside" }] }, { ...good, objects: [{ ...row, size: -1 }] },
    { ...good, objects: [{ ...row, etag: 1 }] }, { ...good, objects: [{ key: row.key, size: 2 }] },
    { ...good, objects: [{ ...row, size: Number.MAX_SAFE_INTEGER + 1 }] },
    { ...good, commonPrefixes: "bad" }, { ...good, commonPrefixes: ["outside/"] },
    { ...good, commonPrefixes: ["dir/b/", "dir/c/"] }, { ...good, nextCursor: "" },
    { ...good, truncated: "true" }, { ...good, objects: [{ ...row, key: "dir/b/nested" }] },
  ]) {
    await assert.rejects(list(), hasCode("runtime_error"));
  }
  page = good;
  assert.deepEqual(await list(), good);
  const safe = { ...row, size: Number.MAX_SAFE_INTEGER, metadata: { "français": "✓" } };
  for (const data of [42, null, "AA==", [0], { length: 1 }]) {
    page = { ...good, objects: [{ ...safe, data }] };
    assert.deepEqual(await list(), { ...good, objects: [safe] });
  }
  page = { ...good, objects: [] };
  assert.deepEqual(await list(), page);
});

test("live host bucket lists reject invalid catalogues without returning a partial view", { skip: jspiSkip }, async (t) => {
  const original = [{ name: "second", creationDate: "yesterday" }, { name: "first", creationDate: "" }];
  let buckets: unknown = original;
  const runtime = await openFixture(async () => response({ buckets, usage: { bytes: 0, objects: 0 } }));
  t.after(() => runtime.close());
  assert.deepEqual(await runtime.listBuckets(), original);
  for (buckets of [null, {}, [...original, {}], [...original, original[0]]]) {
    await assert.rejects(runtime.listBuckets(), hasCode("runtime_error"));
  }
  buckets = original;
  assert.deepEqual(await runtime.listBuckets(), original);
});

test("host copy confirms the admitted destination, size and ETag even after a lost reply", { skip: jspiSkip }, async (t) => {
  const source = { bucket: "assets", key: "source", size: 4, etag: "original" };
  const copy = { ...source, key: "copy" };
  let current = source;
  let reply: unknown;
  let publications = 0;
  const runtime = await openFixture(async (metadata) => {
    const { op, key } = JSON.parse(metadata);
    if (op === "listBuckets") {
      const objects = current === source ? 1 : 2;
      return response({ buckets: [{ name: "assets" }], usage: { objects, bytes: objects * source.size } });
    }
    if (op === "headObject") {
      if (key === source.key) return response(source);
      if (key === copy.key && current === copy) return response(copy);
      return { metadata: JSON.stringify({ version: 2, ok: false, error: { code: "object_not_found" } }) };
    }
    if (op === "close") return response(null);
    if (op !== "copyObject") throw new Error(`unexpected ${op}`);
    current = copy;
    publications++;
    if (reply === undefined) throw new Error("reply lost");
    return response(reply);
  }, 8);
  t.after(() => runtime.close());
  const publish = (key = copy.key) => runtime.copyObject(source.bucket, source.key, copy.bucket, key);
  for (reply of [undefined, null, source, { ...copy, bucket: "wrong" }, { ...copy, size: 0 }, { ...copy, etag: "stale" }]) {
    const before = publications;
    await assert.rejects(publish(), hasCode("runtime_error"));
    assert.deepEqual(await runtime.usage(), { bytes: 8, objects: 2 });
    await assert.rejects(publish("extra"), hasCode("quota_exceeded"));
    assert.equal(publications, before + 1);
  }
  reply = copy;
  assert.equal((await publish()).etag, source.etag);
});

for (const backend of ["memory", "host"] as const) {
  test(`real async ${backend} delimiter pages preserve prefix rows and UTF-8 cursors`, { skip: backend === "host" ? jspiSkip : false }, async () => {
    const adapter = new MemoryContentAdapter();
    let runtime: AsyncEmbeddedStow | undefined;
    try {
      if (backend === "memory") {
        runtime = await AsyncEmbeddedStow.open({ callBinary: (m, d) => host().callBinaryAsync(m, d) });
      } else {
        await adapter.open("listing");
        const storage = new ContentObjectHost(new ContentStore(adapter));
        runtime = await openCatalogue(storage);
      }
      await runtime.createBucket("listing");
      for (const key of ["dir/\u{10000}/a", "dir/\uE000/a", "dir/\uE000/b", "dir/a.txt", "other/b"]) {
        await runtime.putObject("listing", key, new Uint8Array([1]));
      }
      let cursor: string | undefined;
      for (const [index, expected] of ["dir/a.txt", "dir/\uE000/", "dir/\u{10000}/"].entries()) {
        const page = await runtime.listObjects("listing", { prefix: "dir/", delimiter: "/", limit: 1, cursor });
        assert.deepEqual(page.objects.map((object) => object.key), index === 0 ? [expected] : []);
        assert.deepEqual(page.commonPrefixes ?? [], index === 0 ? [] : [expected]);
        assert.equal(page.truncated, index < 2);
        if (page.truncated) assert.equal(page.nextCursor, expected);
        cursor = page.nextCursor;
      }
    } finally {
      try { await runtime?.close(); } finally { if (backend === "host") await adapter.close(); }
    }
  });
}
