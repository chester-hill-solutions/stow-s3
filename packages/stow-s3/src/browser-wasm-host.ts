import type { AsyncWasmBridge } from "./wasm-bridge.js";
import { instantiateBloodWasm, wasmHostFacade, type BloodWasmBridge } from "./wasm-runtime.js";
import { WorkerEmbeddedHost, type WorkerHostOptions } from "./worker-host.js";

export interface BrowserWasmOptions {
  wasmUrl?: string | URL;
  /** Ignored compatibility option; Blood WASM needs no separate runtime JS asset. */
  runtimeUrl?: string | URL;
}

export interface BrowserWasmBridge extends AsyncWasmBridge {
  call(request: string): string;
  close(): Promise<void>;
}

/** Loads the Blood WASM runtime in the current realm; use within a custom worker to supply host storage. */
export async function loadBrowserWasmBridge(options: BrowserWasmOptions = {}): Promise<BrowserWasmBridge> {
  const response = await fetch(options.wasmUrl ?? new URL("./stow-runtime.wasm", import.meta.url));
  if (!response.ok) throw new Error(`WASM fetch failed with status ${response.status}`);
  const wasmBytes = await response.arrayBuffer();
  const bridge: BloodWasmBridge = await instantiateBloodWasm(wasmBytes);
  let closed = false;
  return {
    ...wasmHostFacade(bridge),
    exit: () => bridge.exit(),
    close: async () => {
      if (closed) return;
      closed = true;
      await bridge.close();
    },
  };
}

export interface BrowserWorkerHostOptions extends WorkerHostOptions {
  /** Custom module worker entry may instantiate its own persistence adapter. */
  workerUrl?: string | URL;
}

export class BrowserWorkerEmbeddedHost extends WorkerEmbeddedHost {
  private readonly failure = () => this.close();

  constructor(private readonly worker: Worker, options: WorkerHostOptions = {}) {
    super(worker, options);
    worker.addEventListener("error", this.failure);
    worker.addEventListener("messageerror", this.failure);
  }

  override close(): void {
    super.close();
    this.worker.removeEventListener("error", this.failure);
    this.worker.removeEventListener("messageerror", this.failure);
    this.worker.terminate();
  }
}

export function loadBrowserWasmHost(options: BrowserWorkerHostOptions = {}): BrowserWorkerEmbeddedHost {
  const worker = new Worker(options.workerUrl ?? new URL("./browser-wasm-worker.js", import.meta.url), { type: "module" });
  return new BrowserWorkerEmbeddedHost(worker, options);
}

export function loadBrowserPersistentWasmHost(options: BrowserWorkerHostOptions = {}): BrowserWorkerEmbeddedHost {
  return loadBrowserWasmHost({ ...options, workerUrl: options.workerUrl ?? new URL("./browser-content-worker.js", import.meta.url) });
}
