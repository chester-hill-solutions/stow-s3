import { withCleanup } from "./runtime-failure.js";
import { PendingBudget } from "./pending-budget.js";
import { byteLengthOf, byteView, isByteArray } from "./byte-view.js";
import { BrowserPersistenceError } from "./browser-types.js";
import { streamParts } from "./stream-parts.js";
import type {
  ContentAdapter, ContentReference, ContentStageOptions, ContentStoreOptions,
  ContentUsage, StagedContent,
} from "./content-types.js";

function fixedBuffer(bytes: Uint8Array): bytes is Uint8Array<ArrayBuffer> {
  const buffer = Reflect.get(Uint8Array.prototype, "buffer", bytes);
  return buffer instanceof ArrayBuffer && !Reflect.get(ArrayBuffer.prototype, "resizable", buffer);
}

export async function contentHash(bytes: Uint8Array): Promise<string> {
  // WebCrypto snapshots ordinary fixed views. Normalize shared and resizable stores.
  byteLengthOf(bytes);
  const digest = await globalThis.crypto.subtle.digest("SHA-256", fixedBuffer(bytes) ? bytes : new Uint8Array(bytes));
  return Array.from(new Uint8Array(digest), (value) => value.toString(16).padStart(2, "0")).join("");
}

// Queued puts take their snapshot at submission. Only this class can supply
// an owned span; consuming it through either path exhausts the same input.
export class ContentSnapshot implements AsyncIterable<Uint8Array> {
  #bytes?: Uint8Array;
  constructor(input: Uint8Array) { this.#bytes = new Uint8Array(input); }

  static take(input: ContentSnapshot): Uint8Array {
    const bytes = input.#bytes;
    if (!bytes) throw new TypeError("content snapshot already consumed");
    input.#bytes = undefined;
    return bytes;
  }

  async *[Symbol.asyncIterator]() { yield ContentSnapshot.take(this); }
}

const stageBudgets = new WeakMap<ContentAdapter, PendingBudget>();

export class ContentStore {
  private readonly chunkBytes: number;
  private readonly cacheLimit: number;
  private readonly cache = new Map<string, Uint8Array>();
  private cacheBytes = 0;
  private readonly loading = new Map<string, { sizes: Set<number>; bytes: Promise<Uint8Array> }>();

  constructor(readonly adapter: ContentAdapter, options: ContentStoreOptions = {}) {
    this.chunkBytes = options.chunkBytes ?? 1024 * 1024;
    this.cacheLimit = options.cacheBytes ?? 64 * 1024 * 1024;
    if (!Number.isSafeInteger(this.chunkBytes) || this.chunkBytes < 1 ||
        !Number.isSafeInteger(this.cacheLimit) || this.cacheLimit < 0) {
      throw new RangeError("chunkBytes must be positive and cacheBytes must be non-negative integers");
    }
  }

  async stage(input: Uint8Array | AsyncIterable<Uint8Array>, options: ContentStageOptions = {}): Promise<StagedContent> {
    const { signal, stageId: suppliedStage } = options;
    signal?.throwIfAborted();
    const owned = input instanceof ContentSnapshot;
    const view = owned ? ContentSnapshot.take(input) : isByteArray(input) ? byteView(input) : undefined;
    // Streams need one rechunking buffer; their total length remains unbounded.
    const bytes = view?.byteLength ?? this.chunkBytes;
    let pending = stageBudgets.get(this.adapter);
    if (!pending) { pending = new PendingBudget(); stageBudgets.set(this.adapter, pending); }
    const stageId = suppliedStage ?? globalThis.crypto.randomUUID();
    if (!pending.reserve(bytes, 1, this.chunkBytes)) throw new BrowserPersistenceError("quota_exceeded", "pending stage limit reached");
    try {
      const source = view ? (owned ? view : new Uint8Array(view)) : input;
      return await this.stageChunks(source, stageId, signal);
    } catch (error) {
      if (suppliedStage === undefined) {
        try { await this.adapter.releaseStage(stageId); }
        catch (cleanup) { throw withCleanup(error, cleanup); }
      }
      throw error;
    } finally { pending.release(bytes); }
  }

  private async stageChunks(source: Uint8Array | AsyncIterable<Uint8Array>, stageId: string, signal?: AbortSignal): Promise<StagedContent> {
    const content: ContentReference = { size: 0, chunks: [] };
    for await (const bytes of fixedChunks(source, this.chunkBytes, signal)) {
      const hash = await contentHash(bytes);
      signal?.throwIfAborted();
      const size = bytes.byteLength;
      await this.adapter.stageChunk(stageId, hash, bytes);
      signal?.throwIfAborted();
      content.chunks.push({ hash, size });
      content.size += size;
    }
    signal?.throwIfAborted();
    return { stageId, content };
  }

  async *stream(content: ContentReference, options: { start?: number; end?: number; signal?: AbortSignal } = {}): AsyncIterable<Uint8Array> {
    const { start = 0, end = content.size, signal } = options;
    const parts = readParts(content, start, end);
    if (parts.length === 0 && content.size > 0) signal?.throwIfAborted();
    for (const { hash, size, from, to } of parts) {
      signal?.throwIfAborted();
      const bytes = await this.loadChunk(hash, size);
      signal?.throwIfAborted();
      yield bytes.slice(from, to);
    }
  }

  async readRange(content: ContentReference, start = 0, end = content.size): Promise<Uint8Array> {
    const parts = readParts(content, start, end);
    const result = new Uint8Array(end - start);
    let offset = 0;
    for (const { hash, size, from, to } of parts) {
      const bytes = await this.loadChunk(hash, size);
      result.set(bytes.subarray(from, to), offset);
      offset += to - from;
    }
    return result;
  }

