import { consumeClose, observeClose, workerCloseOutcome } from "../dist/close-consumption.js";
import assert from "node:assert/strict";
import { test, type TestContext } from "node:test";
import { loadNodeWasmHost, type NodeWasmHost } from "../dist/node-wasm-host.js";
import { AsyncEmbeddedStow } from "../dist/async-embedded.js";
import { serveEmbeddedWorker } from "../dist/worker-server.js";
import { WorkerEmbeddedHost } from "../dist/worker-host.js";
import { decodeEmbeddedResponse, type EmbeddedBinaryResponse, type EmbeddedCapabilities } from "../dist/embedded.js";
import { isRecord, workerMetadata } from "../dist/worker-protocol.js";
import { ContentObjectHost } from "../src/content-object-host.js";
import { ContentStore } from "../src/content-store.js";
import { MemoryContentAdapter } from "./content-fixtures.js";
import { deferred } from "./deferred.js";
import { jspiSkip, pair, response } from "./wasm-host-fixture.js";

async function fixture(t: TestContext, wasm: NodeWasmHost) {
  const adapter = new MemoryContentAdapter();
  await adapter.open("terminal");
  t.after(() => adapter.close());
  const storage = new ContentObjectHost(new ContentStore(adapter));
  const receipt = await wasm.openHost(JSON.stringify({ version: 2, op: "open", options: {} }), storage);
  const { handle, capabilities } = decodeEmbeddedResponse<{ handle: number; capabilities: EmbeddedCapabilities }>(JSON.parse(receipt.metadata), 2);
  const runtime = AsyncEmbeddedStow.attach({ callBinary: wasm.callBinaryAsync }, handle, capabilities);
  await runtime.createBucket("assets");
  await runtime.putObject("assets", "base", Uint8Array.of(1));
  const protect = adapter.protect.bind(adapter);
  const abort = new AbortController();
  adapter.protect = async (name, ids, options) => {
    if (options?.lifetime === "handle" && !ids.length) throw new Error("unpin denied");
    await protect(name, ids, options);
    if (options?.lifetime === "handle") abort.abort();
  };
  return { runtime, storage, signal: abort.signal };
}

const js = { skip: jspiSkip, timeout: 5000 };
test("Worker retires declined releases on consumed close errors across handles", js, async (t) => {
  const wasm = await loadNodeWasmHost();
  const { port1, port2 } = new MessageChannel();
  const calls: unknown[] = [];
  const stop = serveEmbeddedWorker(port2, Promise.resolve({
    callBinary(metadata: string) {
      calls.push(workerMetadata(metadata).op);
      return wasm.callBinaryAsync(metadata);
    },
  }));
  const host = new WorkerEmbeddedHost(port1, { maxResponseBytes: 1 });
  t.after(async () => {
    host.close();
    stop();
    port1.close();
    port2.close();
    await wasm.close();
  });
  const probes = [];
  for (let i = 0; i < 4; i++) {
    const { runtime, storage } = await fixture(t, wasm);
    const request = (op: string) => host.callBinary(JSON.stringify({ version: 2, handle: runtime.handle, op, bucket: "assets", key: "base" }));
    calls.length = 0;
    await assert.rejects(request("openObjectRead"), { code: "runtime_error" });
    assert.deepEqual(calls, ["openObjectRead", "closeObjectRead", "closeObjectRead"]);
    await assert.rejects(request("close"), { code: "payload_limit" });
    assert.equal(storage.hasWriter, false);
    probes.push(() => request("openObjectRead"));
  }
  // A retired handle must reach dispatch directly, never retry a stale token.
  calls.length = 0;
  for (const probe of probes) await assert.rejects(probe());
  assert.deepEqual(calls, probes.map(() => "openObjectRead"));
});

test("direct consumed close reports failure once and leaves the runtime closed", js, async (t) => {
  const wasm = await loadNodeWasmHost();
  t.after(() => wasm.close());
  const { runtime, signal, storage } = await fixture(t, wasm);
  await assert.rejects(runtime.getObjectStream("assets", "base", { signal }), { code: "runtime_error" });
  await assert.rejects(runtime.close(), { code: "runtime_error" });
  assert.equal(storage.hasWriter, false);
  await runtime.close();
  assert.throws(() => runtime.usage(), { code: "closed" });
});

