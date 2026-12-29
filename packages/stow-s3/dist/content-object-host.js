import { workerDiagnostic } from "./worker-diagnostics.js";
import { PendingBudget } from "./pending-budget.js";
import { byteView } from "./byte-view.js";
import { ContentSnapshot } from "./content-store.js";
import { ContentObjectCatalog } from "./content-object-catalog.js";
import { decodeEmbeddedResponse, EmbeddedStowError } from "./embedded.js";
import { isRecord } from "./project-format.js";
const budgets = new WeakMap();
function failure(error) {
    return { metadata: JSON.stringify({ version: 2, ok: false, error: workerDiagnostic(error, "persistence_error") }) };
}
const queues = new WeakMap();
/** Host persistence beneath the shared object runtime; bytes are never replayed at open. */
export class ContentObjectHost {
    store;
    /** Installed by the host-backed runtime to evaluate its shared atomic write predicates. */
    checkConditions;
    catalog;
    puts = new Map();
    reads = new Map();
    state = "open";
    active;
    queuedWrites = new Map();
    pending;
    stagingLimit = 64 * 1024 * 1024;
    constructor(store, options = {}) {
        this.store = store;
        this.pending = budgets.get(store.adapter) ?? new PendingBudget(4 * 1024 * 1024);
        budgets.set(store.adapter, this.pending);
        this.catalog = new ContentObjectCatalog(store, options.name ?? "embedded-object-catalog");
        this.maxStreams = options.maxStreams ?? 16;
        if (!Number.isSafeInteger(this.maxStreams) || this.maxStreams < 1)
            throw new RangeError("maxStreams must be positive");
    }
    maxStreams;
    #session;
    get hasWriter() { return this.#session !== undefined; }
    async acquireWriter() {
        if (this.state !== "open")
            throw new EmbeddedStowError("closed", "object host is closed");
        // Only this endpoint may use the writer token. The caller keeps its own
        // catalogue, predicates, staged uploads and pinned reads.
        const session = new ContentObjectHost(this.store, { name: this.catalog.headName, maxStreams: this.maxStreams });
        const writer = await session.catalog.acquireWriter();
        if (this.state !== "open") {
            writer.release();
            throw new EmbeddedStowError("closed", "object host is closed");
        }
        this.#session = session;
        let activated = false;
        return {
            session,
            opened: (maxBytes) => {
                if (activated)
                    return;
                activated = true;
                if (maxBytes !== undefined && Number.isSafeInteger(maxBytes) && maxBytes > 0)
                    session.stagingLimit = maxBytes;
                writer.opened();
            },
            drain: () => session.drain(),
            release: () => {
                session.retire();
                if (this.#session === session)
                    this.#session = undefined;
                writer.release();
            },
        };
    }
    retire() {
        this.state = "closed";
        for (const { size } of this.queuedWrites.values())
            this.pending.release(size);
        this.queuedWrites.clear();
    }
    // Retire queued calls before joining this session's active stage or pin.
    // An unrelated host can stall the store queue. Keep the lease until release.
    drain() {
        this.retire();
        const cleanup = (this.active ?? Promise.resolve()).then(() => this.releaseStreams());
        this.active = this.completion(cleanup);
        return cleanup;
    }
    completion(task) {
        const clear = () => { if (this.active === done)
            this.active = undefined; };
        const done = task.then(clear, clear);
        return done;
    }
    hasActiveStage(stageId) {
        return this.puts.has(stageId) || this.#session?.puts.has(stageId) === true;
    }
    admit(input, data) {
        if (input.op === "close" && this.state === "open")
            this.state = "closing";
        if (input.op !== "writePut" || this.state !== "open" ||
            typeof input.token !== "string" || !this.puts.has(input.token))
            return;
        let bytes;
        try {
            bytes = byteView(data);
        }
        catch (error) {
            // Unavailable input follows the queued refusal for an oversized write.
            if (error instanceof TypeError)
                return;
            throw error;
        }
        const size = bytes.byteLength;
        if (size > 256 * 1024)
            return;
        if (!this.pending.reserve(size))
            throw new EmbeddedStowError("backpressure", "pending write limit reached");
        try {
            this.queuedWrites.set(input, { snapshot: new ContentSnapshot(bytes), size });
        }
        catch (error) {
            this.pending.release(size);
            throw error;
        }
    }
    call(metadata, data) {
        // Only writes consume bytes. Keep state checks and errors on the store queue.
        let input;
        let inputError;
        try {
            const request = JSON.parse(metadata);
            if (isRecord(request) && request.version === 2) {
                input = request;
                try {
                    this.admit(input, data);
                }
                catch (error) {
                    return Promise.resolve(failure(error));
                }
            }
        }
        catch (error) {
            inputError = error;
        }
        const result = (queues.get(this.store) ?? Promise.resolve()).then(async () => {
            while (this.active)
                await this.active;
            this.active = done;
            const captured = input && this.queuedWrites.get(input);
            if (input)
                this.queuedWrites.delete(input);
            try {
                if (inputError)
                    throw inputError;
                if (!input || typeof input.op !== "string")
                    throw new EmbeddedStowError("invalid_request", "invalid host request");
                if (this.state === "closed" && input.op !== "close")
                    throw new EmbeddedStowError("closed", "object host is closed");
                const output = await this.dispatch(input, captured);
                return { metadata: JSON.stringify({ version: 2, ok: true, result: output.result }), data: output.data };
            }
            catch (error) {
                return failure(error);
            }
            finally {
                if (captured)
                    this.pending.release(captured.size);
            }
        });
        const done = this.completion(result);
        queues.set(this.store, done);
        return result;
    }
    async dispatch(request, write) {
        const op = String(request.op);
        if (op === "startPut")
            return { result: this.startPut(request) };
        if (op === "writePut") {
            await this.writePut(request, write);
            return { result: null };
        }
        if (op === "commitPut")
            return { result: await this.commitPut(request) };
        if (op === "abortPut") {
            await this.abortPut(field(request, "token"));
            return { result: null };
        }
        if (op === "readObject")
            return { result: null, data: await this.readObject(request) };
        if (op === "closeObject") {
            await this.closeRead(field(request, "token"));
            return { result: null };
        }
        if (op === "close") {
            this.retire();
            await this.releaseStreams();
            return { result: null };
        }
        if (op === "openObject")
            return { result: await this.openObject(request) };
        return { result: await this.catalogOperation(op, request) };
    }
    async catalogOperation(op, request) {
        const loaded = await this.catalog.load();
        const catalog = loaded.catalog;
        if (op === "listBuckets") {
            const bytes = catalog.objects.reduce((sum, entry) => sum + entry.object.size, 0);
            if (!Number.isSafeInteger(bytes))
                throw new EmbeddedStowError("persistence_corrupt", "catalogue size exceeds safe integer range");
            return { buckets: catalog.buckets, usage: { bytes, objects: catalog.objects.length } };
        }
        const bucket = field(request, op === "copyObject" ? "destinationBucket" : "bucket");
        if (op === "createBucket") {
            if (catalog.buckets.some((item) => item.name === bucket))
                throw new EmbeddedStowError("bucket_exists", "bucket exists");
            catalog.buckets.push({ name: bucket, creationDate: new Date().toISOString() });
        }
        else if (op === "deleteBucket") {
            this.catalog.requireBucket(catalog, bucket);
            if (catalog.objects.some((entry) => entry.object.bucket === bucket))
                throw new EmbeddedStowError("bucket_not_empty", "bucket is not empty");
            catalog.buckets = catalog.buckets.filter((item) => item.name !== bucket);
        }
        else if (op === "listObjects")
            return this.listObjects(catalog, bucket, request.list);
        else if (op === "headObject")
            return this.catalog.entry(catalog, bucket, field(request, "key")).object;
        else if (op === "deleteObject") {
            this.catalog.requireBucket(catalog, bucket);
            const key = field(request, "key");
            catalog.objects = catalog.objects.filter((entry) => entry.object.bucket !== bucket || entry.object.key !== key);
        }
        else if (op === "copyObject") {
            this.catalog.requireBucket(catalog, bucket);
            const source = this.catalog.entry(catalog, field(request, "sourceBucket"), field(request, "sourceKey"));
            const object = { ...source.object, bucket, key: field(request, "destinationKey"), lastModified: new Date().toISOString() };
            const record = this.catalog.record(object, await this.catalog.content(source));
            catalog.objects = replaceEntry(catalog, { id: record.id, object });
            await this.catalog.publish(loaded, catalog, crypto.randomUUID(), [record]);
            return object;
        }
        else
            throw new EmbeddedStowError("invalid_request", `unknown host operation ${op}`);
        await this.catalog.publish(loaded, catalog);
        return null;
    }
    listObjects(catalog, bucket, raw) {
        this.catalog.requireBucket(catalog, bucket);
        const options = isRecord(raw) ? raw : {};
        const prefix = typeof options.prefix === "string" ? options.prefix : "";
        const delimiter = typeof options.delimiter === "string" ? options.delimiter : "";
        const after = typeof options.cursor === "string" ? options.cursor : "";
        const limit = typeof options.limit === "number" && options.limit > 0 ? options.limit : 1000;
        // One row per key, or per delimiter group, so a page can end on a group and the
        // cursor names that group rather than a key inside it. Handing back a key from
        // inside a group would repeat the group on the next page.
        const rows = new Map();
        for (const entry of catalog.objects) {
            const { object } = entry;
            if (object.bucket !== bucket || !object.key.startsWith(prefix))
                continue;
            const rest = object.key.slice(prefix.length);
            const cut = delimiter === "" ? -1 : rest.indexOf(delimiter);
            if (cut >= 0) {
                rows.set(prefix + rest.slice(0, cut + delimiter.length), null);
                continue;
            }
            rows.set(object.key, object);
        }
        const encoder = new TextEncoder();
        const cursorBytes = encoder.encode(after);
        const ordered = [...rows.entries()].map(([value, object]) => ({ value, object, bytes: encoder.encode(value) }))
            .filter((row) => compareKeyBytes(row.bytes, cursorBytes) > 0)
            .sort((left, right) => compareKeyBytes(left.bytes, right.bytes));
        const page = ordered.slice(0, limit);
        const truncated = ordered.length > limit;
        return {
            objects: page.flatMap(({ object }) => (object === null ? [] : [object])),
            commonPrefixes: page.flatMap(({ value, object }) => (object === null ? [value] : [])),
            truncated,
            nextCursor: truncated ? page[page.length - 1]?.value : undefined,
        };
    }
    startPut(request) {
        this.checkStreamLimit();
        const token = crypto.randomUUID();
        const bucket = field(request, "bucket"), key = field(request, "key");
        this.puts.set(token, { charged: 0, bucket, key, request, content: { size: 0, chunks: [] } });
        return { token };
    }
    async writePut(request, write) {
        const token = field(request, "token");
        const session = this.puts.get(token);
        if (!session || !write || numberField(request, "offset") !== session.content.size)
            throw new EmbeddedStowError("invalid_request", "invalid staged write");
        // Raw startPut has no declared size. This endpoint serializes writes;
        // the existing token map owns every charge through commit or abort.
        let remaining = this.stagingLimit;
        for (const put of this.puts.values())
            remaining -= put.charged;
        if (write.size > remaining)
            throw new EmbeddedStowError("quota_exceeded", "staged byte limit reached");
        // A failed multi-chunk stage can already own pins. Keep its full charge
        // until publication or acknowledged abort; the logical offset stays put.
        session.charged += write.size;
        const staged = await this.store.stage(write.snapshot, { stageId: token });
        for (const chunk of staged.content.chunks)
            session.content.chunks.push(chunk);
        session.content.size += staged.content.size;
    }
    async commitPut(request) {
        const token = field(request, "token");
        const session = this.puts.get(token);
        if (!session || numberField(request, "size") !== session.content.size)
            throw new EmbeddedStowError("invalid_request", "staged size differs");
        const loaded = await this.catalog.load();
        this.catalog.requireBucket(loaded.catalog, session.bucket);
        const previous = loaded.catalog.objects.find((entry) => entry.object.bucket === session.bucket && entry.object.key === session.key);
        const ifMatch = session.request.ifMatch;
        const ifNoneMatch = session.request.ifNoneMatch;
        if (ifMatch || ifNoneMatch) {
            if (!this.checkConditions)
                throw new EmbeddedStowError("conditional_write_unsupported", "conditional writes require the shared runtime predicate");
            const result = JSON.parse(this.checkConditions(JSON.stringify({ ifMatch, ifNoneMatch, existing: previous ? { etag: previous.object.etag } : null })));
            decodeEmbeddedResponse(result, 2);
        }
        const object = { bucket: session.bucket, key: session.key, size: session.content.size, etag: field(request, "etag"), lastModified: field(request, "lastModified") };
        if (typeof session.request.contentType === "string")
            object.contentType = session.request.contentType;
        if (isRecord(session.request.metadata))
            object.metadata = Object.fromEntries(Object.entries(session.request.metadata).map(([key, value]) => [key, String(value)]));
        const record = this.catalog.record(object, session.content);
        loaded.catalog.objects = replaceEntry(loaded.catalog, { id: record.id, object });
        await this.catalog.publish(loaded, loaded.catalog, token, [record]);
        this.puts.delete(token);
        return object;
    }
    async openObject(request) {
        this.checkStreamLimit();
        const loaded = await this.catalog.load();
        const entry = this.catalog.entry(loaded.catalog, field(request, "bucket"), field(request, "key"));
        const content = await this.catalog.content(entry);
        const token = crypto.randomUUID();
        await this.store.adapter.protect(token, [entry.id], { lifetime: "handle" });
        this.reads.set(token, { recordId: entry.id, content });
        return { token, object: entry.object };
    }
    async readObject(request) {
        const session = this.reads.get(field(request, "token"));
        const start = numberField(request, "offset");
        const length = numberField(request, "length");
        if (!session || start < 0 || length < 0 || length > 256 * 1024 || start > session.content.size)
            throw new EmbeddedStowError("invalid_request", "invalid stream range");
        return this.store.readRange(session.content, start, Math.min(start + length, session.content.size));
    }
    async abortPut(token) {
        if (!this.puts.has(token))
            return;
        await this.store.adapter.releaseStage(token);
        this.puts.delete(token);
    }
    async closeRead(token) {
        if (!this.reads.has(token))
            return;
        await this.store.adapter.protect(token, [], { lifetime: "handle" });
        this.reads.delete(token);
    }
    checkStreamLimit() {
        if (this.puts.size + this.reads.size >= this.maxStreams)
            throw new EmbeddedStowError("quota_exceeded", "too many open streams");
    }
    async releaseStreams() {
        const results = await Promise.allSettled([
            ...Array.from(this.puts.keys(), (token) => this.abortPut(token)),
            ...Array.from(this.reads.keys(), (token) => this.closeRead(token)),
        ]);
        for (const result of results)
            if (result.status === "rejected")
                throw result.reason;
    }
}
function field(request, key) {
    const value = request[key];
    if (typeof value !== "string" || !value)
        throw new EmbeddedStowError("invalid_request", `missing ${key}`);
    return value;
}
function numberField(request, key) {
    const value = request[key] ?? 0;
    if (typeof value !== "number" || !Number.isSafeInteger(value))
        throw new EmbeddedStowError("invalid_request", `invalid ${key}`);
    return value;
}
function replaceEntry(catalog, entry) {
    return [...catalog.objects.filter((item) => item.object.bucket !== entry.object.bucket || item.object.key !== entry.object.key), entry];
}
// Match the shared Go paginator: S3 key and cursor order is UTF-8 byte order.
function compareKeyBytes(left, right) {
    for (let index = 0; index < Math.min(left.length, right.length); index += 1) {
        const difference = (left[index] ?? 0) - (right[index] ?? 0);
        if (difference !== 0)
            return difference;
    }
    return left.length - right.length;
}
//# sourceMappingURL=content-object-host.js.map