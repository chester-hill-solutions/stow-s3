import type { EmbeddedBinaryResponse, EmbeddedHost } from "./embedded.js";
export interface HostWriter {
    /** Dedicated endpoint when the caller also uses the original store directly. */
    session?: HostObjectStoreBridge;
    /** Discard the pinned catalogue. The runtime supplies its granted staging limit in bytes. */
    opened?(maxBytes?: number): void;
    /** Release remaining runtime stages and pins without closing the caller's store. */
    drain?(): Promise<void>;
    release(): void;
}
export interface HostObjectStoreBridge {
    /** Acquire exclusive backing-store ownership and pin one validated catalogue until opened. */
    acquireWriter?(): Promise<HostWriter>;
    call(metadata: string, data: Uint8Array): Promise<EmbeddedBinaryResponse>;
    checkConditions?: (metadata: string) => string;
}
export interface AsyncWasmBridge extends EmbeddedHost {
    callBinaryAsync(metadata: string, data?: Uint8Array): Promise<EmbeddedBinaryResponse>;
    openHost(metadata: string, store: HostObjectStoreBridge): Promise<EmbeddedBinaryResponse>;
    exit(): void;
}
//# sourceMappingURL=wasm-bridge.d.ts.map