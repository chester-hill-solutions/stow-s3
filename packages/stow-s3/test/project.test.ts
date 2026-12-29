import { runInNewContext } from "node:vm";
import { deferred } from "./deferred.js";
import assert from "node:assert/strict";
import { test } from "node:test";
import { ContentStore } from "../src/content-store.js";
import { BrowserProject } from "../src/project.js";
import type { ObjectSyncRemote, SyncRemoteObject, SyncRemoteWrite } from "../src/file-history-types.js";
import { FileHistoryError } from "../src/file-history-types.js";
import { MemoryContentAdapter } from "./content-fixtures.js";

const bytes = (value: string) => new TextEncoder().encode(value);
async function fixture(maxVersions = 50, quota = Number.MAX_SAFE_INTEGER) {
  const adapter = new MemoryContentAdapter(undefined, quota);
  await adapter.open("project");
  const store = new ContentStore(adapter, { chunkBytes: 4, cacheBytes: 8 });
  const remote = new ProjectRemote();
  const project = await BrowserProject.open(store, { projectId: "example", maxVersions, remote, remoteBucket: "projects" });
  return { adapter, store, remote, project };
}
class ProjectRemote implements ObjectSyncRemote {
  readonly objects = new Map<string, SyncRemoteObject>();
  writes = 0;
  manifestWrites = 0;
  loseManifestReply = false;
  pause?: () => Promise<void>;
  async headObject(_bucket: string, key: string) {
    const item = this.objects.get(key);
    return item ? { etag: item.etag, size: item.data.byteLength, metadata: item.metadata } : null;
  }
  async getObject(_bucket: string, key: string) { return structuredClone(this.objects.get(key) ?? null); }
  async putObject(_bucket: string, key: string, data: Uint8Array, options: SyncRemoteWrite) {
    if (key.endsWith("manifest.json")) await this.pause?.();
    const previous = this.objects.get(key);
    if (("etag" in options.basis && previous?.etag !== options.basis.etag) || ("absent" in options.basis && previous)) throw new FileHistoryError("conflict", "remote changed");
    const etag = crypto.randomUUID();
    this.objects.set(key, { data: data.slice(), etag, contentType: options.contentType, metadata: options.metadata, saveId: options.saveId });
    this.writes++;
    if (key.endsWith("manifest.json")) {
      this.manifestWrites++;
      if (this.loseManifestReply) { this.loseManifestReply = false; throw new Error("lost reply"); }
    }
    return { etag };
  }
}

test("project commits multiple files atomically and rolls back a failed publication", async () => {
  const { adapter, project } = await fixture();
  await project.commit([{ type: "put", key: "doc", data: bytes("one") }, { type: "put", key: "asset", data: bytes("abcdabcd") }]);
  adapter.failNextPublish = true;
  await assert.rejects(project.commit([{ type: "put", key: "doc", data: bytes("two") }, { type: "delete", key: "asset" }]));
  assert.equal(new TextDecoder().decode(await project.read("doc")), "one");
  assert.equal((await project.listFiles()).length, 2);
  assert.equal((await project.status()).versions.length, 1);
});

test("large unchanged assets share chunks through document history and lazy reopen", async () => {
  const { adapter, store, project } = await fixture();
  await project.commit([{ type: "put", key: "asset", data: bytes("abcdefgh") }, { type: "put", key: "doc", data: bytes("one") }]);
  await project.commit([{ type: "put", key: "doc", data: bytes("two") }]);
  assert.equal((await adapter.usage()).chunks, 4);
  const reads = adapter.chunkReads;
  const reopened = await BrowserProject.open(new ContentStore(adapter), { projectId: "example" });
  await reopened.listFiles();
  assert.equal(adapter.chunkReads, reads);
  await project.undo();
  assert.equal(new TextDecoder().decode(await project.read("doc")), "one");
  await project.redo();
  assert.equal(new TextDecoder().decode(await project.read("doc")), "two");
  assert.ok(((await store.usage()).cacheBytes ?? 0) <= 8);
});