function refusingReader(
  dispatch: (op: unknown, metadata: string) => Promise<EmbeddedBinaryResponse>,
  onAttempt?: (attempt: number) => Promise<void>,
) {
  let attempts = 0;
  return {
    get attempts() { return attempts; },
    async callBinary(metadata: string) {
      const { op } = workerMetadata(metadata);
      if (op !== "closeObjectRead") return dispatch(op, metadata);
      attempts++;
      await onAttempt?.(attempts);
      throw new Error("retryable close refused");
    },
  };
}

for (const phase of ["late decline", "pending release", "shared retry"]) {
  test(`consumed close prevents ${phase} from touching a reused handle`, js, async (t) => {
    const wasm = await loadNodeWasmHost();
    t.after(() => wasm.close());
    const { runtime } = await fixture(t, wasm);
    const [client, server] = pair();
    const host = new WorkerEmbeddedHost(client);
    const held = deferred();
    const release = deferred();
    const started = deferred();
    const declined = deferred();
    const post = server.postMessage.bind(server);
    let reused = false;
    server.postMessage = (message, transfer) => {
      if (!reused && isRecord(message) && message.requiresAck) return held.resolve();
      post(message, transfer);
    };
    client.addEventListener("message", ({ data }) => {
      if (isRecord(data) && data.type === "stow-error") declined.resolve();
    });
    const bridge = refusingReader(async (_op, metadata) => {
      // Built-in handles increase monotonically. A custom bridge can reuse an ID.
      if (reused) return response({ token: "fresh" });
      return wasm.callBinaryAsync(metadata);
    }, async (attempt) => {
      if (attempt === (phase === "pending release" ? 1 : 3)) {
        started.resolve();
        await release.promise;
      }
    });
    const stop = serveEmbeddedWorker(server, Promise.resolve(bridge));
    t.after(() => { host.close(); stop(); });
    const call = (op: string, signal?: AbortSignal) =>
      host.callBinary(JSON.stringify({ version: 2, op, handle: runtime.handle, bucket: "assets", key: "base" }), undefined, { signal });
    const abort = new AbortController();
    const opening = assert.rejects(call("openObjectRead", abort.signal), { code: "cancelled" });
    await held.promise;
    let retries: Promise<void>[] = [];
    if (phase !== "late decline") {
      abort.abort();
      if (phase === "shared retry") {
        await declined.promise;
        retries = Array.from({ length: 3 }, () => assert.rejects(call("openObjectRead"), /refused/));
      }
      await started.promise;
    }
    const closed = await call("close");
    assert.throws(() => decodeEmbeddedResponse(JSON.parse(closed.metadata), 2), { code: "runtime_error" });
    reused = true;
    abort.abort();
    release.resolve();
    await Promise.all([opening, declined.promise, ...retries]);
    assert.equal(bridge.attempts, phase === "late decline" ? 0 : phase === "pending release" ? 1 : 3);
    assert.deepEqual(JSON.parse((await call("openObjectRead")).metadata).result, { token: "fresh" });
  });
}

test("a refused close leaves the direct handle and its pending release retryable", js, async (t) => {
  const wasm = await loadNodeWasmHost();
  t.after(() => wasm.close());
  const { runtime, signal, storage } = await fixture(t, wasm);
  let refusals = 0;
  let releases = 0;
  const client = AsyncEmbeddedStow.attach({
    async callBinary(metadata) {
      const { op } = workerMetadata(metadata);
      if (op === "closeObjectRead") releases++;
      if (op === "close" && ++refusals === 1) throw new Error("refused before dispatch");
      if (op === "close" && refusals === 2) {
        return { metadata: JSON.stringify({ version: 2, ok: false, error: { code: "runtime_error", message: "refused" } }) };
      }
      return wasm.callBinaryAsync(metadata);
    },
  }, runtime.handle, runtime.capabilities());
  await assert.rejects(client.getObjectStream("assets", "base", { signal }), { code: "runtime_error" });
  await assert.rejects(client.close(), /refused before dispatch/);
  await assert.rejects(client.close(), { code: "runtime_error", message: "refused" });
  assert.equal(storage.hasWriter, true);
  await assert.rejects(client.getObjectStream("assets", "base"), { code: "runtime_error" });
  assert.equal(releases, 3);
  await assert.rejects(client.close(), { code: "runtime_error" });
  assert.equal(storage.hasWriter, false);
  await client.close();
});

