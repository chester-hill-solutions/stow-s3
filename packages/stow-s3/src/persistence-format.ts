import { byteView, isByteArray } from "./byte-view.js";
import {
  BROWSER_PERSISTENCE_FORMAT_VERSION,
  BrowserPersistenceError,
  type PersistenceChange,
  type PersistenceSnapshot,
} from "./browser-types.js";
import type { EmbeddedBucket, EmbeddedObject } from "./embedded.js";

export function normalizeSnapshot(
  value: unknown,
  fallbackGeneration = 0,
): PersistenceSnapshot {
  if (!isRecord(value)) {
    throw corrupt("persistence snapshot is not an object");
  }
  const formatVersion = value.formatVersion ?? value.version;
  if (formatVersion !== BROWSER_PERSISTENCE_FORMAT_VERSION) {
    throw corrupt(`unsupported persistence format version ${String(formatVersion)}`);
  }
  const { generation = fallbackGeneration } = value;
  if (!isGeneration(generation)) {
    throw corrupt("persistence snapshot has an invalid generation");
  }
  const { buckets: rawBuckets, objects: rawObjects } = value;
  if (!Array.isArray(rawBuckets) || !Array.isArray(rawObjects)) {
    throw corrupt("persistence snapshot has invalid collections");
  }

  const buckets = rawBuckets.map(normalizeBucket);
  const bucketNames = new Set<string>();
  for (const bucket of buckets) {
    if (bucketNames.has(bucket.name)) {
      throw corrupt(`persistence snapshot repeats bucket ${bucket.name}`);
    }
    bucketNames.add(bucket.name);
  }
  const objects = rawObjects.map(item => normalizeObject(item));
  const objectKeys = new Set<string>();
  for (const object of objects) {
    if (!bucketNames.has(object.bucket)) {
      throw corrupt(`persistence object references missing bucket ${object.bucket}`);
    }
    const key = objectKey(object.bucket, object.key);
    if (objectKeys.has(key)) {
      throw corrupt(`persistence snapshot repeats object ${object.bucket}/${object.key}`);
    }
    objectKeys.add(key);
  }
  return {
    formatVersion: BROWSER_PERSISTENCE_FORMAT_VERSION,
    generation,
    buckets,
    objects,
  };
}

export function applyChanges(
  snapshot: PersistenceSnapshot,
  changes: PersistenceChange[],
): PersistenceSnapshot {
  // Snapshot records are privately owned after normalization. Reuse unchanged
  // records; normalize only incoming changes before admitting their buffers.
  const buckets = new Map(snapshot.buckets.map((bucket) => [bucket.name, { ...bucket }]));
  const objects = new Map(
    snapshot.objects.map((object) => [objectKey(object.bucket, object.key), object]),
  );
  for (const rawChange of changes) {
    const change = normalizeChange(rawChange);
    switch (change.type) {
      case "putBucket":
        buckets.set(change.bucket.name, { ...change.bucket });
        break;
      case "deleteBucket":
        buckets.delete(change.bucket);
        deleteBucketObjects(objects, change.bucket);
        break;
      case "putObject":
        objects.set(objectKey(change.object.bucket, change.object.key), change.object);
        break;
      case "deleteObject":
        objects.delete(objectKey(change.bucket, change.key));
        break;
    }
  }
  return {
    formatVersion: BROWSER_PERSISTENCE_FORMAT_VERSION,
    generation: snapshot.generation,
    buckets: [...buckets.values()].sort((left, right) => left.name.localeCompare(right.name)),
    objects: [...objects.values()].sort(compareObjects),
  };
}

function deleteBucketObjects(
  objects: Map<string, EmbeddedObject>,
  bucket: string,
): void {
  for (const [key, object] of objects) {
    if (object.bucket === bucket) {
      objects.delete(key);
    }
  }
}

export function snapshotUsage(snapshot: PersistenceSnapshot): { bytes: number; objects: number } {
  return snapshot.objects.reduce(
    (usage, object) => ({
      bytes: usage.bytes + (object.data?.byteLength ?? 0),
      objects: usage.objects + 1,
    }),
    { bytes: 0, objects: 0 },
  );
}

export function emptySnapshot(generation: number): PersistenceSnapshot {
  return {
    formatVersion: BROWSER_PERSISTENCE_FORMAT_VERSION,
    generation,
    buckets: [],
    objects: [],
  };
}

export function normalizeChange(value: unknown): PersistenceChange {
  return prepareChange(value)();
}