test("fixed range edits stage only changed chunks and preserve the old revision", async () => {
  const { adapter, project } = await fixture();
  await project.commit([{ type: "put", key: "file", data: bytes("abcdefghijkl") }]);
  const before = await adapter.usage();
  await project.commit([{ type: "replaceRange", key: "file", offset: 5, data: bytes("XY") }]);
  assert.equal((await adapter.usage()).chunks - before.chunks, 1);
  assert.equal(new TextDecoder().decode(await project.read("file")), "abcdeXYhijkl");
  await project.undo();
  assert.equal(new TextDecoder().decode(await project.read("file")), "abcdefghijkl");
});

test("stream pins survive pruning and GC until the reader releases them", async () => {
  const { adapter, project } = await fixture(2);
  await project.commit([{ type: "put", key: "file", data: bytes("abcdefghijkl") }]);
  const reader = project.stream("file")[Symbol.asyncIterator]();
  assert.equal(new TextDecoder().decode((await reader.next()).value), "abcd");
  await project.commit([{ type: "put", key: "file", data: bytes("new1") }]);
  await project.commit([{ type: "put", key: "file", data: bytes("new2") }]);
  await adapter.collect();
  assert.equal(new TextDecoder().decode((await reader.next()).value), "efgh");
  await reader.return?.();
  await adapter.collect();
  assert.equal((await adapter.usage()).chunks, 2);
});

async function assertReaderReleased(adapter: MemoryContentAdapter) {
  assert.deepEqual(await adapter.listProtections(), []);
  assert.equal((await adapter.collect()).chunks, 4);
}

async function separateProjects() {
  const { adapter, project: writer } = await fixture(2);
  const store = new ContentStore(adapter, { chunkBytes: 4, cacheBytes: 0 });
  const project = await BrowserProject.open(store, { projectId: "example", maxVersions: 2 });
  const write = (value: string) => writer.commit([{ type: "put", key: "file", data: bytes(value) }]);
  await write("aaaaAAAA");
  return { adapter, project, write };
}

for (const method of ["read", "readRange"]) {
  test(`${method} pins through collection by a second store`, async () => {
    const { adapter, project, write } = await separateProjects();
    const getChunk = adapter.getChunk.bind(adapter);
    adapter.getChunk = async hash => {
      const first = await getChunk(hash);
      adapter.getChunk = getChunk;
      await write("bbbbBBBB");
      await write("ccccCCCC");
      await adapter.collect();
      return first;
    };
    if (method === "read") assert.deepEqual(await project.read("file"), bytes("aaaaAAAA"));
    else assert.deepEqual(await project.readRange("file", 1, 7), bytes("aaaAAA"));
    await assertReaderReleased(adapter);
  });
}

test("a stream uses the revision it pins across a separate store's publication and collection", async () => {
  const { adapter, project, write } = await separateProjects();
  const getHead = adapter.getHead.bind(adapter);
  adapter.getHead = async name => {
    const head = await getHead(name);
    adapter.getHead = getHead;
    await write("bbbbBBBB");
    return head;
  };
  const reader = project.stream("file")[Symbol.asyncIterator]();
  try {
    const first = await reader.next();
    await write("ccccCCCC");
    await write("ddddDDDD");
    await adapter.collect();
    const second = await reader.next();
    assert.deepEqual(first.value, bytes("aaaa"));
    assert.deepEqual(second.value, bytes("AAAA"));
  } finally { await reader.return?.(); }
  await assertReaderReleased(adapter);
});

test("collection before pinning rejects even with a shared first chunk and leaves no protection", async () => {
  const { adapter, project, write } = await separateProjects();
  const protect = adapter.protect.bind(adapter);
  adapter.protect = async (...args) => {
    adapter.protect = protect;
    await write("aaaaBBBB");
    await write("ccccCCCC");
    await adapter.collect();
    await protect(...args);
  };
  const reader = project.stream("file")[Symbol.asyncIterator]();
  try { await assert.rejects(reader.next(), { code: "corrupt" }); }
  finally { await reader.return?.(); }
  await assertReaderReleased(adapter);
});

