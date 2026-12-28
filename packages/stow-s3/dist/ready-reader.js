import { createReadyFramer } from "./ready-framing.js";
import { parseReadyMessage, READY_PROTOCOL_VERSION, StowProtocolError } from "./ready.js";
import { DEFAULT_REGION } from "./instance.js";
const READY_RE = /^STOW_READY endpoint=(\S+) access_key=(\S+) secret_key=(\S+) mode=(\S+)/;
/**
 * Parse the pre-protocol single-line readiness announcement.
 *
 * Still read, because a server that ignores --ready-fd and writes the legacy
 * line to stdout is a server a client can still talk to. Its capabilities are
 * genuinely unknown in that case and are reported as unknown rather than
 * invented.
 */
export function parseReadyLine(line) {
    const match = line.trim().match(READY_RE);
    if (!match) {
        return null;
    }
    const [, endpoint, accessKeyId, secretAccessKey, mode] = match;
    if (!endpoint || !accessKeyId || !secretAccessKey || !mode) {
        return null;
    }
    return {
        endpoint,
        accessKeyId,
        secretAccessKey,
        mode: mode === "run-through" ? "run-through" : "local",
    };
}
/**
 * Reading the server's readiness message.
 *
 * Separate from spawning the server so each file has one job: this one
 * implements the wire contract, and start.ts implements the process lifecycle.
 */
const MAX_DIAGNOSTIC_BYTES = 64 * 1024;
// How long to let a child report its own exit after the readiness pipe closes.
// The pipe closing is a consequence of the exit, not an independent fault, and
// the exit message names the cause.
const READY_END_GRACE_MS = 50;
// Descriptor the server writes the versioned readiness object to. Index 3 is the
// first entry after stdin, stdout, and stderr.
export const READY_FD = 3;
// A pipe error can arrive after the readiness result, including during shutdown.
// Keep the error guard independent of the reader's buffers and child reference.
function guardUntilClosed(pipe) {
    // destroy(error) can set closed before Node delivers the queued error.
    const ignore = () => { };
    pipe.on("error", ignore);
    pipe.once("close", () => pipe.off("error", ignore));
}
function toReadyLine(message) {
    return {
        endpoint: message.endpoint,
        accessKeyId: message.accessKeyId,
        secretAccessKey: message.secretAccessKey,
        mode: message.mode,
    };
}
/**
 * A best-effort message for a server that only printed the legacy line. Limits
 * are reported as 0, the protocol's "no limit reported" value, so a caller can
 * tell the difference between "unlimited" and "we do not know".
 */