test("Worker keeps declined grants on refused or wrong-version closes", { timeout: 5000 }, async (t) => {
  const [client, server] = pair();
  const host = new WorkerEmbeddedHost(client, { maxResponseBytes: 1 });
  let version = 1;
  const bridge = refusingReader(async (op) => {
    if (op !== "close") return response({ token: "grant" });
    if (version === 0) throw new Error("pre-dispatch");
    return { metadata: JSON.stringify({ version, ok: true }) };
  });
  const stop = serveEmbeddedWorker(server, Promise.resolve(bridge));
  t.after(() => { host.close(); stop(); });
  const send = (op: string) => host.callBinary(JSON.stringify({ version: 2, handle: 1, op }));
  await assert.rejects(send("openObjectRead"), /retryable/);
  assert.equal(bridge.attempts, 2);
  for (version of [0, 1, 2]) {
    await assert.rejects(send("close"), version ? /payload limit/ : /pre-dispatch/);
    await assert.rejects(send("openObjectRead"), /retryable/);
    assert.equal(bridge.attempts, [3, 4, 6][version]);
  }
});

test("writer disposal failure cannot retire another runtime with the same ID", js, async (t) => {
  const wasm = await loadNodeWasmHost();
  t.after(() => wasm.close());
  const adapter = new MemoryContentAdapter();
  await adapter.open("disposal");
  t.after(() => adapter.close());
  const storage = new ContentObjectHost(new ContentStore(adapter));
  const acquire = storage.acquireWriter.bind(storage);
  const failure = new Error("writer release failed");
  storage.acquireWriter = async () => {
    const owner = await acquire();
    return { ...owner, release() { owner.release(); throw failure; } };
  };
  const opened = await wasm.openHost(JSON.stringify({ version: 2, op: "open", options: {} }), storage);
  const { handle, capabilities } = decodeEmbeddedResponse<{ handle: number; capabilities: EmbeddedCapabilities }>(JSON.parse(opened.metadata), 2);
  const runtime = AsyncEmbeddedStow.attach({ callBinary: wasm.callBinaryAsync }, handle, capabilities);
  const independent = AsyncEmbeddedStow.attach({
    async callBinary(metadata) {
      if (workerMetadata(metadata).op === "close") throw failure;
      return response({ bytes: 0, objects: 0 });
    },
  }, handle, capabilities);
  await assert.rejects(runtime.close(), (error) => error === failure);
  assert.equal(storage.hasWriter, false);
  await runtime.close();
  await assert.rejects(independent.close(), (error) => error === failure);
  assert.deepEqual(await independent.usage(), { bytes: 0, objects: 0 });
});

test("Worker close notices require the matching pending handle", async (t) => {
  const [client, server] = pair();
  const host = new WorkerEmbeddedHost(client);
  t.after(() => host.close());
  let attempt = 0;
  server.addEventListener("message", ({ data }) => {
    if (!isRecord(data) || data.type !== "stow-call") return;
    if (attempt === 0 && typeof data.metadata === "string" && workerMetadata(data.metadata).op === "open") {
      server.postMessage({ type: "stow-result", id: data.id, ...response({ handle: 1, capabilities: {} }) });
      return;
    }
    const closedHandle = [undefined, 2, "1", 1][attempt++];
    server.postMessage({ type: "stow-error", id: data.id, code: "worker_error", message: "close failed", closedHandle });
  });
  const api = await AsyncEmbeddedStow.open(host);
  for (let i = 0; i < 4; i++) {
    assert.deepEqual(api.capabilities(), {});
    await assert.rejects(api.close(), { code: "worker_error" });
  }
  assert.throws(() => api.capabilities(), { code: "closed" });
  await api.close();
  assert.equal(attempt, 4);
});

