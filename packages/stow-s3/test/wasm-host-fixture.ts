import { ContentStore } from "../src/content-store.js";
import { ContentObjectHost } from "../src/content-object-host.js";
import type { MemoryContentAdapter } from "./content-fixtures.js";
import { AsyncEmbeddedStow } from "../dist/async-embedded.js";
import type { WorkerEndpoint } from "../dist/worker-protocol.js";
import { WorkerEmbeddedHost, type WorkerHostOptions } from "../dist/worker-host.js";
import { serveEmbeddedWorker } from "../dist/worker-server.js";
import { decodeEmbeddedResponse, type EmbeddedCapabilities, EmbeddedStowError, type EmbeddedBinaryResponse } from "../dist/embedded.js";
import { before, after } from "node:test";
import { loadNodeWasmHost, type NodeWasmHost } from "../dist/node-wasm-host.js";

export function sharedWasmHost(): () => NodeWasmHost {
  let host: NodeWasmHost;
  before(async () => { host = await loadNodeWasmHost(); });
  after(async () => { await host.close(); });
  return () => host;
}

export const hasWasmJspi = typeof Reflect.get(WebAssembly, "Suspending") === "function";
export const jspiSkip = hasWasmJspi ? false : "host-backed runtime requires WebAssembly JSPI (Node 24+)";

export function response(result: unknown, data?: Uint8Array): EmbeddedBinaryResponse {
  return { metadata: JSON.stringify({ version: 2, ok: true, result }), data };
}

export function hasCode(code: string): (error: unknown) => boolean {
  return (error) => error instanceof EmbeddedStowError && error.code === code;
}

export async function openHostStreams(adapter: MemoryContentAdapter, maxStreams = 64) {
  const wasm = await loadNodeWasmHost();
  await adapter.open("stream-test");
  const content = new ContentStore(adapter, { cacheBytes: 262_144, chunkBytes: 262_144 });
  const storage = new ContentObjectHost(content, { maxStreams });
  const receipt = await wasm.openHost(JSON.stringify({ version: 2, op: "open", options: { maxBytes: 10_000_000, maxObjects: 5 } }), storage);
  const opened = decodeEmbeddedResponse<{ handle: number; capabilities: EmbeddedCapabilities }>(JSON.parse(receipt.metadata), 2);
  const runtime = AsyncEmbeddedStow.attach({ callBinary: (request, data) => wasm.callBinaryAsync(request, data) }, opened.handle, opened.capabilities);
  return { wasm, content, runtime };
}

export function workerConnection(wasm: NodeWasmHost, options?: WorkerHostOptions) {
  const { port1, port2 } = new MessageChannel();
  const stop = serveEmbeddedWorker(port2, Promise.resolve({
    callBinary: wasm.callBinaryAsync,
  }));
  const host = new WorkerEmbeddedHost(port1, options);
  return {
    host,
    close() {
      host.close();
      stop();
      port1.close();
      port2.close();
    },
  };
}

class Endpoint implements WorkerEndpoint {
  readonly listeners = new Set<(event: MessageEvent<unknown>) => void>();
  peer?: Endpoint;

  postMessage(message: unknown, transfer: Transferable[] = []): void {
    const data: unknown = structuredClone(message, { transfer });
    queueMicrotask(() => {
      const event = new MessageEvent<unknown>("message", { data });
      for (const listener of this.peer?.listeners ?? []) listener(event);
    });
  }

  addEventListener(_type: "message", listener: (event: MessageEvent<unknown>) => void): void { this.listeners.add(listener); }
  removeEventListener(_type: "message", listener: (event: MessageEvent<unknown>) => void): void { this.listeners.delete(listener); }
}

export function pair(): [Endpoint, Endpoint] {
  const client = new Endpoint();
  const server = new Endpoint();
  client.peer = server;
  server.peer = client;
  return [client, server];
}

export async function checkReaderSlots(runtime: AsyncEmbeddedStow, key: string) {
  const readers = [];
  const { signal } = new AbortController();
  for (let i = 0; i < 16; i++) readers.push(await runtime.getObjectStream("assets", key, { signal }));
  await Promise.all(readers.flatMap((reader) => [reader.close(), reader.close()]));
}
