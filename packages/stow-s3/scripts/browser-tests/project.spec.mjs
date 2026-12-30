import { rm } from "node:fs/promises";
import { chromium, test, expect } from "@playwright/test";

async function modules(page) {
  await page.goto("/test/harness.html");
  await page.evaluate(async () => {
    const { IndexedDbContentAdapter, ContentStore, BrowserProject, ContentObjectHost } = await import("/runtime/project-library.js");
    window.projectTest = { IndexedDbContentAdapter, ContentStore, BrowserProject, ContentObjectHost };
  });
}

test("project revisions share assets, replace only overlapping chunks, and reopen with undo", async ({ page }) => {
  await modules(page);
  const result = await page.evaluate(async () => {
    const { IndexedDbContentAdapter, ContentStore, BrowserProject } = window.projectTest;
    const databaseName = `project-${crypto.randomUUID()}`;
    let adapter = new IndexedDbContentAdapter({ databaseName });
    await adapter.open("projects");
    let store = new ContentStore(adapter, { chunkBytes: 4, cacheBytes: 4 });
    let project = await BrowserProject.open(store, { projectId: "design" });
    await project.commit([{ type: "put", key: "asset", data: new Uint8Array([1, 2, 3, 4, 5, 6, 7, 8]) }, { type: "put", key: "document", data: new Uint8Array([1]) }]);
    const initial = await project.listFiles();
    await project.commit([{ type: "replaceRange", key: "asset", offset: 5, data: new Uint8Array([99]) }]);
    const changed = await project.listFiles();
    await project.commit([{ type: "put", key: "document", data: new Uint8Array([2]) }]);
    const usage = await store.usage();
    await project.close(); await adapter.close();
    adapter = new IndexedDbContentAdapter({ databaseName });
    await adapter.open("projects");
    let reads = 0;
    const load = adapter.getChunk.bind(adapter);
    adapter.getChunk = async (hash) => { reads++; return load(hash); };
    store = new ContentStore(adapter, { cacheBytes: 4 });
    project = await BrowserProject.open(store, { projectId: "design" });
    const status = await project.status(); const listed = await project.listFiles();
    const beforeReads = reads;
    await project.undo();
    const undone = await project.read("document");
    await project.undo();
    const original = await project.read("asset");
    await project.close(); await adapter.close();
    return { initial, changed, usage, status, beforeReads, listed: listed.length, undone: [...undone], original: [...original] };
  });
  const initial = result.initial.find((file) => file.key === "asset");
  const changed = result.changed.find((file) => file.key === "asset");
  expect(initial.content.chunks[0].hash).toBe(changed.content.chunks[0].hash);
  expect(initial.content.chunks[1].hash).not.toBe(changed.content.chunks[1].hash);
  expect(result.usage.chunks).toBe(5);
  expect(result.status.versions).toHaveLength(3);
  expect(result.beforeReads).toBe(0);
  expect(result.undone).toEqual([1]);
  expect(result.original).toEqual([1, 2, 3, 4, 5, 6, 7, 8]);
});

