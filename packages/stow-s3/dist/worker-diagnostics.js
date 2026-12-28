// Transport diagnostics have their own small UTF-8 allowance even when the
// requested binary result limit is too small for an error envelope.
const encoder = new TextEncoder();
const decoder = new TextDecoder("utf-8", { ignoreBOM: true });
const scratch = new Uint8Array(4096);
const codeBytes = 128;
function field(error, key) {
    if (typeof error === "string" && key === "message")
        return error;
    try {
        return typeof error === "object" && error !== null ? Reflect.get(error, key) : undefined;
    }
    catch {
        return undefined;
    }
}
export function diagnosticMessage(error, fallback) {
    const text = field(error, "message");
    if (typeof text !== "string" || !text)
        return fallback;
    const { written } = encoder.encodeInto(text.slice(0, scratch.length + 1), scratch);
    return decoder.decode(scratch.subarray(0, written));
}
export function workerDiagnostic(error, fallback = "worker_error") {
    const raw = field(error, "code");
    // Never truncate a code into a different protocol action. Avoid coercing
    // adapter objects or retaining slices of arbitrarily large diagnostics.
    const length = typeof raw === "string" && raw.length <= codeBytes ? encoder.encodeInto(raw, scratch).written : 0;
    const code = length && length <= codeBytes ? decoder.decode(scratch.subarray(0, length)) : fallback;
    return { code, message: diagnosticMessage(error, "worker call failed") };
}
//# sourceMappingURL=worker-diagnostics.js.map