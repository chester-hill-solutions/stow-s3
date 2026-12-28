import { EmbeddedStowError } from "./embedded.js";
// Preserve the exact two-argument convention of custom bridges.
const boundedReads = new WeakSet();
export function enableWorkerReads(call) {
    boundedReads.add(call);
}
// The server owns cancellation and the delivery limit. Only a read can see
// this option. A started mutation and its cleanup always run to completion.
export class WorkerRead {
    budget;
    controller = new AbortController();
    signal = this.controller.signal;
    constructor(budget) {
        this.budget = budget;
    }
    static forOperation(call, op, budget) {
        if (!boundedReads.has(call))
            return;
        switch (op) {
            case "getObject":
            case "getObjectRange":
            case "readForSave":
            case "openObjectRead":
            case "readObjectChunk":
                return new WorkerRead(budget);
        }
    }
    metadata(json) {
        this.signal.throwIfAborted();
        // Keep the original members, including duplicates, for Blood's decoder.
        return json.replace("{", `{"workerResponseBytes":${this.budget},`);
    }
    check(reply) {
        if (reply.data !== undefined)
            return;
        const error = decodeRequest(reply.metadata)?.error;
        if (isObject(error) && error.code === "payload_limit") {
            throw new EmbeddedStowError("payload_limit", "worker response exceeds payload limit");
        }
    }
}
export function mapError(code, message, version) {
    return JSON.stringify({ version, ok: false, error: { code, message } });
}
export function isObject(value) {
    return typeof value === "object" && value !== null;
}
// The final check runs against the host catalogue during a suspended publish.
// No runtime handle is borrowed by the synchronous predicate export.
export function hostPredicate(exports, invoke) {
    if (typeof exports.stow_check_conditions_v1 !== "function")
        return legacyConditions;
    return (metadata) => {
        const reply = invoke("stow_check_conditions_v1", [], metadata, undefined, false);
        if ("then" in reply)
            throw new Error("condition check must be synchronous");
        if (reply.cleanup)
            throw reply.cleanup;
        return reply.response.metadata;
    };
}
function stripQuotes(value) {
    return value.replace(/^"+|"+$/g, "");
}
function etagMatches(header, actual, weak) {
    for (let candidate of header.split(",")) {
        candidate = candidate.trim();
        if (candidate === "*")
            return true;
        let value = candidate;
        if (value.toLowerCase().startsWith("w/")) {
            if (!weak)
                continue;
            value = value.slice(2);
        }
        if (stripQuotes(value) === stripQuotes(actual))
            return true;
    }
    return false;
}
function legacyConditions(encoded) {
    let conditions;
    try {
        conditions = JSON.parse(encoded);
    }
    catch {
        return mapError("invalid_request", "conditions require JSON metadata", 2);
    }
    if (!isObject(conditions))
        return mapError("invalid_request", "conditions require JSON metadata", 2);
    const existing = isObject(conditions.existing) && typeof conditions.existing.etag === "string"
        ? conditions.existing.etag : undefined;
    const ifMatch = typeof conditions.ifMatch === "string" ? conditions.ifMatch : "";
    const ifNoneMatch = typeof conditions.ifNoneMatch === "string" ? conditions.ifNoneMatch : "";
    if (ifMatch && (existing === undefined || !etagMatches(ifMatch, existing, false))) {
        return mapError("precondition_failed", "precondition failed", 2);
    }
    if (ifNoneMatch && existing !== undefined && etagMatches(ifNoneMatch, existing, true)) {
        return mapError("precondition_failed", "precondition failed", 2);
    }
    return JSON.stringify({ version: 2, ok: true });
}
export function decodeRequest(metadata) {
    try {
        const parsed = JSON.parse(metadata);
        return isObject(parsed) ? parsed : undefined;
    }
    catch {
        return undefined;
    }
}
//# sourceMappingURL=wasm-wire.js.map