  async usage(): Promise<ContentUsage> {
    return { ...await this.adapter.usage(), cacheBytes: this.cacheBytes };
  }

  clearCache(): void { this.cache.clear(); this.loading.clear(); this.cacheBytes = 0; }

  private async loadChunk(hash: string, size: number): Promise<Uint8Array> {
    const cached = this.cache.get(hash);
    if (cached !== undefined) {
      if (cached.byteLength !== size) throw corrupt("content chunk length differs");
      this.cache.delete(hash);
      this.cache.set(hash, cached);
      return cached;
    }
    let pending = this.loading.get(hash);
    if (pending) {
      pending.sizes.add(size);
    } else {
      const sizes = new Set([size]);
      pending = { sizes, bytes: this.fetchChunk(hash, sizes) };
      this.loading.set(hash, pending);
    }
    const bytes = await pending.bytes;
    if (bytes.byteLength !== size) throw corrupt("content chunk length differs");
    return bytes;
  }

  private async fetchChunk(hash: string, sizes: Set<number>): Promise<Uint8Array> {
    try {
      // Install the shared pending entry before invoking a possibly throwing adapter.
      const loaded = await Promise.resolve().then(() => this.adapter.getChunk(hash));
      const bytes = admittedChunk(loaded, sizes);
      if (await contentHash(bytes) !== hash) throw corrupt("content chunk is missing or damaged");
      // clearCache can retire this read and start another for the same hash.
      if (this.loading.get(hash)?.sizes === sizes) this.remember(hash, bytes);
      return bytes;
    } finally {
      if (this.loading.get(hash)?.sizes === sizes) this.loading.delete(hash);
    }
  }

  private remember(hash: string, bytes: Uint8Array): void {
    if (bytes.byteLength > this.cacheLimit) return;
    while (this.cacheBytes + bytes.byteLength > this.cacheLimit) {
      const first = this.cache.entries().next().value;
      if (first === undefined) break;
      this.cache.delete(first[0]);
      this.cacheBytes -= first[1].byteLength;
    }
    this.cache.set(hash, bytes);
    this.cacheBytes += bytes.byteLength;
  }
}

type ReadPart = { hash: string; size: number; from: number; to: number };

// Only retain intersecting descriptors. Validate all of them, and fix the
// selected identities and extents before the first adapter call can suspend.
function readParts(content: ContentReference, start: number, end: number): ReadPart[] {
  const { size: expected, chunks } = content;
  const valid = Number.isSafeInteger(start) && Number.isSafeInteger(end) && start >= 0 && end >= start && end <= expected;
  const parts: ReadPart[] = [];
  checkContent({ size: expected, chunks }, !valid || start === end ? undefined : (hash, size, offset) => {
    if (offset < end && offset + size > start) {
      parts.push({ hash, size, from: Math.max(0, start - offset), to: Math.min(size, end - offset) });
    }
  });
  if (!valid) throw new RangeError("invalid content range");
  return parts;
}

export function validateContent(content: ContentReference): void {
  checkContent(content);
}

function checkContent({ size: expected, chunks }: ContentReference, visit?: (hash: string, size: number, offset: number) => void): void {
  if (!Number.isSafeInteger(expected) || expected < 0 || !Array.isArray(chunks)) throw corrupt("invalid content descriptor");
  let total = 0;
  for (const { hash, size } of chunks) {
    if (typeof hash !== "string" || !/^[a-f0-9]{64}$/.test(hash) || !Number.isSafeInteger(size) || size < 1) throw corrupt("invalid content chunk descriptor");
    visit?.(hash, size, total);
    total += size;
  }
  if (!Number.isSafeInteger(total) || total !== expected) throw corrupt("invalid content size");
}

function admittedChunk(loaded: Uint8Array | null, sizes: Set<number>): Uint8Array {
  if (loaded) {
    try {
      const bytes = byteView(loaded);
      if (sizes.has(bytes.byteLength)) return new Uint8Array(bytes);
    } catch (error) {
      if (!(error instanceof TypeError)) throw error;
    }
  }
  throw corrupt("content chunk is missing or damaged");
}

function ensureCapacity(buffer: Uint8Array | undefined, filled: number, length: number, size: number): Uint8Array {
  const required = filled + length;
  if (buffer && required <= buffer.length) return buffer;
  const capacity = Math.min(size, Math.max(required, (buffer?.length ?? 0) * 2));
  const next = new Uint8Array(capacity);
  if (buffer) next.set(buffer.subarray(0, filled));
  return next;
}

async function* fixedChunks(input: Uint8Array | AsyncIterable<Uint8Array>, size: number, signal?: AbortSignal): AsyncIterable<Uint8Array> {
  // stage already owns the input snapshot. A final short chunk needs no scratch.
  if (input instanceof Uint8Array) {
    for (let offset = 0; offset < input.length; offset += size) {
      signal?.throwIfAborted();
      yield input.length <= size ? input : input.slice(offset, offset + size);
    }
    return;
  }
  let buffer: Uint8Array | undefined;
  let filled = 0;
  for await (const part of streamParts(input, signal)) {
    signal?.throwIfAborted();
    let offset = 0;
    while (offset < part.byteLength) {
      const length = Math.min(size - filled, part.byteLength - offset);
      buffer = ensureCapacity(buffer, filled, length, size);
      buffer.set(part.subarray(offset, offset + length), filled);
      offset += length;
      filled += length;
      if (filled === size) {
        yield buffer;
        buffer = undefined;
        filled = 0;
      }
    }
  }
  signal?.throwIfAborted();
  if (buffer) yield filled === buffer.length ? buffer : buffer.slice(0, filled);
}

function corrupt(message: string): BrowserPersistenceError { return new BrowserPersistenceError("persistence_corrupt", message); }
