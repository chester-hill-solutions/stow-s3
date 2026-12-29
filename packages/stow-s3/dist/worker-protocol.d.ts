import { EmbeddedStowError, type EmbeddedBinaryResponse } from "./embedded.js";
export declare class WorkerStreamReceipt {
    readonly signal: AbortSignal;
    constructor(signal: AbortSignal);
    settle?: (accepted: boolean) => void;
    handoff(): void;
}
export interface WorkerEndpoint {
    postMessage(message: unknown, transfer?: Transferable[]): void;
    addEventListener(type: "message", listener: (event: MessageEvent<unknown>) => void): void;
    removeEventListener(type: "message", listener: (event: MessageEvent<unknown>) => void): void;
}
export interface WorkerRequest {
    type: "stow-call";
    id: number;
    maxResponseBytes?: number;
    metadata: string;
    data?: Uint8Array;
}
export interface WorkerReply extends EmbeddedBinaryResponse {
    closedHandle?: number;
    requiresAck?: boolean;
    type: "stow-result";
    id: number;
}
export interface WorkerFailure {
    closedHandle?: number;
    type: "stow-error";
    id: number;
    message: string;
    code?: string;
}
export declare function isWorkerRequest(value: unknown): value is WorkerRequest;
export declare function isWorkerReply(value: unknown): value is WorkerReply | WorkerFailure;
export declare function isRecord(value: unknown): value is Record<string, unknown>;
export declare function workerTransferData(data: Uint8Array | undefined, mode: "copy" | "transfer" | "reply"): Uint8Array<ArrayBufferLike> | undefined;
export declare function workerLimit(value?: number): number;
export declare function workerPayloadBytes(metadata: string, data?: Uint8Array): number;
export declare function workerResultMetadata(metadata: string, data: Uint8Array | undefined, budget: number, closedHandle?: number): string | EmbeddedStowError;
export declare function workerAdmission(metadata: string, data?: Uint8Array): {
    bytes: number;
    control: boolean;
    closeHandle: number | undefined;
};
export declare function streamInverse(op: unknown): "closeObjectRead" | "abortObjectWrite" | undefined;
export declare function workerMetadata(metadata: string): Record<string, unknown>;
export declare function acquisitionCleanup(request: Record<string, unknown>, response: string): {
    op: string;
    handle: unknown;
    observationToken?: undefined;
    token?: undefined;
} | {
    op: string;
    handle: unknown;
    observationToken: unknown;
    token?: undefined;
} | {
    op: string;
    handle: unknown;
    token: unknown;
    observationToken?: undefined;
} | undefined;
//# sourceMappingURL=worker-protocol.d.ts.map