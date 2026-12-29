import { type EmbeddedBinaryResponse } from "./embedded.js";
export declare function workerCloseOutcome<T extends EmbeddedBinaryResponse | Error>(result: T, expected?: number, closed?: number): T;
export declare function withReplyFailure(response: EmbeddedBinaryResponse, version: number, cleanup: unknown): unknown;
export declare function consumeClose(handle: number, response: EmbeddedBinaryResponse, version: number, release: () => void): void;
export declare function observeClose(handle: number, pending: EmbeddedBinaryResponse | Promise<EmbeddedBinaryResponse>, retire: (handle: number) => void | Promise<void>, boundary?: "forward" | "final"): Promise<EmbeddedBinaryResponse>;
//# sourceMappingURL=close-consumption.d.ts.map