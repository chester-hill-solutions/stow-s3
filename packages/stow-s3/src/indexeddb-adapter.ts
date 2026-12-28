import { EmbeddedStowError } from "./embedded.js";
import { PendingBudget } from "./pending-budget.js";
import { byteView } from "./byte-view.js";
import { openIndexedDatabase } from "./indexeddb-lifecycle.js";

const DATABASE_VERSION = 1;
const DEFAULT_DATABASE_NAME = "chs-stow-adapter";
const OBJECT_STORE = "objects";
const MAX_KEYS_DEFAULT = 1000;

export type IndexedDbAdapterErrorCode = "not_found" | "precondition_failed" | "invalid" | "closed" | "unsupported";

export class IndexedDbAdapterError extends Error {
  readonly code: IndexedDbAdapterErrorCode;
  constructor(code: IndexedDbAdapterErrorCode, message: string) {
    super(message);
    this.name = "IndexedDbAdapterError";
    this.code = code;
  }
}

export interface IndexedDbAdapterOptions {
  databaseName?: string;
  indexedDB?: IDBFactory;
  now?: () => number;
}

export interface AdapterObjectMetadata {
  key: string;
  size: number;
  etag: string;
  modified: string;
  contentType: string;
  metadata: Record<string, string>;
}

export interface AdapterObject {
  metadata: AdapterObjectMetadata;
  data: Uint8Array;
}

export interface AdapterPutOptions {
  contentType?: string;
  metadata?: Record<string, string>;
}

export interface AdapterCondition {
  ifMatch?: string;
  ifAbsent?: boolean;
}

export interface AdapterConditionalPutOptions extends AdapterPutOptions {
  condition: AdapterCondition;
}

export interface AdapterListOptions {
  prefix?: string;
  delimiter?: string;
  continuationToken?: string;
  startAfter?: string;
  maxKeys?: number;
}

export interface AdapterListResult {
  objects: AdapterObjectMetadata[];
  commonPrefixes: string[];
  isTruncated: boolean;
  nextContinuationToken: string;
}

interface ObjectRecord {
  bucket: string;
  key: string;
  data: ArrayBuffer;
  etag: string;
  size: number;
  modified: number;
  contentType: string;
  metadata: Record<string, string>;
}

interface Continuation {
  after?: string;
  group?: string;
}

export class IndexedDbAdapter {
  private readonly pending = new PendingBudget();
  private readonly database: IDBDatabase;
  private readonly now: () => number;
  private closed = false;

  private constructor(database: IDBDatabase, now: () => number) {
    this.database = database;
    this.now = now;
  }

  static async open(options: IndexedDbAdapterOptions = {}): Promise<IndexedDbAdapter> {
    const factory = options.indexedDB ?? globalIndexedDb();
    const database = await openIndexedDatabase(factory, {
      name: options.databaseName ?? DEFAULT_DATABASE_NAME,
      version: DATABASE_VERSION,
      failedMessage: "IndexedDB open failed",
      blockedMessage: "IndexedDB open was blocked",
      upgrade: (database) => {
        if (!database.objectStoreNames.contains(OBJECT_STORE)) {
          database.createObjectStore(OBJECT_STORE, { keyPath: ["bucket", "key"] });
        }
      },
    });
    return new IndexedDbAdapter(database, options.now ?? (() => Date.now()));
  }

  async get(bucket: string, key: string): Promise<AdapterObject> {
    const record = await this.read(bucket, key);
    if (record === undefined) {
      throw new IndexedDbAdapterError("not_found", `object not found: ${bucket}/${key}`);
    }
    return { metadata: metadataOf(record), data: new Uint8Array(record.data.slice(0)) };
  }

  async put(bucket: string, key: string, data: Uint8Array, options: AdapterPutOptions = {}): Promise<AdapterObjectMetadata> {
    return this.write(bucket, key, data, options, undefined);
  }

  async conditionalPut(
    bucket: string,
    key: string,
    data: Uint8Array,
    options: AdapterConditionalPutOptions,
  ): Promise<AdapterObjectMetadata> {
    return this.write(bucket, key, data, options, options.condition);
  }

  async delete(bucket: string, key: string): Promise<void> {
    this.assertOpen();
    await new Promise<void>((resolve, reject) => {
      const transaction = this.database.transaction(OBJECT_STORE, "readwrite");
      const store = transaction.objectStore(OBJECT_STORE);
      let missing = false;
      const request = store.get([bucket, key]);
      request.onsuccess = () => {
        if (request.result === undefined) {
          missing = true;
          return;
        }
        store.delete([bucket, key]);
      };
      transaction.oncomplete = () => {
        if (missing) reject(new IndexedDbAdapterError("not_found", `object not found: ${bucket}/${key}`));
        else resolve();
      };
      transaction.onerror = () => reject(transaction.error ?? new Error("IndexedDB delete failed"));
      transaction.onabort = () => reject(transaction.error ?? new Error("IndexedDB delete aborted"));
    });
  }

