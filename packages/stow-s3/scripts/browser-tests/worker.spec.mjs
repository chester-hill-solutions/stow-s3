import { expect, test } from "@playwright/test";

test("dedicated worker loads real WASM and carries binary objects without detaching ordinary saves", async ({ page }) => {
  await page.goto("/");
  const result = await page.evaluate(async () => {
    const { loadBrowserWasmHost } = await import("/runtime/browser-wasm-host.js");
    const { AsyncEmbeddedStow } = await import("/runtime/async-embedded.js");
    const host = loadBrowserWasmHost({ maxInFlightBytes: 2_000_000 });
    const runtime = await AsyncEmbeddedStow.open(host, { maxBytes: 2_000_000 });
    try {
      await runtime.createBucket("worker");
      const input = new Uint8Array(1_000_000);
      input[0] = 128;
      input[input.length - 1] = 255;
      await runtime.putObject("worker", "large", input);
      const preservedLength = input.byteLength;
      input[0] = 9;
      const object = await runtime.getObject("worker", "large");
      const transferred = new Uint8Array([7, 128, 255]);
      await runtime.putObject("worker", "transferred", transferred, {}, { transfer: true });
      const read = await runtime.getObjectRange("worker", "large", { offset: 999_999, length: 1 });
      await runtime.putObject("worker", "empty", new Uint8Array());
      const empty = await runtime.getObject("worker", "empty");
      return {
        preservedLength, transferredLength: transferred.byteLength,
        first: object.data[0], last: object.data[object.data.length - 1],
        range: Array.from(read.data), emptyLength: empty.data.byteLength,
      };
    } finally {
      await runtime.close();
      host.close();
    }
  });
  expect(result).toEqual({ preservedLength: 1_000_000, transferredLength: 0, first: 128, last: 255, range: [255], emptyLength: 0 });
});

test("persistent worker releases declined open receipts before a peer reopens", async ({ page }) => {
  await page.goto("/");
  const codes = await page.evaluate(async () => {
    const { loadBrowserPersistentWasmHost } = await import("/runtime/browser-wasm-host.js");
    const { WorkerEmbeddedHost } = await import("/runtime/worker-host.js");
    const { AsyncEmbeddedStow } = await import("/runtime/async-embedded.js");
    const options = { namespace: crypto.randomUUID(), databaseName: "stow-worker-receipts" };
    const peer = loadBrowserPersistentWasmHost();
    const codes = [];
    try {
      for (const cancel of [false, true]) {
        const worker = new Worker("/runtime/browser-content-worker.js", { type: "module" });
        const abort = new AbortController();
        const rollback = new Promise((resolve) => worker.addEventListener("message", ({ data }) => {
          if (data.type === "stow-result" && !data.requiresAck) resolve("unacknowledged");
          if (data.type === "stow-result" && cancel) abort.abort();
          if (data.type === "stow-error") resolve(data.code);
        }));
        const host = new WorkerEmbeddedHost(worker, cancel ? {} : { maxResponseBytes: 1 });
        try {
          const opened = cancel
            ? host.callBinary(JSON.stringify({ version: 2, op: "openHost", options }), undefined, { signal: abort.signal })
            : AsyncEmbeddedStow.openPersistent(host, options);
          codes.push(await opened.then(() => "unexpected success", (error) => error.code));
          codes.push(await rollback);
          const runtime = await AsyncEmbeddedStow.openPersistent(peer, options);
          await runtime.close();
        } finally {
          host.close();
          worker.terminate();
        }
      }
      return codes;
    } finally {
      peer.close();
    }
  });
  expect(codes).toEqual(["payload_limit", "payload_limit", "cancelled", "cancelled"]);
});

