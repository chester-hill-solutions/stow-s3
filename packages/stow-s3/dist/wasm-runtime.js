import { diagnosticMessage, workerDiagnostic } from "./worker-diagnostics.js";
import { PendingBudget } from "./pending-budget.js";
import { workerAdmission } from "./worker-protocol.js";
import { WasmStaging } from "./wasm-staging.js";
import { byteView } from "./byte-view.js";
import { withCleanup } from "./runtime-failure.js";
import { bindCalls } from "./wasm-calls.js";
import { WorkerRead, enableWorkerReads, hostPredicate, decodeRequest, isObject, mapError } from "./wasm-wire.js";
import { consumeClose, withReplyFailure } from "./close-consumption.js";
import { decodeEmbeddedResponse } from "./embedded.js";
export function wasmHostFacade(bridge) {
    return {
        call: (request) => bridge.call(request),
        callBinary: (metadata, data = new Uint8Array()) => bridge.callBinary(metadata, data),
        callBinaryAsync: bridge.callBinaryAsync,
        openHost: (metadata, store) => bridge.openHost(metadata, store),
    };
}
function reportsClosed(value) { return value === 1n || value === 1; }
function nativeBox(value) {
    return typeof value === "bigint" ? value : BigInt(Number(value));
}
const encoder = new TextEncoder();
const decoder = new TextDecoder();
function suspender() {
    const Suspending = Reflect.get(WebAssembly, "Suspending");
    const promising = Reflect.get(WebAssembly, "promising");
    if (typeof Suspending !== "function" || typeof promising !== "function")
        return undefined;
    return {
        Suspending: Suspending,
        promising: promising,
    };
}
function hostResponse(input) {
    if (isObject(input)) {
        const { metadata, data } = input;
        if (typeof metadata === "string" && (data === undefined || data instanceof Uint8Array)) {
            return { metadata: encoder.encode(metadata), data: data === undefined ? undefined : byteView(data) };
        }
    }
    throw new Error("host store returned an invalid response");
}
function validWriterSession(writer, endpoint) {
    return typeof endpoint?.call === "function" &&
        (writer.opened === undefined || typeof writer.opened === "function") &&
        (writer.drain === undefined || typeof writer.drain === "function");
}
async function acquireHostWriter(metadata, store) {
    const record = decodeRequest(metadata);
    if (record === undefined)
        return mapError("invalid_request", "invalid JSON request", 2);
    if (record.version !== 2)
        return mapError("unsupported_protocol", "host open requires binary protocol v2", 2);
    if (record.op !== "open")
        return mapError("invalid_request", "expected host open request", 2);
    if (typeof store.acquireWriter !== "function")
        return mapError("persistence_unsupported", "host cannot exclude concurrent writers", 2);
    try {
        const writer = await store.acquireWriter();
        if (!writer || typeof writer.release !== "function")
            return mapError("persistence_unsupported", "host did not grant writer ownership", 2);
        return writer;
    }
    catch (error) {
        const { code, message } = workerDiagnostic(error, "persistence_error");
        return mapError(code, message, 2);
    }
}
function createImports(state) {
    const randomBytes = new Uint8Array(256);
    const copy = (ptr, len, bytes) => {
        if (!bytes?.byteLength)
            return 0n;
        const span = bytes.byteLength <= len ? bytes : bytes.subarray(0, len);
        state.writeSlice(ptr, span);
        return BigInt(span.byteLength);
    };
    const hostCall = async (hostId, metaPtr, metaLen, dataPtr, dataLen) => {
        const entry = state.handles.get(Number(hostId));
        const host = entry?.host;
        const metadata = state.readText(metaPtr, metaLen);
        const data = state.readSlice(dataPtr, dataLen);
        entry?.staging?.observeHostCall(metadata);
        let receipt;
        try {
            let response;
            if (host === undefined)
                throw new Error("host store is not open");
            // Bridge shutdown releases runtime streams and leases. Only an explicit
            // handle close forwards close to the caller's store.
            if (host.disposing && decodeRequest(metadata)?.op === "close") {
                response = { metadata: '{"version":2,"ok":true,"result":null}' };
            }
            else {
                // Always take delivery of pin grants and release acknowledgements.
                const checkWindow = () => {
                    if (host.read?.signal.aborted && decodeRequest(metadata)?.op === "readObject")
                        host.read.signal.throwIfAborted();
                };
                checkWindow();
                response = await host.store.call(metadata, data);
                checkWindow();
            }
            receipt = hostResponse(response);
        }
        catch (error) {
            receipt = { metadata: encoder.encode(mapError("runtime_error", diagnosticMessage(error, "host call failed"), 2)) };
        }
        const token = state.hostResponseCounter.value;
        state.hostResponseCounter.value += 1n;
        state.hostResponses.set(token, receipt);
        return token;
    };
    return {
        env: {
            stow_wall_ns: () => BigInt(Date.now()) * 1000000n,
            stow_mono_ns: () => BigInt(Math.floor(performance.now() * 1_000_000)),
            stow_random: (ptr, len) => {
                if (len > randomBytes.byteLength)
                    throw new Error("runtime random request exceeds bound");
                globalThis.crypto.getRandomValues(randomBytes.subarray(0, len));
                state.writeSlice(ptr, randomBytes.subarray(0, len));
                return BigInt(len);
            },
            stow_deliver: (metaPtr, metaLen, dataPtr, dataLen, hasData) => {
                state.setDelivered({
                    metadata: state.readText(metaPtr, metaLen),
                    data: hasData !== 0 ? state.readSlice(dataPtr, dataLen) : undefined,
                });
            },
            stow_host_call: state.suspender === undefined
                ? () => { throw new Error("WebAssembly JSPI support is required for host-backed Stow operations"); }
                : new state.suspender.Suspending(hostCall),
            stow_host_meta_len: (token) => BigInt(state.hostResponses.get(token)?.metadata.byteLength ?? 0),
            stow_host_data_len: (token) => BigInt(state.hostResponses.get(token)?.data?.byteLength ?? 0),
            stow_host_copy_meta: (token, ptr, len) => copy(ptr, len, state.hostResponses.get(token)?.metadata),
            stow_host_copy_data: (token, ptr, len) => copy(ptr, len, state.hostResponses.get(token)?.data),
            stow_host_release: (token) => { state.hostResponses.delete(token); },
        },
    };
}
async function loadRuntime(source) {
    const WebAssemblySuspender = suspender();
    const runtime = {};
    // JSPI calls are queued, but a synchronous call can nest before a suspended
    // invocation resumes or between delivery and its promise continuation.
    const stack = {};
    const hostResponses = new Map();
    const hostResponseCounter = { value: 1n };
    const handles = new Map();
    const memoryView = () => {
        const instance = runtime.instance;
        if (instance === undefined)
            throw new Error("runtime is not initialized");
        const buffer = instance.exports.memory;
        if (!(buffer instanceof WebAssembly.Memory))
            throw new Error("runtime memory export is missing");
        return new Uint8Array(buffer.buffer);
    };
    const readSlice = (ptr, len) => memoryView().slice(ptr, ptr + len);
    const writeSlice = (ptr, bytes) => { memoryView().set(bytes, ptr); };
    const imports = createImports({
        handles,
        hostResponses,
        hostResponseCounter,
        suspender: WebAssemblySuspender,
        setDelivered: (response) => {
            if (!stack.active)
                throw new Error("runtime delivered outside a call");
            stack.active.response = response;
        },
        readSlice,
        readText: (ptr, len) => decoder.decode(memoryView().subarray(ptr, ptr + len)),
        writeSlice,
    });
    const result = await WebAssembly.instantiate(source, imports);
    runtime.instance = result.instance;
    const exports = result.instance.exports;
    const consumedVersion = exports.stow_close_consumed_version;
    const reportsConsumption = typeof consumedVersion === "function" && consumedVersion() === 1;
    const writerVersion = exports.stow_host_writer_version;
    const supportsHostWriter = reportsConsumption && typeof writerVersion === "function" && writerVersion() === 1;
    const callExport = bindCalls(exports, WebAssemblySuspender, stack, writeSlice);
    const reportsWriters = typeof exports.stow_dispatch_v1 === "function";
    const checkConditions = hostPredicate(exports, callExport);
    return { callExport, handles, hostResponses, reportsConsumption, supportsHostWriter, WebAssemblySuspender, reportsWriters, checkConditions };
}
class RuntimeQueue {
    handles;
    constructor(handles) {
        this.handles = handles;
    }
    closing;
    tail = Promise.resolve();
    pending = new PendingBudget();
    controls = new PendingBudget(32 * 4096, 32);
    enqueue(metadata, data, run) {
        if (this.closing)
            return Promise.resolve({ metadata: mapError("closed", "runtime is closed", 2) });
        const { bytes, control } = workerAdmission(metadata, data);
        const budget = control ? this.controls : this.pending;
        const idleLimit = bytes > 64 * 1024 * 1024 ? this.wholeObjectLimit(metadata, data, bytes) : undefined;
        if (!budget.reserve(bytes, 1, idleLimit))
            return Promise.resolve({ metadata: mapError("backpressure", "runtime queue limit reached", 2) });
        const next = this.tail.then(run).finally(() => budget.release(bytes));
        this.tail = next.then(() => undefined, () => undefined);
        return next;
    }
    // An otherwise empty queue may admit one whole object at its handle's
    // grant. Compare spans separately: the grant can be MAX_SAFE_INTEGER.
    wholeObjectLimit(metadata, data, bytes) {
        if (!data || bytes - data.byteLength > 1024 * 1024)
            return;
        const request = decodeRequest(metadata);
        if (request?.version !== 2 || typeof request.handle !== "number")
            return;
        if (request.op !== "putObject" && request.op !== "saveObject")
            return;
        const grant = this.handles.get(request.handle)?.staging?.limit;
        if (grant !== undefined && data.byteLength <= grant)
            return bytes;
    }
    close(dispose) {
        return this.closing ??= this.tail.then(dispose);
    }
}
/**
 * Instantiates the Blood WASM runtime with the JS imports it needs and returns
 * the bridge the Node and browser hosts share. Async host calls use JSPI when
 * the platform provides it; memory runtimes remain synchronous-dispatchable
 * without it.
 */
