import { readFile } from "node:fs/promises";

import type { EmbeddedBinaryResponse, EmbeddedHost } from "./embedded.js";
import type { HostObjectStoreBridge } from "./wasm-bridge.js";
import { instantiateBloodWasm, wasmHostFacade, type BloodWasmBridge } from "./wasm-runtime.js";

export interface NodeWasmHost extends EmbeddedHost {
  callBinaryAsync(metadata: string, data?: Uint8Array): Promise<EmbeddedBinaryResponse>;
  openHost(metadata: string, store: HostObjectStoreBridge): Promise<EmbeddedBinaryResponse>;
  close(): Promise<void>;
}

/** Loads the packaged Blood WASM runtime for Node. */
export async function loadNodeWasmHost(): Promise<NodeWasmHost> {
  const wasmBytes = await readFile(new URL("./stow-runtime.wasm", import.meta.url));
  const bridge: BloodWasmBridge = await instantiateBloodWasm(wasmBytes);
  return {
    ...wasmHostFacade(bridge),
    close: () => bridge.close(),
  };
}
