import type { EmbeddedBinaryResponse, EmbeddedHost } from "./embedded.js";
import type { HostObjectStoreBridge } from "./wasm-bridge.js";

export interface BloodWasmBridge {
  call(request: string): string;
  callBinary(metadata: string, data?: Uint8Array): EmbeddedBinaryResponse;
  callBinaryAsync(metadata: string, data?: Uint8Array): Promise<EmbeddedBinaryResponse>;
  openHost(metadata: string, store: HostObjectStoreBridge): Promise<EmbeddedBinaryResponse>;
  exit(): void;
  close(): Promise<void>;
}

export interface WasmHostFacade extends EmbeddedHost {
  callBinary(metadata: string, data?: Uint8Array): EmbeddedBinaryResponse;
  callBinaryAsync(metadata: string, data?: Uint8Array): Promise<EmbeddedBinaryResponse>;
  openHost(metadata: string, store: HostObjectStoreBridge): Promise<EmbeddedBinaryResponse>;
}

export function wasmHostFacade(bridge: BloodWasmBridge): WasmHostFacade {
  return {
    call: (request) => bridge.call(request),
    callBinary: (metadata, data = new Uint8Array()) => bridge.callBinary(metadata, data),
    callBinaryAsync: (metadata, data = new Uint8Array()) => bridge.callBinaryAsync(metadata, data),
    openHost: (metadata, store) => bridge.openHost(metadata, store),
  };
}

interface PendingResponse {
  metadata: string;
  data?: Uint8Array;
}

interface HandleRecord {
  box: bigint;
  hostId: number;
  host: boolean;
}

interface Suspender {
  Suspending: new <T extends (...args: never[]) => unknown>(fn: T) => T;
  promising: <T extends (...args: never[]) => unknown>(fn: T) => T;
}

interface ImportState {
  hosts: Map<number, HostObjectStoreBridge>;
  hostResponses: Map<bigint, EmbeddedBinaryResponse>;
  hostResponseCounter: { value: bigint };
  suspender: Suspender | undefined;
  setDelivered(response: PendingResponse): void;
  readSlice(ptr: number, len: number): Uint8Array;
  writeSlice(ptr: number, bytes: Uint8Array): void;
}

const encoder = new TextEncoder();
const decoder = new TextDecoder();

function suspender(): Suspender | undefined {
  const Suspending = Reflect.get(WebAssembly, "Suspending");
  const promising = Reflect.get(WebAssembly, "promising");
  if (typeof Suspending !== "function" || typeof promising !== "function") return undefined;
  return {
    Suspending: Suspending as Suspender["Suspending"],
    promising: promising as Suspender["promising"],
  };
}

