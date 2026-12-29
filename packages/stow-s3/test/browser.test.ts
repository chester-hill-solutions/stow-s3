import assert from "node:assert/strict";
import { beforeEach, describe, it } from "node:test";
import { BrowserPersistenceError, IndexedDbPersistenceAdapter, openBrowserEmbeddedStow } from "../dist/browser.js";
import { TransactionalPersistence, MemoryHost, emptySnapshot, openProfile } from "./browser-fixtures.js";

beforeEach(() => TransactionalPersistence.owners.clear());

describe("openBrowserEmbeddedStow", () => {
  it("commits mutations before resolving and serializes them FIFO", async () => {
    const events: string[] = [];
    const adapter = new TransactionalPersistence(events);
    const host = new MemoryHost(events);
    const stow = await openBrowserEmbeddedStow(host, {
      namespace: "profile",
      persistence: adapter,
      maxBytes: 1_000,
      maxObjects: 10,
    });

    await stow.createBucket("assets");
    const first = stow.putObject("assets", "a.txt", new TextEncoder().encode("a"));
    const second = stow.putObject("assets", "b.txt", new TextEncoder().encode("b"));
    await first;
    events.push("resolved:first");
    await second;
    events.push("resolved:second");

    const firstPut = events.indexOf("inner:putObject");
    const firstCommit = events.indexOf("commit:start:profile", firstPut);
    assert.ok(firstCommit > firstPut);
    assert.ok(events.indexOf("commit:end:profile", firstCommit) < events.indexOf("resolved:first"));
    assert.ok(events.lastIndexOf("inner:putObject") < events.lastIndexOf("commit:end:profile"));
    assert.ok(events.indexOf("resolved:second") < events.length);
    assert.deepEqual(await stow.usage(), { bytes: 2, objects: 2 });
    await stow.close();
  });

  it("restores the last durable generation when a commit fails", async () => {
    const events: string[] = [];
    const { adapter, stow } = await openProfile(events);
    await stow.createBucket("assets");
    await stow.putObject("assets", "hello.txt", new TextEncoder().encode("before"));

    adapter.failNextCommit = true;
    await assert.rejects(
      stow.putObject("assets", "hello.txt", new TextEncoder().encode("after")),
      (error: unknown) => error instanceof BrowserPersistenceError && error.code === "persistence_error",
    );
    assert.deepEqual(
      (await stow.getObject("assets", "hello.txt")).data,
      new TextEncoder().encode("before"),
    );
    assert.equal(adapter.snapshot.objects[0]?.data?.[0], "b".charCodeAt(0));
    await stow.close();
  });

  it("captures queued writes and persists their bytes without reading them back", async () => {
    const events: string[] = [];
    const { adapter, stow } = await openProfile(events);
    await stow.createBucket("assets");
    events.length = 0;
    const data = new Uint8Array([1, 2, 3]);
    const options = { metadata: { label: "original" } };
    const writing = stow.putObject("assets", "queued", data, options);
    data.fill(9);
    options.metadata.label = "changed";
    await writing;
    assert.equal(events.includes("inner:getObject"), false);
    assert.deepEqual(adapter.snapshot.objects[0]?.data, new Uint8Array([1, 2, 3]));
    assert.deepEqual(adapter.snapshot.objects[0]?.metadata, { label: "original" });
    await stow.close();
  });
});

