import type { bindCalls } from "./wasm-calls.js";
import { type EmbeddedBinaryResponse } from "./embedded.js";
export declare function enableWorkerReads(call: object): void;
export declare class WorkerRead {
    readonly budget: number;
    readonly controller: AbortController;
    readonly signal: AbortSignal;
    constructor(budget: number);
    static forOperation(call: object, op: unknown, budget: number): WorkerRead | undefined;
    metadata(json: string): string;
    check(reply: EmbeddedBinaryResponse): void;
}
export declare function mapError(code: string, message: string, version: number): string;
export declare function isObject(value: unknown): value is Record<string, unknown>;
export declare function hostPredicate(exports: WebAssembly.Exports, invoke: ReturnType<typeof bindCalls>): typeof legacyConditions;
declare function legacyConditions(encoded: string): string;
export declare function decodeRequest(metadata: string): Record<string, unknown> | undefined;
export {};
//# sourceMappingURL=wasm-wire.d.ts.map