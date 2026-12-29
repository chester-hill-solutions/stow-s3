import { byteView } from "./byte-view.js";
import {
  EmbeddedStow,
  type EmbeddedBucket,
  type EmbeddedCapabilities,
  type EmbeddedHost,
  type EmbeddedListOptions,
  type EmbeddedObject,
  type EmbeddedObjectPage,
  type EmbeddedPutOptions,
  type EmbeddedStowOptions,
  type EmbeddedUsage,
} from "./embedded.js";
import {
  BrowserPersistenceError,
  type BrowserObjectMutation,
  type PersistenceAdapter,
  type PersistenceSnapshot,
  type PersistenceChange,
  type PersistentEmbeddedStowOptions,
  validatePersistenceNamespace,
} from "./browser-types.js";
import {
  applyChanges,
  emptySnapshot,
  normalizeSnapshot,
  replaySnapshot,
} from "./snapshot-replay.js";
import { normalizeChange } from "./persistence-format.js";
import { batchSlots, PendingBudget } from "./pending-budget.js";
import {
  normalizePersistenceError,
  restoreSnapshot,
  validateGeneration,
  validateQuotaOptions,
  validateSnapshotQuota,
  verifyRestored,
} from "./browser-validation.js";

type ProfileState = "open" | "closing" | "closed" | "poisoned";

function capturePut(data: Uint8Array, options?: EmbeddedPutOptions) {
  return {
    data: new Uint8Array(data),
    options: {
      contentType: options?.contentType,
      metadata: { ...options?.metadata },
      ifMatch: options?.ifMatch,
      ifNoneMatch: options?.ifNoneMatch,
    },
  };
}

export class BrowserEmbeddedStow {
  private state: ProfileState = "open";
  private tail: Promise<void> = Promise.resolve();
  private closePromise: Promise<void> | undefined;
  private durableSnapshot: PersistenceSnapshot;
  private readonly pendingWrites: PendingBudget;

  private constructor(
    private readonly embedded: EmbeddedStow,
    private readonly adapter: PersistenceAdapter,
    private readonly namespace: string,
    durableSnapshot: PersistenceSnapshot,
  ) {
    this.durableSnapshot = durableSnapshot;
    this.pendingWrites = new PendingBudget(embedded.capabilities().maxBytes || undefined);
  }

  static open(
    host: EmbeddedHost,
    options: PersistentEmbeddedStowOptions,
  ): Promise<BrowserEmbeddedStow> {
    return openBrowserEmbeddedStow(host, options);
  }

  static async create(
    host: EmbeddedHost,
    adapter: PersistenceAdapter,
    namespace: string,
    options: EmbeddedStowOptions = {},
  ): Promise<BrowserEmbeddedStow> {
    validatePersistenceNamespace(namespace);
    validateQuotaOptions(options);
    let adapterOpened = false;
    let embedded: EmbeddedStow | undefined;
    try {
      await adapter.open(namespace);
      adapterOpened = true;
      const loaded = await adapter.load(namespace);
      const durable = loaded === null || loaded === undefined
        ? emptySnapshot(0)
        : normalizeSnapshot(loaded);
      validateSnapshotQuota(durable, options);
      embedded = EmbeddedStow.open(host, options);
      replaySnapshot(embedded, durable);
      verifyRestored(embedded, durable);
      return new BrowserEmbeddedStow(embedded, adapter, namespace, durable);
    } catch (error) {
      if (embedded !== undefined) {
        try {
          embedded.close();
        } catch {
          // Preserve the original open failure.
        }
      }
      if (adapterOpened) {
        try {
          await adapter.close();
        } catch {
          // Preserve the original open failure.
        }
      }
      throw normalizePersistenceError(error);
    }
  }

  get handle(): number {
    return this.embedded.handle;
  }

  capabilities(): Promise<EmbeddedCapabilities> {
    return this.enqueue(() => {
      const capabilities = this.embedded.capabilities();
      return {
        ...capabilities,
        backend: "indexeddb",
        persistent: true,
        multipart: false,
        upstream: false,
      };
    });
  }

  usage(): Promise<EmbeddedUsage> {
    return this.enqueue(() => this.embedded.usage());
  }

