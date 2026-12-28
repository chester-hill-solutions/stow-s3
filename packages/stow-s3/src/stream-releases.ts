interface StreamRelease {
  handle: number;
  release(): Promise<void>;
}

// SDK-owned releases share each attempt until acknowledgement or teardown.
export class StreamReleases {
  private readonly pending = new Set<StreamRelease>();

  get empty(): boolean { return this.pending.size === 0; }

  retire(handle: unknown): void {
    for (const item of this.pending) if (item.handle === handle) this.pending.delete(item);
  }

  async retry(handle: unknown): Promise<void> {
    for (const item of this.pending) {
      if (item.handle === handle) await item.release();
    }
  }

  defer(handle: number, close: () => Promise<void>): StreamRelease {
    let attempt: Promise<void> | undefined;
    const item: StreamRelease = {
      handle,
      release: () => attempt ??= close()
        .then(() => { this.pending.delete(item); })
        .finally(() => { attempt = undefined; }),
    };
    this.pending.add(item);
    return item;
  }

  async rollback(handle: number, close: () => Promise<void>): Promise<void> {
    const item = this.defer(handle, close);
    try { await item.release(); }
    catch { if (this.pending.has(item)) await item.release(); }
  }
}
