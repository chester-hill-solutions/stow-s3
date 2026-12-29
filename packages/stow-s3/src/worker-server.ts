import { workerDiagnostic } from "./worker-diagnostics.js";
import { byteView } from "./byte-view.js";
import { WorkerRead } from "./wasm-wire.js";
import { observeClose } from "./close-consumption.js";
import { StreamReleases } from "./stream-releases.js";
import { decodeEmbeddedResponse, EMBEDDED_BINARY_PROTOCOL_VERSION, EmbeddedStowError, type EmbeddedBinaryResponse, type EmbeddedHost } from "./embedded.js";
import { streamInverse, acquisitionCleanup, workerMetadata, isRecord, isWorkerRequest, workerAdmission, workerLimit, workerTransferData, workerResultMetadata, type WorkerEndpoint, type WorkerRequest } from "./worker-protocol.js";
import type { AsyncEmbeddedHost, WorkerHostOptions } from "./worker-host.js";

interface AdmittedCall {
  cancelled: boolean;
  budget: number;
  read?: WorkerRead;
  streamHandle?: number;
  consumed?: boolean;
  closedHandle?: number;
  receipt?: (accepted: boolean) => void;
}

/** Started mutations finish; a declined acquisition is released before returning admission. */
export function serveEmbeddedWorker(
  endpoint: WorkerEndpoint,
  host: Promise<EmbeddedHost | AsyncEmbeddedHost>,
  options: WorkerHostOptions = {},
): () => void {
  const admitted = new Map<number, AdmittedCall>();
  const releases = new StreamReleases();
  const controls = new Set<number>();
  const maxBytes = workerLimit(options.maxInFlightBytes);
  const maxResponseBytes = workerLimit(options.maxResponseBytes);
  const maxInFlight = workerLimit(options.maxInFlight ?? 4);
  let bytes = 0;
  let controlBytes = 0;
  let closed = false;
  const receive = (event: MessageEvent<unknown>) => {
    const incoming = event.data;
    if (closed) return;
    if (!isWorkerRequest(incoming)) return handleControl(incoming);
    const { data, type, id, metadata } = incoming;
    // Structured clone preserves ordinary views. Pin a shared view before counting it.
    const range = data && !(data.buffer instanceof ArrayBuffer) ? byteView(data) : data;
    const { bytes: size, control } = workerAdmission(incoming.metadata, range);
    const full = control ? controls.size >= 1 : admitted.size - controls.size >= maxInFlight || bytes - controlBytes + size > maxBytes;
    if (admitted.has(incoming.id) || full) {
      endpoint.postMessage({ type: "stow-error", id: incoming.id, message: "worker admission limit reached" });
      return;
    }
    // Direct protocol clients can send shared or oversized stores. Keep only the
    // admitted range across awaits, without replacing data on the incoming event.
    const message = { type, id, metadata, maxResponseBytes: incoming.maxResponseBytes, data: admittedData(range) };
    const budget = Math.min(maxResponseBytes, message.maxResponseBytes ?? maxResponseBytes);
    const call: AdmittedCall = { cancelled: false, budget };
    admitted.set(message.id, call);
    bytes += size;
    if (control) { controls.add(message.id); controlBytes += size; }
    void (async () => {
      try {
        await execute(message, call);
      } catch (error) {
        endpoint.postMessage({ type: "stow-error", id: message.id, closedHandle: call.closedHandle, ...workerDiagnostic(error) });
      } finally {
        admitted.delete(message.id);
        bytes -= size;
        if (controls.delete(message.id)) controlBytes -= size;
      }
    })().catch(stop);
  };

  function retireStreams(handle: number) {
    releases.retire(handle);
    // Teardown also consumes grants still awaiting receipt. Keep no tombstones.
    for (const call of admitted.values()) {
      if (call.streamHandle === handle) call.consumed = true;
    }
  }

  async function execute(message: WorkerRequest, call: AdmittedCall) {
    const bridge = await host;
    if (bridge.callBinary === undefined) throw new Error("worker requires a binary bridge");
    const request = workerMetadata(message.metadata);
    const inverse = streamInverse(request.op);
    if (inverse) {
      if (typeof request.handle === "number") call.streamHandle = request.handle;
      // Declined readers and writers occupy the same host stream slots.
      if (!releases.empty) await releases.retry(request.handle);
    }
    if (call.cancelled) throw new EmbeddedStowError("cancelled", "worker call cancelled before execution");
    if (call.consumed) throw new EmbeddedStowError("closed", "runtime closed during stream cleanup");
    call.read = WorkerRead.forOperation(bridge.callBinary, request.op, call.budget);
    const pending = call.read
      ? bridge.callBinary(message.metadata, message.data, call.read)
      : bridge.callBinary(message.metadata, message.data);
    const result = request.op === "close" && typeof request.handle === "number"
      ? await observeClose(request.handle, pending, (handle) => {
          call.closedHandle = handle;
          retireStreams(handle);
        })
      : await pending;
    const metadata = result.metadata;
    const cleanup = acquisitionCleanup(request, metadata);
    try {
      const receipt = deliver(message, { metadata, data: result.data }, call, cleanup !== undefined);
      if (receipt && !(await receipt)) throw new EmbeddedStowError("cancelled", "worker receipt declined");
    } catch (error) {
      cancel(call);
      if (cleanup && !call.consumed) await rollback(releases, cleanup, bridge.callBinary.bind(bridge));
      throw error;
    }
  }

  function handleControl(message: unknown): void {
    if (!isRecord(message) || typeof message.id !== "number") return;
    const call = admitted.get(message.id);
    if (!call) return;
    if (message.type === "stow-cancel") cancel(call);
    if (message.type === "stow-accept") call.receipt?.(!call.cancelled);
  }

  function deliver(message: WorkerRequest, result: EmbeddedBinaryResponse, call: AdmittedCall, acquired: boolean) {
    if (call.cancelled) throw new EmbeddedStowError("cancelled", "worker call cancelled");
    const range = result.data === undefined ? undefined : byteView(result.data);
    const metadata = workerResultMetadata(result.metadata, range, call.budget, call.closedHandle);
    if (typeof metadata !== "string") throw metadata;
    const data = workerTransferData(range, "reply");
    // Register before posting so even synchronous endpoints can acknowledge delivery.
    const receipt = acquired && message.maxResponseBytes !== undefined
      ? new Promise<boolean>((resolve) => { call.receipt = resolve; }) : undefined;
    endpoint.postMessage({ type: "stow-result", id: message.id, closedHandle: call.closedHandle, metadata, data, requiresAck: !!receipt }, data ? [data.buffer] : []);
    return receipt;
  }

  function stop() {
    closed = true;
    endpoint.removeEventListener("message", receive);
    for (const call of admitted.values()) cancel(call);
  }
  endpoint.addEventListener("message", receive);
  return stop;
}

function admittedData(range?: Uint8Array) {
  const buffer = range?.buffer;
  const resizable = buffer instanceof ArrayBuffer && "resizable" in buffer && buffer.resizable;
  return workerTransferData(range, resizable ? "copy" : "reply");
}

function cancel(call: AdmittedCall): void {
  call.cancelled = true;
  call.read?.controller.abort();
  call.receipt?.(false);
}

async function rollback(
  releases: StreamReleases,
  cleanup: NonNullable<ReturnType<typeof acquisitionCleanup>>,
  send: (metadata: string) => EmbeddedBinaryResponse | Promise<EmbeddedBinaryResponse>,
) {
  const version = EMBEDDED_BINARY_PROTOCOL_VERSION;
  const metadata = JSON.stringify({ version, ...cleanup });
  const close = async () => {
    const released = await send(metadata);
    decodeEmbeddedResponse<void>(JSON.parse(released.metadata), version);
  };
  const { handle } = cleanup;
  if (!("token" in cleanup) || typeof handle !== "number") return close();
  await releases.rollback(handle, close);
}