export async function instantiateBloodWasm(source) {
    const { callExport, handles, hostResponses, reportsConsumption, supportsHostWriter, WebAssemblySuspender, reportsWriters, checkConditions } = await loadRuntime(source);
    let nextHandle = 1;
    const queue = new RuntimeQueue(handles);
    function retire(handle, writer, cleanup) {
        handles.delete(handle);
        try {
            writer?.release();
        }
        catch (error) {
            throw withCleanup(error, cleanup);
        }
        if (cleanup)
            throw cleanup;
    }
    const openMemory = (metadata, data, mode) => {
        const handle = nextHandle++;
        const invoked = callExport("stow_open", [mode, BigInt(handle)], metadata, data, mode === 2);
        const done = ({ value, response, cleanup }) => {
            const box = nativeBox(value);
            if (box !== 0n)
                handles.set(handle, { box, staging: new WasmStaging(response.metadata, false, reportsWriters) });
            if (cleanup) {
                if (box === 0n)
                    throw withReplyFailure(response, mode === 0 ? 1 : 2, cleanup);
                const request = { version: 2, op: "close", handle };
                try {
                    const closed = dispatch(request, JSON.stringify(request), undefined, 1);
                    decodeEmbeddedResponse(decodeRequest(closed.metadata), 2);
                }
                catch (error) {
                    throw withCleanup(cleanup, error);
                }
                throw cleanup;
            }
            return mode === 0 ? response.metadata : response;
        };
        return "then" in invoked ? invoked.then(done) : done(invoked);
    };
    const dispatchName = (op) => reportsWriters && WasmStaging.writing(op) ? "stow_dispatch_v1" : "stow_dispatch";
    const dispatch = (record, metadata, data, mode) => {
        const handle = Number.isSafeInteger(record.handle) ? Number(record.handle) : 0;
        const entry = handles.get(handle);
        if (entry === undefined || entry.box === 0n) {
            const error = mapError("runtime_error", `runtime handle ${handle} is not open`, mode === 0 ? 1 : 2);
            return mode === 0 ? error : { metadata: error };
        }
        if (mode !== 2 && entry.host) {
            const error = mapError("runtime_error", "host-backed runtime requires asynchronous calls", mode === 0 ? 1 : 2);
            return mode === 0 ? error : { metadata: error };
        }
        const settle = entry.staging?.begin(record, mode === 2);
        if (settle === false) {
            return { metadata: mapError("quota_exceeded", "aggregate staged write limit reached", 2) };
        }
        // During JSPI settlement the native close may already have consumed its
        // box. Reserve this handle before entry, leaving unrelated calls available.
        const box = entry.box;
        const reserved = record.op === "close";
        if (reserved)
            entry.box = 0n;
        const failed = (error) => {
            if (reserved)
                entry.box = box;
            throw error;
        };
        const done = ({ value, response, cleanup }) => {
            settle?.(response.metadata, value);
            // Keep the first cleanup fault with its handle. Deliver accepted writes,
            // stream tokens and cursor progress intact, then report it on retirement.
            // Only memory handles can come from legacy binaries that always return zero.
            const consumed = reportsConsumption ? reportsClosed(value) : reserved && decodeRequest(response.metadata)?.ok === true;
            if (consumed && entry.cleanup && cleanup) {
                entry.cleanup = new AggregateError([entry.cleanup, cleanup], "earlier and terminal cleanup failed", { cause: entry.cleanup });
            }
            else
                entry.cleanup ??= cleanup;
            if (consumed) {
                // Disposal keeps the lease through drain, even after native consumption.
                if (entry.host?.disposing)
                    entry.box = 0n;
                else
                    consumeClose(handle, response, mode === 0 ? 1 : 2, () => retire(handle, entry.host?.writer, entry.cleanup));
            }
            else if (reserved)
                entry.box = box;
            return mode === 0 ? response.metadata : response;
        };
        let invoked;
        try {
            invoked = callExport(dispatchName(record.op), [box, mode], metadata, data, mode === 2);
        }
        catch (error) {
            return failed(error);
        }
        return "then" in invoked ? invoked.then(done, failed) : done(invoked);
    };
    const disposeHandle = async (handle, entry, failures) => {
        const { host } = entry;
        const request = { version: 2, op: "close", handle };
        if (host)
            host.disposing = true;
        try {
            const response = await dispatch(request, JSON.stringify(request), undefined, 2);
            decodeEmbeddedResponse(decodeRequest(response.metadata), 2);
        }
        catch (error) {
            failures.push(error);
        }
        // Disposal owns the lease even if native close failed before its host callback.
        if (host) {
            try {
                await host.writer.drain?.();
            }
            catch (error) {
                failures.push(error);
            }
        }
        if (handles.has(handle)) {
            try {
                retire(handle, host?.writer, entry.cleanup);
            }
            catch (error) {
                failures.push(error);
            }
        }
    };
    // exit() stops waiting, never the accepted writes. close() rejoins that drain.
    // A stalled adapter must settle or cancel its own I/O before we release its lease.
    const dispose = async () => {
        const failures = [];
        for (const [handle, entry] of handles) {
            await disposeHandle(handle, entry, failures);
        }
        hostResponses.clear();
        if (failures.length)
            throw new AggregateError(failures, "failed to dispose runtime");
    };
    const bridge = {
        call(request) {
            if (queue.closing)
                return mapError("closed", "runtime is closed", 1);
            const record = decodeRequest(request);
            if (record === undefined)
                return mapError("invalid_request", "invalid JSON request", 1);
            if (record.op === "open")
                return openMemory(request, undefined, 0);
            return dispatch(record, request, undefined, 0);
        },
        callBinary(metadata, data) {
            if (queue.closing)
                return { metadata: mapError("closed", "runtime is closed", 2) };
            const record = decodeRequest(metadata);
            if (record === undefined)
                return { metadata: mapError("invalid_request", "invalid JSON request", 2) };
            const input = data === undefined ? undefined : byteView(data);
            if (record.op === "open")
                return openMemory(metadata, input, 1);
            return dispatch(record, metadata, input, 1);
        },
        async callBinaryAsync(metadata, data, options) {
            const input = data === undefined ? undefined : byteView(data);
            return queue.enqueue(metadata, input, async () => {
                const record = decodeRequest(metadata);
                if (record === undefined)
                    return { metadata: mapError("invalid_request", "invalid JSON request", 2) };
                if (record.op === "open")
                    return await openMemory(metadata, input, 2);
                if (!(options instanceof WorkerRead))
                    return await dispatch(record, metadata, input, 2);
                const host = typeof record.handle === "number" ? handles.get(record.handle)?.host : undefined;
                if (host)
                    host.read = options;
                try {
                    const reply = await dispatch(record, options.metadata(metadata), input, 2);
                    options.check(reply);
                    return reply;
                }
                finally {
                    if (host)
                        host.read = undefined;
                }
            });
        },
        openHost(metadata, store) {
            return queue.enqueue(metadata, undefined, async () => {
                if (!supportsHostWriter)
                    return { metadata: mapError("persistence_unsupported", "WASM runtime requires host writer and close reporting v1", 2) };
                if (!WebAssemblySuspender)
                    return { metadata: mapError("runtime_error", "host-backed runtime requires WebAssembly JSPI support", 2) };
                const writer = await acquireHostWriter(metadata, store);
                if (typeof writer === "string")
                    return { metadata: writer };
                const handle = nextHandle++;
                const entry = { box: 0n };
                let invoked;
                try {
                    const { session: endpoint = store } = writer;
                    if (!validWriterSession(writer, endpoint)) {
                        const response = { metadata: mapError("persistence_unsupported", "invalid host writer session", 2) };
                        invoked = { value: 0n, response };
                    }
                    else {
                        endpoint.checkConditions = checkConditions;
                        // Catalogue calls need the session before there is a dispatchable box.
                        entry.host = { store: endpoint, writer, disposing: false };
                        handles.set(handle, entry);
                        const id = BigInt(handle);
                        invoked = await callExport("stow_open_host", [id, id], metadata, undefined, true);
                        entry.box = nativeBox(invoked.value);
                        entry.staging = new WasmStaging(invoked.response.metadata, true, reportsWriters);
                    }
                }
                catch (error) {
                    try {
                        retire(handle, writer);
                    }
                    catch (cleanup) {
                        throw withCleanup(error, cleanup);
                    }
                    throw error;
                }
                if (entry.box === 0n) {
                    try {
                        retire(handle, writer, invoked.cleanup);
                    }
                    catch (error) {
                        throw withReplyFailure(invoked.response, 2, error);
                    }
                    return invoked.response;
                }
                // Preserve completion order if synchronous memory opens ran during JSPI.
                handles.delete(handle);
                handles.set(handle, entry);
                try {
                    if (invoked.cleanup)
                        throw invoked.cleanup;
                    await writer.opened?.(entry.staging?.limit);
                    return invoked.response;
                }
                catch (error) {
                    const failures = [];
                    await disposeHandle(handle, entry, failures);
                    if (failures.length)
                        throw new AggregateError([error, ...failures], "host activation and cleanup failed", { cause: error });
                    throw error;
                }
            });
        },
        exit() {
            void bridge.close().catch(() => undefined);
        },
        close() {
            return queue.close(dispose);
        },
    };
    enableWorkerReads(bridge.callBinaryAsync);
    return bridge;
}
//# sourceMappingURL=wasm-runtime.js.map