describe("browser pending write limits", () => {
  it("holds the batch reservation while a write option submits another put", async t => {
    const { stow } = await openProfile([]);
    t.after(() => stow.close());
    await stow.createBucket("assets");
    const { maxBytes } = await stow.capabilities();
    let nested: Promise<void> | undefined;
    const outer = stow.writeBatch([{
      type: "put", bucket: "assets", key: "outer", data: new Uint8Array(maxBytes),
      options: {
        get contentType() {
          nested = assert.rejects(stow.putObject("assets", "inner", Uint8Array.of(1)), { code: "quota_exceeded" });
          return "application/octet-stream";
        },
      },
    }]);
    assert.ok(nested);
    await Promise.all([outer, nested]);
    await stow.putObject("assets", "outer", Uint8Array.of(2));
  });

  for (const inherited of [false, true]) {
    for (const method of ["writeBatch", "putObject"] as const) {
      it(`captures changing ${inherited ? "inherited" : "own"} getters once for ${method}`, async () => {
        const { stow, adapter } = await openProfile([]);
        await stow.createBucket("assets");
        const reads: string[] = [];
        function getters<T extends object>(fields: T): T {
          const target = { ...fields };
          for (const [name, value] of Object.entries(fields)) {
            Object.defineProperty(target, name, {
              enumerable: true,
              get() {
                const repeated = reads.includes(name);
                reads.push(name);
                return repeated ? undefined : value;
              },
            });
          }
          return inherited ? Object.create(target) : target;
        }
        const data = Uint8Array.of(7);
        const metadata = { label: "original" };
        const options = getters({ contentType: "text/plain", metadata, ifMatch: "", ifNoneMatch: "" });
        const put = { type: "put", bucket: "assets", key: "queued", data, options } as const;
        const writing = method === "writeBatch"
          ? stow.writeBatch([getters(put)])
          : stow.putObject(put.bucket, put.key, data, options);
        data.fill(9);
        metadata.label = "changed";
        await writing;
        const expected = ["contentType", "metadata", "ifMatch", "ifNoneMatch"];
        if (method === "writeBatch") expected.push(...Object.keys(put));
        assert.deepEqual(reads.sort(), expected.sort());
        const object = await stow.getObject("assets", "queued");
        assert.deepEqual(object.data, Uint8Array.of(7));
        assert.equal(object.contentType, "text/plain");
        assert.deepEqual(object.metadata, { label: "original" });
        assert.deepEqual(adapter.snapshot.objects[0]?.data, object.data);
        await stow.close();
      });
    }
  }

  it("charges prototype puts before copying and dispatches prototype deletes", async () => {
    const { stow } = await openProfile([]);
    await stow.createBucket("assets");
    const { maxBytes } = await stow.capabilities();
    class Put {
      get type() { return "put" as const; }
      bucket = "assets";
      key = "queued";
      data = Uint8Array.of(7);
    }
    const put = new Put();
    const writing = stow.writeBatch([put]);
    put.data.fill(9);
    const overflow = stow.writeBatch([{
      type: "put", bucket: "assets", key: "extra", data: new Uint8Array(maxBytes),
      options: { get metadata(): never { throw new Error("unexpected capture"); } },
    }]);
    await assert.rejects(overflow, { code: "quota_exceeded" });
    await writing;
    assert.deepEqual((await stow.getObject("assets", "queued")).data, Uint8Array.of(7));
    class Delete {
      get type() { return "delete" as const; }
      get bucket() { return "assets"; }
      get key() { return "queued"; }
      get data(): never { throw new Error("unexpected delete payload"); }
    }
    await stow.writeBatch([new Delete()]);
    assert.deepEqual(await stow.usage(), { bytes: 0, objects: 0 });
    await stow.close();
  });

  it("preserves inherited write conditions on single and batch puts", async () => {
    const { stow } = await openProfile([]);
    await stow.createBucket("assets");
    const data = Uint8Array.of(7);
    const unsupported = { code: "persistence_error", message: "host does not support conditional writes" };
    class Match { get ifMatch() { return "etag"; } }
    class Absent { get ifNoneMatch() { return "*"; } }
    await assert.rejects(stow.putObject("assets", "key", data, new Match()), unsupported);
    await assert.rejects(stow.writeBatch([{
      type: "put", bucket: "assets", key: "key", data, options: new Absent(),
    }]), unsupported);
    await stow.close();
  });

});

