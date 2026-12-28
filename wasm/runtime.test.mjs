import assert from "node:assert/strict";
import { after, test } from "node:test";

import { EmbeddedStow, EmbeddedStowError } from "../packages/stow-s3/dist/embedded.js";
import { instantiateBloodWasm } from "../packages/stow-s3/dist/wasm-runtime.js";
import {
  acquireWriter, bridge, host, missing, ok, refusedCatalogue, requiresJSPI,
  runtime, sendRequest, text, wasmBytes,
} from "./runtime-harness.mjs";

test("EmbeddedStow drives the real memory runtime", async (t) => {
  const embedded = EmbeddedStow.open(host, { maxBytes: 10, maxObjects: 2 });
  t.after(() => embedded.close());
  const capabilities = embedded.capabilities();
  assert.equal(capabilities.conditionalWrites, true);
  assert.equal(capabilities.guardedSaves, true);
  assert.equal(capabilities.durableSaveRequests, false);
  assert.equal(capabilities.recoveryHolds, false);
  embedded.createBucket("assets");
  const put = embedded.putObject("assets", "hello.txt", text.encode("hello"), { ifNoneMatch: "*" });
  assert.equal(put.size, 5);

  const got = embedded.getObject("assets", "hello.txt");
  assert.deepEqual(got.data, text.encode("hello"));
  const otherRead = embedded.getObject("assets", "hello.txt");
  embedded.putObject("assets", "hello.txt", text.encode("world"), {
    ifMatch: `"${got.etag}"`,
  });
  for (const [key, options] of [
    ["hello.txt", { ifMatch: otherRead.etag }],
    ["hello.txt", { ifNoneMatch: "*" }],
    ["missing.txt", { ifMatch: otherRead.etag }],
  ]) {
    assert.throws(
      () => embedded.putObject("assets", key, text.encode("stale"), options),
      (error) => error instanceof EmbeddedStowError && error.code === "precondition_failed",
    );
  }
  assert.deepEqual(embedded.getObject("assets", "hello.txt").data, text.encode("world"));
  assert.deepEqual(embedded.usage(), { bytes: 5, objects: 1 });
  embedded.putObject("assets", "hello.txt", text.encode("hello"));
  const listed = embedded.listObjects("assets", { limit: 1 });
  assert.equal(listed.truncated, false);
  assert.deepEqual(listed.objects.map((object) => object.key), ["hello.txt"]);
  assert.deepEqual(embedded.listBuckets().map((bucket) => bucket.name), ["assets"]);
  embedded.copyObject("assets", "hello.txt", "assets", "copy.txt");

  assert.throws(
    () => embedded.putObject("assets", "too-large", text.encode("123456")),
    /quota/i,
  );
  assert.deepEqual(embedded.usage(), { bytes: 10, objects: 2 });
  embedded.reset();
  assert.deepEqual(embedded.usage(), { bytes: 0, objects: 0 });
  embedded.close();
  assert.throws(() => embedded.usage(), EmbeddedStowError);
});

const refusedWith = (code) => (error) => error?.code === code;

test("guarded saves observe, publish, refuse a stale observation, and replace", async (t) => {
  const embedded = EmbeddedStow.open(host, { maxBytes: 1 << 20, maxObjects: 100 });
  t.after(() => embedded.close());
  embedded.createBucket("saves");
  const save = (value, options) => embedded.saveObject("saves", "doc.txt", text.encode(value), options);

  const absent = embedded.readForSave("saves", "doc.txt");
  assert.equal(absent.absent, true);
  assert.equal(typeof absent.observationToken, "string");
  const created = save("first", { observationToken: absent.observationToken });
  assert.equal(created.outcome, "committed");

  const observed = embedded.readForSave("saves", "doc.txt");
  assert.deepEqual(observed.object.data, text.encode("first"));
  embedded.putObject("saves", "doc.txt", text.encode("interloper"));
  assert.throws(() => save("second", { observationToken: observed.observationToken }), refusedWith("save_conflict"));
  // The refused save did not overwrite what the other writer published.
  assert.deepEqual(embedded.getObject("saves", "doc.txt").data, text.encode("interloper"));

  const fresh = embedded.readForSave("saves", "doc.txt");
  assert.equal(
    save("third", { observationToken: fresh.observationToken }).outcome,
    "committed",
  );

  assert.throws(() => save("unobserved", {}), refusedWith("invalid_save_condition"));
  assert.throws(() => save("keyed", { replace: true, requestKey: "rk-1" }), refusedWith("save_requests_unsupported"));

  const released = embedded.readForSave("saves", "doc.txt");
  embedded.releaseObservation(released.observationToken);
  assert.throws(() => save("after release", { observationToken: released.observationToken }), refusedWith("invalid_observation"));

  assert.equal(save("replaced", { replace: true }).outcome, "committed");
  assert.deepEqual(embedded.getObject("saves", "doc.txt").data, text.encode("replaced"));
});