// Keep a fixed span until the entire batch has passed byte admission.
export function prepareChange(value: unknown, charge?: (size: number) => void): () => PersistenceChange {
  if (!isRecord(value)) {
    throw corrupt("persistence change is not an object");
  }
  const type = value.type;
  switch (type) {
    case "putBucket":
      return () => normalizePutBucket(type, value);
    case "deleteBucket":
      return () => normalizeDeleteBucket(type, value);
    case "putObject": {
      const nested = value.object;
      const object = isRecord(nested) ? nested : value;
      const data = prepareBytes(object.data);
      const length = data.length;
      charge?.(length);
      return () => {
        if (data instanceof Uint8Array && data.length !== length) throw corrupt("persistence data changed during capture");
        return { type, object: normalizeObject(object, copyBytes(data, length)) };
      };
    }
    case "deleteObject":
      return () => normalizeDeleteObject(type, value);
    default:
      throw corrupt("persistence change has an unknown type");
  }
}

function normalizePutBucket(type: "putBucket", value: Record<string, unknown>): PersistenceChange {
  const { bucket } = value;
  const raw = isRecord(bucket) ? bucket : typeof bucket === "string" ? { name: bucket } : value;
  return { type, bucket: normalizeBucket(raw) };
}

function normalizeDeleteBucket(type: "deleteBucket", value: Record<string, unknown>): PersistenceChange {
  const { bucket } = value;
  const name = typeof bucket === "string" ? bucket : value.name;
  if (typeof name !== "string" || name.length === 0) {
    throw corrupt("persistence change has an invalid bucket name");
  }
  return { type, bucket: name };
}

function normalizeDeleteObject(type: "deleteObject", value: Record<string, unknown>): PersistenceChange {
  const { bucket, key } = value;
  if (typeof bucket !== "string" || typeof key !== "string") {
    throw corrupt("persistence change has an invalid object key");
  }
  return { type, bucket, key };
}

function normalizeBucket(value: unknown): EmbeddedBucket {
  if (!isRecord(value)) throw corrupt("persistence snapshot has an invalid bucket");
  const { name } = value;
  if (typeof name !== "string" || !name) throw corrupt("persistence snapshot has an invalid bucket");
  const { creationDate } = value;
  return typeof creationDate === "string" ? { name, creationDate } : { name };
}

function normalizeObject(value: unknown, captured?: Uint8Array): EmbeddedObject {
  if (!isRecord(value)) throw corrupt("persistence snapshot has an invalid object");
  const { bucket, key } = value;
  if (typeof bucket !== "string" || !bucket || typeof key !== "string" || !key) {
    throw corrupt("persistence snapshot has an invalid object");
  }
  const data = captured ?? copyBytes(prepareBytes(value.data));
  const { size } = value;
  if (typeof size === "number" && size !== data.byteLength) {
    throw corrupt(`persistence object ${bucket}/${key} has an invalid size`);
  }
  const { etag, contentType, metadata, lastModified } = value;
  const tags = isRecord(metadata) ? { ...metadata } : undefined;
  return {
    bucket, key, data, size: data.byteLength,
    etag: typeof etag === "string" ? etag : "",
    ...(typeof contentType === "string" ? { contentType } : {}),
    ...(isStringRecord(tags) ? { metadata: tags } : {}),
    ...(typeof lastModified === "string" ? { lastModified } : {}),
  };
}

function prepareBytes(value: unknown): Uint8Array | number[] {
  if (isByteArray(value)) return byteView(value);
  if (value instanceof ArrayBuffer) return byteView(new Uint8Array(value));
  if (ArrayBuffer.isView(value)) return new Uint8Array(value.buffer, value.byteOffset, value.byteLength);
  if (Array.isArray(value)) return value;
  throw corrupt("persistence object data is not bytes");
}

function copyBytes(data: Uint8Array | number[], length = data.length): Uint8Array {
  if (data instanceof Uint8Array) return new Uint8Array(data);
  const bytes = new Uint8Array(length);
  for (let i = 0; i < bytes.length; i++) {
    const item = data[i];
    if (item === undefined || !Number.isInteger(item) || item < 0 || item > 255) throw corrupt("persistence object data is not bytes");
    bytes[i] = item;
  }
  return bytes;
}

function isStringRecord(value: unknown): value is Record<string, string> {
  return isRecord(value) && Object.values(value).every((item) => typeof item === "string");
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

function isGeneration(value: unknown): value is number {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 0;
}

function objectKey(bucket: string, key: string): string {
  return `${bucket.length}:${bucket}${key}`;
}

function compareObjects(left: EmbeddedObject, right: EmbeddedObject): number {
  const bucketOrder = left.bucket.localeCompare(right.bucket);
  return bucketOrder === 0 ? left.key.localeCompare(right.key) : bucketOrder;
}

function corrupt(message: string): BrowserPersistenceError {
  return new BrowserPersistenceError("persistence_corrupt", message);
}
