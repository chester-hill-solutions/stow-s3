import assert from "node:assert/strict";
import { test } from "node:test";
import { decodeEmbeddedResponse, EmbeddedStowError } from "../dist/embedded.js";
import { takeClose } from "../dist/runtime-failure.js";
import { WorkerEmbeddedHost } from "../dist/worker-host.js";
import { isRecord, isWorkerRequest, workerMetadata } from "../dist/worker-protocol.js";
import { serveEmbeddedWorker } from "../dist/worker-server.js";
import { deferred } from "./deferred.js";
import { hasCode, pair, response } from "./wasm-host-fixture.js";

const fullCode = "🙂".repeat(32);
const fullMessage = "é".repeat(2046) + "🙂";
const prefix = "界".repeat(1365); // One byte left; the next scalar cannot fit.
const longMessage = prefix + "🙂x";
const close = JSON.stringify({ version: 2, op: "close", handle: 7 });

function diagnostic(value: unknown, code: string, message = "worker call failed") {
  assert.ok(isRecord(value));
  assert.equal(value.code, code);
  assert.ok(typeof value.message === "string" && Buffer.byteLength(value.message) <= 4096);
  assert.equal(value.message, message);
}

function inaccessible(): never { throw new Error("diagnostic getter failed"); }

for (const { name, fields, code, message } of [
  { name: "inclusive UTF-8 limits", fields: { code: fullCode, message: fullMessage }, code: fullCode, message: fullMessage },
  { name: "oversized code", fields: { code: fullCode + "x", message: "intact" }, code: "worker_error", message: "intact" },
  { name: "partial scalar", fields: { code: "object_not_found", message: longMessage }, code: "object_not_found", message: prefix },
  { name: "non-string fields", fields: { code: ["closed"], message: { invalid: true } }, code: "worker_error" },
  { name: "empty code and missing message", fields: { code: "" }, code: "worker_error" },
  { name: "throwing code", fields: { get code() { return inaccessible(); }, message: "intact" }, code: "worker_error", message: "intact" },
  { name: "throwing message", fields: { code: "payload_limit", get message() { return inaccessible(); } }, code: "payload_limit" },
]) {
  test(`worker server bounds diagnostics on the wire: ${name}`, async (t) => {
    const [client, server] = pair();
    const error = Object.defineProperties(new Error(), Object.getOwnPropertyDescriptors(fields));
    const stop = serveEmbeddedWorker(server, Promise.resolve({
      async callBinary() { throw error; },
    }), { maxResponseBytes: 1 });
    t.after(stop);
    const wire = new Promise<unknown>((resolve) => client.addEventListener("message", (event) => resolve(event.data)));
    client.postMessage({ type: "stow-call", id: 9, metadata: "{}", maxResponseBytes: 1 });
    const frame = await wire;
    assert.ok(isRecord(frame));
    assert.equal(frame.type, "stow-error");
    assert.equal(frame.id, 9);
    diagnostic(frame, code, message);
  });

  test(`worker sender bounds custom diagnostics and matches close receipts: ${name}`, async (t) => {
    const [client] = pair();
    const host = new WorkerEmbeddedHost(client, { maxResponseBytes: 1 });
    t.after(() => host.close());
    for (const closedHandle of [8, 7]) {
      // Custom endpoints can deliver accessors without a structured clone.
      client.postMessage = (request) => {
        assert.ok(isWorkerRequest(request));
        const data = Object.defineProperties({ type: "stow-error", id: request.id, closedHandle },
          Object.getOwnPropertyDescriptors(fields));
        for (const receive of client.listeners) receive(new MessageEvent("message", { data }));
      };
      await assert.rejects(host.callBinary(close), (error: unknown) => {
        assert.ok(error instanceof EmbeddedStowError);
        diagnostic(error, code, message);
        assert.equal(takeClose(error, 7), closedHandle === 7);
        assert.equal(takeClose(error, 8), false);
        return true;
      });
    }
  });
}

for (const source of ["server", "custom"]) {
  test(`worker bounds ${source} error envelopes and preserves bounded failures above the binary limit`, async (t) => {
    const [client, server] = pair();
    const metadata = JSON.stringify({ version: 2, ok: false, error: { code: fullCode + "x", message: longMessage.repeat(2) } });
    if (source === "server") {
      t.after(serveEmbeddedWorker(server, Promise.resolve({ async callBinary() { return { metadata }; } })));
    } else {
      server.addEventListener("message", ({ data }) => {
        if (isWorkerRequest(data)) server.postMessage({ type: "stow-result", id: data.id, metadata });
      });
    }
    const frames: unknown[] = [];
    client.addEventListener("message", ({ data }) => frames.push(data));
    const size = Buffer.byteLength(metadata);
    const host = new WorkerEmbeddedHost(client, { maxResponseBytes: size });
    try {
      const result = await host.callBinary("{}");
      diagnostic(workerMetadata(result.metadata).error, "worker_error", prefix);
      if (source === "server") {
        const frame = frames[0];
        assert.ok(isRecord(frame) && typeof frame.metadata === "string");
        diagnostic(workerMetadata(frame.metadata).error, "worker_error", prefix);
      }
    } finally { host.close(); }
    const limited = new WorkerEmbeddedHost(client, { maxResponseBytes: 1 });
    t.after(() => limited.close());
    await assert.rejects(limited.callBinary("{}"), e => { diagnostic(e, "worker_error", prefix); return true; });
  });
}