test("a delimiter groups keys into directory rows", async (t) => {
  const embedded = EmbeddedStow.open(host, { maxBytes: 1 << 20, maxObjects: 100 });
  t.after(() => embedded.close());
  embedded.createBucket("tree");
  for (const key of ["root.txt", "docs/a.txt", "docs/b.txt", "docs/deep/c.txt", "img/logo.png"]) {
    embedded.putObject("tree", key, text.encode(key));
  }

  const flat = embedded.listObjects("tree", {});
  assert.equal(flat.objects.length, 5);
  assert.deepEqual(flat.commonPrefixes, []);

  const top = embedded.listObjects("tree", { delimiter: "/" });
  assert.deepEqual(top.objects.map((object) => object.key), ["root.txt"]);
  assert.deepEqual(top.commonPrefixes, ["docs/", "img/"]);

  const docs = embedded.listObjects("tree", { prefix: "docs/", delimiter: "/" });
  assert.deepEqual(docs.objects.map((object) => object.key), ["docs/a.txt", "docs/b.txt"]);
  assert.deepEqual(docs.commonPrefixes, ["docs/deep/"]);

  const first = embedded.listObjects("tree", { delimiter: "/", limit: 1 });
  assert.equal(first.truncated, true);
  assert.deepEqual(first.commonPrefixes, ["docs/"]);
  assert.equal(first.nextCursor, "docs/");
  const second = embedded.listObjects("tree", { delimiter: "/", limit: 1, cursor: first.nextCursor });
  assert.deepEqual(second.commonPrefixes, ["img/"]);
  const third = embedded.listObjects("tree", { delimiter: "/", limit: 1, cursor: second.nextCursor });
  assert.deepEqual(third.objects.map((object) => object.key), ["root.txt"]);
  assert.equal(third.truncated, false);
});

test("replacement rechecks its predecessor and preserves other reservations", async (t) => {
  const call = await runtime(t);
  const seven = new Uint8Array(7).fill(7);
  await call("putObject", {}, seven);
  const { token } = await call("openObjectWrite", { size: 7 });
  await call("writeObjectChunk", { token }, seven);
  await call("deleteObject");
  await call("putObject", { key: "b" }, seven);
  await call("commitObjectWrite", { token }, undefined, "quota_exceeded");
  await call("getObject", {}, undefined, "object_not_found");
  assert.deepEqual(await call("getObject", { key: "b" }), seven);
  assert.deepEqual((await call("listObjects")).objects.map(({ key }) => key), ["b"]);
  assert.deepEqual(await call("usage"), { bytes: 7, objects: 1 });

  const pending = await call("openObjectWrite", { size: 3 });
  await call("putObject", { key: "c" }, new Uint8Array(1), "quota_exceeded");
  await call("putObject", { key: "b" }, new Uint8Array(2));
  await call("putObject", {}, new Uint8Array(1));
  await call("writeObjectChunk", pending, seven.slice(0, 3));
  await call("commitObjectWrite", pending);
  assert.deepEqual(await call("usage"), { bytes: 5, objects: 2 });
});