test("collection preserves every revision and shared asset across a cold Chromium relaunch", async ({ baseURL }, testInfo) => {
  const profile = testInfo.outputPath("profile");
  const documents = [[0, 1, 2, 3, 4], [0, 1, 2, 3, 255], [5, 6, 7, 8, 9]];
  const asset = [255, 0, 128, 64, 32, 16, 8, 4, 2];
  async function launch(input) {
    const context = await chromium.launchPersistentContext(profile, { baseURL, headless: true });
    try {
      const page = await context.newPage();
      await modules(page);
      return await page.evaluate(async (seed) => {
        const { IndexedDbContentAdapter, ContentStore, BrowserProject } = window.projectTest;
        const adapter = new IndexedDbContentAdapter({ databaseName: "cold-reopen" });
        await adapter.open("projects");
        const store = new ContentStore(adapter, { chunkBytes: 4, cacheBytes: 0 });
        const project = await BrowserProject.open(store, { projectId: "design", maxVersions: 3 });
        try {
          if (seed) {
            for (const [index, document] of seed.documents.entries()) {
              const changes = [{ type: "put", key: "document", data: new Uint8Array(document) }];
              if (index === 0) changes.push({ type: "put", key: "asset", data: new Uint8Array(seed.asset) });
              await project.commit(changes);
            }
            const orphan = await store.stage(new Uint8Array([91, 92, 93]));
            const hash = orphan.content.chunks[0].hash;
            await adapter.releaseStage(orphan.stageId);
            const before = await adapter.getChunk(hash);
            await adapter.collect();
            return { before: before && [...before], after: await adapter.getChunk(hash), versions: (await project.status()).versions };
          }
          const { versions } = await project.status();
          const files = [];
          for (const { id } of versions) {
            await project.checkout(id);
            files.push({ document: [...(await project.read("document"))], asset: [...(await project.read("asset"))] });
          }
          return { versions, files };
        } finally {
          await project.close();
          await adapter.close();
        }
      }, input);
    } finally {
      await context.close();
    }
  }

  try {
    const collected = await launch({ documents, asset });
    expect(collected.before).toEqual([91, 92, 93]);
    expect(collected.after).toBeNull();
    const reopened = await launch();
    expect(reopened.versions).toEqual(collected.versions);
    expect(reopened.files).toEqual(documents.map(document => ({ document, asset })));
  } finally {
    await rm(profile, { recursive: true, force: true });
  }
});

test("project commit failure preserves its complete prior revision", async ({ page }) => {
  await modules(page);
  const result = await page.evaluate(async () => {
    const { IndexedDbContentAdapter, ContentStore, BrowserProject } = window.projectTest;
    const adapter = new IndexedDbContentAdapter({ databaseName: `project-${crypto.randomUUID()}` });
    await adapter.open("projects");
    const store = new ContentStore(adapter);
    const project = await BrowserProject.open(store, { projectId: "design" });
    await project.commit([{ type: "put", key: "a", data: new Uint8Array([1]) }, { type: "put", key: "b", data: new Uint8Array([2]) }]);
    let failed = false;
    try { await project.commit([{ type: "put", key: "a", data: new Uint8Array([3]) }, { type: "replaceRange", key: "missing", offset: 0, data: new Uint8Array([4]) }]); } catch { failed = true; }
    const a = await project.read("a"); const b = await project.read("b");
    const status = await project.status(); const stages = await adapter.listStages();
    await adapter.collect();
    const usage = await adapter.usage();
    await project.close(); await adapter.close();
    return { failed, a: [...a], b: [...b], status, stages, usage };
  });
  expect(result.failed).toBe(true);
  expect(result.a).toEqual([1]); expect(result.b).toEqual([2]);
  expect(result.status.versions).toHaveLength(1);
  expect(result.stages).toEqual([]);
  expect(result.usage.chunks).toBe(2);
});