  async list(bucket: string, options: AdapterListOptions = {}): Promise<AdapterListResult> {
    this.assertOpen();
    const prefix = options.prefix ?? "";
    const delimiter = options.delimiter ?? "";
    const limit = options.maxKeys && options.maxKeys > 0 ? options.maxKeys : MAX_KEYS_DEFAULT;
    const range = listRange(bucket, prefix, options);
    if (range === undefined) {
      return { objects: [], commonPrefixes: [], isTruncated: false, nextContinuationToken: "" };
    }
    return new Promise<AdapterListResult>((resolve, reject) => {
      const transaction = this.database.transaction(OBJECT_STORE, "readonly");
      const store = transaction.objectStore(OBJECT_STORE);
      const objects: AdapterObjectMetadata[] = [];
      const prefixes: string[] = [];
      let lastKey = "";
      let lastGroup = "";
      let truncated = false;
      const request = store.openCursor(range);
      request.onsuccess = () => {
        const cursor = request.result;
        if (cursor === null) return;
        const record = cursor.value as ObjectRecord;
        if (objects.length + prefixes.length >= limit) {
          truncated = true;
          return;
        }
        const group = delimiter === "" ? "" : groupOf(record.key, prefix, delimiter);
        if (group !== "") {
          if (!prefixes.includes(group)) prefixes.push(group);
          lastGroup = group;
          lastKey = "";
          const next = prefixEnd(group);
          if (next !== undefined) cursor.continue([bucket, next]);
          return;
        }
        objects.push(metadataOf(record));
        lastKey = record.key;
        lastGroup = "";
        cursor.continue();
      };
      transaction.oncomplete = () => {
        resolve({
          objects,
          commonPrefixes: prefixes,
          isTruncated: truncated,
          nextContinuationToken: truncated ? encodeContinuation(lastKey, lastGroup) : "",
        });
      };
      transaction.onerror = () => reject(transaction.error ?? new Error("IndexedDB list failed"));
      transaction.onabort = () => reject(transaction.error ?? new Error("IndexedDB list aborted"));
    });
  }

  close(): void {
    if (this.closed) return;
    this.closed = true;
    this.database.close();
  }

  private async read(bucket: string, key: string): Promise<ObjectRecord | undefined> {
    this.assertOpen();
    return new Promise<ObjectRecord | undefined>((resolve, reject) => {
      const transaction = this.database.transaction(OBJECT_STORE, "readonly");
      const request = transaction.objectStore(OBJECT_STORE).get([bucket, key]);
      request.onsuccess = () => resolve(request.result as ObjectRecord | undefined);
      request.onerror = () => reject(request.error ?? new Error("IndexedDB read failed"));
    });
  }

  private async write(
    bucket: string,
    key: string,
    data: Uint8Array,
    options: AdapterPutOptions,
    condition: AdapterCondition | undefined,
  ): Promise<AdapterObjectMetadata> {
    this.assertOpen();
    const view = byteView(data);
    const size = view.byteLength;
    if (!this.pending.reserve(size)) throw new EmbeddedStowError("backpressure", "pending write limit reached");
    try { return await this.publish(bucket, key, new Uint8Array(view).buffer, options, condition && { ifMatch: condition.ifMatch, ifAbsent: condition.ifAbsent }); }
    finally { this.pending.release(size); }
  }