describe("browser pending capacity", () => {
  it("counts active and queued puts against the runtime byte grant before capture", async () => {
    const events: string[] = [];
    const { stow } = await openProfile(events);
    await stow.createBucket("assets");
    const { maxBytes } = await stow.capabilities();
    events.length = 0;
    const input = new Uint8Array(1);
    Object.defineProperty(input, "byteLength", { value: 0 });
    const active = stow.putObject("assets", "first", input);
    await Promise.resolve();
    assert.ok(events.includes("commit:start:profile"));
    const queued = stow.putObject("assets", "second", new Uint8Array(maxBytes - 1));
    await assert.rejects(
      stow.putObject("assets", "overflow", new Uint8Array(1), {
        get metadata(): never { throw new Error("unexpected capture"); },
      }),
      (error: unknown) => error instanceof BrowserPersistenceError && error.code === "quota_exceeded",
    );
    await Promise.all([active, queued]);
    await stow.putObject("assets", "second", new Uint8Array(maxBytes - 1));
    await stow.close();
  });

  it("releases pending bytes after capture and commit failures", async () => {
    const { adapter, stow } = await openProfile([]);
    await stow.createBucket("assets");
    const { maxBytes } = await stow.capabilities();
    const data = new Uint8Array(maxBytes);
    await assert.rejects(stow.putObject("assets", "key", data, {
      get metadata(): never { throw new Error("capture failed"); },
    }), /capture failed/);
    adapter.failNextCommit = true;
    await assert.rejects(stow.putObject("assets", "key", data), /injected commit failure/);
    await stow.putObject("assets", "key", data);
    await stow.close();
  });

  it("bounds zero-byte puts by count and reuses settled slots", async () => {
    const { stow } = await openProfile([]);
    await stow.createBucket("assets");
    const putEmpty = () => stow.putObject("assets", "empty", new Uint8Array(0));
    const pending = Array.from({ length: 256 }, putEmpty);
    await assert.rejects(putEmpty(), (error: unknown) =>
      error instanceof BrowserPersistenceError && error.code === "quota_exceeded");
    await Promise.all(pending);
    await putEmpty();
    await stow.close();
  });

  it("admits repeated batch payloads atomically against pending put bytes", async () => {
    const { adapter, stow } = await openProfile([]);
    await stow.createBucket("assets");
    const { maxBytes } = await stow.capabilities();
    const put = { type: "put", bucket: "assets", key: "batch", data: new Uint8Array(maxBytes / 2) } as const;
    Object.defineProperty(put.data, "byteLength", { value: 0 });
    const active = stow.putObject("assets", "single", new Uint8Array(1));
    const overflow = stow.writeBatch([
      { ...put, options: { get metadata(): never { throw new Error("unexpected capture"); } } },
      put,
    ]);
    const admitted = stow.writeBatch([put]);
    await assert.rejects(overflow, { code: "quota_exceeded" });
    await Promise.all([active, admitted]);
    assert.equal(adapter.generation, 3);
    const full = stow.writeBatch([put, put]);
    await assert.rejects(stow.putObject("assets", "extra", new Uint8Array(1)), { code: "quota_exceeded" });
    await full;
    await stow.close();
  });

  it("shares item slots across empty batches, deletes and zero-byte puts", async () => {
    const { stow } = await openProfile([]);
    await stow.createBucket("assets");
    const put = { type: "put", bucket: "assets", key: "empty", data: new Uint8Array(0) } as const;
    const batch = Array.from({ length: 256 }, () => put);
    const empty = Array.from({ length: 254 }, () => stow.writeBatch([]));
    const full = stow.writeBatch([...batch, { type: "delete", bucket: "assets", key: "empty" }]);
    await assert.rejects(stow.putObject("assets", "extra", put.data), { code: "quota_exceeded" });
    await Promise.all([...empty, full]);
    await stow.putObject("assets", "extra", put.data);
    await stow.close();
  });

  it("rolls back batch reservations on capture failure and failed commit", async () => {
    const { adapter, stow } = await openProfile([]);
    await stow.createBucket("assets");
    const { maxBytes } = await stow.capabilities();
    const put = { type: "put", bucket: "assets", key: "batch", data: new Uint8Array(maxBytes) } as const;
    await assert.rejects(stow.writeBatch([put, {
      ...put, data: new Uint8Array(0),
      options: { get metadata(): never { throw new Error("capture failed"); } },
    }]), /capture failed/);
    adapter.failNextCommit = true;
    await assert.rejects(stow.writeBatch([put]), /injected commit failure/);
    assert.deepEqual(await stow.usage(), { bytes: 0, objects: 0 });
    const retry = stow.putObject("assets", "retry", put.data);
    const empty = { ...put, data: new Uint8Array(0) };
    await Promise.all([retry, stow.writeBatch(Array.from({ length: 255 }, () => empty))]);
    await stow.close();
  });
});

