import { byteView, isByteArray } from "./byte-view.js";
export async function* streamParts(source, signal) {
    signal?.throwIfAborted();
    if (isByteArray(source)) {
        yield byteView(source);
        return;
    }
    const iterator = source[Symbol.asyncIterator]();
    let exhausted = false;
    try {
        while (true) {
            const part = signal ? await abortable(() => iterator.next(), signal) : await iterator.next();
            signal?.throwIfAborted();
            if (part.done) {
                exhausted = true;
                return;
            }
            const bytes = part.value;
            if (!isByteArray(bytes))
                throw new RangeError("stream contains invalid bytes");
            yield byteView(bytes);
        }
    }
    finally {
        // An async generator queues return() behind next(). Storage cleanup must
        // proceed even if either hangs or fails after the consumer has stopped.
        if (!exhausted)
            void Promise.resolve().then(() => iterator.return?.()).catch(() => { });
    }
}
export async function abortable(start, signal) {
    signal.throwIfAborted();
    let abort;
    const result = new Promise((resolve, reject) => {
        abort = () => reject(signal.reason);
        signal.addEventListener("abort", abort, { once: true });
        // Keep observing a late rejection even if cancellation wins.
        Promise.resolve(start()).then(resolve, reject);
    });
    try {
        return await result;
    }
    finally {
        if (abort)
            signal.removeEventListener("abort", abort);
    }
}
//# sourceMappingURL=stream-parts.js.map