  createBucket(bucket: string): Promise<void> {
    return this.enqueue(async () => {
      await this.persistMutation(
        () => {
          this.embedded.createBucket(bucket);
          return this.embedded.listBuckets().find((item) => item.name === bucket) ?? { name: bucket };
        },
        (created) => [{ type: "putBucket", bucket: created }],
      );
    });
  }

  deleteBucket(bucket: string): Promise<void> {
    return this.enqueue(() => this.persistMutation(
      () => {
        this.embedded.deleteBucket(bucket);
        return undefined;
      },
      () => [{ type: "deleteBucket", bucket }],
    ));
  }

  listBuckets(): Promise<EmbeddedBucket[]> {
    return this.enqueue(() => this.embedded.listBuckets());
  }

  async putObject(
    bucket: string,
    key: string,
    data: Uint8Array,
    options: EmbeddedPutOptions = {},
  ): Promise<EmbeddedObject> {
    if (this.state !== "open") throw this.stateError();
    const view = byteView(data);
    return this.withPendingWrites(view.byteLength, 1, () => {
      const captured = capturePut(view, options);
      return this.enqueue(() => this.persistMutation(
        () => this.embedded.putObject(bucket, key, captured.data, captured.options),
        (object) => [{
          type: "putObject",
          object: { ...object, bucket, key, data: captured.data },
        }],
      ));
    });
  }

  getObject(bucket: string, key: string): Promise<EmbeddedObject> {
    return this.enqueue(() => this.embedded.getObject(bucket, key));
  }

  headObject(bucket: string, key: string): Promise<EmbeddedObject> {
    return this.enqueue(() => this.embedded.headObject(bucket, key));
  }

  listObjects(bucket: string, options: EmbeddedListOptions = {}): Promise<EmbeddedObjectPage> {
    return this.enqueue(() => this.embedded.listObjects(bucket, options));
  }

  deleteObject(bucket: string, key: string): Promise<void> {
    return this.enqueue(() => this.persistMutation(
      () => {
        this.embedded.deleteObject(bucket, key);
        return undefined;
      },
      () => [{ type: "deleteObject", bucket, key }],
    ));
  }

  /** Atomically save related objects (for example, a revision and its history record). */
  async writeBatch(mutations: BrowserObjectMutation[]): Promise<void> {
    if (this.state !== "open") throw this.stateError();
    const count = mutations.length;
    if (count > 65_536) throw new BrowserPersistenceError("quota_exceeded", "browser batch too large");
    const captured: BrowserObjectMutation[] = [];
    let bytes = 0;
    for (let i = 0; i < count; i++) {
      const mutation = mutations[i];
      if (!mutation) throw new TypeError("missing browser mutation");
      const { type, bucket, key } = mutation;
      if (type === "delete") {
        captured.push({ type, bucket, key });
      } else {
        const data = byteView(mutation.data);
        bytes += data.byteLength;
        captured.push({ type: "put", bucket, key, data, options: mutation.options });
      }
    }
    return this.withPendingWrites(bytes, batchSlots(count), () => {
      for (const change of captured) {
        if (change.type === "put") Object.assign(change, capturePut(change.data, change.options));
      }
      return this.enqueue(async () => {
        await this.persistMutation(
          () => captured.map((mutation): PersistenceChange => {
            const { bucket, key } = mutation;
            if (mutation.type === "delete") {
              this.embedded.deleteObject(bucket, key);
              return { type: "deleteObject", bucket, key };
            }
            const object = this.embedded.putObject(bucket, key, mutation.data, mutation.options);
            return { type: "putObject", object: { ...object, bucket, key, data: mutation.data } };
          }),
          (changes) => changes,
        );
      });
    });
  }

  copyObject(
    sourceBucket: string,
    sourceKey: string,
    destinationBucket: string,
    destinationKey: string,
  ): Promise<EmbeddedObject> {
    return this.enqueue(() => this.persistMutation(
      () => this.embedded.copyObject(
        sourceBucket,
        sourceKey,
        destinationBucket,
        destinationKey,
      ),
      (object) => [{
        type: "putObject",
        object: this.completeObject(destinationBucket, destinationKey, object),
      }],
    ));
  }

  async reset(): Promise<void> {
    await this.enqueue(() => this.resetInternal());
  }

