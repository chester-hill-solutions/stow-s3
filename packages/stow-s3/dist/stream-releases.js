// SDK-owned releases share each attempt until acknowledgement or teardown.
export class StreamReleases {
    pending = new Set();
    get empty() { return this.pending.size === 0; }
    retire(handle) {
        for (const item of this.pending)
            if (item.handle === handle)
                this.pending.delete(item);
    }
    async retry(handle) {
        for (const item of this.pending) {
            if (item.handle === handle)
                await item.release();
        }
    }
    defer(handle, close) {
        let attempt;
        const item = {
            handle,
            release: () => attempt ??= close()
                .then(() => { this.pending.delete(item); })
                .finally(() => { attempt = undefined; }),
        };
        this.pending.add(item);
        return item;
    }
    async rollback(handle, close) {
        const item = this.defer(handle, close);
        try {
            await item.release();
        }
        catch {
            if (this.pending.has(item))
                await item.release();
        }
    }
}
//# sourceMappingURL=stream-releases.js.map