test("persistent worker streams above transport limits, pins reads, and reopens without replay", async ({ page }) => {
  await page.goto("/");
  const result = await page.evaluate(async () => {
    const { loadBrowserPersistentWasmHost } = await import("/runtime/browser-wasm-host.js");
    const { AsyncEmbeddedStow } = await import("/runtime/async-embedded.js");
    const namespace = crypto.randomUUID();
    const settings = { namespace, databaseName: "stow-worker-tests", cacheBytes: 262_144, physicalQuotaBytes: 12_000_000, maxBytes: 10_000_000 };
    let host = loadBrowserPersistentWasmHost({ maxInFlightBytes: 1_000_000, maxResponseBytes: 1_000_000 });
    let runtime = await AsyncEmbeddedStow.openPersistent(host, settings);
    try {
      await runtime.createBucket("assets");
      await runtime.putObject("assets", "base", new Uint8Array([1, 2, 3, 4]));
      const size = 20 * 262_144;
      async function* source() {
        for (let index = 0; index < 20; index++) {
          if (index === 1) await runtime.headObject("assets", "base");
          yield new Uint8Array(262_144).fill(7);
        }
      }
      const saved = await runtime.putObjectStream("assets", "large", source(), { size });
      const pinned = await runtime.getObjectStream("assets", "large");
      await runtime.putObject("assets", "large", new Uint8Array([9]));
      let readBytes = 0;
      let first = null;
      for await (const chunk of pinned.chunks) { first ??= chunk[0]; readBytes += chunk.byteLength; }
      const controller = new AbortController();
      async function* interrupted() { yield new Uint8Array([5]); controller.abort(); yield new Uint8Array([6]); }
      let cancelled = false;
      try { await runtime.putObjectStream("assets", "interrupted", interrupted(), { size: 2, signal: controller.signal }); }
      catch { cancelled = true; }
      let absent = false;
      try { await runtime.headObject("assets", "interrupted"); } catch (error) { absent = error.code === "object_not_found"; }
      await runtime.close();
      host.close();
      host = loadBrowserPersistentWasmHost({ maxInFlightBytes: 1_000_000, maxResponseBytes: 1_000_000 });
      runtime = await AsyncEmbeddedStow.openPersistent(host, settings);
      return {
        backend: runtime.capabilities().backend, persistent: runtime.capabilities().persistent,
        savedSize: saved.size, pinnedSize: pinned.object.size, readBytes, first,
        latest: Array.from((await runtime.getObject("assets", "large")).data),
        cancelled, absent,
      };
    } finally {
      await runtime.close();
      host.close();
    }
  });
  expect(result).toEqual({ backend: "host", persistent: true, savedSize: 5_242_880, pinnedSize: 5_242_880, readBytes: 5_242_880, first: 7, latest: [9], cancelled: true, absent: true });
});

test("persistent worker releases concurrently closed readers and their content pins", async ({ page }) => {
  await page.goto("/");
  const protections = await page.evaluate(async () => {
    const { loadBrowserPersistentWasmHost } = await import("/runtime/browser-wasm-host.js");
    const { AsyncEmbeddedStow } = await import("/runtime/async-embedded.js");
    const host = loadBrowserPersistentWasmHost();
    const runtime = await AsyncEmbeddedStow.openPersistent(host, {
      namespace: crypto.randomUUID(), databaseName: "stow-worker-close-tests", maxBytes: 1_000_000,
    });
    try {
      await runtime.createBucket("assets");
      await runtime.putObject("assets", "file", new Uint8Array([1, 2, 3]));
      const counts = [];
      for (let round = 0; round < 2; round++) {
        const readers = [];
        for (let index = 0; index < 16; index++) readers.push(await runtime.getObjectStream("assets", "file"));
        counts.push((await runtime.inspectRecovery()).protections.length);
        await Promise.all(readers.flatMap((reader) => [reader.close(), reader.close()]));
        counts.push((await runtime.inspectRecovery()).protections.length);
      }
      return counts;
    } finally {
      await runtime.close();
      host.close();
    }
  });
  expect(protections).toEqual([16, 0, 16, 0]);
});