test("deleted bucket retires the writer on failed publication", async (t) => {
  const call = await runtime(t);
  const writer = await call("openObjectWrite", { size: 10 });
  await call("writeObjectChunk", writer, new Uint8Array(10));
  await call("deleteBucket");
  await call("commitObjectWrite", writer, undefined, "bucket_not_found");
  await call("createBucket");
  const retry = await call("openObjectWrite", { size: 10 });
  await call("abortObjectWrite", retry);
});

test("reader pins ordinary replacements; reset retires sessions and observations", async (t) => {
  const call = await runtime(t);
  const { observationToken } = await call("readForSave", { key: "missing" });
  const first = await call("putObject", {}, Uint8Array.of(1, 2));
  const { token } = await call("openObjectRead");
  const range = (offset, length, error) => call("getObjectRange", { range: { offset, length } }, undefined, error);
  assert.deepEqual(await range(1, 1), Uint8Array.of(2));
  assert.deepEqual(await range(2, 0), new Uint8Array());
  await range(2, 1, "runtime_error");
  await range(-1, 1, "runtime_error");
  await range(0, 262145, "runtime_error");
  const writer = await call("openObjectWrite", { size: 1, ifMatch: first.etag });
  await call("writeObjectChunk", writer, Uint8Array.of(4));
  await call("putObject", {}, Uint8Array.of(3));
  await call("commitObjectWrite", writer, undefined, "precondition_failed");
  assert.deepEqual(await call("readObjectChunk", { token, length: 1 }), Uint8Array.of(1));
  const pending = await call("openObjectWrite", { size: 10 });
  await call("writeObjectChunk", pending, new Uint8Array(10).fill(5));
  await call("reset");
  await call("createBucket");
  await call("readObjectChunk", { token, length: 1 }, undefined, "runtime_error");
  await call("commitObjectWrite", pending, undefined, "runtime_error");
  await call("saveObject", { observationToken, key: "missing" }, Uint8Array.of(6), "invalid_observation");
  await call("putObject", {}, new Uint8Array(10));
  assert.equal((await call("usage")).bytes, 10);
});

test("host refuses reset, aborts short and oversized writes, and drains exhausted retries on close", requiresJSPI, async (t) => {
  const stages = new Set();
  let attempts = 0;
  let persistent = false;
  let drained = 0;
  const call = await runtime(null, {
    acquireWriter,
    async call(metadata) {
      const { op, token } = JSON.parse(metadata);
      if (op === "listBuckets") return ok({ buckets: [{ name: "assets" }] });
      if (op === "listObjects") return ok({ objects: [], truncated: false });
      if (op === "headObject") return missing;
      if (op === "startPut") {
        const id = crypto.randomUUID();
        stages.add(id);
        return ok({ token: id });
      }
      if (op === "abortPut") {
        if (++attempts === 1 || persistent) throw new Error("release failed");
        stages.delete(token);
        return ok(null);
      }
      if (op === "close") {
        drained = stages.size;
        stages.clear();
        return ok(null);
      }
      if (op === "writePut") return ok(null);
      throw new Error(`unexpected ${op}`);
    },
  });
  for (let i = 0; i < 64; i++) {
    const writer = await call("openObjectWrite", { size: 2 });
    if (!i) await call("reset", {}, undefined, "runtime_error");
    await call("writeObjectChunk", writer, Uint8Array.of(1));
    await call("commitObjectWrite", writer, undefined, "runtime_error");
    await call("abortObjectWrite", writer);
  }
  assert.equal(stages.size, 0);
  assert.equal(attempts, 65);
  const oversized = await call("openObjectWrite", { size: 10 });
  await call("writeObjectChunk", oversized, new Uint8Array(11), "runtime_error");
  assert.equal(stages.size, 0);
  const pending = await call("openObjectWrite", { size: 10 });
  const beforeFailure = attempts;
  persistent = true;
  await call("abortObjectWrite", pending, undefined, "runtime_error");
  await call("abortObjectWrite", pending);
  assert.equal(attempts - beforeFailure, 2);
  assert.equal(stages.size, 1);
  await call("close", {}, undefined, "runtime_error");
  assert.equal(drained, 1);
  assert.equal(stages.size, 0);
  assert.equal(attempts - beforeFailure, 3);
});

