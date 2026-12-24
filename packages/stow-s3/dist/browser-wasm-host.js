import { instantiateBloodWasm, wasmHostFacade } from "./wasm-runtime.js";
import { WorkerEmbeddedHost } from "./worker-host.js";
/** Loads the Blood WASM runtime in the current realm; use within a custom worker to supply host storage. */
export async function loadBrowserWasmBridge(options = {}) {
    const response = await fetch(options.wasmUrl ?? new URL("./stow-runtime.wasm", import.meta.url));
    if (!response.ok)
        throw new Error(`WASM fetch failed with status ${response.status}`);
    const wasmBytes = await response.arrayBuffer();
    const bridge = await instantiateBloodWasm(wasmBytes);
    let closed = false;
    return {
        ...wasmHostFacade(bridge),
        exit: () => bridge.exit(),
        close: async () => {
            if (closed)
                return;
            closed = true;
            await bridge.close();
        },
    };
}
export class BrowserWorkerEmbeddedHost extends WorkerEmbeddedHost {
    worker;
    failure = () => this.close();
    constructor(worker, options = {}) {
        super(worker, options);
        this.worker = worker;
        worker.addEventListener("error", this.failure);
        worker.addEventListener("messageerror", this.failure);
    }
    close() {
        super.close();
        this.worker.removeEventListener("error", this.failure);
        this.worker.removeEventListener("messageerror", this.failure);
        this.worker.terminate();
    }
}
export function loadBrowserWasmHost(options = {}) {
    const worker = new Worker(options.workerUrl ?? new URL("./browser-wasm-worker.js", import.meta.url), { type: "module" });
    return new BrowserWorkerEmbeddedHost(worker, options);
}
export function loadBrowserPersistentWasmHost(options = {}) {
    return loadBrowserWasmHost({ ...options, workerUrl: options.workerUrl ?? new URL("./browser-content-worker.js", import.meta.url) });
}
//# sourceMappingURL=browser-wasm-host.js.map