for (const kind of ["result", "error"]) {
  test(`a consumed Worker ${kind} is specific to the first final close`, async (t) => {
    const [client, server] = pair();
    const host = new WorkerEmbeddedHost(client);
    t.after(() => host.close());
    server.addEventListener("message", ({ data }) => {
      if (!isRecord(data)) return;
      const error = { code: "runtime_error", message: "close failed" };
      const reply = kind === "error" ? error : { metadata: JSON.stringify({ version: 2, ok: false, error }) };
      server.postMessage({ type: `stow-${kind}`, id: data.id, closedHandle: 1, ...reply });
    });
    let cached: Promise<EmbeddedBinaryResponse> | undefined;
    const open = () => AsyncEmbeddedStow.open({
      callBinary(metadata) {
        if (workerMetadata(metadata).op === "open") return Promise.resolve(response({ handle: 1, capabilities: {} }));
        return cached ??= host.callBinary(metadata);
      },
    });
    const original = await open();
    await assert.rejects(original.close(), /close failed/);
    assert.throws(() => original.capabilities(), { code: "closed" });
    const fresh = await open();
    await assert.rejects(fresh.close(), /close failed/);
    assert.deepEqual(fresh.capabilities(), {});
  });
}

test("a queued Worker close ignores a reply that precedes dispatch", { timeout: 5000 }, async (t) => {
  const [client, server] = pair();
  const host = new WorkerEmbeddedHost(client);
  t.after(() => host.close());
  const sent: number[] = [];
  server.addEventListener("message", ({ data }) => {
    if (!isRecord(data) || typeof data.id !== "number") return;
    sent.push(data.id);
    if (sent.length === 1) server.postMessage({ type: "stow-error", id: data.id + 1, closedHandle: 2, message: "early" });
    server.postMessage({ type: "stow-error", id: data.id, message: "refused" });
  });
  await Promise.all([1, 2].map(handle => assert.rejects(
    host.callBinary(JSON.stringify({ version: 2, op: "close", handle })), /refused/,
  )));
  assert.deepEqual(sent, [1, 2]);
});

for (const source of ["native reply", "writer failure", "Worker error"]) {
  for (const fail of [false, true]) {
    test(`forwarded ${source} transfers its close receipt through ${fail ? "failed" : "normal"} retirement`, async () => {
      const refusal = { code: "runtime_error", message: "refused" };
      const original = Promise.resolve().then(() => {
        if (source === "Worker error") throw workerCloseOutcome(new Error("failed"), 7, 7);
        const reply = { metadata: JSON.stringify({ version: 2, ok: false, error: refusal }) };
        consumeClose(7, reply, 2, () => { if (source === "writer failure") throw new Error("writer failed"); });
        return reply;
      });
      const calls: string[] = [];
      const forward = observeClose(7, original, () => {
        calls.push("adapter");
        if (fail) throw new Error("adapter failed");
      }, "forward");
      await assert.rejects(observeClose(7, forward, () => { calls.push("server"); }).then((reply) => {
        decodeEmbeddedResponse(JSON.parse(reply.metadata), 2);
      }), (error: unknown) => {
        if (fail) {
          assert.ok(error instanceof AggregateError);
          assert.equal(error.errors[1].message, "adapter failed");
        }
        return true;
      });
      for (const pending of [original, forward]) {
        await observeClose(7, pending, () => { calls.push("replay"); }).catch(() => undefined);
      }
      assert.deepEqual(calls, ["adapter", "server"]);
    });
  }
}

test("missing and malformed close replies leave ownership with the caller", async () => {
  const grants: number[] = [];
  for (const invalid of ["null", "false", "0", "{}", "{\"metadata\":\"bad\"}"]) {
    const reply = JSON.parse(invalid);
    await observeClose(7, reply, (handle) => { grants.push(handle); }).catch(() => undefined);
  }
  assert.deepEqual(grants, []);
});

test("forwarding a close transfers its receipt before a replay can claim it", async () => {
  const original = { metadata: JSON.stringify({ version: 2, ok: false, error: { code: "runtime_error", message: "closed" } }) };
  consumeClose(7, original, 2, () => {});
  const gate = deferred(), entered = deferred();
  const owners: string[] = [];
  const forward = observeClose(7, original, () => {
    entered.resolve();
    return gate.promise;
  }, "forward");
  const owner = observeClose(7, forward, () => { owners.push("owner"); });
  await entered.promise;
  gate.resolve();
  await observeClose(7, original, () => { owners.push("replay"); });
  const result = await owner;
  assert.equal(result.metadata, original.metadata);
  assert.deepEqual(owners, ["owner"]);
});