test("oversize memory chunk retires its reservation and token", async (t) => {
  const call = await runtime(t);
  const writer = await call("openObjectWrite", { size: 10 });
  await call("writeObjectChunk", writer, new Uint8Array(11), "runtime_error");
  await call("writeObjectChunk", writer, new Uint8Array(1), "runtime_error");
  await call("putObject", {}, new Uint8Array(10));
});

test("summary usage still requires a valid bucket enumeration", requiresJSPI, async () => {
  for (const buckets of [null, {}, [{}], [{ name: "assets" }, { name: "assets" }]]) {
    await refusedCatalogue(async () => ok({ buckets, usage: { bytes: 0, objects: 0 } }));
  }
});

test("open refuses malformed catalogue pages", requiresJSPI, async () => {
  for (const page of [{ objects: [{ size: -1 }] }, { objects: [], truncated: true }, {}]) {
    await refusedCatalogue(async (metadata) =>
      ok(JSON.parse(metadata).op === "listBuckets" ? { buckets: [{ name: "assets" }] } : page));
  }
});

test("native close signals consumption only after taking the handle", () => {
  const module = new WebAssembly.Module(wasmBytes);
  const env = Object.fromEntries(WebAssembly.Module.imports(module).map(({ name }) => [name, () => 0n]));
  const wasm = new WebAssembly.Instance(module, { env }).exports;
  assert.equal(wasm.stow_host_writer_version(), 1);
  assert.equal(wasm.stow_close_consumed_version(), 1);
  assert.equal(typeof wasm.stow_dispatch_v1, "function");
  assert.equal(typeof wasm.stow_check_conditions_v1, "function");
  const send = (...args) => sendRequest(wasm, ...args);
  for (const mode of [0, 1]) {
    const version = mode + 1;
    const box = send(wasm.stow_open, [mode, 1n], version, "open");
    assert.notEqual(box, 0n);
    const dispatch = (op, v = version) => send(wasm.stow_dispatch, [box, mode], v, op);
    assert.equal(dispatch("close", 99), 0n);
    assert.equal(dispatch("usage"), 0n);
    assert.equal(dispatch("close"), 1n);
    assert.equal(dispatch("close"), 0n);
  }
});

test("host validates commit acknowledgements and reconciles usage after lost or invalid replies", requiresJSPI, async (t) => {
  let ack;
  let current;
  let publications = 0;
  let staged = false;
  const call = await runtime(t, {
    acquireWriter,
    async call(metadata) {
      const request = JSON.parse(metadata);
      switch (request.op) {
        case "listBuckets":
          return ok({ buckets: [{ name: "assets" }], usage: { bytes: current?.size ?? 0, objects: current ? 1 : 0 } });
        case "headObject":
          if (current?.key === request.key) return ok(current);
          return missing;
        case "startPut":
          staged = true;
          return ok({ token: "stage" });
        case "commitPut":
          publications++;
          current = { bucket: "assets", key: "a", size: request.size, etag: request.etag };
          if (ack === undefined) throw new Error("reply lost");
          return ok(ack === null ? null : { ...current, ...ack });
        case "abortPut":
          staged = false;
          return ok(null);
        case "writePut":
        case "close":
          return ok(null);
        default:
          throw new Error(`unexpected ${request.op}`);
      }
    },
  });
  await call("putObject", {}, new Uint8Array(7), "runtime_error");
  assert.equal(publications, 1);
  assert.equal(staged, false);
  assert.deepEqual(await call("usage"), { bytes: 7, objects: 1 });
  await call("putObject", { key: "b" }, new Uint8Array(4), "quota_exceeded");
  const pending = await call("openObjectWrite", { size: 1, ifMatch: current.etag });
  await call("writeObjectChunk", pending, Uint8Array.of(1));
  current.etag = '"changed"';
  await call("commitObjectWrite", pending, undefined, "precondition_failed");
  assert.equal(publications, 1);
  assert.equal(staged, false);
  const valid = {};
  for (ack of [null, { bucket: "other" }, { key: "b" }, { size: 0 }, { etag: '"stale"' }, valid]) {
    const before = publications;
    const size = before + 1;
    const writer = await call("openObjectWrite", { size });
    await call("writeObjectChunk", writer, new Uint8Array(size));
    await call("commitObjectWrite", writer, undefined, ack === valid ? undefined : "runtime_error");
    assert.equal(publications, before + 1);
    assert.deepEqual(await call("usage"), { bytes: size, objects: 1 });
  }
});