test("persistent worker inspects crashed stages, refuses live discard, and reclaims abandoned bytes", async ({ page }) => {
  await page.goto("/");
  const result = await page.evaluate(async () => {
    const { loadBrowserPersistentWasmHost } = await import("/runtime/browser-wasm-host.js");
    const { AsyncEmbeddedStow } = await import("/runtime/async-embedded.js");
    const options = { namespace: crypto.randomUUID(), databaseName: "stow-worker-recovery", maxBytes: 1_000_000, physicalQuotaBytes: 2_000_000 };
    let host = loadBrowserPersistentWasmHost();
    let runtime = await AsyncEmbeddedStow.openPersistent(host, options);
    try {
      await runtime.createBucket("assets");
      await runtime.putObject("assets", "retained", new Uint8Array([1, 2, 3, 4]));
      let release;
      const gate = new Promise((resolve) => { release = resolve; });
      async function* partial() { yield new Uint8Array(262_144).fill(55); await gate; yield new Uint8Array([6]); }
      const writing = runtime.putObjectStream("assets", "partial", partial(), { size: 262_145 });
      const ended = writing.catch((error) => error.code);
      let inspection;
      for (let attempt = 0; attempt < 100; attempt++) {
        inspection = await runtime.inspectRecovery();
        if (inspection.stages.length > 0) break;
        await new Promise((resolve) => setTimeout(resolve, 10));
      }
      if (!inspection?.stages.length) throw new Error("the write never staged a chunk");
      const stage = inspection.stages[0];
      let refusedLive = false;
      try { await runtime.discardAbandonedStage(stage); } catch (error) { refusedLive = error.code === "stage_active"; }
      const before = await runtime.collectGarbage();
      host.close();
      release();
      await ended;
      host = loadBrowserPersistentWasmHost();
      for (let attempt = 0; attempt < 100; attempt++) {
        try { runtime = await AsyncEmbeddedStow.openPersistent(host, options); break; }
        catch (error) {
          if (error.code !== "already_open" || attempt === 99) throw error;
          await new Promise((resolve) => setTimeout(resolve, 10));
        }
      }
      const recovered = await runtime.inspectRecovery();
      const foundCrashStage = recovered.stages.includes(stage);
      await runtime.discardAbandonedStage(stage);
      const after = await runtime.collectGarbage();
      const final = await runtime.inspectRecovery();
      let partialAbsent = false;
      try { await runtime.headObject("assets", "partial"); } catch (error) { partialAbsent = error.code === "object_not_found"; }
      return {
        supported: runtime.capabilities().hostMaintenance, refusedLive, foundCrashStage,
        reclaimed: before.physicalBytes - after.physicalBytes,
        stages: final.stages.length, protections: final.protections.length, cacheBytes: after.cacheBytes,
        retained: Array.from((await runtime.getObject("assets", "retained")).data), partialAbsent,
      };
    } finally {
      await runtime.close();
      host.close();
    }
  });
  expect(result).toMatchObject({ supported: true, refusedLive: true, foundCrashStage: true, stages: 0, protections: 0, cacheBytes: 0, retained: [1, 2, 3, 4], partialAbsent: true });
  expect(result.reclaimed).toBeGreaterThanOrEqual(262_144);
});

test("browser WASM starts with streamed and fallback responses and keeps read chunks owned", async ({ page }) => {
  await page.goto("/");
  for (const streaming of [true, false]) {
    if (!streaming) {
      await page.route("**/stow-runtime.wasm", async route => {
        const response = await route.fetch();
        await route.fulfill({ response, headers: { ...response.headers(), "content-type": "application/octet-stream" } });
      });
    }
    const result = await page.evaluate(async () => {
      const { loadBrowserWasmBridge } = await import("/runtime/browser-wasm-host.js");
      const { AsyncEmbeddedStow } = await import("/runtime/async-embedded.js");
      const bridge = await loadBrowserWasmBridge();
      const runtime = await AsyncEmbeddedStow.open({ callBinary: (metadata, data) => bridge.callBinaryAsync(metadata, data) }, { maxBytes: 3_000_000 });
      try {
        await runtime.createBucket("assets");
        const data = new Uint8Array(2_000_000);
        for (let n = 0; n < data.length; n++) data[n] = (n >>> 18) + 1;
        await runtime.putObject("assets", "large", data);
        const read = await runtime.getObjectStream("assets", "large");
        const chunks = [];
        for await (const chunk of read.chunks) chunks.push(chunk);
        let offset = 0;
        for (const chunk of chunks) {
          for (let n = 0; n < chunk.length; n++) if (chunk[n] !== data[offset + n]) throw new Error("retained chunk was changed by buffer reuse");
          offset += chunk.length;
        }
        chunks[0].fill(0);
        const saved = await runtime.getObject("assets", "large");
        return { size: offset, first: saved.data[0], last: saved.data[saved.data.length - 1] };
      } finally {
        await runtime.close();
        await bridge.close();
      }
    });
    expect(result).toEqual({ size: 2_000_000, first: 1, last: 8 });
  }
});

