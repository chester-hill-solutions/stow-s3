import { type EmbeddedBinaryResponse, type EmbeddedHost } from "./embedded.js";
import type { HostObjectStoreBridge } from "./wasm-bridge.js";
export interface BloodWasmBridge {
    call(request: string): string;
    callBinary(metadata: string, data?: Uint8Array): EmbeddedBinaryResponse;
    callBinaryAsync(metadata: string, data?: Uint8Array): Promise<EmbeddedBinaryResponse>;
    openHost(metadata: string, store: HostObjectStoreBridge): Promise<EmbeddedBinaryResponse>;
    exit(): void;
    close(): Promise<void>;
}
export interface WasmHostFacade extends EmbeddedHost {
    callBinary(metadata: string, data?: Uint8Array): EmbeddedBinaryResponse;
    callBinaryAsync(metadata: string, data?: Uint8Array): Promise<EmbeddedBinaryResponse>;
    openHost(metadata: string, store: HostObjectStoreBridge): Promise<EmbeddedBinaryResponse>;
}
export declare function wasmHostFacade(bridge: BloodWasmBridge): WasmHostFacade;
/**
 * Instantiates the Blood WASM runtime with the JS imports it needs and returns
 * the bridge the Node and browser hosts share. Async host calls use JSPI when
 * the platform provides it; memory runtimes remain synchronous-dispatchable
 * without it.
 */
export declare function instantiateBloodWasm(source: BufferSource): Promise<BloodWasmBridge>;
//# sourceMappingURL=wasm-runtime.d.ts.map