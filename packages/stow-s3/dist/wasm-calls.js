import { withCleanup } from "./runtime-failure.js";
const encoder = new TextEncoder();
export function bindCalls(exports, suspender, stack, write) {
    const deallocate = exports.blood_free;
    if (typeof deallocate !== "function")
        throw new Error("runtime deallocator is missing");
    const allocate = (length) => {
        if (!length)
            return 0;
        if (length > 0xffff_ffff)
            throw new RangeError("input exceeds wasm32");
        const fn = exports.blood_alloc;
        if (typeof fn !== "function")
            throw new Error("runtime allocator is missing");
        const value = fn(length, 16);
        const ptr = typeof value === "bigint" ? Number(value) : value >>> 0;
        if (!ptr || ptr < 0 || ptr > 0xffff_ffff)
            throw new Error("runtime allocation failed");
        return ptr;
    };
    const promising = new Map();
    return function callExport(name, prefix, metadata, data, asyncMode) {
        const exported = exports[name];
        if (typeof exported !== "function")
            throw new Error(`runtime export ${name} is missing`);
        const dataLen = data?.byteLength ?? 0;
        if (data && !dataLen)
            data.values();
        if (dataLen > 0xffff_ffff)
            throw new RangeError("payload exceeds wasm32");
        const meta = encoder.encode(metadata);
        let metaPtr = 0;
        let dataPtr = 0;
        const parent = stack.active;
        const frame = {};
        const release = () => {
            stack.active = parent;
            let fault;
            const free = (ptr, size) => {
                if (!ptr)
                    return;
                try {
                    deallocate(ptr, size);
                }
                catch (error) {
                    const cause = error instanceof Error ? error : new Error("runtime deallocation failed", { cause: error });
                    fault = fault ? new AggregateError([fault, cause], "both runtime releases failed", { cause: fault }) : cause;
                }
            };
            free(dataPtr, dataLen);
            free(metaPtr, meta.byteLength);
            return fault;
        };
        const failed = (error) => { throw withCleanup(error, release()); };
        const done = (value) => {
            if (!frame.response)
                return failed(new Error("runtime returned no response"));
            // The caller must process the native receipt even if a free threw.
            return { value, response: frame.response, cleanup: release() };
        };
        let value;
        try {
            metaPtr = allocate(meta.byteLength);
            dataPtr = allocate(dataLen);
            if (metaPtr)
                write(metaPtr, meta);
            if (dataPtr && data)
                write(dataPtr, data);
            stack.active = frame;
            if (asyncMode && suspender) {
                let fn = promising.get(name);
                if (!fn) {
                    fn = suspender.promising(exported);
                    promising.set(name, fn);
                }
                return fn(...prefix, metaPtr, meta.byteLength, dataPtr, dataLen).then(done, failed);
            }
            value = exported(...prefix, metaPtr, meta.byteLength, dataPtr, dataLen);
        }
        catch (error) {
            return failed(error);
        }
        return done(value);
    };
}
//# sourceMappingURL=wasm-calls.js.map