test("host object bridge persists streams lazily and protects active reads through overwrite", async ({ page }) => {
  await modules(page);
  const result = await page.evaluate(async () => {
    const { IndexedDbContentAdapter, ContentStore, ContentObjectHost } = window.projectTest;
    const databaseName = `host-${crypto.randomUUID()}`;
    let adapter = new IndexedDbContentAdapter({ databaseName });
    await adapter.open("objects");
    let store = new ContentStore(adapter, { chunkBytes: 4, cacheBytes: 0 });
    let host = new ContentObjectHost(store);
    const call = async (request, data = new Uint8Array()) => {
      const response = await host.call(JSON.stringify({ version: 2, ...request }), data);
      const metadata = JSON.parse(response.metadata);
      if (!metadata.ok) throw new Error(metadata.error.message);
      return { ...metadata, data: response.data };
    };
    await call({ op: "createBucket", bucket: "assets" });
    const write = async (bytes, etag) => {
      const start = await call({ op: "startPut", bucket: "assets", key: "image" });
      await call({ op: "writePut", token: start.result.token, offset: 0 }, bytes);
      await call({ op: "commitPut", token: start.result.token, size: bytes.length, etag, lastModified: new Date().toISOString() });
    };
    await write(new Uint8Array([1, 2, 3, 4]), "first");
    const read = await call({ op: "openObject", bucket: "assets", key: "image" });
    await write(new Uint8Array([5, 6, 7, 8]), "second");
    await adapter.collect();
    const pinned = await call({ op: "readObject", token: read.result.token, offset: 0, length: 4 });
    await call({ op: "closeObject", token: read.result.token });
    const collected = await adapter.collect();
    await call({ op: "close" }); await adapter.close();
    adapter = new IndexedDbContentAdapter({ databaseName });
    await adapter.open("objects");
    let reads = 0;
    const load = adapter.getChunk.bind(adapter);
    adapter.getChunk = async (hash) => { reads++; return load(hash); };
    store = new ContentStore(adapter, { cacheBytes: 0 });
    host = new ContentObjectHost(store);
    const head = await call({ op: "headObject", bucket: "assets", key: "image" });
    const beforeReads = reads;
    const next = await call({ op: "openObject", bucket: "assets", key: "image" });
    const current = await call({ op: "readObject", token: next.result.token, offset: 1, length: 2 });
    await call({ op: "close" }); await adapter.close();
    return { pinned: [...pinned.data], current: [...current.data], collected, beforeReads, etag: head.result.etag };
  });
  expect(result.pinned).toEqual([1, 2, 3, 4]);
  expect(result.current).toEqual([6, 7]);
  expect(result.collected.chunks).toBe(1);
  expect(result.beforeReads).toBe(0);
  expect(result.etag).toBe("second");
});

test("project sync permits local saves and reconciles a lost hosted reply", async ({ page }) => {
  await modules(page);
  const result = await page.evaluate(async () => {
    const { IndexedDbContentAdapter, ContentStore, BrowserProject } = window.projectTest;
    const { editorRemote } = await import("/remote.mjs");
    const transport = editorRemote(() => false);
    let release;
    let reached;
    const gate = new Promise((resolve) => { release = resolve; });
    const waiting = new Promise((resolve) => { reached = resolve; });
    let block = true;
    let loseReply = false;
    let writes = 0;
    let manifests = 0;
    const remote = {
      getObject: (...args) => transport.getObject(...args),
      async putObject(bucket, key, data, options) {
        writes++;
        const manifest = key.endsWith("/manifest.json");
        if (manifest) {
          manifests++;
          if (block) { block = false; reached(); await gate; }
        }
        const result = await transport.putObject(bucket, key, data, options);
        if (manifest && loseReply) { loseReply = false; throw new Error("injected lost hosted reply"); }
        return result;
      },
    };
    const adapter = new IndexedDbContentAdapter({ databaseName: `project-${crypto.randomUUID()}` });
    await adapter.open("projects");
    const project = await BrowserProject.open(new ContentStore(adapter, { chunkBytes: 4 }), { projectId: crypto.randomUUID(), remote, remoteBucket: "editor" });
    await project.commit([{ type: "put", key: "asset", data: new Uint8Array([1, 2, 3, 4, 5, 6, 7, 8]) }, { type: "put", key: "document", data: new Uint8Array([1]) }]);
    const syncing = project.sync();
    await waiting;
    const localSave = await Promise.race([
      project.commit([{ type: "put", key: "document", data: new Uint8Array([2]) }]),
      new Promise((_, reject) => setTimeout(() => reject(new Error("local save was blocked by remote publication")), 5000)),
    ]);
    release();
    const oldAcknowledgement = await syncing;
    const updated = await project.sync();
    await project.commit([{ type: "put", key: "document", data: new Uint8Array([3]) }]);
    loseReply = true;
    let lost = false;
    try { await project.sync(); } catch { lost = true; }
    const uncertain = await project.status();
    const writesBeforeReconcile = writes;
    const reconciled = await project.sync();
    const writesAfterReconcile = writes;
    const current = await project.read("document");
    await project.close(); await adapter.close();
    return { localSave, oldAcknowledgement, updated, lost, uncertain, reconciled, writesBeforeReconcile, writesAfterReconcile, manifests, current: [...current] };
  });
  expect(result.localSave.versions).toHaveLength(2);
  expect(result.oldAcknowledgement.pending).toBe(true);
  expect(result.updated.pending).toBe(false);
  expect(result.lost).toBe(true);
  expect(result.uncertain.hasUncertainWrite).toBe(true);
  expect(result.reconciled.hasUncertainWrite).toBe(false);
  expect(result.reconciled.pending).toBe(false);
  expect(result.writesAfterReconcile).toBe(result.writesBeforeReconcile);
  expect(result.manifests).toBe(3);
  expect(result.current).toEqual([3]);
});

