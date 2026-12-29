import { workerDiagnostic } from "./worker-diagnostics.js";
import { EmbeddedStowError, type EmbeddedBinaryResponse } from "./embedded.js";

// Only public stream opens defer acknowledgement until the stream is ready.
export class WorkerStreamReceipt {
  constructor(readonly signal: AbortSignal) {}
  settle?: (accepted: boolean) => void;

  handoff(): void {
    if (!this.settle) return;
    this.settle(!this.signal.aborted);
    this.signal.throwIfAborted();
  }
}

export interface WorkerEndpoint {
  postMessage(message: unknown, transfer?: Transferable[]): void;
  addEventListener(type: "message", listener: (event: MessageEvent<unknown>) => void): void;
  removeEventListener(type: "message", listener: (event: MessageEvent<unknown>) => void): void;
}

export interface WorkerRequest {
  type: "stow-call";
  id: number;
  maxResponseBytes?: number;
  metadata: string;
  data?: Uint8Array;
}

export interface WorkerReply extends EmbeddedBinaryResponse {
  closedHandle?: number;
  requiresAck?: boolean;
  type: "stow-result";
  id: number;
}

export interface WorkerFailure {
  closedHandle?: number;
  type: "stow-error";
  id: number;
  message: string;
  code?: string;
}

export function isWorkerRequest(value: unknown): value is WorkerRequest {
  return isRecord(value) && value.type === "stow-call" && isId(value.id) &&
    (value.maxResponseBytes === undefined || isId(value.maxResponseBytes)) &&
    typeof value.metadata === "string" &&
    (value.data === undefined || value.data instanceof Uint8Array);
}

export function isWorkerReply(value: unknown): value is WorkerReply | WorkerFailure {
  if (!isRecord(value) || !isId(value.id)) return false;
  if (value.type === "stow-error") return typeof value.message === "string" &&
    (value.code === undefined || typeof value.code === "string");
  return value.type === "stow-result" && typeof value.metadata === "string" &&
    (value.data === undefined || value.data instanceof Uint8Array);
}

export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

// Structured clone includes the entire backing store. Buffer.slice aliases it.
export function workerTransferData(data: Uint8Array | undefined, mode: "copy" | "transfer" | "reply") {
  if (!data) return undefined;
  if (mode !== "copy" && data.buffer instanceof ArrayBuffer && data.byteOffset === 0 && data.byteLength === Reflect.get(ArrayBuffer.prototype, "byteLength", data.buffer)) {
    return data;
  }
  if (mode === "transfer") {
    throw new EmbeddedStowError("invalid_transfer", "transferred data must span an ordinary ArrayBuffer");
  }
  return new Uint8Array(data);
}

export function workerLimit(value: number = 64 * 1024 * 1024): number {
  if (!Number.isSafeInteger(value) || value < 1) throw new RangeError("worker limits must be positive safe integers");
  return value;
}

const encoder = new TextEncoder();
const scratch = new Uint8Array(4096);

export function workerPayloadBytes(metadata: string, data?: Uint8Array): number {
  let bytes = data?.byteLength ?? 0;
  // Encode at most one window at a time. No UTF-16 code unit takes less
  // than one byte, so the encoder cannot consume a split trailing pair.
  for (let offset = 0; offset < metadata.length;) {
    const { read, written } = encoder.encodeInto(metadata.slice(offset, offset + scratch.length), scratch);
    offset += read;
    bytes += written;
  }
  return bytes;
}

// Only a small, data-free v2 error may cross an insufficient result budget as
// a transport failure. Never admit binary data by shortening its diagnostics.
export function workerResultMetadata(metadata: string, data: Uint8Array | undefined, budget: number, closedHandle?: number): string | EmbeddedStowError {
  if (typeof metadata !== "string") return refused();
  const fits = metadata.length <= budget && workerPayloadBytes(metadata, data) <= budget;
  // A consumed close reports delivery failure alongside its separate receipt.
  if (!fits && (closedHandle !== undefined || data?.byteLength || metadata.length > 32 * 1024)) return refused();
  if (!metadata.includes('"error"') && !metadata.includes("\\")) return fits ? metadata : refused();
  const envelope = workerMetadata(metadata);
  if (envelope.ok !== false || envelope.version !== 2) return fits ? metadata : refused();
  return boundedFailure(envelope.error, data, fits ? budget : 0);
}

function refused() {
  return new EmbeddedStowError("payload_limit", "worker response exceeds payload limit");
}

function boundedFailure(fields: unknown, data: Uint8Array | undefined, budget: number) {
  if (!isRecord(fields) || typeof fields.code !== "string" || typeof fields.message !== "string") {
    // Keep the envelope invalid without relaying arbitrary adapter fields.
    const invalid = '{"version":2,"ok":false}';
    return workerPayloadBytes(invalid, data) <= budget ? invalid : refused();
  }
  const error = workerDiagnostic(fields);
  const bounded = JSON.stringify({ version: 2, ok: false, error });
  if (workerPayloadBytes(bounded, data) <= budget) return bounded;
  if (data?.byteLength) return refused();
  return new EmbeddedStowError(error.code, error.message);
}

export function workerAdmission(metadata: string, data?: Uint8Array) {
  const bytes = workerPayloadBytes(metadata, data);
  const request = bytes <= 4096 && !data?.byteLength ? workerMetadata(metadata) : undefined;
  const control = typeof request?.op === "string" && cleanupOps.has(request.op);
  const closeHandle = request?.op === "close" && isId(request.handle) ? request.handle : undefined;
  return { bytes, control, closeHandle };
}

const inverses = new Map([
  ["open", "close"],
  ["openHost", "close"],
  ["openObjectRead", "closeObjectRead"],
  ["openObjectWrite", "abortObjectWrite"],
  ["readForSave", "releaseObservation"],
]);
export function streamInverse(op: unknown) {
  const inverse = typeof op === "string" ? inverses.get(op) : undefined;
  return inverse === "closeObjectRead" || inverse === "abortObjectWrite" ? inverse : undefined;
}

const cleanupOps = new Set(inverses.values());

export function workerMetadata(metadata: string): Record<string, unknown> {
  try {
    const parsed: unknown = JSON.parse(metadata);
    if (isRecord(parsed)) return parsed;
  } catch { /* Opaque metadata still goes to the bridge. */ }
  return {};
}

export function acquisitionCleanup(request: Record<string, unknown>, response: string) {
  const op = typeof request.op === "string" ? inverses.get(request.op) : undefined;
  if (!op) return;
  const reply = workerMetadata(response);
  if (reply.ok !== true || !isRecord(reply.result)) return;
  const { handle, token, observationToken } = reply.result;
  if (op === "close") return { op, handle };
  if (op === "releaseObservation") return { op, handle: request.handle, observationToken };
  return { op, handle: request.handle, token };
}

function isId(value: unknown): value is number {
  return typeof value === "number" && Number.isSafeInteger(value) && value > 0;
}