function legacyMessage(line) {
    return {
        protocolVersion: READY_PROTOCOL_VERSION,
        binaryVersion: "unknown",
        endpoint: line.endpoint,
        region: DEFAULT_REGION,
        accessKeyId: line.accessKeyId,
        secretAccessKey: line.secretAccessKey,
        mode: line.mode,
        backend: "unknown",
        capabilities: {
            persistent: false,
            multipart: false,
            upstream: false,
            conditionalWrites: false,
            presignedUrls: false,
            maxBytes: 0,
            maxObjects: 0,
            maxRequestBytes: 0,
        },
    };
}
export async function waitForReady(child, timeoutMs = 10_000, signal) {
    const descriptor = child.stdio[READY_FD];
    const readyStream = descriptor && typeof descriptor.on === "function"
        ? descriptor
        : undefined;
    return new Promise((resolve, reject) => {
        let stdoutBuffer = "";
        let stderrBuffer = "";
        const frameReady = createReadyFramer();
        let settled = false;
        const timer = setTimeout(() => {
            if (settled) {
                return;
            }
            settled = true;
            cleanup();
            reject(new Error(`Timed out waiting for STOW_READY line.\nstdout:\n${stdoutBuffer}\nstderr:\n${stderrBuffer}`));
        }, timeoutMs);
        const onError = (error) => {
            if (settled)
                return;
            settled = true;
            cleanup();
            reject(error);
        };
        const onAbort = () => {
            if (settled) {
                cleanup();
                return;
            }
            settled = true;
            cleanup();
            reject(new StowProtocolError("cancelled", "cancelled while waiting for the server to become ready"));
        };
        const onExit = (code, signal) => {
            if (settled) {
                cleanup();
                return;
            }
            settled = true;
            cleanup();
            reject(new Error(`stow exited before STOW_READY (code=${code ?? "null"}, signal=${signal ?? "null"}).\nstdout:\n${stdoutBuffer}\nstderr:\n${stderrBuffer}`));
        };
        const fail = (error) => {
            if (settled) {
                return;
            }
            settled = true;
            cleanup();
            reject(error);
        };
        const onReadyData = (chunk) => {
            if (settled)
                return;
            let message;
            try {
                const record = frameReady(chunk);
                if (record === undefined)
                    return;
                message = parseReadyMessage(record);
            }
            catch (error) {
                // Stream callback exceptions must reject the pending startup.
                fail(error instanceof Error ? error : new Error(String(error)));
                return;
            }
            settled = true;
            cleanup();
            resolve({ line: toReadyLine(message), message });
        };
        // A readiness pipe that closes before a record arrives is a failure, not a
        // condition to wait out the full timeout for.
        //
        // The descriptor closes as a consequence of the child exiting, so 'end'
        // usually arrives first and would otherwise replace the far more useful
        // exit diagnosis with a pipe one. Wait briefly for the child to report its
        // own exit before concluding the descriptor failed by itself. The grace is
        // short: it only has to span the gap between the pipe closing and the exit
        // event, not a real timeout.
        let endGraceTimer;
        const onReadyEnd = () => {
            endGraceTimer = setTimeout(() => {
                fail(new Error(`readiness descriptor closed before a complete STOW_READY record arrived.\nstdout:\n${stdoutBuffer}\nstderr:\n${stderrBuffer}`));
            }, READY_END_GRACE_MS);
        };
        const onReadyError = (error) => {
            fail(new Error(`readiness descriptor failed: ${error.message}\nstdout:\n${stdoutBuffer}\nstderr:\n${stderrBuffer}`));
        };
        const onStdout = (chunk) => {
            if (settled) {
                return;
            }
            stdoutBuffer = (stdoutBuffer + chunk.toString("utf8")).slice(-MAX_DIAGNOSTIC_BYTES);
            // Fallback for a server that ignores --ready-fd and writes the legacy
            // line instead. Capabilities are unknown in that case and reported as
            // such rather than invented.
            for (const line of stdoutBuffer.split(/\r?\n/)) {
                const legacy = parseReadyLine(line);
                if (!legacy) {
                    continue;
                }
                if (settled) {
                    return;
                }
                settled = true;
                cleanup();
                resolve({ line: legacy, message: legacyMessage(legacy) });
                return;
            }
        };
        const onStderr = (chunk) => {
            if (settled) {
                return;
            }
            stderrBuffer = (stderrBuffer + chunk.toString("utf8")).slice(-MAX_DIAGNOSTIC_BYTES);
        };
        const cleanup = () => {
            clearTimeout(timer);
            if (endGraceTimer !== undefined) {
                clearTimeout(endGraceTimer);
            }
            signal?.removeEventListener("abort", onAbort);
            // Removing data listeners leaves the pipes flowing without retaining the reader.
            child.stdout?.off("data", onStdout);
            child.stderr?.off("data", onStderr);
            readyStream?.off("data", onReadyData);
            readyStream?.off("end", onReadyEnd);
            readyStream?.off("error", onReadyError);
            // A failed spawn has no PID; Node still emits its error on the next tick.
            if (child.pid !== undefined)
                child.off("error", onError);
            child.off("exit", onExit);
        };
        child.stdout?.on("data", onStdout);
        child.stderr?.on("data", onStderr);
        if (readyStream)
            guardUntilClosed(readyStream);
        readyStream?.on("data", onReadyData);
        readyStream?.on("end", onReadyEnd);
        readyStream?.on("error", onReadyError);
        child.once("error", onError);
        child.on("exit", onExit);
        signal?.addEventListener("abort", onAbort, { once: true });
        if (signal?.aborted)
            onAbort();
    });
}
//# sourceMappingURL=ready-reader.js.map