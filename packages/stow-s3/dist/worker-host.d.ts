import { type EmbeddedBinaryResponse } from "./embedded.js";
import { type WorkerEndpoint } from "./worker-protocol.js";
export interface WorkerCallOptions {
    signal?: AbortSignal;
    /** Detach the entire input ArrayBuffer. Defaults to copying; views must span it. */
    transfer?: boolean;
}
export interface WorkerHostOptions {
    maxInFlight?: number;
    maxInFlightBytes?: number;
    maxResponseBytes?: number;
}
export interface AsyncEmbeddedHost {
    /** The transport rolls back acquisitions cancelled before receipt. */
    readonly cancellableAcquisitions?: boolean;
    callBinary(metadata: string, data?: Uint8Array, options?: WorkerCallOptions): Promise<EmbeddedBinaryResponse>;
}
/** Bounds admitted calls instead of retaining an unbounded queue of copied payloads. */
export declare class WorkerEmbeddedHost implements AsyncEmbeddedHost {
    private readonly endpoint;
    readonly cancellableAcquisitions = true;
    private readonly pending;
    private nextId;
    private closed;
    private readonly maxInFlight;
    private readonly maxInFlightBytes;
    private readonly maxResponseBytes;
    constructor(endpoint: WorkerEndpoint, options?: WorkerHostOptions);
    callBinary(metadata: string, data?: Uint8Array, options?: WorkerCallOptions): Promise<EmbeddedBinaryResponse>;
    private full;
    close(): void;
    private readonly receive;
    private settle;
    private accept;
    private cancel;
    private release;
    private dispatchControl;
}
//# sourceMappingURL=worker-host.d.ts.map