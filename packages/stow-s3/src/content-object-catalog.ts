import { type ContentStore, validateContent } from "./content-store.js";
import type { ContentHead, ContentRecord, ContentReference } from "./content-types.js";
import type { EmbeddedBucket, EmbeddedObject } from "./embedded.js";
import { decodeContent, isRecord } from "./project-format.js";
import { EmbeddedStowError } from "./embedded.js";

export interface CatalogEntry { id: string; object: EmbeddedObject }
export interface ObjectCatalog { formatVersion: 1; buckets: EmbeddedBucket[]; objects: CatalogEntry[] }
export interface LoadedCatalog { head: ContentHead; catalog: ObjectCatalog }
export class ContentObjectCatalog {
  private writer?: symbol | null;
  private pinned?: LoadedCatalog;
  constructor(readonly store: ContentStore, readonly headName: string) {}

  async acquireWriter() {
    const adapter = this.store.adapter;
    if (typeof adapter.acquireWriter !== "function") throw new EmbeddedStowError("persistence_unsupported", "adapter cannot exclude concurrent writers");
    const owner = adapter.acquireWriter(this.headName);
    const token = owner?.token;
    if (typeof token !== "symbol" || typeof owner.release !== "function") {
      if (typeof owner?.release === "function") owner.release();
      throw new EmbeddedStowError("persistence_unsupported", "adapter did not grant a writer token");
    }
    this.writer = token;
    const opened = () => { if (this.writer === token) this.pinned = undefined; };
    const release = () => {
      if (this.writer !== token) return;
      opened();
      // Never let a suspended session resume as an unowned direct publisher.
      this.writer = null;
      owner.release();
    };
    try {
      this.pinned = await this.load();
      for (const entry of this.pinned.catalog.objects) await this.content(entry);
      return { opened, release };
    } catch (error) {
      release();
      throw error;
    }
  }

  async load(): Promise<LoadedCatalog> {
    if (this.pinned) return this.pinned;
    const head = await this.store.adapter.getHead(this.headName);
    if (head.name !== this.headName) throw corrupt("object catalogue head differs from requested head");
    if (head.recordId === null) return { head, catalog: { formatVersion: 1, buckets: [], objects: [] } };
    const record = await this.store.adapter.getRecord(head.recordId);
    if (!record || record.id !== head.recordId) throw corrupt("object catalogue is missing");
    const value = decodeMetadata(record);
    if (!Array.isArray(value.buckets) || !Array.isArray(value.objects)) throw corrupt("invalid object catalogue");
    const buckets = value.buckets.map((item: unknown) => {
      if (!isRecord(item) || typeof item.name !== "string") throw corrupt("invalid bucket metadata");
      return { name: item.name, creationDate: typeof item.creationDate === "string" ? item.creationDate : undefined };
    });
    const objects = value.objects.map((item: unknown) => {
      if (!isRecord(item) || typeof item.id !== "string") throw corrupt("invalid object entry");
      return { id: item.id, object: decodeObject(item.object) };
    });
    const names = new Set(buckets.map((bucket) => bucket.name));
    if (names.size !== buckets.length || objects.some((entry) => !names.has(entry.object.bucket)) ||
      new Set(objects.map((entry) => JSON.stringify([entry.object.bucket, entry.object.key]))).size !== objects.length ||
      JSON.stringify([...record.references].sort()) !== JSON.stringify(objects.map((entry) => entry.id).sort())) throw corrupt("object catalogue references are inconsistent");
    return { head, catalog: { formatVersion: 1, buckets, objects } };
  }
  requireBucket(catalog: ObjectCatalog, bucket: string): void {
    if (!catalog.buckets.some((item) => item.name === bucket)) throw new EmbeddedStowError("bucket_not_found", "bucket is missing");
  }
  entry(catalog: ObjectCatalog, bucket: string, key: string): CatalogEntry {
    this.requireBucket(catalog, bucket);
    const entry = catalog.objects.find((item) => item.object.bucket === bucket && item.object.key === key);
    if (!entry) throw new EmbeddedStowError("object_not_found", "object is missing");
    return entry;
  }
  async content(entry: CatalogEntry): Promise<ContentReference> {
    const record = await this.store.adapter.getRecord(entry.id);
    if (!record || record.id !== entry.id || record.contents.length !== 1) throw corrupt("object content record is missing");
    const content = record.contents[0];
    if (!content) throw corrupt("object content is missing");
    validateContent(content);
    if (content.size !== entry.object.size) throw corrupt("object size differs from its content");
    const descriptor = decodeMetadata(record);
    if (objectIdentity(decodeObject(descriptor.object)) !== objectIdentity(entry.object)) throw corrupt("object metadata differs from its catalogue entry");
    return content;
  }
  async publish(loaded: LoadedCatalog, catalog: ObjectCatalog, stageId: string = crypto.randomUUID(), records: ContentRecord[] = []): Promise<void> {
    if (this.writer === null) throw new EmbeddedStowError("closed", "object writer was released");
    await this.store.adapter.publish({
      writer: this.writer,
      head: this.headName, expectedGeneration: loaded.head.generation, stageId,
      record: { id: crypto.randomUUID(), metadata: new TextEncoder().encode(JSON.stringify(catalog)), contents: [], references: catalog.objects.map((entry) => entry.id) },
      additionalRecords: records,
    });
  }
  record(object: EmbeddedObject, content: ContentReference): ContentRecord {
    return { id: crypto.randomUUID(), metadata: new TextEncoder().encode(JSON.stringify({ formatVersion: 1, object })), contents: [content], references: [] };
  }
}
function decodeMetadata(record: ContentRecord): Record<string, unknown> {
  let value: unknown;
  try { value = JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(record.metadata)); }
  catch { throw corrupt("invalid object metadata encoding"); }
  if (!isRecord(value) || value.formatVersion !== 1) throw corrupt("invalid object metadata format");
  return value;
}
function objectIdentity(object: EmbeddedObject): string {
  return JSON.stringify([object.bucket, object.key, object.size, object.etag, object.contentType,
    object.lastModified, Object.entries(object.metadata ?? {}).sort(([a], [b]) => a.localeCompare(b))]);
}
function decodeObject(value: unknown): EmbeddedObject {
  if (!isRecord(value) || typeof value.bucket !== "string" || typeof value.key !== "string" || !value.key ||
    typeof value.etag !== "string" || typeof value.size !== "number" || !Number.isSafeInteger(value.size) || value.size < 0) throw corrupt("invalid object metadata");
  let metadata: Record<string, string> | undefined;
  if (value.metadata !== undefined) {
    if (!isRecord(value.metadata) || !Object.values(value.metadata).every((item) => typeof item === "string")) throw corrupt("invalid user metadata");
    metadata = Object.fromEntries(Object.entries(value.metadata).map(([key, item]) => [key, String(item)]));
  }
  return { bucket: value.bucket, key: value.key, size: value.size, etag: value.etag,
    contentType: typeof value.contentType === "string" ? value.contentType : undefined,
    lastModified: typeof value.lastModified === "string" ? value.lastModified : undefined, metadata };
}
export function hostContent(value: unknown): ContentReference { return decodeContent(value); }
function corrupt(message: string): EmbeddedStowError { return new EmbeddedStowError("persistence_corrupt", message); }
