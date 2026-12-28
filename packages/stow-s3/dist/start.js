import { spawn } from "node:child_process";
import { StowBinaryNotFoundError, resolveStowBinary, stowBinaryAvailable } from "./bin.js";
import { resetOwnedData } from "./ownership.js";
import { waitForReady, READY_FD } from "./ready-reader.js";
import { StowProtocolError } from "./ready.js";
import { cleanupFailure, createBucket, createStowInstance } from "./instance.js";
// The legacy readiness line lives with the rest of the protocol reader. It is
// re-exported here because it was part of this module's public surface before
// the reader was split out, and moving a symbol is not a reason to break an
// import path.
export { parseReadyLine } from "./ready-reader.js";
/**
 * The Go collector target a session's own server runs with.
 *
 * A session is short-lived and one of many on the machine, so its peak memory is
 * what matters and its throughput rarely is. The Python client must use the same
 * value; check-version.mjs fails if the two drift.
 */
export const SESSION_GOGC = "50";
const STARTUP_TIMEOUT_MS = 10_000;
const STOP_GRACE_PERIOD_MS = 5_000;
const STOP_WAIT_PERIOD_MS = 10_000;
export async function stopChild(child, graceMs = STOP_GRACE_PERIOD_MS, waitMs = STOP_WAIT_PERIOD_MS) {
    if (child.exitCode !== null ||
        child.signalCode !== null ||
        child.pid === undefined) {
        return;
    }
    await new Promise((resolve, reject) => {
        let settled = false;
        function finish(error) {
            if (settled) {
                return;
            }
            settled = true;
            clearTimeout(forceTimer);
            clearTimeout(deadlineTimer);
            child.off("exit", onExit);
            child.off("close", onClose);
            child.off("error", onError);
            if (error) {
                reject(error);
                return;
            }
            resolve();
        }
        function onExit() {
            finish();
        }
        function onClose() {
            finish();
        }
        function onError(error) {
            finish(error);
        }
        const forceTimer = setTimeout(() => {
            try {
                if (!child.kill("SIGKILL")) {
                    finish(new Error("stow child could not be force-stopped"));
                }
            }
            catch (error) {
                finish(error instanceof Error ? error : new Error(String(error)));
            }
        }, graceMs);
        const deadlineTimer = setTimeout(() => {
            try {
                child.kill("SIGKILL");
            }
            catch {
                // The timeout error below is the useful diagnostic for the caller.
            }
            finish(new Error("timed out waiting for stow child to exit"));
        }, waitMs);
        child.once("exit", onExit);
        child.once("close", onClose);
        child.once("error", onError);
        try {
            if (!child.kill("SIGTERM")) {
                finish(new Error("stow child could not be stopped"));
            }
        }
        catch (error) {
            finish(error instanceof Error ? error : new Error(String(error)));
        }
    });
}
function createStopProcess(child) {
    let stopPromise;
    return () => {
        stopPromise ??= stopChild(child);
        return stopPromise;
    };
}
// The SDK may ignore abort or even abort the caller synchronously inside send.
// Race the request itself so its owner can always destroy the client.
export async function sendStartupBucket(client, command, remainingStartupMs, message, signal) {
    checkCancellation(signal);
    const request = new AbortController();
    let timer;
    let onAbort;
    try {
        await new Promise((resolve, reject) => {
            onAbort = () => {
                reject(new StowProtocolError("cancelled", "cancelled during bucket setup"));
                request.abort(signal?.reason);
            };
            signal?.addEventListener("abort", onAbort, { once: true });
            client.send(command, { abortSignal: request.signal }).then(() => resolve(), reject);
            timer = setTimeout(() => {
                reject(new Error(message));
                request.abort();
            }, remainingStartupMs());
        });
    }
    finally {
        clearTimeout(timer);
        if (onAbort)
            signal?.removeEventListener("abort", onAbort);
    }
}
function buildServeArgs(options, dataDir, port, host) {
    const { cacheMaxBytes, cacheMaxObjects, cacheTtlSeconds } = options;
    assertUsableStartupLimits({ cacheMaxBytes, cacheMaxObjects, cacheTtlSeconds });
    const args = ["serve", "--port", String(port), "--data-dir", dataDir, "--host", host];
    if (options.baseHost) {
        args.push("--base-host", options.baseHost);
    }
    if (options.allowPublicAdmin) {
        args.push("--allow-public-admin");
    }
    if (options.backend) {
        args.push("--backend", options.backend);
    }
    if (options.mode) {
        args.push("--mode", options.mode);
    }
    if (options.region) {
        args.push("--region", options.region);
    }
    if (options.cacheDir) {
        args.push("--cache-dir", options.cacheDir);
    }
    if (cacheMaxBytes !== undefined) {
        args.push("--cache-max-bytes", String(cacheMaxBytes));
    }
    if (cacheMaxObjects !== undefined) {
        args.push("--cache-max-objects", String(cacheMaxObjects));
    }
    if (cacheTtlSeconds !== undefined) {
        args.push("--cache-ttl", `${cacheTtlSeconds}s`);
    }
    appendTransportLimits(args, options);
    if (options.allowLiveWrites) {
        args.push("--allow-live-writes");
    }
    if (options.maxBytes !== undefined) {
        args.push("--max-bytes", String(options.maxBytes));
    }
    if (options.maxObjects !== undefined) {
        args.push("--max-objects", String(options.maxObjects));
    }
    // Ask for the versioned readiness channel. The server then keeps credentials
    // off stdout and writes them to this descriptor instead.
    args.push("--ready-fd", String(READY_FD));
    if (options.parentPid) {
        // Opt-in parent-death watch. The server exits if this process disappears,
        // even if it is killed rather than closed cleanly.
        args.push("--parent-pid", String(options.parentPid));
    }
    return args;
}
export function buildChildEnv(options) {
    const childEnv = { ...process.env };
    if (options.isolatedEnvironment) {
        // A scoped session must not inherit cloud configuration from the parent
        // shell. STOW_*, S3_*, and AWS_* are stripped before any session-specific
        // values are set below, so a stray credential cannot turn a local session
        // into a run-through one.
        for (const key of Object.keys(childEnv)) {
            if (/^(STOW_|S3_|AWS_)/.test(key)) {
                delete childEnv[key];
            }
        }
        // A session is an ephemeral local test fixture that several may run at once,
        // so its peak memory matters more than its throughput. Measured on 4 MiB
        // puts, a session's peak RSS per MiB of payload falls from 4.19 to 3.27 at
        // GOGC=50, and to 2.96 at GOGC=20, at roughly 6% and 45% more put latency
        // respectively. 50 takes most of the memory for a fraction of the cost.
        //
        // A caller who set GOGC themselves keeps their value: an explicit choice in
        // the environment outranks a default. A long-lived server never reaches this
        // branch, so its collector is left alone.
        if (childEnv.GOGC === undefined) {
            childEnv.GOGC = SESSION_GOGC;
        }
    }
    if (options.accessKey) {
        childEnv.STOW_LOCAL_ACCESS_KEY_ID = options.accessKey;
    }
    if (options.secretKey) {
        childEnv.STOW_LOCAL_SECRET_ACCESS_KEY = options.secretKey;
    }
    if (options.adminToken !== undefined)
        childEnv.STOW_ADMIN_TOKEN = options.adminToken;
    return childEnv;
}
async function createStartupBuckets(instance, buckets, remainingStartupMs, signal) {
    for (const bucket of buckets) {
        await createBucket(instance.awsSdkV3Config(), bucket, (client, command) => sendStartupBucket(client, command, remainingStartupMs, `Timed out creating bucket ${bucket}`, signal));
    }
}
export async function startStow(options = {}) {
    return (await startStowWithReady(options)).instance;
}
// Both flags request recursive deletion. The marker records initialization
// only; unrelated files and data in active use can also be removed.
async function resetDataDirIfRequested(options, dataDir, signal) {
    if (options.resetOwnedData || options.cleanSlate) {
        checkCancellation(signal);
        await resetOwnedData(dataDir);
    }
}
function assertUsableStartupLimits(options) {
    if ((options.cacheMaxBytes ?? 0) < 0 ||
        (options.cacheMaxObjects ?? 0) < 0 ||
        (options.cacheTtlSeconds ?? 0) < 0) {
        throw new Error("cache limits must not be negative");
    }
}
// Resolving the binary is separated from spawning it so a missing binary fails
// with an actionable message instead of a bare ENOENT for the literal "stow".
function resolveStartableBinary() {
    const binary = resolveStowBinary();
    if (!stowBinaryAvailable()) {
        throw new StowBinaryNotFoundError(binary);
    }
    return binary;
}
function checkCancellation(signal) {
    if (signal?.aborted)
        throw new StowProtocolError("cancelled", "cancelled before the server was started");
}
export async function startStowWithReady(options = {}, lifecycle) {
    const source = options.signal;
    const signal = source && typeof AbortSignal.any === "function" ? AbortSignal.any([source]) : source;
    checkCancellation(signal);
    const dataDir = options.dataDir ?? ".stow";
    const port = options.port ?? 0;
    const host = options.host ?? "127.0.0.1";
    const args = buildServeArgs(options, dataDir, port, host);
    const env = buildChildEnv(options);
    const buckets = options.buckets?.slice() ?? [];
    const timeout = options.timeoutMs ?? STARTUP_TIMEOUT_MS;
    await resetDataDirIfRequested(options, dataDir, signal);
    checkCancellation(signal);
    const startupDeadline = Date.now() + timeout;
    const remainingStartupMs = () => Math.max(1, startupDeadline - Date.now());
    const binary = resolveStartableBinary();
    const child = spawn(binary, args, {
        // The fourth entry is the readiness descriptor the server writes to.
        stdio: ["ignore", "pipe", "pipe", "pipe"],
        env,
    });
    if (lifecycle)
        lifecycle.child = child;
    const stopProcess = createStopProcess(child);
    try {
        const ready = await waitForReady(child, remainingStartupMs(), signal);
        checkCancellation(signal);
        const instance = createStowInstance({
            endpoint: ready.line.endpoint,
            accessKeyId: ready.line.accessKeyId,
            secretAccessKey: ready.line.secretAccessKey,
            // The server reports its own region. Forcing a constant here discarded
            // the field the readiness protocol went to the trouble of sending, and
            // produced signatures for the wrong region against a non-default server.
            region: ready.message.region,
            mode: ready.line.mode,
            dataDir,
            stopProcess,
        });
        await createStartupBuckets(instance, buckets, remainingStartupMs, signal);
        checkCancellation(signal);
        return { instance, ready: ready.message, remainingStartupMs, signal };
    }
    catch (error) {
        try {
            await stopProcess();
        }
        catch (cleanup) {
            throw cleanupFailure(error, cleanup, "stow startup and shutdown both failed");
        }
        throw error;
    }
}
export function assertRequestLimit(limit, label = "maxRequestBytes") {
    if (limit !== undefined && (!Number.isSafeInteger(limit) || limit <= 0)) {
        throw new StowProtocolError("internal", `${label} must be a positive integer`);
    }
}
function appendTransportLimits(args, options) {
    const { maxRequestBytes, maxConcurrentRequests } = options;
    assertRequestLimit(maxRequestBytes);
    assertRequestLimit(maxConcurrentRequests, "maxConcurrentRequests");
    if (options.allowInsecureRemote)
        args.push("--allow-insecure-remote");
    if (options.allowInsecureUpstream)
        args.push("--allow-insecure-upstream");
    if (maxConcurrentRequests !== undefined)
        args.push("--max-concurrent-requests", String(maxConcurrentRequests));
    if (maxRequestBytes !== undefined)
        args.push("--max-request-bytes", String(maxRequestBytes));
}
//# sourceMappingURL=start.js.map