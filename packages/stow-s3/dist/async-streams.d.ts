import { type EmbeddedObject, type EmbeddedPutOptions } from "./embedded.js";
import type { WorkerCallOptions } from "./worker-host.js";
export declare const EMBEDDED_STREAM_CHUNK_BYTES: number;
export interface EmbeddedStreamPutOptions extends EmbeddedPutOptions {
    size: number;
    signal?: AbortSignal;
}
export interface EmbeddedObjectStream {
    object: EmbeddedObject;
    chunks: AsyncIterable<Uint8Array>;
    close(): Promise<void>;
}
export interface AsyncOperationInvoker {
    <T>(request: Record<string, unknown>, data?: Uint8Array, options?: WorkerCallOptions): Promise<T>;
}
export declare class EmbeddedStreamOperations {
    private readonly invoke;
    private readonly handle;
    private readonly cancellableAcquisitions;
    private releases;
    private recovering;
    constructor(invoke: AsyncOperationInvoker, handle: number, cancellableAcquisitions?: boolean);
    retire(): void;
    private recover;
    private acquire;
    put(bucket: string, key: string, source: Uint8Array | AsyncIterable<Uint8Array>, options: EmbeddedStreamPutOptions): Promise<EmbeddedObject>;
    openRead(bucket: string, key: string, options?: {
        signal?: AbortSignal;
    }): Promise<EmbeddedObjectStream>;
    private abortWriter;
    private cleanup;
}
//# sourceMappingURL=async-streams.d.ts.map