  private publish(
    bucket: string, key: string, bytes: ArrayBuffer, options: AdapterPutOptions, condition: AdapterCondition | undefined,
  ): Promise<AdapterObjectMetadata> {
    const contentType = options.contentType ?? "";
    const metadata = { ...options.metadata };
    return digest(bytes).then((etag) => new Promise<AdapterObjectMetadata>((resolve, reject) => {
      const transaction = this.database.transaction(OBJECT_STORE, "readwrite");
      const store = transaction.objectStore(OBJECT_STORE);
      const record: ObjectRecord = {
        bucket, key, data: bytes, etag, size: bytes.byteLength, modified: this.now(), contentType, metadata,
      };
      let refusal: IndexedDbAdapterError | undefined;
      const publish = () => {
        if (refusal !== undefined) return;
        store.put(record);
      };
      if (condition === undefined) {
        publish();
      } else {
        const current = store.get([bucket, key]);
        current.onsuccess = () => {
          const existing = current.result as ObjectRecord | undefined;
          if (condition.ifAbsent === true && existing !== undefined) {
            refusal = new IndexedDbAdapterError("precondition_failed", `object already exists: ${bucket}/${key}`);
          } else if (condition.ifMatch !== undefined && existing?.etag !== condition.ifMatch) {
            refusal = new IndexedDbAdapterError("precondition_failed", `entity tag does not match: ${bucket}/${key}`);
          }
          publish();
        };
      }
      transaction.oncomplete = () => {
        if (refusal !== undefined) reject(refusal);
        else resolve(metadataOf(record));
      };
      transaction.onerror = () => reject(transaction.error ?? new Error("IndexedDB write failed"));
      transaction.onabort = () => reject(transaction.error ?? new Error("IndexedDB write aborted"));
    }));
  }

  private assertOpen(): void {
    if (this.closed) throw new IndexedDbAdapterError("closed", "persistence adapter is closed");
  }
}

function globalIndexedDb(): IDBFactory {
  const factory = (globalThis as { indexedDB?: IDBFactory }).indexedDB;
  if (factory === undefined) {
    throw new IndexedDbAdapterError("unsupported", "IndexedDB is not available in this host");
  }
  return factory;
}

function metadataOf(record: ObjectRecord): AdapterObjectMetadata {
  return {
    key: record.key,
    size: record.size,
    etag: record.etag,
    modified: new Date(record.modified).toISOString(),
    contentType: record.contentType,
    metadata: { ...record.metadata },
  };
}

function groupOf(key: string, prefix: string, delimiter: string): string {
  const relative = key.slice(prefix.length);
  const index = relative.indexOf(delimiter);
  return index === -1 ? "" : prefix + relative.slice(0, index + delimiter.length);
}

function listRange(bucket: string, prefix: string, options: AdapterListOptions): IDBKeyRange | undefined {
  const continuation = decodeContinuation(options.continuationToken);
  const after = continuation.after ?? (options.startAfter || undefined);
  let lower = prefix;
  let lowerOpen = false;
  if (continuation.group !== undefined) {
    const next = prefixEnd(continuation.group);
    if (next === undefined) return undefined;
    if (next > lower) lower = next;
  } else if (after !== undefined && after >= lower) {
    lower = after;
    lowerOpen = true;
  }
  const end = prefixEnd(prefix);
  if (end !== undefined && lower >= end) return undefined;
  // An array key sorts after every string and keeps an open-ended range in this bucket.
  return IDBKeyRange.bound([bucket, lower], [bucket, end ?? []], lowerOpen, true);
}

function prefixEnd(prefix: string): string | undefined {
  for (let index = prefix.length - 1; index >= 0; index--) {
    const code = prefix.charCodeAt(index);
    if (code < 0xffff) return prefix.slice(0, index) + String.fromCharCode(code + 1);
  }
  return undefined;
}

function encodeContinuation(after: string, group: string): string {
  const value: Continuation = group !== "" ? { group } : { after };
  // Keep the existing Latin-1 token format and escape code units outside btoa's range.
  const json = JSON.stringify(value).replace(/[\u0100-\uffff]/g, (unit) => "\\u" + unit.charCodeAt(0).toString(16).padStart(4, "0"));
  return btoa(json).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

function decodeContinuation(token: string | undefined): Continuation {
  if (token === undefined || token === "") return {};
  const normalized = token.replace(/-/g, "+").replace(/_/g, "/");
  try {
    const parsed: unknown = JSON.parse(atob(normalized));
    if (typeof parsed !== "object" || parsed === null) throw new Error("not an object");
    const value = parsed as { after?: unknown; group?: unknown };
    if (typeof value.after !== "string" && typeof value.group !== "string") throw new Error("empty continuation");
    return { after: typeof value.after === "string" ? value.after : undefined, group: typeof value.group === "string" ? value.group : undefined };
  } catch {
    throw new IndexedDbAdapterError("invalid", "continuation token is not valid for this adapter");
  }
}

async function digest(data: ArrayBuffer): Promise<string> {
  const subtle = globalThis.crypto?.subtle;
  if (subtle === undefined) {
    throw new IndexedDbAdapterError("unsupported", "SHA-256 is not available in this host");
  }
  const buffer = await subtle.digest("SHA-256", data);
  return [...new Uint8Array(buffer)].map((byte) => byte.toString(16).padStart(2, "0")).join("");
}
