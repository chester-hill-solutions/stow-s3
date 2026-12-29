import { StreamReleases } from "./stream-releases.js";
import { EmbeddedStowError, fromBridgeObject, type BridgeObject, type EmbeddedObject, type EmbeddedPutOptions } from "./embedded.js";
import { WorkerStreamReceipt } from "./worker-protocol.js";
import type { WorkerCallOptions } from "./worker-host.js";
import { abortable, streamParts } from "./stream-parts.js";

export const EMBEDDED_STREAM_CHUNK_BYTES = 256 * 1024;

export interface EmbeddedStreamPutOptions extends EmbeddedPutOptions {
  size: number;
  signal?: AbortSignal;
}

export interface EmbeddedObjectStream {
  object: EmbeddedObject;
  chunks: AsyncIterable<Uint8Array>;
  close(): Promise<void>;
}

export interface AsyncOperationInvoker {
  <T>(request: Record<string, unknown>, data?: Uint8Array, options?: WorkerCallOptions): Promise<T>;
}

function readerObject(raw: BridgeObject, bucket: string, key: string): EmbeddedObject {
  if (raw?.bucket !== bucket || raw.key !== key || !Number.isSafeInteger(raw.size) || raw.size < 0 || typeof raw.etag !== "string") {
    throw new EmbeddedStowError("protocol", "object stream returned invalid metadata");
  }
  return fromBridgeObject(raw);
}

export class EmbeddedStreamOperations {
  private releases = new StreamReleases();
  private recovering = false;

  constructor(private readonly invoke: AsyncOperationInvoker, private readonly handle: number, private readonly cancellableAcquisitions = false) {}

  retire(): void {
    this.releases.retire(this.handle);
    this.releases = new StreamReleases();
  }

  // Keep one retry owner even when its caller aborts. Never queue payloads
  // behind a stalled unpin or put a normal acquisition behind a later close.
  private async recover(): Promise<void> {
    if (this.recovering) throw new EmbeddedStowError("backpressure", "stream cleanup in progress");
    this.recovering = true;
    try { await this.releases.retry(this.handle); }
    finally { this.recovering = false; }
  }

  private async acquire<T>(request: Record<string, unknown>, signal?: AbortSignal): Promise<{ grant: T; receipt?: WorkerStreamReceipt }> {
    signal?.throwIfAborted();
    // Readers and writers compete for the same runtime slots.
    if (!this.releases.empty) {
      if (signal) await abortable(() => this.recover(), signal);
      else await this.recover();
      signal?.throwIfAborted();
    }
    // Direct hosts must return the token so the stream can release it on abort.
    if (!signal || !this.cancellableAcquisitions) return { grant: await this.invoke<T>(request) };
    const receipt = new WorkerStreamReceipt(signal);
    try {
      return { grant: await this.invoke<T>(request, undefined, receipt), receipt };
    } catch (error) {
      receipt.settle?.(false);
      if (error instanceof EmbeddedStowError && error.code === "cancelled") signal.throwIfAborted();
      throw error;
    }
  }

  async put(bucket: string, key: string, source: Uint8Array | AsyncIterable<Uint8Array>, options: EmbeddedStreamPutOptions): Promise<EmbeddedObject> {
    const { size, signal, ...putOptions } = options;
    if (!Number.isSafeInteger(size) || size < 0) throw new RangeError("stream size must be a non-negative safe integer");
    const { grant: { token }, receipt } = await this.acquire<{ token: string }>({ op: "openObjectWrite", bucket, key, size, ...putOptions }, signal);
    const owner = this.releases;
    receipt?.handoff();
    let written = 0;
    try {
      for await (const part of streamParts(source, signal)) {
        signal?.throwIfAborted();
        if (written + part.byteLength > size) throw new RangeError("stream exceeds declared size or contains invalid bytes");
        for (let offset = 0; offset < part.byteLength; offset += EMBEDDED_STREAM_CHUNK_BYTES) {
          // Buffer.slice aliases its input. Transfer only an owned, bounded copy.
          const chunk = new Uint8Array(part.subarray(offset, offset + EMBEDDED_STREAM_CHUNK_BYTES));
          const length = chunk.byteLength;
          await this.invoke<void>({ op: "writeObjectChunk", token }, chunk, { signal, transfer: true });
          signal?.throwIfAborted();
          written += length;
        }
      }
      signal?.throwIfAborted();
      if (written !== size) throw new RangeError("stream differs from declared size");
      const object = await this.invoke<BridgeObject>({ op: "commitObjectWrite", token }, undefined, { signal });
      return fromBridgeObject(object);
    } catch (error) {
      try { await this.abortWriter(owner, token); }
      catch (cleanupError) { throw new AggregateError([error, cleanupError], "stream write and cleanup both failed", { cause: cleanupError }); }
      throw error;
    }
  }

  async openRead(bucket: string, key: string, options: { signal?: AbortSignal } = {}): Promise<EmbeddedObjectStream> {
    const { signal } = options;
    const { grant, receipt } = await this.acquire<{ token: string; object: BridgeObject }>({ op: "openObjectRead", bucket, key }, signal);
    const token = grant?.token;
    if (typeof token !== "string" || !token) {
      receipt?.settle?.(false);
      throw new EmbeddedStowError("protocol", "object stream returned no reader token");
    }
    let object: EmbeddedObject;
    try {
      signal?.throwIfAborted();
      object = readerObject(grant.object, bucket, key);
    } catch (error) {
      if (receipt?.settle) receipt.settle(false);
      else await this.releases.rollback(this.handle, () => this.cleanup("closeObjectRead", token));
      throw error;
    }
    // Share pending and successful cleanup. Only a failed release permits retry.
    let completion: Promise<void> | undefined;
    const close = () => completion ??= this.cleanup("closeObjectRead", token).catch((error: unknown) => {
      completion = undefined;
      throw error;
    });
    const invoke = this.invoke;
    const chunks = (async function* () {
      let read = 0;
      try {
        while (!completion && read < object.size) {
          options.signal?.throwIfAborted();
          const length = Math.min(EMBEDDED_STREAM_CHUNK_BYTES, object.size - read);
          const result = await invoke<{ eof: boolean; data?: Uint8Array }>({ op: "readObjectChunk", token, length }, undefined, options);
          options.signal?.throwIfAborted();
          if (result.data === undefined || result.data.byteLength === 0 || result.data.byteLength > length) {
            throw new EmbeddedStowError("protocol", "object stream returned an invalid chunk");
          }
          read += result.data.byteLength;
          yield result.data;
          if (result.eof && read !== object.size) throw new EmbeddedStowError("protocol", "object stream ended before its declared size");
        }
      } finally {
        await close();
      }
    })();
    receipt?.handoff();
    return { object, chunks, close };
  }

  private async abortWriter(owner: StreamReleases, token: string): Promise<void> {
    if (owner !== this.releases) return;
    const abort = () => this.cleanup("abortObjectWrite", token);
    try { await abort(); }
    catch (error) {
      if (!(error instanceof EmbeddedStowError && error.code === "backpressure")) throw error;
      // The control was never admitted. Keep only the token for the next
      // acquisition, unless reset or terminal close retired this owner.
      if (owner === this.releases) owner.defer(this.handle, abort);
    }
  }

  private async cleanup(op: string, token: string): Promise<void> {
    try { await this.invoke<void>({ op, token }); } catch (error) {
      // A closed host/runtime has already released resources. Admission and
      // persistence failures still need acknowledgement or a caller retry.
      if (!(error instanceof EmbeddedStowError && error.code === "closed")) throw error;
    }
  }
}
