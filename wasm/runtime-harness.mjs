import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

import { instantiateBloodWasm } from "../packages/stow-s3/dist/wasm-runtime.js";

export const wasmBytes = await readFile(new URL("../bin/stow-runtime.wasm", import.meta.url));
export const bridge = await instantiateBloodWasm(wasmBytes);
export const text = new TextEncoder();
export const host = { call: (request) => bridge.call(request) };
export const acquireWriter = async () => ({ release() {} });
export const missing = { metadata: JSON.stringify({ version: 2, ok: false, error: { code: "object_not_found" } }) };
export const requiresJSPI = { skip: !WebAssembly.Suspending };
export const ok = (result) => ({ metadata: JSON.stringify({ version: 2, ok: true, result }) });

export async function runtime(t, store, endpoint = bridge) {
  const metadata = JSON.stringify({ version: 2, op: "open", options: { maxBytes: 10, maxObjects: 3 } });
  const opened = JSON.parse((store ? await endpoint.openHost(metadata, store) : await endpoint.callBinaryAsync(metadata)).metadata);
  assert.equal(opened.ok, true, JSON.stringify(opened));
  const handle = opened.result.handle;
  async function call(op, fields = {}, data, error) {
    const request = { version: 2, handle, op, bucket: "assets", key: "a", ...fields };
    const reply = await endpoint.callBinaryAsync(JSON.stringify(request), data);
    const envelope = JSON.parse(reply.metadata);
    assert.equal(envelope.ok, !error, `${op}: ${reply.metadata}`);
    if (error) assert.equal(envelope.error.code, error);
    return reply.data ?? envelope.result;
  }
  t?.after(() => call("close"));
  if (!store) await call("createBucket");
  return call;
}

export async function refusedCatalogue(call) {
  const reply = await bridge.openHost(JSON.stringify({ version: 2, op: "open" }), { acquireWriter, call });
  const result = JSON.parse(reply.metadata);
  assert.equal(result.ok, false);
  assert.equal(result.error.code, "runtime_error");
}

export function sendRequest(wasm, fn, args, version, op) {
  const bytes = text.encode(JSON.stringify({ version, op }));
  const ptr = wasm.blood_alloc(bytes.length, 16);
  try {
    new Uint8Array(wasm.memory.buffer, ptr, bytes.length).set(bytes);
    return fn(...args, ptr, bytes.length, 0, 0);
  } finally {
    wasm.blood_free(ptr, bytes.length);
  }
}
