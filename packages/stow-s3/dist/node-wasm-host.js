import { readFile } from "node:fs/promises";
import { instantiateBloodWasm, wasmHostFacade } from "./wasm-runtime.js";
/** Loads the packaged Blood WASM runtime for Node. */
export async function loadNodeWasmHost() {
    const wasmBytes = await readFile(new URL("./stow-runtime.wasm", import.meta.url));
    const bridge = await instantiateBloodWasm(wasmBytes);
    return {
        ...wasmHostFacade(bridge),
        close: () => bridge.close(),
    };
}
//# sourceMappingURL=node-wasm-host.js.map