test("a failed pin reply or missing file leaves no project reader behind", async () => {
  const { adapter, project } = await separateProjects();
  const protect = adapter.protect.bind(adapter);
  adapter.protect = async (...args) => {
    adapter.protect = protect;
    await protect(...args);
    throw new Error("lost pin reply");
  };
  await assert.rejects(project.stream("file")[Symbol.asyncIterator]().next(), /lost pin reply/);
  assert.deepEqual(await adapter.listProtections(), []);
  await assert.rejects(project.stream("missing")[Symbol.asyncIterator]().next(), { code: "not_found" });
  assert.deepEqual(await adapter.listProtections(), []);
});

test("slow publication permits local edits and acknowledges only its captured revision", async () => {
  const { project, remote } = await fixture();
  await project.commit([{ type: "put", key: "doc", data: bytes("one") }]);
  const started = deferred();
  const gate = deferred();
  remote.pause = async () => { started.resolve(); await gate.promise; };
  const syncing = project.sync();
  await started.promise;
  await project.commit([{ type: "put", key: "doc", data: bytes("two") }]);
  gate.resolve();
  assert.equal((await syncing).pending, true);
  assert.equal(new TextDecoder().decode(await project.read("doc")), "two");
  remote.pause = undefined;
  assert.equal((await project.sync()).pending, false);
  assert.equal(remote.manifestWrites, 2);
});

test("uncertain manifest attempts remain protected after restart and pruning", async () => {
  const { adapter, store, project, remote } = await fixture(2);
  await project.commit([{ type: "put", key: "doc", data: bytes("one") }]);
  remote.loseManifestReply = true;
  await assert.rejects(project.sync(), /lost reply/);
  await project.commit([{ type: "put", key: "doc", data: bytes("two") }]);
  await project.commit([{ type: "put", key: "doc", data: bytes("three") }]);
  await adapter.collect();
  const reopened = await BrowserProject.open(store, { projectId: "example", maxVersions: 2, remote, remoteBucket: "projects" });
  assert.equal((await reopened.status()).hasUncertainWrite, true);
  assert.equal((await reopened.sync()).pending, false);
  assert.equal(remote.manifestWrites, 2);
  assert.equal(new TextDecoder().decode(await reopened.read("doc")), "three");
});

test("repeated project sync uploads unchanged chunks once and refuses a competing manifest", async () => {
  const { project, remote } = await fixture();
  await project.commit([{ type: "put", key: "asset", data: bytes("abcdefgh") }, { type: "put", key: "doc", data: bytes("one") }]);
  await project.sync();
  const writes = remote.writes;
  await project.commit([{ type: "put", key: "doc", data: bytes("two") }]);
  await project.sync();
  assert.equal(remote.writes - writes, 2);
  const key = "stow-projects/example/manifest.json";
  const manifest = remote.objects.get(key);
  assert.ok(manifest);
  remote.objects.set(key, { ...manifest, etag: "competing" });
  await project.commit([{ type: "put", key: "doc", data: bytes("three") }]);
  await assert.rejects(project.sync(), { code: "conflict" });
  assert.equal(new TextDecoder().decode(await project.read("doc")), "three");
});

test("streamed input stays chunked, range materialization is bounded, and failed quota leaves the head intact", async () => {
  const { project, adapter } = await fixture();
  async function* source() { yield bytes("abcdef"); yield bytes("ghijkl"); }
  await project.commit([{ type: "put", key: "file", data: source() }]);
  const limited = await BrowserProject.open(new ContentStore(adapter), { projectId: "example", maxReadBytes: 4 });
  await assert.rejects(limited.read("file"), { code: "read_too_large" });
  assert.equal(new TextDecoder().decode(await limited.readRange("file", 4, 8)), "efgh");
  const small = await fixture(2, 3);
  await assert.rejects(small.project.commit([{ type: "put", key: "file", data: bytes("abcdef") }]), { code: "quota_exceeded" });
  assert.equal((await small.project.status()).currentVersionId, null);
});