  close(): Promise<void> {
    if (this.closePromise !== undefined) {
      return this.closePromise;
    }
    this.state = "closing";
    this.closePromise = this.tail
      .then(() => this.closeResources())
      .finally(() => {
        this.state = "closed";
      });
    return this.closePromise;
  }

  private async withPendingWrites<T>(bytes: number, items: number, write: () => Promise<T>): Promise<T> {
    if (this.state !== "open") throw this.stateError();
    if (!this.pendingWrites.reserve(bytes, items)) {
      throw new BrowserPersistenceError("quota_exceeded", "pending browser write limit exceeded");
    }
    try {
      return await write();
    } finally {
      this.pendingWrites.release(bytes, items);
    }
  }

  private enqueue<T>(operation: () => T | Promise<T>): Promise<T> {
    if (this.state !== "open") {
      return Promise.reject(this.stateError());
    }
    const result = this.tail.then(operation);
    this.tail = result.then(
      () => undefined,
      () => undefined,
    );
    return result;
  }

  private async persistMutation<T>(
    mutate: () => T,
    changesForResult: (result: T) => PersistenceChange[],
  ): Promise<T> {
    let nextSnapshot: PersistenceSnapshot;
    try {
      const result = mutate();
      const changes = changesForResult(result);
      nextSnapshot = applyChanges(this.durableSnapshot, changes);
      const generation = await this.adapter.commit(
        this.namespace,
        this.durableSnapshot.generation,
        changes.map(normalizeChange),
      );
      validateGeneration(generation);
      this.durableSnapshot = { ...nextSnapshot, generation };
      return result;
    } catch (error) {
      if (!(await this.recoverDurableState())) {
        throw new BrowserPersistenceError(
          "persistence_error",
          "persistence commit failed and durable state could not be restored",
        );
      }
      throw normalizePersistenceError(error);
    }
  }

  private async resetInternal(): Promise<void> {
    let memoryReset = false;
    try {
      this.embedded.reset();
      memoryReset = true;
      const generation = await this.adapter.clear(
        this.namespace,
        this.durableSnapshot.generation,
      );
      validateGeneration(generation);
      this.durableSnapshot = emptySnapshot(generation);
    } catch (error) {
      if (memoryReset && !(await this.recoverDurableState())) {
        throw new BrowserPersistenceError(
          "persistence_error",
          "persistence reset failed and durable state could not be restored",
        );
      }
      throw normalizePersistenceError(error);
    }
  }

  private completeObject(
    bucket: string,
    key: string,
    object: EmbeddedObject,
  ): EmbeddedObject {
    if (object.data !== undefined) {
      return { ...object, bucket, key, data: new Uint8Array(object.data) };
    }
    return this.embedded.getObject(bucket, key);
  }

  private async recoverDurableState(): Promise<boolean> {
    try {
      restoreSnapshot(this.embedded, this.durableSnapshot);
      return true;
    } catch {
      await this.poison();
      return false;
    }
  }

  private async poison(): Promise<void> {
    this.state = "poisoned";
    try {
      this.embedded.close();
    } catch {
      // The profile is already unusable.
    }
    try {
      await this.adapter.close();
    } catch {
      // The profile is already unusable.
    }
  }

  private async closeResources(): Promise<void> {
    let firstError: unknown;
    try {
      this.embedded.close();
    } catch (error) {
      firstError = error;
    }
    try {
      await this.adapter.close();
    } catch (error) {
      firstError ??= error;
    }
    if (firstError !== undefined) {
      throw normalizePersistenceError(firstError);
    }
  }

  private stateError(): BrowserPersistenceError {
    if (this.state === "poisoned") {
      return new BrowserPersistenceError("persistence_error", "browser embedded profile is poisoned");
    }
    return new BrowserPersistenceError("closed", "browser embedded profile is closed");
  }
}

export async function openBrowserEmbeddedStow(
  host: EmbeddedHost,
  options: PersistentEmbeddedStowOptions,
): Promise<BrowserEmbeddedStow> {
  const { namespace, persistence, ...embeddedOptions } = options;
  return BrowserEmbeddedStow.create(host, persistence, namespace, embeddedOptions);
}
