// Count operations independently: empty inputs still retain a queue node.
export class PendingBudget {
  private bytes = 0;
  private items = 0;

  constructor(private readonly maxBytes = 64 * 1024 * 1024, private readonly maxItems = 256) {}

  reserve(bytes: number, items = 1, idleLimit = this.maxBytes): boolean {
    const limit = this.items === 0 ? Math.max(this.maxBytes, idleLimit) : this.maxBytes;
    if (!Number.isSafeInteger(bytes) || bytes < 0 || bytes > limit - this.bytes ||
        !Number.isSafeInteger(items) || items < 0 || items > this.maxItems - this.items) return false;
    this.bytes += bytes;
    this.items += items;
    return true;
  }

  release(bytes: number, items = 1): void {
    if (bytes > this.bytes || items > this.items) throw new Error("unbalanced pending reservation");
    this.bytes -= bytes;
    this.items -= items;
  }
}

// Bound descriptors without making a normal history-pruning batch consume
// the entire queue. Even an empty batch needs a slot.
export function batchSlots(length: number): number {
  return Math.max(1, Math.ceil(length / 256));
}