test("aggregate staging refuses an extra byte and recovers after abort", async (t) => {
  const call = await runtime(t);
  const data = new Uint8Array(7);
  await call("putObject", {}, data);
  const replacement = await call("openObjectWrite", { size: 7 });
  await call("writeObjectChunk", replacement, data);
  await call("deleteObject");
  const request = { key: "b", size: 4 };
  await call("openObjectWrite", request, undefined, "quota_exceeded");
  assert.deepEqual(await call("usage"), { bytes: 0, objects: 0 });
  await call("abortObjectWrite", replacement);
  const retry = await call("openObjectWrite", request);
  const bytes = Uint8Array.of(1, 2, 3, 4);
  await call("writeObjectChunk", retry, bytes);
  await call("commitObjectWrite", retry);
  assert.deepEqual(await call("getObject", { key: "b" }), bytes);
});

test("commit leaves competing byte and object reservations intact", async (t) => {
  const call = await runtime(t);
  const data = new Uint8Array(7);
  await call("putObject", {}, data);
  // The writers stage exactly 10 bytes. The committed byte makes publication cost 11.
  await call("putObject", { key: "held" }, Uint8Array.of(9));
  const replacement = await call("openObjectWrite", { size: 6 });
  await call("writeObjectChunk", replacement, data.slice(0, 6));
  await call("deleteObject");
  const pending = await call("openObjectWrite", { key: "b", size: 4 });
  await call("writeObjectChunk", pending, Uint8Array.of(1, 2));
  await call("commitObjectWrite", replacement, undefined, "quota_exceeded");
  await call("putObject", {}, data.slice(0, 6), "quota_exceeded");
  await call("writeObjectChunk", pending, Uint8Array.of(3, 4));
  await call("commitObjectWrite", pending);
  assert.deepEqual(await call("getObject", { key: "b" }), Uint8Array.of(1, 2, 3, 4));
  assert.deepEqual(await call("usage"), { bytes: 5, objects: 2 });
  await call("deleteObject", { key: "held" });
  await call("deleteObject", { key: "b" });
  await call("putObject", {}, data);

  // A leaked six-byte charge would block this full replacement.
  const recovered = await call("openObjectWrite", { size: 7 });
  await call("abortObjectWrite", recovered);

  const empty = await call("openObjectWrite", { key: "b", size: 0 });
  await call("putObject", { key: "c" }, new Uint8Array());
  await call("putObject", { key: "d" }, new Uint8Array(), "quota_exceeded");
  await call("commitObjectWrite", empty);
  assert.deepEqual(await call("usage"), { bytes: 7, objects: 3 });
});

test("paged host open counts every object at the admission boundary", requiresJSPI, async () => {
  for (const maxBytes of [6, 7]) {
    const request = JSON.stringify({ version: 2, op: "open", options: { maxBytes } });
    const events = [];
    const reply = await bridge.openHost(request, {
      async acquireWriter() {
        events.push("acquire");
        return { opened() { events.push("opened"); }, release() { events.push("release"); } };
      },
      async call(metadata) {
        const { version, op, list } = JSON.parse(metadata);
        assert.equal(version, 2);
        events.push(op === "listObjects" ? `page:${list.cursor}` : op);
        if (op === "close") return ok(null);
        if (op === "listBuckets") return ok({ buckets: [{ name: "assets" }] });
        return list.cursor === ""
          ? ok({ objects: [{ key: "a", size: 3 }], truncated: true, nextCursor: "a" })
          : ok({ objects: [{ key: "b", size: 4 }], truncated: false });
      },
    });
    const response = JSON.parse(reply.metadata);
    const enumeration = ["acquire", "listBuckets", "page:", "page:a"];
    if (maxBytes === 6) {
      assert.equal(response.error.code, "quota_exceeded");
      assert.deepEqual(events, [...enumeration, "release"]);
    } else {
      assert.deepEqual(events, [...enumeration, "opened"]);
      assert.equal(response.result.capabilities.backend, "host");
      const close = JSON.stringify({ version: 2, op: "close", handle: response.result.handle });
      assert.equal(JSON.parse((await bridge.callBinaryAsync(close)).metadata).ok, true);
      assert.deepEqual(events, [...enumeration, "opened", "close", "release"]);
    }
  }
});

