import { decodeRequest, isObject } from "./wasm-wire.js";
// A handle can stage at most one logical store's worth of replacements.
// Only async dispatch grants writers, and that lane is serialized through
// receipt processing. Nested synchronous calls may reset or close the handle.
export class WasmStaging {
    hosted;
    limit;
    generation = 0;
    writers = new Map();
    currentWriter;
    constructor(openReceipt, hosted = false) {
        this.hosted = hosted;
        const result = decodeRequest(openReceipt)?.result;
        const capabilities = isObject(result) && result.capabilities;
        const limit = isObject(capabilities) && capabilities.maxBytes;
        this.limit = typeof limit === "number" && Number.isSafeInteger(limit) && limit > 0 ? limit : 64 * 1024 * 1024;
    }
    accepts(size) {
        if (!Number.isSafeInteger(size) || size < 0)
            return false;
        let remaining = this.limit;
        for (const bytes of this.writers.values())
            remaining -= bytes;
        return size <= remaining;
    }
    begin(request, asyncMode) {
        const { op, size } = request;
        const writing = op === "writeObjectChunk" || op === "commitObjectWrite" || op === "abortObjectWrite";
        if (this.hosted) {
            // Host dispatch is serialized. Only these operations can initiate
            // abortPut for a stream; acquisitions may retry earlier cleanup.
            this.currentWriter = writing && typeof request.token === "string" ? request.token : undefined;
        }
        if (!writing && op !== "openObjectWrite" && op !== "reset")
            return;
        if (op === "openObjectWrite" && asyncMode && typeof size === "number" && !this.accepts(size))
            return false;
        const generation = this.generation;
        return (metadata) => {
            if (generation === this.generation)
                this.settle(request, metadata);
        };
    }
    // reject_chunk and finish_write take the writer before calling abortPut.
    // The host owns its separate stage charge through retries and drain.
    observeHostCall(metadata) {
        if (this.currentWriter !== undefined && decodeRequest(metadata)?.op === "abortPut") {
            this.writers.delete(this.currentWriter);
        }
    }
    settle({ op, size, token }, metadata) {
        const reply = decodeRequest(metadata);
        if (reply?.ok !== true) {
            if (!this.hosted && typeof token === "string" && retiredInMemory(op, reply))
                this.writers.delete(token);
            return;
        }
        if (op === "reset") {
            this.generation++;
            this.writers.clear();
        }
        else if (op === "openObjectWrite") {
            const grant = reply.result;
            if (isObject(grant) && typeof grant.token === "string" && typeof size === "number")
                this.writers.set(grant.token, size);
        }
        else if (typeof token === "string" && (op === "commitObjectWrite" || op === "abortObjectWrite")) {
            this.writers.delete(token);
        }
    }
}
// A short commit still requires explicit abort. Unknown or pre-dispatch
// failures do not establish that the memory writer was taken.
function retiredInMemory(op, reply) {
    if ((reply?.version !== 1 && reply?.version !== 2) || reply.ok !== false || !isObject(reply.error))
        return false;
    const { code, message } = reply.error;
    if (op === "writeObjectChunk")
        return code === "runtime_error" && message === "stream chunk exceeds bound or declared size";
    return op === "commitObjectWrite" && (code === "quota_exceeded" || code === "precondition_failed" || code === "bucket_not_found");
}
//# sourceMappingURL=wasm-staging.js.map