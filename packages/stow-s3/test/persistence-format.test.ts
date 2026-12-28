import assert from "node:assert/strict";
import { it } from "node:test";
import { applyChanges, normalizeChange, normalizeSnapshot, prepareChange } from "../src/persistence-format.js";

it("reuses unchanged owned buffers and isolates new changes from their caller", () => {
  const original = new Uint8Array(1024 * 1024);
  original[0] = 7;
  const snapshot = normalizeSnapshot({
    formatVersion: 1,
    generation: 1,
    buckets: [{ name: "assets" }],
    objects: [{ bucket: "assets", key: "large", data: original, size: original.length }],
  });
  original[0] = 9;
  assert.equal(snapshot.objects[0]?.data?.[0], 7);
  const small = new Uint8Array([1]);
  const metadata = { label: "original" };
  const next = applyChanges(snapshot, [{
    type: "putObject",
    object: { bucket: "assets", key: "small", data: small, size: 1, etag: "", metadata },
  }]);
  assert.strictEqual(next.objects[0]?.data, snapshot.objects[0]?.data);
  small[0] = 5;
  metadata.label = "changed";
  assert.equal(next.objects[1]?.data?.[0], 1);
  assert.deepEqual(next.objects[1]?.metadata, { label: "original" });
  const removed = applyChanges(next, [{ type: "deleteObject", bucket: "assets", key: "small" }]);
  assert.strictEqual(removed.objects[0]?.data, snapshot.objects[0]?.data);
});

it("persistence writes use the same fields they validate", () => {
  let reads = 0;
  let tags = 0;
  class Put {
    get key() { return ++reads === 1 ? "first" : "changed"; }
    get bucket() { return "assets"; }
    get data() { return Uint8Array.of(7); }
    get metadata() { return { get label() { return ++tags === 1 ? "original" : "changed"; } }; }
  }
  const change = normalizeChange({ type: "putObject", object: new Put() });
  assert.equal(change.type, "putObject");
  assert.equal(change.object.key, "first");
  assert.deepEqual(change.object.metadata, { label: "original" });
  assert.equal(reads, 1);
  assert.equal(tags, 1);
});

it("a changing array length cannot enlarge an admitted persistence change", () => {
  let reads = 0;
  const data = new Proxy([7, 9], {
    get(target, key, receiver) {
      if (key === "length") return ++reads === 1 ? 1 : 2;
      return Reflect.get(target, key, receiver);
    },
  });
  let charged = 0;
  const capture = prepareChange({ type: "putObject", bucket: "assets", key: "file", data }, n => { charged += n; });
  const change = capture();
  assert.equal(change.type, "putObject");
  assert.equal(charged, 1);
  assert.equal(reads, 1);
  assert.deepEqual(change.object.data, Uint8Array.of(7));
});