test("remote content cannot be reused by copying unverified hash metadata", async () => {
  const { project, remote } = await fixture();
  await project.commit([{ type: "put", key: "doc", data: bytes("one") }]);
  await project.sync();
  const chunk = [...remote.objects.entries()].find(([key]) => key.includes("/chunks/"));
  assert.ok(chunk);
  remote.objects.set(chunk[0], { ...chunk[1], data: bytes("bad") });
  await project.commit([]);
  await assert.rejects(project.sync(), { code: "conflict" });
  assert.equal(remote.manifestWrites, 1);
  assert.equal(new TextDecoder().decode(await project.read("doc")), "one");
});

test("migration tokens are own data properties even when named __proto__", async () => {
  const { project } = await fixture();
  await project.commit([{ type: "put", key: "doc", data: bytes("one") }], { migrationToken: "__proto__" });
  const revision = (await project.status()).currentVersionId;
  assert.equal(await project.migrationProgress("__proto__"), revision);
  await project.commit([{ type: "put", key: "doc", data: bytes("two") }], { migrationToken: "__proto__" });
  assert.equal((await project.status()).versions.length, 1);
  assert.equal(new TextDecoder().decode(await project.read("doc")), "one");
});

test("commit honors inherited settings and rejects an inherited abort before touching a stream", async () => {
  const { project } = await fixture();
  const controller = new AbortController();
  let signals = 0, labels = 0, tokens = 0;
  class Settings {
    get signal() { signals++; return controller.signal; }
    get label() { return "change-" + ++labels; }
    get migrationToken() { return "token-" + ++tokens; }
  }
  const status = await project.commit([], new Settings());
  controller.abort();
  let pulled = false;
  async function* source() { pulled = true; yield bytes("x"); }
  await assert.rejects(project.commit([{ type: "put", key: "doc", data: source() }], new Settings()), { name: "AbortError" });
  assert.equal(pulled, false);
  assert.equal(signals, 2);
  assert.equal(status.versions[0]?.label, "change-1");
  assert.equal(await project.migrationProgress("token-1"), status.currentVersionId);
});

test("project captures inherited change fields once and snapshots bytes and metadata at submission", async () => {
  const { project } = await fixture();
  const data = bytes("abcd"), edit = bytes("X"), metadata = { tag: "original" };
  const reads = new Set<string>();
  function once<T>(field: string, value: T): T {
    assert.ok(!reads.has(field), field);
    reads.add(field);
    return value;
  }
  class Put {
    get type() { return once("type", "put" as const); }
    get key() { return once("key", "doc"); }
    get data() { return once("put", data); }
    get metadata() { return once("metadata", metadata); }
    get contentType() { return once("contentType", "text/plain"); }
  }
  class Range {
    readonly type = "replaceRange";
    key = "doc";
    get offset() { return once("offset", 1); }
    get data() { return once("range", edit); }
  }
  const commit = project.commit([new Put(), new Range()]);
  data.fill(0);
  edit.fill(0);
  metadata.tag = "later";
  await commit;
  assert.deepEqual(await project.read("doc"), bytes("aXcd"));
  const [file] = await project.listFiles();
  assert.equal(file?.contentType, "text/plain");
  assert.equal(file?.metadata?.tag, "original");
});

test("project admission counts repeated puts and ranges before copying a batch", async () => {
  const { project } = await fixture();
  const data = new Uint8Array(1024 * 1024);
  class Put {
    readonly type = "put";
    key = "asset";
    get data() { return data; }
  }
  let pulled = false;
  async function* source() { pulled = true; yield data; }
  const metadata = { get unexpected(): string { throw new Error("copied before admission"); } };
  await assert.rejects(project.commit([
    { type: "put", key: "stream", data: source(), metadata },
    ...Array.from({ length: 64 }, () => new Put()),
    { type: "replaceRange", key: "asset", offset: 0, get data() { return data; } },
  ]), { code: "backpressure" });
  assert.equal(pulled, false);
  const remove = { type: "delete" as const, key: "unused" };
  await assert.rejects(project.commit(Array.from({ length: 65_537 }, () => remove)), { code: "backpressure" });
  await project.commit(Array.from({ length: 512 }, () => remove));
  assert.equal((await project.status()).versions.length, 1);
});

