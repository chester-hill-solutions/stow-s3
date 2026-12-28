import { workerDiagnostic } from "./worker-diagnostics.js";
import { byteView } from "./byte-view.js";
import { workerCloseOutcome } from "./close-consumption.js";
import { EmbeddedStowError, type EmbeddedBinaryResponse } from "./embedded.js";
import { WorkerStreamReceipt, isRecord, isWorkerReply, workerAdmission, workerLimit, workerTransferData, workerResultMetadata, type WorkerEndpoint, type WorkerRequest } from "./worker-protocol.js";

export interface WorkerCallOptions {
  signal?: AbortSignal;
  /** Detach the entire input ArrayBuffer. Defaults to copying; views must span it. */
  transfer?: boolean;
}

export interface WorkerHostOptions {
  maxInFlight?: number;
  maxInFlightBytes?: number;
  maxResponseBytes?: number;
}

export interface AsyncEmbeddedHost {
  /** The transport rolls back acquisitions cancelled before receipt. */
  readonly cancellableAcquisitions?: boolean;
  callBinary(metadata: string, data?: Uint8Array, options?: WorkerCallOptions): Promise<EmbeddedBinaryResponse>;
}

interface Pending {
  closeHandle?: number;
  receipt?: WorkerStreamReceipt;
  bytes: number;
  control: boolean;
  resolve(value: EmbeddedBinaryResponse): void;
  reject(error: unknown): void;
  detachAbort(): void;
  state: { kind: "queued"; send(): void } | { kind: "sent" | "cancelled" };
}

// One runtime permits 16 streams. Cleanup has its own bounded queue so closing
// those streams together does not discard releases when the reserved lane is busy.
const MAX_PENDING_CONTROLS = 32;

/** Bounds admitted calls instead of retaining an unbounded queue of copied payloads. */
export class WorkerEmbeddedHost implements AsyncEmbeddedHost {
  readonly cancellableAcquisitions = true;
  private readonly pending = new Map<number, Pending>();
  private nextId = 1;
  private closed = false;
  private readonly maxInFlight: number;
  private readonly maxInFlightBytes: number;
  private readonly maxResponseBytes: number;

  constructor(private readonly endpoint: WorkerEndpoint, options: WorkerHostOptions = {}) {
    this.maxInFlight = workerLimit(options.maxInFlight ?? 4);
    this.maxInFlightBytes = workerLimit(options.maxInFlightBytes);
    this.maxResponseBytes = workerLimit(options.maxResponseBytes);
    endpoint.addEventListener("message", this.receive);
  }

  callBinary(metadata: string, data?: Uint8Array, options: WorkerCallOptions = {}): Promise<EmbeddedBinaryResponse> {
    if (this.closed) return Promise.reject(new EmbeddedStowError("closed", "worker host is closed"));
    let signal: AbortSignal | undefined;
    let transfer: boolean;
    let receipt: WorkerStreamReceipt | undefined;
    try {
      signal = options.signal;
      if (signal?.aborted) return Promise.reject(abortError());
      transfer = options.transfer === true;
      if (options instanceof WorkerStreamReceipt) receipt = options;
      if (data !== undefined) data = byteView(data);
    } catch (error) { return Promise.reject(error); }
    // Option getters may have submitted work, closed the host or cancelled.
    if (signal?.aborted) return Promise.reject(abortError());
    if (this.closed) return Promise.reject(new EmbeddedStowError("closed", "worker host is closed"));
    const { bytes, control, closeHandle } = workerAdmission(metadata, data);
    if (this.full(bytes, control)) return Promise.reject(new EmbeddedStowError("backpressure", "worker in-flight limit reached"));
    const id = this.nextId++;
    return new Promise((resolve, reject) => {
      // Snapshot copies at admission. Explicit transfers stay attached until dispatch.
      let length: number | undefined;
      const send = () => {
        pending.state = { kind: "sent" };
        try {
          if (data && (data.byteLength !== length || Reflect.get(ArrayBuffer.prototype, "byteLength", data.buffer) !== length)) {
            throw new EmbeddedStowError("invalid_transfer", "transferred buffer changed size before dispatch");
          }
          const request: WorkerRequest = { type: "stow-call", id, metadata, data, maxResponseBytes: this.maxResponseBytes };
          this.endpoint.postMessage(request, data ? [data.buffer] : []);
        } catch (error) {
          this.release(id, pending);
          reject(error);
        }
      };
      const pending: Pending = { bytes, control, closeHandle, resolve, reject, detachAbort: () => undefined, state: { kind: "queued", send } };
      pending.receipt = receipt;
      const abort = () => {
        const queued = pending.state.kind === "queued";
        pending.state = { kind: "cancelled" };
        pending.detachAbort();
        reject(abortError());
        if (queued) this.release(id, pending);
        else this.cancel(id);
      };
      this.pending.set(id, pending);
      try {
        data = workerTransferData(data, transfer ? "transfer" : "copy");
        length = data?.byteLength;
        pending.detachAbort = () => signal?.removeEventListener("abort", abort);
        signal?.addEventListener("abort", abort, { once: true });
        if (!this.pending.has(id)) return;
        if (signal?.aborted) return abort();
        if (control) this.dispatchControl();
        else send();
      } catch (error) {
        this.release(id, pending);
        reject(error);
      }
    });
  }