// M38 characterizes host-controlled routing. Reusing a manifest guard and
// attempt ID does not authenticate the namespace behind the browser host.
for (const scenario of ["competing writer", "missing destination", "retry current", "reselect B", "unsafe retarget"]) {
  test(`offline project after reopen: ${scenario}`, async ({ page }) => {
    test.skip(scenario === "unsafe retarget" && (Boolean(process.env.STOW_BROWSER_REMOTE_CONFIG) || process.env.STOW_BROWSER_ALLOW_LIVE === "1"),
      "Local recovery characterization only");
    await modules(page);
    const result = await page.evaluate(async (scenario) => {
      const { IndexedDbContentAdapter, ContentStore, BrowserProject } = window.projectTest;
      const { editorRemote } = await import("/remote.mjs");
      const projectId = crypto.randomUUID();
      const manifest = `stow-projects/${projectId}/manifest.json`;
      let offline = false;
      const host = editorRemote(() => offline);
      const calls = [];
      let drop = false;
      // The demo host uses one bucket. Route two isolated namespaces through it.
      const remote = {
        getObject(bucket, key) {
          calls.push({ method: "GET", bucket, key });
          return host.getObject(bucket, `${bucket}/${key}`);
        },
        async putObject(bucket, key, data, options) {
          calls.push({ method: "PUT", bucket, key, basis: options.basis, id: options.saveId,
            revision: options.metadata["stow-project-revision"] });
          const reply = await host.putObject(bucket, `${bucket}/${key}`, data, options);
          if (key === manifest && drop) { drop = false; throw new Error("lost manifest reply"); }
          return reply;
        },
      };
      let adapter, project;
      async function open(remoteBucket) {
        if (project) { await project.close(); await adapter.close(); }
        adapter = new IndexedDbContentAdapter({ databaseName: projectId });
        await adapter.open("projects");
        project = await BrowserProject.open(new ContentStore(adapter), { projectId, remoteBucket, remote });
      }
      const save = async value => (await project.commit([
        { type: "put", key: "map.bin", data: new TextEncoder().encode(value) },
      ])).currentVersionId;
      const read = async () => new TextDecoder().decode(await project.read("map.bin"));
      const observe = bucket => host.getObject(bucket, `${bucket}/${manifest}`);
      async function remoteByte(bucket, object) {
        if (!object) return null;
        const doc = JSON.parse(new TextDecoder().decode(object.data));
        const hash = doc.files[0].content.chunks[0].hash;
        const chunk = await host.getObject(bucket, `${bucket}/stow-projects/${projectId}/chunks/${hash}`);
        return new TextDecoder().decode(chunk.data);
      }
      const target = scenario === "missing destination" ? "other" : "original";
      await open("original");
      try {
        await save("A");
        await project.sync();
        const a = await observe("original");
        let copiedTag;
        if (scenario === "unsafe retarget") {
          const doc = JSON.parse(new TextDecoder().decode(a.data));
          const chunkKey = `stow-projects/${projectId}/chunks/${doc.files[0].content.chunks[0].hash}`;
          const chunk = await host.getObject("original", `original/${chunkKey}`);
          await host.putObject("other", `other/${chunkKey}`, chunk.data, {
            basis: { absent: true }, contentType: chunk.contentType, metadata: chunk.metadata, saveId: chunk.saveId,
          });
          const copy = await host.putObject("other", `other/${manifest}`, a.data, {
            basis: { absent: true }, contentType: a.contentType, metadata: a.metadata, saveId: a.saveId,
          });
          copiedTag = copy.etag;
        }
        calls.length = 0;
        offline = true;
        const b = await save("B");
        await open(target);
        const local = await read();
        const status = await project.status();
        offline = false;
        const automatic = calls.splice(0);
        if (scenario === "unsafe retarget") {
          // B was accepted at the original target, but the reply was lost. Reopening
          // against an identical A at another namespace must not replay that write.
          drop = true;
          const lost = await project.sync().then(() => null, e => e.message);
          const firstAttempt = calls.splice(0);
          const originalB = await observe("original");
          await open("other");
          const reopened = await project.status();
          offline = true;
          const denied = await project.sync().then(() => null, e => e.message);
          const blocked = calls.splice(0);
          const stillUncertain = await project.status();
          offline = false;
          const synced = await project.sync();
          const retry = calls.splice(0);
          const secondB = await observe("other");
          return { b, local, status, automatic, manifest, tag: a.etag, copiedTag, target, lost, firstAttempt,
            originalB: await remoteByte("original", originalB), reopened, denied, blocked, stillUncertain,
            synced, retry, originalId: originalB.saveId, secondId: secondB.saveId,
            secondRevision: secondB.metadata["stow-project-revision"], secondBytes: await remoteByte("other", secondB) };
        }
        if (scenario === "competing writer") {
          // An independent store publishes a different, valid project manifest.
          const peer = new IndexedDbContentAdapter({ databaseName: crypto.randomUUID() });
          await peer.open("projects");
          const other = await BrowserProject.open(new ContentStore(peer), { projectId, remote, remoteBucket: "peer" });
          try {
            await other.commit([{ type: "put", key: "map.bin", data: Uint8Array.of(88) }]);
            await other.sync();
            const x = await observe("peer");
            const doc = JSON.parse(new TextDecoder().decode(x.data));
            const hash = doc.files[0].content.chunks[0].hash;
            const chunk = `stow-projects/${projectId}/chunks/${hash}`;
            await host.putObject("original", `original/${chunk}`, Uint8Array.of(88), { basis: { absent: true }, saveId: hash });
            await host.putObject("original", `original/${manifest}`, x.data, { ...x, basis: { etag: a.etag } });
          } finally { await other.close(); await peer.close(); }
          calls.length = 0;
        }
        drop = target === "original" && scenario !== "competing writer";
        const before = await observe(target);
        const error = await project.sync().then(() => null, e => e.code ?? e.message);
        const attempted = calls.splice(0);
        const effect = await observe(target);
        const common = { b, local, status, automatic, manifest, tag: a.etag, target, error, attempted,
          observed: await remoteByte(target, effect) };
        if (error === "conflict") {
          await open(target);
          const chunk = attempted.find(call => call.method === "PUT");
          const staged = await host.getObject(target, `${target}/${chunk.key}`);
          return { ...common, staged: new TextDecoder().decode(staged.data), after: await project.status(), bytes: await read(),
            before: before?.etag, remote: (await observe(target))?.etag };
        }
        const c = await save("C");
        await open(target);
        const uncertain = await project.status();
        if (scenario === "reselect B") {
          const selected = await project.checkout(b);
          if (selected.currentVersionId !== b || await read() !== "B") throw new Error("selection changed");
        }
        const beforeRetry = calls.splice(0);
        const synced = await project.sync();
        if (scenario === "reselect B") await project.checkout(c);
        const final = await observe(target);
        return { ...common, c, uncertain, beforeRetry, synced, retry: calls, after: await project.status(),
          bytes: await read(), bTag: effect.etag, bAttempt: effect.saveId, finalId: final.saveId,
          finalBytes: await remoteByte(target, final), remote: final.metadata["stow-project-revision"] };
      } finally { await project.close(); await adapter.close(); }
    }, scenario);
    const { b, c, target, manifest, tag, attempted } = result;
    expect(result.automatic).toEqual([]);
    expect(result.local).toBe("B");
    expect(result.status).toMatchObject({ currentVersionId: b, pending: true, hasUncertainWrite: false });
    if (scenario === "unsafe retarget") {
      expect(result.lost).toBe("lost manifest reply");
      expect(result.originalB).toBe("B");
      expect(result.reopened).toMatchObject({ currentVersionId: b, pending: true, hasUncertainWrite: true });
      expect(result.denied).toBeTruthy();
      expect(result.blocked.filter(call => call.method === "PUT")).toEqual([]);
      expect(result.stillUncertain.hasUncertainWrite).toBe(true);
      expect(result.synced).toMatchObject({ pending: false, hasUncertainWrite: false });
      expect(result.secondBytes).toBe("B");
      expect(result.secondRevision).toBe(b);
      expect(result.secondId).toBe(result.originalId);
      expect(result.copiedTag).toBe(result.tag);
      expect(result.originalId).toBeTruthy();
      expect(result.firstAttempt.filter(call => call.method === "PUT" && call.key === manifest)).toEqual([
        { method: "PUT", bucket: "original", key: manifest, revision: b, id: result.originalId, basis: { etag: result.tag } },
      ]);
      expect(result.retry.filter(call => call.method === "PUT" && call.key === manifest)).toEqual([
        { method: "PUT", bucket: "other", key: manifest, revision: b, id: result.originalId, basis: { etag: result.tag } },
      ]);
      return;
    }
    const writes = attempted.filter(call => call.method === "PUT");
    expect(writes).toHaveLength(2);
    expect(writes[0]).toMatchObject({ bucket: target, basis: { absent: true }, key: expect.stringContaining("/chunks/") });
    expect(writes[1]).toMatchObject({ bucket: target, key: manifest, revision: b, basis: { etag: tag } });
    if (scenario === "competing writer" || scenario === "missing destination") {
      expect(result.error).toBe("conflict");
      expect(result.after).toMatchObject({ currentVersionId: b, pending: true, hasUncertainWrite: false });
      expect(result.bytes).toBe("B");
      expect(result.staged).toBe("B"); // Manifest refusal does not undo a chunk upload.
      expect(result.observed).toBe(scenario === "competing writer" ? "X" : null);
      if (scenario === "competing writer") expect(result.before).not.toBe(tag);
      else expect(result.before).toBeUndefined();
      expect(result.remote).toBe(result.before);
      return;
    }
    expect(result.error).toBe("lost manifest reply");
    expect(result.observed).toBe("B");
    expect(result.bAttempt).toBe(writes[1].id);
    expect(result.uncertain).toMatchObject({ currentVersionId: c, pending: true, hasUncertainWrite: true });
    expect(result.beforeRetry).toEqual([]);
    expect(result.retry[0]).toEqual({ method: "GET", bucket: target, key: manifest });
    const selected = scenario === "reselect B";
    const publication = selected ? b : c;
    expect(result.synced).toMatchObject({ currentVersionId: publication, pending: false, hasUncertainWrite: false });
    expect(result.after).toMatchObject({ currentVersionId: c, pending: selected });
    expect(result.bytes).toBe("C");
    expect(result.remote).toBe(publication);
    expect(result.finalBytes).toBe(selected ? "B" : "C");
    if (selected) {
      expect(result.retry).toHaveLength(1);
      expect(result.finalId).toBe(result.bAttempt);
    } else {
      expect(result.retry.filter(call => call.key === manifest && call.method === "PUT")).toEqual([
        { method: "PUT", bucket: target, key: manifest, revision: c, id: result.finalId, basis: { etag: result.bTag } },
      ]);
      expect(result.finalId).not.toBe(result.bAttempt);
    }
  });
}