test("projects share adapter bytes and release queued aborts but hold active work until settlement", async () => {
  const { project, adapter } = await fixture();
  const other = await BrowserProject.open(new ContentStore(adapter), { projectId: "other" });
  const gate = adapter.pauseHeadReads();
  const active = new AbortController();
  const queued = new AbortController();
  const put = { type: "put" as const, key: "doc", data: bytes("x") };
  const running = assert.rejects(project.commit([put], { signal: active.signal }), { name: "AbortError" });
  await gate.entered;
  const waiting = assert.rejects(project.commit([put], { signal: queued.signal }), { name: "AbortError" });
  // Fail capture at the exact boundary without allocating the full snapshot.
  const data = new Uint8Array(1024 * 1024);
  const probe = (remaining: number) => other.commit([
    { ...put, data: new Uint8Array(), metadata: { get check(): string { throw new Error("admitted"); } } },
    ...Array.from({ length: 63 }, () => ({ ...put, data })),
    { ...put, data: data.subarray(0, data.length - remaining) },
  ]);
  try {
    await assert.rejects(probe(1), { code: "backpressure" });
    queued.abort();
    await assert.rejects(probe(1), /admitted/);
    active.abort();
    await assert.rejects(probe(0), { code: "backpressure" });
  } finally {
    active.abort();
    queued.abort();
    gate.resume();
    await Promise.all([running, waiting]);
  }
  await assert.rejects(probe(0), /admitted/);
  await other.commit([put]);
  assert.deepEqual(await other.read("doc"), put.data);
});

test("empty project commits bound cancelled queue entries and recover after drain", async () => {
  const { project } = await fixture();
  const cancelled = Array.from({ length: 256 }, () => {
    const controller = new AbortController();
    const done = assert.rejects(project.commit([], { signal: controller.signal }), { name: "AbortError" });
    controller.abort();
    return done;
  });
  await assert.rejects(project.commit([]), { code: "backpressure" });
  await Promise.all(cancelled);
  await project.commit([]);
  assert.equal((await project.status()).versions.length, 1);
});

test("foreign byte views are charged and captured like local project and stage inputs", async () => {
  const { project, store } = await fixture();
  const view: Uint8Array = runInNewContext("new Uint8Array(1024 * 1024)");
  const put = { type: "put", key: "k", data: view } as const;
  const metadata = { get unexpected(): never { throw new Error("copied before admission"); } };
  await assert.rejects(project.commit([
    { ...put, data: new Uint8Array(), metadata }, ...Array.from({ length: 65 }, () => put),
  ]), { code: "backpressure" });
  const small = view.subarray(0, 1);
  small[0] = 7;
  const saving = project.commit([{ ...put, data: small }]);
  const staging = store.stage(small);
  small[0] = 9;
  await saving;
  assert.deepEqual(await project.read("k"), Uint8Array.of(7));
  const staged = await staging;
  assert.deepEqual(await store.readRange(staged.content), Uint8Array.of(7));
  await store.adapter.releaseStage(staged.stageId);
  async function* foreignChunks() { yield small; }
  await project.commit([{ ...put, data: foreignChunks() }]);
  assert.deepEqual(await project.read("k"), Uint8Array.of(9));
});

test("stream read failure remains primary if releasing the revision fails", async () => {
  const { adapter, project } = await separateProjects();
  const read = new Error("read failed");
  const unpin = new Error("unpin failed");
  adapter.getChunk = async () => { throw read; };
  const protect = adapter.protect.bind(adapter);
  adapter.protect = async (...args) => {
    if (!args[1].length) {
      adapter.protect = protect;
      throw unpin;
    }
    await protect(...args);
  };
  await assert.rejects(project.stream("file")[Symbol.asyncIterator]().next(), error => {
    assert.ok(error instanceof AggregateError);
    assert.deepEqual(error.errors, [read, unpin]);
    assert.equal(error.cause, read);
    return true;
  });
  await project.close();
  assert.deepEqual(await adapter.listProtections(), []);
});
