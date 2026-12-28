import { withCleanup } from "./runtime-failure.js";
import type { EmbeddedBinaryResponse } from "./embedded.js";

export interface Invocation {
  value: unknown;
  response: EmbeddedBinaryResponse;
  cleanup?: Error;
}

export interface ResponseStack {
  active?: { response?: EmbeddedBinaryResponse };
}

export interface Suspender {
  Suspending: new <T extends (...args: never[]) => unknown>(fn: T) => T;
  promising: <T extends (...args: never[]) => unknown>(fn: T) => T;
}

const encoder = new TextEncoder();

export function bindCalls(
  exports: WebAssembly.Exports,
  suspender: Suspender | undefined,
  stack: ResponseStack,
  write: (ptr: number, bytes: Uint8Array) => void,
) {
  const deallocate = exports.blood_free;
  if (typeof deallocate !== "function") throw new Error("runtime deallocator is missing");

  const allocate = (length: number): number => {
    if (!length) return 0;
    if (length > 0xffff_ffff) throw new RangeError("input exceeds wasm32");
    const fn = exports.blood_alloc;
    if (typeof fn !== "function") throw new Error("runtime allocator is missing");
    const value = fn(length, 16);
    const ptr = typeof value === "bigint" ? Number(value) : value >>> 0;
    if (!ptr || ptr < 0 || ptr > 0xffff_ffff) throw new Error("runtime allocation failed");
    return ptr;
  };

  const promising = new Map<string, (...args: unknown[]) => Promise<unknown>>();
  return function callExport(
    name: string, prefix: Array<number | bigint>, metadata: string, data: Uint8Array | undefined, asyncMode: boolean,
  ): Invocation | Promise<Invocation> {
    const exported = exports[name];
    if (typeof exported !== "function") throw new Error(`runtime export ${name} is missing`);
    const dataLen = data?.byteLength ?? 0;
    if (data && !dataLen) data.values();
    if (dataLen > 0xffff_ffff) throw new RangeError("payload exceeds wasm32");
    const meta = encoder.encode(metadata);
    let metaPtr = 0;
    let dataPtr = 0;
    const parent = stack.active;
    const frame: { response?: EmbeddedBinaryResponse } = {};
    const release = (): Error | undefined => {
      stack.active = parent;
      let fault: Error | undefined;
      const free = (ptr: number, size: number) => {
        if (!ptr) return;
        try { deallocate(ptr, size); }
        catch (error) {
          const cause = error instanceof Error ? error : new Error("runtime deallocation failed", { cause: error });
          fault = fault ? new AggregateError([fault, cause], "both runtime releases failed", { cause: fault }) : cause;
        }
      };
      free(dataPtr, dataLen);
      free(metaPtr, meta.byteLength);
      return fault;
    };
    const failed = (error: unknown): never => { throw withCleanup(error, release()); };
    const done = (value: unknown): Invocation => {
      if (!frame.response) return failed(new Error("runtime returned no response"));
      // The caller must process the native receipt even if a free threw.
      return { value, response: frame.response, cleanup: release() };
    };
    let value: unknown;
    try {
      metaPtr = allocate(meta.byteLength);
      dataPtr = allocate(dataLen);
      if (metaPtr) write(metaPtr, meta);
      if (dataPtr && data) write(dataPtr, data);
      stack.active = frame;
      if (asyncMode && suspender) {
        let fn = promising.get(name);
        if (!fn) {
          fn = suspender.promising(exported as (...args: unknown[]) => unknown) as (...args: unknown[]) => Promise<unknown>;
          promising.set(name, fn);
        }
        return fn(...prefix, metaPtr, meta.byteLength, dataPtr, dataLen).then(done, failed);
      }
      value = exported(...prefix, metaPtr, meta.byteLength, dataPtr, dataLen);
    } catch (error) { return failed(error); }
    return done(value);
  };
}
