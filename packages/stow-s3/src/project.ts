import { batchSlots } from "./pending-budget.js";
import { withCleanup } from "./runtime-failure.js";
import { byteView, isByteArray } from "./byte-view.js";
import { enqueueOperation, enqueueSnapshot, operationQueues, type OperationQueues } from "./operation-queue.js";
import { ContentSnapshot, type ContentStore } from "./content-store.js";
import { replaceContentRange } from "./project-content.js";
import { ProjectStorage } from "./project-storage.js";
import { syncProject } from "./project-sync.js";
import { ProjectError, type BrowserProjectOptions, type ProjectChange, type ProjectCommitOptions, type ProjectFile, type ProjectRevision, type ProjectStatus } from "./project-types.js";

/** Durable project revisions over lazy immutable content. The caller owns rendering and edit semantics. */
export class BrowserProject {
  private lifecycle: { kind: "open" | "retry" } | { kind: "closing" | "closed"; completion: Promise<void> } = { kind: "open" };
  private readonly readers = new Set<() => Promise<void>>();
  get retentionLimit(): number { return this.storage.maxVersions; }
  private constructor(private readonly storage: ProjectStorage, private readonly queue: OperationQueues) {}
  static async open(store: ContentStore, options: BrowserProjectOptions): Promise<BrowserProject> {
    const storage = new ProjectStorage(store, options);
    const project = new BrowserProject(storage, operationQueues(store, storage.headName, store.adapter));
    await project.enqueue(() => storage.load());
    return project;
  }
  status(): Promise<ProjectStatus> { return this.enqueue(async () => this.storage.status(await this.storage.load())); }
  listFiles(): Promise<ProjectFile[]> {
    return this.enqueue(async () => {
      const loaded = await this.storage.load();
      return (await this.storage.manifest(this.storage.current(loaded.state))).files;
    });
  }
  commit(changes: ProjectChange[], options: ProjectCommitOptions = {}): Promise<ProjectStatus> {
    if (this.lifecycle.kind !== "open") return Promise.reject(new ProjectError("closed", "project is closed"));
    const { signal } = options;
    if (signal?.aborted) return Promise.reject(signal.reason);
    const settings = { signal, label: options.label, migrationToken: options.migrationToken };
    const count = changes.length;
    return enqueueSnapshot(this.queue, batchSlots(count), reserve => {
      const captured = captureChanges(changes, count, reserve);
      if (this.lifecycle.kind !== "open") throw new ProjectError("closed", "project is closed");
      return this.commitCaptured.bind(this, captured, settings);
    }, settings.signal);
  }
  private async commitCaptured(captured: ProjectChange[], settings: ProjectCommitOptions): Promise<ProjectStatus> {
    settings.signal?.throwIfAborted();
    const loaded = await this.storage.load();
    if (settings.migrationToken && Object.hasOwn(loaded.state.migrations, settings.migrationToken)) return this.storage.status(loaded);
    const manifest = await this.storage.manifest(this.storage.current(loaded.state));
    const files = new Map(manifest.files.map((file) => [file.key, file]));
    const stageId = crypto.randomUUID();
    try {
      for (const change of captured) await this.apply(files, change, { stageId, signal: settings.signal });
      const revision: ProjectRevision = { id: crypto.randomUUID(), createdAt: new Date().toISOString(), label: settings.label };
      const versions = [...loaded.state.versions.slice(0, loaded.state.cursor + 1), revision].slice(-this.storage.maxVersions);
      const migrations = settings.migrationToken ? { ...loaded.state.migrations, [settings.migrationToken]: revision.id } : loaded.state.migrations;
      const state = { ...loaded.state, versions, cursor: versions.length - 1, migrations };
      const record = this.storage.revisionRecord(revision.id, { ...manifest, files: [...files.values()].sort((a, b) => a.key.localeCompare(b.key)) });
      settings.signal?.throwIfAborted();
      return this.storage.status(await this.storage.publish(loaded, state, stageId, [record]));
    } catch (error) {
      try { await this.storage.store.adapter.releaseStage(stageId); }
      catch (cleanup) { throw withCleanup(error, cleanup); }
      throw error;
    }
  }
  read(key: string): Promise<Uint8Array> { return this.materialize(key); }
  readRange(key: string, start: number, end: number): Promise<Uint8Array> {
    return this.materialize(key, start, end);
  }
  private materialize(key: string, start = 0, end?: number): Promise<Uint8Array> {
    return this.enqueue(async () => {
      if (end !== undefined && end - start > this.storage.maxReadBytes) throw new ProjectError("read_too_large", "requested range exceeds the materialization limit");
      const { file, release } = await this.openReader(key);
      let bytes: Uint8Array;
      try {
        if (end === undefined && file.content.size > this.storage.maxReadBytes) throw new ProjectError("read_too_large", "use stream or readRange for this file");
        bytes = await this.storage.store.readRange(file.content, start, end);
      } catch (error) {
        try { await release(); }
        catch (cleanup) { throw withCleanup(error, cleanup); }
        throw error;
      }
      await release();
      return bytes;
    });
  }
  async *stream(key: string, options: { signal?: AbortSignal } = {}): AsyncIterable<Uint8Array> {
    const { signal } = options;
    const { file, release } = await this.enqueue(() => this.openReader(key, signal));
    const check = () => {
      signal?.throwIfAborted();
      if (this.lifecycle.kind !== "open") throw new ProjectError("closed", "project is closed");
    };
    let failure: { error: unknown } | undefined;
    try {
      check();
      for await (const bytes of this.storage.store.stream(file.content, { signal })) {
        check();
        yield bytes;
        check();
      }
    } catch (error) {
      failure = { error };
      throw error;
    } finally {
      await release().catch(cleanup => {
        throw failure ? withCleanup(failure.error, cleanup) : cleanup;
      });
    }
  }
  private async openReader(key: string, signal?: AbortSignal) {
    signal?.throwIfAborted();
    const revisionId = this.storage.current((await this.storage.load()).state);
    if (!revisionId) throw new ProjectError("not_found", "project has no files");
    const protection = crypto.randomUUID();
    // A paused generator may never enter finally. Abort and close join the
    // same release; a refused unpin remains available for a subsequent close.
    let pending: Promise<void> | undefined;
    const abort = () => { void release().catch(() => {}); };
    const release = (): Promise<void> => {
      signal?.removeEventListener("abort", abort);
      return pending ??= Promise.resolve().then(async () => {
        try {
          await this.storage.store.adapter.protect(protection, [], { lifetime: "handle" });
          this.readers.delete(release);
        } catch (error) {
          pending = undefined;
          throw error;
        }
      });
    };
    this.readers.add(release);
    try {
      await this.storage.store.adapter.protect(protection, [revisionId], { lifetime: "handle" });
      // Another store can prune between load and protect. Resolve the pinned
      // manifest now, even if its first chunk is still reachable elsewhere.
      const file = await this.file(key, revisionId);
      signal?.addEventListener("abort", abort, { once: true });
      return { file, release };
    } catch (error) {
      try { await release(); }
      catch (cleanup) { throw withCleanup(error, cleanup); }
      throw error;
    }
  }
  undo(): Promise<ProjectStatus> { return this.move(-1); }
  redo(): Promise<ProjectStatus> { return this.move(1); }
  checkout(revisionId: string): Promise<ProjectStatus> {
    return this.enqueue(async () => {
      const loaded = await this.storage.load();
      const cursor = loaded.state.versions.findIndex((version) => version.id === revisionId);
      if (cursor < 0) throw new ProjectError("not_found", "project revision is not retained");
      return this.storage.status(await this.storage.publish(loaded, { ...loaded.state, cursor }));
    });
  }
  migrationProgress(token: string): Promise<string | undefined> {
    return this.enqueue(async () => {
      const migrations = (await this.storage.load()).state.migrations;
      return Object.hasOwn(migrations, token) ? migrations[token] : undefined;
    });
  }
  sync(): Promise<ProjectStatus> {
    if (this.lifecycle.kind !== "open") return Promise.reject(new ProjectError("closed", "project is closed"));
    const { remote, remoteBucket } = this.storage.options;
    if (!remote || !remoteBucket) return Promise.reject(new ProjectError("remote_unavailable", "project remote and bucket are required"));
    return enqueueOperation(this.queue, "syncTail", () => syncProject(this.storage, remote, remoteBucket, (operation) => this.schedule(operation)));
  }
  /** Closing ends this project's readers, including iterators paused at yield. */
  close(): Promise<void> {
    if (this.lifecycle.kind === "closed" || this.lifecycle.kind === "closing") return this.lifecycle.completion;
    const completion = this.drain().then(
      () => { this.lifecycle = { kind: "closed", completion }; },
      (error: unknown) => { this.lifecycle = { kind: "retry" }; throw error; },
    );
    this.lifecycle = { kind: "closing", completion };
    return completion;
  }
  private async drain(): Promise<void> {
    await Promise.all([this.queue.tail, this.queue.syncTail]);
    const results = await Promise.allSettled(Array.from(this.readers, release => release()));
    const failures = results.flatMap(result => result.status === "rejected" ? [result.reason] : []);
    if (failures.length > 1) throw new AggregateError(failures, "reader releases failed", { cause: failures[0] });
    if (failures.length) throw failures[0];
  }
  private move(direction: number): Promise<ProjectStatus> {
    return this.enqueue(async () => {
      const loaded = await this.storage.load();
      const cursor = loaded.state.cursor + direction;
      if (cursor < 0 || cursor >= loaded.state.versions.length) throw new ProjectError("history_boundary", "no further retained project revision");
      await this.storage.manifest(loaded.state.versions[cursor]?.id ?? null);
      return this.storage.status(await this.storage.publish(loaded, { ...loaded.state, cursor }));
    });
  }
  private async file(key: string, revisionId: string): Promise<ProjectFile> {
    const manifest = await this.storage.manifest(revisionId);
    const file = manifest.files.find((file) => file.key === key);
    if (!file) throw new ProjectError("not_found", `project file ${key} is missing`);
    return file;
  }
  private async apply(files: Map<string, ProjectFile>, change: ProjectChange, options: { stageId: string; signal?: AbortSignal }): Promise<void> {
    if (!change.key) throw new ProjectError("invalid_options", "file key is required");
    if (change.type === "delete") { files.delete(change.key); return; }
    if (change.type === "put") {
      const { content } = await this.storage.store.stage(change.data, options);
      files.set(change.key, { key: change.key, content, contentType: change.contentType, metadata: change.metadata });
      return;
    }
    const file = files.get(change.key);
    if (!file) throw new ProjectError("not_found", `project file ${change.key} is missing`);
    const content = await replaceContentRange(this.storage.store, file.content, { ...options, offset: change.offset, data: change.data });
    files.set(change.key, { ...file, content });
  }
  private enqueue<T>(operation: () => Promise<T>): Promise<T> {
    if (this.lifecycle.kind !== "open") return Promise.reject(new ProjectError("closed", "project is closed"));
    return this.schedule(operation);
  }
  private schedule<T>(operation: () => Promise<T>): Promise<T> {
    return enqueueOperation(this.queue, "tail", operation);
  }
}

function captureChanges(changes: ProjectChange[], count: number, reserve: (bytes: number) => void): ProjectChange[] {
  const captured: ProjectChange[] = [];
  let bytes = 0;
  function account(input: Uint8Array) {
    const view = byteView(input);
    bytes += view.byteLength;
    return view;
  }
  for (let i = 0; i < count; i++) {
    const input = changes[i];
    if (!input) throw new ProjectError("invalid_options", "missing project change");
    const { type, key } = input;
    if (type === "delete") {
      captured.push({ type, key });
    } else if (type === "replaceRange") {
      captured.push({ type, key, offset: input.offset, data: account(input.data) });
    } else {
      const { data, contentType, metadata } = input;
      captured.push({ type, key, data: isByteArray(data) ? account(data) : data, contentType, metadata });
    }
  }
  reserve(bytes);
  for (const change of captured) {
    if (change.type === "replaceRange") change.data = new Uint8Array(change.data);
    if (change.type === "put") {
      if (change.data instanceof Uint8Array) change.data = new ContentSnapshot(change.data);
      if (change.metadata) change.metadata = { ...change.metadata };
    }
  }
  return captured;
}