test("worker preserves a consumed close on a payload_limit wire failure", async (t) => {
  const [client, server] = pair();
  const stop = serveEmbeddedWorker(server, Promise.resolve({ async callBinary() { return response(undefined); } }));
  const host = new WorkerEmbeddedHost(client, { maxResponseBytes: 1 });
  t.after(() => { host.close(); stop(); });
  let frame: unknown;
  client.addEventListener("message", ({ data }) => { frame = data; });
  await assert.rejects(host.callBinary(close), (error: unknown) => {
    assert.ok(error instanceof EmbeddedStowError);
    assert.equal(error.code, "payload_limit");
    assert.ok(takeClose(error, 7));
    return true;
  });
  assert.ok(isRecord(frame));
  assert.equal(frame.type, "stow-error");
  assert.equal(frame.closedHandle, 7);
  assert.equal(frame.code, "payload_limit");
});

test("cancelled acquisition retains admission through rollback and bounds its failure on the wire", async (t) => {
  const [client, server] = pair();
  const controller = new AbortController();
  const rollback = deferred();
  const finish = deferred();
  const requests: Record<string, unknown>[] = [];
  const stop = serveEmbeddedWorker(server, Promise.resolve({
    async callBinary(metadata: string) {
      const request = workerMetadata(metadata);
      requests.push(request);
      if (request.op === "open") return response({ handle: 7 });
      if (request.op === "close") {
        rollback.resolve();
        await finish.promise;
        throw new EmbeddedStowError("runtime_error", longMessage);
      }
      return response({});
    },
  }));
  // Cancel between posting the grant and accepting it.
  const wire = new Promise<unknown>((resolve) => client.addEventListener("message", ({ data }) => {
    if (isRecord(data) && data.type === "stow-result" && data.requiresAck) controller.abort();
    else resolve(data);
  }));
  const host = new WorkerEmbeddedHost(client, { maxInFlight: 1 });
  t.after(() => { finish.resolve(); host.close(); stop(); });
  await assert.rejects(host.callBinary('{"version":2,"op":"open"}', undefined, { signal: controller.signal }), hasCode("cancelled"));
  await rollback.promise;
  await assert.rejects(host.callBinary("{}"), hasCode("backpressure"));
  assert.deepEqual(requests, [{ version: 2, op: "open" }, { version: 2, op: "close", handle: 7 }]);
  finish.resolve();
  const frame = await wire;
  assert.ok(isRecord(frame));
  assert.equal(frame.type, "stow-error");
  assert.equal(frame.id, 1);
  diagnostic(frame, "runtime_error", prefix);
  assert.equal((await host.callBinary("{}")).metadata, response({}).metadata);
});

for (const source of ["server", "sender"]) {
  test(`worker ${source} preserves small semantic errors but refuses attached bytes at a tiny limit`, async t => {
    const [client, server] = pair();
    const metadata = JSON.stringify({ version: 2, ok: false, error: { code: "quota_exceeded", message: "é" } });
    let data: Uint8Array | undefined = undefined;
    if (source === "server") {
      t.after(serveEmbeddedWorker(server, Promise.resolve({ async callBinary() { return { metadata, data }; } })));
    } else {
      server.addEventListener("message", event => {
        if (isWorkerRequest(event.data)) server.postMessage({ type: "stow-result", id: event.data.id, metadata, data });
      });
    }
    const host = new WorkerEmbeddedHost(client, { maxResponseBytes: 1 });
    t.after(() => host.close());
    await assert.rejects(host.callBinary("{}"), hasCode("quota_exceeded"));
    data = Uint8Array.of(1);
    await assert.rejects(host.callBinary("{}"), hasCode("payload_limit"));
  });
}

for (const source of ["server", "sender"]) {
  test(`worker ${source} never promotes malformed binary diagnostics to semantic errors`, async t => {
    const [client, server] = pair();
    const metadata = JSON.stringify({ version: 2, ok: false, error: { code: "closed" } });
    if (source === "server") {
      t.after(serveEmbeddedWorker(server, Promise.resolve({ async callBinary() { return { metadata }; } })));
    } else {
      server.addEventListener("message", event => {
        if (isWorkerRequest(event.data)) server.postMessage({ type: "stow-result", id: event.data.id, metadata });
      });
    }
    const host = new WorkerEmbeddedHost(client);
    try {
      const result = await host.callBinary("{}");
      assert.throws(() => decodeEmbeddedResponse(JSON.parse(result.metadata), 2), hasCode("protocol"));
    } finally { host.close(); }
    const limited = new WorkerEmbeddedHost(client, { maxResponseBytes: 1 });
    t.after(() => limited.close());
    await assert.rejects(limited.callBinary("{}"), hasCode("payload_limit"));
  });
}
