import type { CreateBucketCommand, S3Client } from "@aws-sdk/client-s3";
import { type ChildProcess } from "node:child_process";
import { type StowReady } from "./ready.js";
import type { StartOptions, StowInstance } from "./types.js";
export { parseReadyLine, type ReadyLine } from "./ready-reader.js";
/**
 * The Go collector target a session's own server runs with.
 *
 * A session is short-lived and one of many on the machine, so its peak memory is
 * what matters and its throughput rarely is. The Python client must use the same
 * value; check-version.mjs fails if the two drift.
 */
export declare const SESSION_GOGC = "50";
export declare function stopChild(child: ChildProcess, graceMs?: number, waitMs?: number): Promise<void>;
export declare function sendStartupBucket(client: S3Client, command: CreateBucketCommand, remainingStartupMs: () => number, message: string, signal?: AbortSignal): Promise<void>;
export declare function buildChildEnv(options: StartOptions): NodeJS.ProcessEnv;
export declare function startStow(options?: StartOptions): Promise<StowInstance>;
export interface StowStartup {
    /** Shared through confirmation so earlier listeners cannot suppress cancellation. */
    signal?: AbortSignal;
    remainingStartupMs(): number;
    instance: StowInstance;
    /**
     * The full readiness message. A session reports capabilities from this rather
     * than from its own assumptions, so the limit a caller is told about is the
     * limit the server is actually enforcing.
     */
    ready: StowReady;
}
export declare function startStowWithReady(options?: StartOptions, lifecycle?: {
    child?: ChildProcess;
}): Promise<StowStartup>;
export declare function assertRequestLimit(limit: number | undefined, label?: string): void;
//# sourceMappingURL=start.d.ts.map