function mapError(code: string, message: string, version: number): string {
  return JSON.stringify({ version, ok: false, error: { code, message } });
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

function stripQuotes(value: string): string {
  return value.replace(/^"+|"+$/g, "");
}

function etagMatches(header: string, actual: string, weak: boolean): boolean {
  for (let candidate of header.split(",")) {
    candidate = candidate.trim();
    if (candidate === "*") return true;
    let value = candidate;
    if (value.toLowerCase().startsWith("w/")) {
      if (!weak) continue;
      value = value.slice(2);
    }
    if (stripQuotes(value) === stripQuotes(actual)) return true;
  }
  return false;
}

function checkConditions(encoded: string): string {
  let conditions: unknown;
  try { conditions = JSON.parse(encoded); } catch { return mapError("invalid_request", "conditions require JSON metadata", 2); }
  if (!isObject(conditions)) return mapError("invalid_request", "conditions require JSON metadata", 2);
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

function acceptsResponse(value: unknown): value is PendingResponse {
  return isObject(value) && typeof value.metadata === "string" &&
    (value.data === undefined || value.data instanceof Uint8Array);
}

function decodeRequest(metadata: string): Record<string, unknown> | undefined {
  try {
    const parsed: unknown = JSON.parse(metadata);
    return isObject(parsed) ? parsed : undefined;
  } catch { return undefined; }
}

function createImports(state: ImportState): WebAssembly.Imports {
  const randomBytes = new Uint8Array(256);
  const hostCall = async (hostId: bigint, metaPtr: number, metaLen: number, dataPtr: number, dataLen: number): Promise<bigint> => {
    const host = state.hosts.get(Number(hostId));
    const metadata = decoder.decode(state.readSlice(metaPtr, metaLen));
    const data = state.readSlice(dataPtr, dataLen);
    let response: EmbeddedBinaryResponse;
    try {
      if (host === undefined) throw new Error("host store is not open");
      response = await host.call(metadata, data);
      if (!acceptsResponse(response)) throw new Error("host store returned an invalid response");
    } catch (error) {
      response = { metadata: mapError("runtime_error", error instanceof Error ? error.message : String(error), 2) };
    }
    const token = state.hostResponseCounter.value;
    state.hostResponseCounter.value += 1n;
    state.hostResponses.set(token, response);
    return token;
  };
  return {
    env: {
      stow_wall_ns: () => BigInt(Date.now()) * 1_000_000n,
      stow_mono_ns: () => BigInt(Math.floor(performance.now() * 1_000_000)),
      stow_random: (ptr: number, len: number): bigint => {
        if (len > randomBytes.byteLength) throw new Error("runtime random request exceeds bound");
        globalThis.crypto.getRandomValues(randomBytes.subarray(0, len));
        state.writeSlice(ptr, randomBytes.subarray(0, len));
        return BigInt(len);
      },
      stow_deliver: (metaPtr: number, metaLen: number, dataPtr: number, dataLen: number, hasData: number): void => {
        state.setDelivered({
          metadata: decoder.decode(state.readSlice(metaPtr, metaLen)),
          data: hasData !== 0 ? state.readSlice(dataPtr, dataLen) : undefined,
        });
      },
      stow_host_call: state.suspender === undefined
        ? (): bigint => { throw new Error("WebAssembly JSPI support is required for host-backed Stow operations"); }
        : new state.suspender.Suspending(hostCall),
      stow_host_meta_len: (token: bigint): bigint => BigInt(encoder.encode(state.hostResponses.get(token)?.metadata ?? "").byteLength),
      stow_host_data_len: (token: bigint): bigint => BigInt(state.hostResponses.get(token)?.data?.byteLength ?? 0),
      stow_host_copy_meta: (token: bigint, ptr: number, len: number): bigint => {
        const bytes = encoder.encode(state.hostResponses.get(token)?.metadata ?? "");
        const copied = bytes.subarray(0, len);
        state.writeSlice(ptr, copied);
        return BigInt(copied.byteLength);
      },
      stow_host_copy_data: (token: bigint, ptr: number, len: number): bigint => {
        const source = state.hostResponses.get(token)?.data ?? new Uint8Array();
        const copied = source.subarray(0, len);
        state.writeSlice(ptr, copied);
        return BigInt(copied.byteLength);
      },
      stow_host_release: (token: bigint): void => { state.hostResponses.delete(token); },
    },
  };
}

/**
 * Instantiates the Blood WASM runtime with the JS imports it needs and returns
 * the bridge the Node and browser hosts share. Async host calls use JSPI when
 * the platform provides it; memory runtimes remain synchronous-dispatchable
 * without it.
 */
export async function instantiateBloodWasm(source: BufferSource): Promise<BloodWasmBridge> {
  const WebAssemblySuspender = suspender();
  const runtime: { instance?: WebAssembly.Instance } = {};
  let delivered: PendingResponse | null = null;
  const hostResponses = new Map<bigint, EmbeddedBinaryResponse>();
  const hostResponseCounter = { value: 1n };
  const hosts = new Map<number, HostObjectStoreBridge>();
  let nextHost = 1;
  const handles = new Map<number, HandleRecord>();
  let nextHandle = 1;
  let closed = false;
  let queue: Promise<unknown> = Promise.resolve();

  const memoryView = (): Uint8Array => {
    const instance = runtime.instance;
    if (instance === undefined) throw new Error("runtime is not initialized");
    const buffer = instance.exports.memory;
    if (!(buffer instanceof WebAssembly.Memory)) throw new Error("runtime memory export is missing");
    return new Uint8Array(buffer.buffer);
  };
  const readSlice = (ptr: number, len: number): Uint8Array => memoryView().slice(ptr, ptr + len);
  const writeSlice = (ptr: number, bytes: Uint8Array): void => { memoryView().set(bytes, ptr); };
  const imports = createImports({
    hosts,
    hostResponses,
    hostResponseCounter,
    suspender: WebAssemblySuspender,
    setDelivered: (response) => { delivered = response; },
    readSlice,
    writeSlice,
  });

  const result = await WebAssembly.instantiate(source, imports);
  runtime.instance = result.instance;
  const exports = result.instance.exports;
  const alloc = (len: number): number => {
    if (len === 0) return 0;
    const fn = exports.blood_alloc;
    if (typeof fn !== "function") throw new Error("runtime allocator is missing");
    const value = (fn as (n: number, align: number) => number | bigint)(len, 16);
    return typeof value === "bigint" ? Number(value) : value >>> 0;
  };
  const free = (ptr: number, len: number): void => {
    if (ptr === 0 || len === 0) return;
    const fn = exports.blood_free;
    if (typeof fn === "function") (fn as (p: number, n: number) => void)(ptr, len);
  };
  const promisingCache = new Map<string, (...args: unknown[]) => Promise<unknown>>();
  const callExport = (
    name: string,
    prefix: Array<number | bigint>,
    metadata: string,
    data: Uint8Array | undefined,
    asyncMode: boolean,
  ): { value: unknown; response: PendingResponse } | Promise<{ value: unknown; response: PendingResponse }> => {
    const metaBytes = encoder.encode(metadata);
    const payload = data ?? new Uint8Array();
    const metaPtr = alloc(metaBytes.byteLength);
    const dataPtr = alloc(payload.byteLength);
    if (metaPtr !== 0) writeSlice(metaPtr, metaBytes);
    if (dataPtr !== 0) writeSlice(dataPtr, payload);
    delivered = null;
    let released = false;
    const release = (): void => {
      if (released) return;
      released = true;
      free(metaPtr, metaBytes.byteLength);
      free(dataPtr, payload.byteLength);
    };
    const cleanup = (value: unknown): { value: unknown; response: PendingResponse } => {
      release();
      if (delivered === null) throw new Error("runtime returned no response");
      return { value, response: delivered };
    };
    if (asyncMode && WebAssemblySuspender !== undefined) {
      let fn = promisingCache.get(name);
      if (fn === undefined) {
        const exported = exports[name];
        if (typeof exported !== "function") throw new Error(`runtime export ${name} is missing`);
        fn = WebAssemblySuspender.promising(exported as (...args: unknown[]) => unknown) as (...args: unknown[]) => Promise<unknown>;
        promisingCache.set(name, fn);
      }
      return fn(...prefix, metaPtr, metaBytes.byteLength, dataPtr, payload.byteLength)
        .then(cleanup, (error: unknown) => { release(); throw error; });
    }
    const exported = exports[name];
    if (typeof exported !== "function") throw new Error(`runtime export ${name} is missing`);
    if (asyncMode) {
      try { return Promise.resolve(cleanup((exported as (...args: unknown[]) => unknown)(...prefix, metaPtr, metaBytes.byteLength, dataPtr, payload.byteLength))); }
      catch (error) { release(); return Promise.reject(error); }
    }
    try { return cleanup((exported as (...args: unknown[]) => unknown)(...prefix, metaPtr, metaBytes.byteLength, dataPtr, payload.byteLength)); }
    catch (error) { release(); throw error; }
  };

  const openMemory = (
    metadata: string,
    data: Uint8Array | undefined,
    mode: number,
    asyncMode: boolean,
  ): string | EmbeddedBinaryResponse | Promise<string | EmbeddedBinaryResponse> => {
    const handle = nextHandle++;
    const invoked = callExport("stow_open", [mode, BigInt(handle)], metadata, data, asyncMode);
    const done = ({ value, response }: { value: unknown; response: PendingResponse }): string | EmbeddedBinaryResponse => {
      const box = typeof value === "bigint" ? value : BigInt(Number(value));
      if (box !== 0n) handles.set(handle, { box, hostId: 0, host: false });
      if (mode === 0) return response.metadata;
      return response;
    };
    return asyncMode ? (invoked as Promise<{ value: unknown; response: PendingResponse }>).then(done) : done(invoked as { value: unknown; response: PendingResponse });
  };
  const dispatch = (
    record: Record<string, unknown>,
    metadata: string,
    data: Uint8Array | undefined,
    mode: number,
    asyncMode: boolean,
  ): string | EmbeddedBinaryResponse | Promise<string | EmbeddedBinaryResponse> => {
    const handle = typeof record.handle === "number" && Number.isSafeInteger(record.handle) ? record.handle : 0;
    const entry = handles.get(handle);
    if (entry === undefined) {
      const error = mapError("runtime_error", `runtime handle ${handle} is not open`, mode === 0 ? 1 : 2);
      return mode === 0 ? error : { metadata: error };
    }
    if (!asyncMode && entry.host) {
      const error = mapError("runtime_error", "host-backed runtime requires asynchronous calls", mode === 0 ? 1 : 2);
      return mode === 0 ? error : { metadata: error };
    }
    const invoked = callExport("stow_dispatch", [entry.box, mode], metadata, data, asyncMode);
    const done = ({ response }: { response: PendingResponse }): string | EmbeddedBinaryResponse => {
      if (mode === 0) return response.metadata;
      if (record.op === "close") {
        handles.delete(handle);
        if (entry.host) hosts.delete(entry.hostId);
      }
      return response;
    };
    return asyncMode ? (invoked as Promise<{ value: unknown; response: PendingResponse }>).then(done) : done(invoked as { value: unknown; response: PendingResponse });
  };

  const bridge: BloodWasmBridge = {
    call(request: string): string {
      if (closed) return mapError("closed", "runtime is closed", 1);
      const record = decodeRequest(request);
      if (record === undefined) return mapError("invalid_request", "invalid JSON request", 1);
      if (record.op === "open") return openMemory(request, undefined, 0, false) as string;
      return dispatch(record, request, undefined, 0, false) as string;
    },
    callBinary(metadata: string, data?: Uint8Array): EmbeddedBinaryResponse {
      if (closed) return { metadata: mapError("closed", "runtime is closed", 2) };
      const record = decodeRequest(metadata);
      if (record === undefined) return { metadata: mapError("invalid_request", "invalid JSON request", 2) };
      if (record.op === "open") return openMemory(metadata, data, 1, false) as EmbeddedBinaryResponse;
      return dispatch(record, metadata, data, 1, false) as EmbeddedBinaryResponse;
    },
    callBinaryAsync(metadata: string, data?: Uint8Array): Promise<EmbeddedBinaryResponse> {
      if (closed) return Promise.resolve({ metadata: mapError("closed", "runtime is closed", 2) });
      const run = async (): Promise<EmbeddedBinaryResponse> => {
        const record = decodeRequest(metadata);
        if (record === undefined) return { metadata: mapError("invalid_request", "invalid JSON request", 2) };
        if (record.op === "open") return await openMemory(metadata, data, 2, true) as EmbeddedBinaryResponse;
        return await dispatch(record, metadata, data, 2, true) as EmbeddedBinaryResponse;
      };
      const next = queue.then(run, run);
      queue = next.then(() => undefined, () => undefined);
      return next;
    },
    openHost(metadata: string, store: HostObjectStoreBridge): Promise<EmbeddedBinaryResponse> {
      if (closed) return Promise.resolve({ metadata: mapError("closed", "runtime is closed", 2) });
      if (WebAssemblySuspender === undefined) {
        return Promise.resolve({ metadata: mapError("runtime_error", "host-backed runtime requires WebAssembly JSPI support", 2) });
      }
      const run = async (): Promise<EmbeddedBinaryResponse> => {
        const record = decodeRequest(metadata);
        if (record === undefined) return { metadata: mapError("invalid_request", "invalid JSON request", 2) };
        const hostId = nextHost++;
        store.checkConditions = checkConditions;
        hosts.set(hostId, store);
        const handle = nextHandle++;
        const invoked = await callExport("stow_open_host", [BigInt(hostId), BigInt(handle)], metadata, undefined, true);
        const response = invoked.response;
        const box = typeof invoked.value === "bigint" ? invoked.value : BigInt(Number(invoked.value));
        if (box !== 0n) handles.set(handle, { box, hostId, host: true });
        else hosts.delete(hostId);
        return response;
      };
      const next = queue.then(run, run);
      queue = next.then(() => undefined, () => undefined);
      return next;
    },
    exit(): void {
      closed = true;
    },
    async close(): Promise<void> {
      if (closed) return;
      closed = true;
      hostResponses.clear();
      hosts.clear();
      handles.clear();
    },
  };
  return bridge;
}