  private full(bytes: number, control: boolean) {
    let count = 0, total = bytes;
    for (const pending of this.pending.values()) {
      if (pending.control !== control) continue;
      count++;
      total += pending.bytes;
    }
    return control ? count >= MAX_PENDING_CONTROLS : count >= this.maxInFlight || total > this.maxInFlightBytes;
  }

  close(): void {
    if (this.closed) return;
    this.closed = true;
    this.endpoint.removeEventListener("message", this.receive);
    for (const [id, pending] of this.pending) {
      if (pending.state.kind === "sent") this.cancel(id);
      this.release(id, pending);
      pending.reject(new EmbeddedStowError("closed", "worker host is closed"));
    }
  }

  private readonly receive = (event: MessageEvent<unknown>): void => {
    const reply = readReply(event.data);
    if (!reply) return;
    const pending = sent(this.pending.get(reply.id));
    if (!pending) return;
    // Cancellation may cross a posted receipt. Keep admission until rollback finishes.
    if (pending.state.kind === "cancelled") {
      if (reply.type !== "stow-result" || !reply.requiresAck) this.release(reply.id, pending);
      return;
    }
    if (reply.type === "stow-error") {
      this.release(reply.id, pending);
      const error = new EmbeddedStowError(reply.code ?? "worker_error", reply.message);
      pending.reject(workerCloseOutcome(error, pending.closeHandle, reply.closedHandle));
      return;
    }
    const data = reply.data && byteView(reply.data);
    const metadata = workerResultMetadata(reply.metadata, data, this.maxResponseBytes, reply.closedHandle);
    if (typeof metadata !== "string") {
      if (reply.requiresAck) this.settle(reply.id, pending, false);
      else this.release(reply.id, pending);
      pending.reject(workerCloseOutcome(metadata, pending.closeHandle, reply.closedHandle));
      return;
    }
    if (reply.requiresAck && pending.receipt) {
      pending.receipt.settle = (accepted) => this.settle(reply.id, pending, accepted);
    } else {
      this.release(reply.id, pending);
      if (reply.requiresAck) {
        try { this.accept(reply.id); }
        catch (error) { pending.reject(error); return; }
      }
    }
    pending.resolve(workerCloseOutcome({ metadata, data }, pending.closeHandle, reply.closedHandle));
  };

  private settle(id: number, pending: Pending, accepted: boolean): void {
    if (pending.state.kind === "cancelled") return;
    if (this.closed) throw new EmbeddedStowError("closed", "worker host is closed");
    if (!accepted) {
      pending.state = { kind: "cancelled" };
      pending.detachAbort();
      this.cancel(id);
      return;
    }
    this.release(id, pending);
    this.accept(id);
  }

  private accept(id: number): void {
    try { this.endpoint.postMessage({ type: "stow-accept", id }); }
    catch (error) { this.cancel(id); throw error; }
  }

  private cancel(id: number): void {
    try { this.endpoint.postMessage({ type: "stow-cancel", id }); }
    catch { if (!this.closed) this.close(); }
  }

  private release(id: number, pending: Pending): void {
    this.pending.delete(id);
    pending.detachAbort();
    if (pending.control) this.dispatchControl();
  }

  private dispatchControl(): void {
    if (this.closed) return;
    for (const pending of this.pending.values()) {
      if (pending.control && pending.state.kind !== "queued") return;
    }
    for (const pending of this.pending.values()) {
      if (pending.control && pending.state.kind === "queued") {
        pending.state.send();
        return;
      }
    }
  }
}

function sent(pending?: Pending) {
  return pending?.state.kind === "queued" ? undefined : pending;
}

function readReply(incoming: unknown) {
  const reply = isRecord(incoming) && incoming.type === "stow-error"
    ? { type: "stow-error", id: incoming.id, closedHandle: incoming.closedHandle, ...workerDiagnostic(incoming) }
    : incoming;
  return isWorkerReply(reply) ? reply : undefined;
}

function abortError(): EmbeddedStowError {
  return new EmbeddedStowError("cancelled", "worker call cancelled; a started mutation may have committed");
}
