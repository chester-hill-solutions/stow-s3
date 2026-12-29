import type { EmbeddedBinaryResponse } from "./embedded.js";
export interface Invocation {
    value: unknown;
    response: EmbeddedBinaryResponse;
    cleanup?: Error;
}
export interface ResponseStack {
    active?: {
        response?: EmbeddedBinaryResponse;
    };
}
export interface Suspender {
    Suspending: new <T extends (...args: never[]) => unknown>(fn: T) => T;
    promising: <T extends (...args: never[]) => unknown>(fn: T) => T;
}
export declare function bindCalls(exports: WebAssembly.Exports, suspender: Suspender | undefined, stack: ResponseStack, write: (ptr: number, bytes: Uint8Array) => void): (name: string, prefix: Array<number | bigint>, metadata: string, data: Uint8Array | undefined, asyncMode: boolean) => Invocation | Promise<Invocation>;
//# sourceMappingURL=wasm-calls.d.ts.map