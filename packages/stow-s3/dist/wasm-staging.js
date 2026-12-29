import { decodeRequest, isObject } from "./wasm-wire.js";
// A handle can stage at most one logical store's worth of replacements.
// Only async dispatch grants writers, and that lane is serialized through
// receipt processing. Nested synchronous calls may reset or close the handle.
export class WasmStaging {
    limit;
    generation = 0;
    writers = new Map();
    legacy;
    static writing(op) {
        return op === "writeObjectChunk" || op === "commitObjectWrite" || op === "abortObjectWrite";
    }
    constructor(openReceipt, hosted = false, reportsWriters = false) {
        if (!reportsWriters)
            this.legacy = new LegacyWriterReceipts(hosted, this.writers);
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
        const writing = WasmStaging.writing(op);
        this.legacy?.begin(writing ? request.token : undefined);
        if (!writing && op !== "openObjectWrite" && op !== "reset")
            return;
        if (op === "openObjectWrite" && asyncMode && typeof size === "number" && !this.accepts(size))
            return false;
        const generation = this.generation;
        return (metadata, receipt) => {
            if (generation !== this.generation)
                return;
            if (!this.legacy && writing) {
                // 2 = retired; 3 = short memory commit, held until explicit abort.
                if (typeof request.token === "string" && receipt === 2n)
                    this.writers.delete(request.token);
                return;
            }
            this.settle(request, metadata);
        };
    }
    observeHostCall(metadata) { this.legacy?.observeHostCall(metadata); }
    settle({ op, size, token }, metadata) {
        const reply = decodeRequest(metadata);
        if (reply?.ok !== true) {
            if (typeof token === "string")
                this.legacy?.failed(op, token, reply);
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
// Compatibility with pre-receipt modules only. Host stage bytes remain
// independently charged until confirmed cleanup, including lost replies.
class LegacyWriterReceipts {
    hosted;
    writers;
    currentWriter;
    constructor(hosted, writers) {
        this.hosted = hosted;
        this.writers = writers;
    }
    begin(token) {
        this.currentWriter = this.hosted && typeof token === "string" ? token : undefined;
    }
    observeHostCall(metadata) {
        if (this.currentWriter !== undefined && decodeRequest(metadata)?.op === "abortPut") {
            this.writers.delete(this.currentWriter);
        }
    }
    failed(op, token, reply) {
        if (this.hosted || (reply?.version !== 1 && reply?.version !== 2) || reply.ok !== false || !isObject(reply.error))
            return;
        const { code, message } = reply.error;
        if (op === "writeObjectChunk" && code === "runtime_error" && message === "stream chunk exceeds bound or declared size")
            this.writers.delete(token);
        if (op === "commitObjectWrite" && (code === "quota_exceeded" || code === "precondition_failed" || code === "bucket_not_found"))
            this.writers.delete(token);
    }
}
//# sourceMappingURL=wasm-staging.js.map