async function withWriterTabs(page, run) {
  const peer = await page.context().newPage();
  const namespace = crypto.randomUUID();
  for (const tab of [page, peer]) {
    await tab.goto("/");
    await tab.evaluate(async (namespace) => {
      const { loadBrowserPersistentWasmHost } = await import("/runtime/browser-wasm-host.js");
      const { AsyncEmbeddedStow } = await import("/runtime/async-embedded.js");
      window.writer = loadBrowserPersistentWasmHost();
      window.openWriter = async () => {
        try {
          window.store = await AsyncEmbeddedStow.openPersistent(window.writer, { namespace, maxBytes: 10 });
          return window.store.usage();
        } catch (error) { return error.code; }
      };
    }, namespace);
  }
  try {
    expect(await page.evaluate(() => window.openWriter())).toEqual({ bytes: 0, objects: 0 });
    await page.evaluate(async () => {
      await window.store.createBucket("assets");
      await window.store.putObject("assets", "a", new Uint8Array(7));
    });
    await run(peer);
  } finally {
    for (const tab of [page, peer]) await tab.evaluate(() => window.writer.close());
    await peer.close();
  }
}

test("refused close keeps persistent Worker ownership across tabs until accepted close", async ({ page }) => {
  await withWriterTabs(page, async (peer) => {
    expect(await page.evaluate(async () => {
      const rejected = await window.writer.callBinary(JSON.stringify({ version: 3, op: "close", handle: window.store.handle }));
      return JSON.parse(rejected.metadata).ok;
    })).toBe(false);
    expect(await peer.evaluate(() => window.openWriter())).toBe("already_open");
    expect(await page.evaluate(() => window.store.usage())).toEqual({ bytes: 7, objects: 1 });
    await page.evaluate(() => window.store.close());
    expect(await peer.evaluate(() => window.openWriter())).toEqual({ bytes: 7, objects: 1 });
    await peer.evaluate(() => window.store.close());
  });
});

test("paused replacement excludes a second tab and preserves quota on reopen", async ({ page }) => {
  await withWriterTabs(page, async (peer) => {
    await page.exposeFunction("tryPeer", () => peer.evaluate(() => window.openWriter()));
    expect(await page.evaluate(async () => {
      let result;
      async function* replacement() {
        yield Uint8Array.of(1);
        result = await window.tryPeer();
        yield new Uint8Array(6).fill(2);
      }
      await window.store.putObjectStream("assets", "a", replacement(), { size: 7 });
      await window.store.close();
      return result;
    })).toBe("already_open");
    expect(await peer.evaluate(() => window.openWriter())).toEqual({ bytes: 7, objects: 1 });
    expect(await peer.evaluate(async () => {
      const store = window.store;
      let code;
      try { await store.putObject("assets", "b", new Uint8Array(7)); } catch (error) { code = error.code; }
      const data = Array.from((await store.getObject("assets", "a")).data);
      const keys = (await store.listObjects("assets")).objects.map((object) => object.key);
      const usage = await store.usage();
      await store.close();
      return { code, data, keys, usage };
    })).toEqual({ code: "quota_exceeded", data: [1, 2, 2, 2, 2, 2, 2], keys: ["a"], usage: { bytes: 7, objects: 1 } });
  });
});
