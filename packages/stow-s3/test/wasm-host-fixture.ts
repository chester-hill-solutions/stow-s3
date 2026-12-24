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