describe("browser recovery and close", () => {
  it("isolates durable recovery buffers from adapters and returned objects", async () => {
    const events: string[] = [];
    const { adapter, stow } = await openProfile(events);
    await stow.createBucket("assets");
    const saved = await stow.putObject("assets", "saved", new Uint8Array([1, 2]), {
      metadata: { label: "original" },
    });
    const loaded = await stow.getObject("assets", "saved");
    loaded.data?.fill(8);
    if (saved.metadata !== undefined) saved.metadata.label = "returned";
    adapter.snapshot.objects[0]?.data?.fill(9);
    const adapterMetadata = adapter.snapshot.objects[0]?.metadata;
    if (adapterMetadata !== undefined) adapterMetadata.label = "adapter";
    adapter.failNextCommit = true;
    await assert.rejects(stow.putObject("assets", "failed", new Uint8Array([3])));
    const recovered = await stow.getObject("assets", "saved");
    assert.deepEqual(recovered.data, new Uint8Array([1, 2]));
    assert.deepEqual(recovered.metadata, { label: "original" });
    await stow.close();
  });

  it("clears persisted state on reset and keeps the profile usable", async () => {
    const events: string[] = [];
    const { adapter, stow } = await openProfile(events);
    await stow.createBucket("assets");
    await stow.putObject("assets", "hello.txt", new TextEncoder().encode("hello"));
    await stow.reset();
    assert.deepEqual(await stow.listBuckets(), []);
    assert.deepEqual(adapter.snapshot, emptySnapshot(adapter.generation));
    await stow.createBucket("fresh");
    await stow.close();
    assert.equal(adapter.closes, 1);
  });

  it("closes idempotently, retains data, and rejects later operations", async () => {
    const events: string[] = [];
    const { adapter, stow } = await openProfile(events);
    await stow.createBucket("assets");
    const firstClose = stow.close();
    const secondClose = stow.close();
    assert.strictEqual(firstClose, secondClose);
    await firstClose;
    await assert.rejects(stow.createBucket("late"), (error: unknown) =>
      error instanceof BrowserPersistenceError && error.code === "closed");
    assert.equal(adapter.closes, 1);
    assert.equal(adapter.snapshot.buckets[0]?.name, "assets");
    assert.equal(events.filter((event) => event === "inner:close").length, 1);
  });

  it("rejects a second live opener of the same namespace", async () => {
    const events: string[] = [];
    const firstAdapter = new TransactionalPersistence(events);
    const first = await openBrowserEmbeddedStow(new MemoryHost(events), { namespace: "profile", persistence: firstAdapter });
    const secondAdapter = new TransactionalPersistence(events);
    await assert.rejects(
      openBrowserEmbeddedStow(new MemoryHost(events), { namespace: "profile", persistence: secondAdapter }),
      (error: unknown) => error instanceof BrowserPersistenceError && error.code === "already_open",
    );
    await first.close();
  });

  it("rejects persisted data that exceeds requested quotas", async () => {
    const events: string[] = [];
    const adapter = new TransactionalPersistence(events);
    adapter.snapshot = {
      ...emptySnapshot(1),
      buckets: [{ name: "assets" }],
      objects: [{
        bucket: "assets",
        key: "big",
        data: new Uint8Array([1, 2, 3]),
        size: 3,
        etag: "etag",
      }],
    };
    await assert.rejects(
      openBrowserEmbeddedStow(new MemoryHost(events), { namespace: "profile", persistence: adapter, maxBytes: 2 }),
      (error: unknown) => error instanceof BrowserPersistenceError && error.code === "quota_exceeded",
    );
  });
});

describe("IndexedDbPersistenceAdapter", () => {
  it("rejects a missing IndexedDB host as unsupported", async () => {
    const adapter = new IndexedDbPersistenceAdapter();
    await assert.rejects(
      adapter.open("profile"),
      (error: unknown) =>
        error instanceof BrowserPersistenceError && error.code === "persistence_unsupported",
    );
  });
});