test("invalid conditions cannot become unconditional writes", async (t) => {
  const call = await runtime(t);
  await call("putObject", {}, Uint8Array.of(1));
  for (const fields of [{ ifMatch: 42 }, { ifNoneMatch: [] }, { ifMatch: null }]) {
    await call("openObjectWrite", { size: 1, ...fields }, undefined, "invalid_request");
    await call("putObject", fields, Uint8Array.of(2), "invalid_request");
  }
  assert.deepEqual(await call("getObject"), Uint8Array.of(1));
  const json = (request) => JSON.parse(bridge.call(request));
  const { handle } = json('{"version":1,"op":"open"}').result;
  t.after(() => json(JSON.stringify({ version: 1, op: "close", handle })));
  for (const condition of ['"ifMatch":null', '"ifMatch":"stale","ifMatch":""']) {
    const request = `{"version":1,"op":"putObject","handle":${handle},"bucket":"assets","key":"a",${condition}}`;
    assert.equal(json(request).error.code, "invalid_request");
  }
});

for (const persistent of [false, true]) test(`caller-owned cleanup, persistent failure: ${persistent}`, requiresJSPI, async (t) => {
  const local = await instantiateBloodWasm(wasmBytes);
  t.after(() => local.exit());
  const live = new Set();
  let closed = false, released = false, serial = 0, failures = 1;
  const attempts = new Map();
  const call = await runtime(null, {
    async acquireWriter() { return { release() { released = true; } }; },
    async call(metadata) {
      const { op, token, key } = JSON.parse(metadata);
      if (op === "listBuckets") return ok({ buckets: [{ name: "assets" }], usage: { bytes: 1, objects: 1 } });
      if (op === "headObject") return missing;
      if (op === "close") { closed = true; return ok(null); }
      if (op === "openObject" || op === "startPut") {
        const id = String(++serial);
        live.add(id);
        const object = key === "missing" ? undefined : { bucket: "assets", key, size: 1 };
        return ok({ token: id, object });
      }
      if (op === "readObject") return { ...ok(null), data: Uint8Array.of(1) };
      if (op === "writePut") throw Error("chunk failed");
      if (op === "closeObject" || op === "abortPut") {
        const count = (attempts.get(token) ?? 0) + 1;
        attempts.set(token, count);
        if (count <= failures) throw Error("release failed");
        live.delete(token);
        return ok(null);
      }
      throw Error(op);
    },
  }, local);
  assert.deepEqual(await call("getObject"), Uint8Array.of(1));
  assert.equal(live.size, 0);
  failures = persistent ? Infinity : 2;
  await call("getObject", { key: "missing" }, undefined, "runtime_error");
  await call("getObjectRange", { range: { offset: 0, length: 1 } }, undefined, "runtime_error");
  const first = await call("openObjectWrite", { size: 4 });
  const other = await call("openObjectWrite", { key: "b", size: 5 });
  await call("writeObjectChunk", first, Uint8Array.of(1), "runtime_error");
  await call("commitObjectWrite", first, undefined, "runtime_error");
  await call("openObjectWrite", { size: 5 }, undefined, "quota_exceeded");
  await call("commitObjectWrite", other, undefined, "runtime_error");
  await call("openObjectWrite", { size: 9 });
  // Only the last writer remains live once the host accepts cleanup again.
  assert.equal(attempts.get("2"), persistent ? 7 : 3);
  assert.equal(live.size, persistent ? 5 : 1);
  const closing = local.close();
  if (persistent) await assert.rejects(closing, AggregateError);
  else await closing;
  assert.deepEqual([closed, released, live.size], [false, true, persistent ? 5 : 0]);
});

after(() => bridge.close());
