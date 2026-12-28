// Count operations independently: empty inputs still retain a queue node.
export class PendingBudget {
    maxBytes;
    maxItems;
    bytes = 0;
    items = 0;
    constructor(maxBytes = 64 * 1024 * 1024, maxItems = 256) {
        this.maxBytes = maxBytes;
        this.maxItems = maxItems;
    }
    reserve(bytes, items = 1, idleLimit = this.maxBytes) {
        const limit = this.items === 0 ? Math.max(this.maxBytes, idleLimit) : this.maxBytes;
        if (!Number.isSafeInteger(bytes) || bytes < 0 || bytes > limit - this.bytes ||
            !Number.isSafeInteger(items) || items < 0 || items > this.maxItems - this.items)
            return false;
        this.bytes += bytes;
        this.items += items;
        return true;
    }
    release(bytes, items = 1) {
        if (bytes > this.bytes || items > this.items)
            throw new Error("unbalanced pending reservation");
        this.bytes -= bytes;
        this.items -= items;
    }
}
// Bound descriptors without making a normal history-pruning batch consume
// the entire queue. Even an empty batch needs a slot.
export function batchSlots(length) {
    return Math.max(1, Math.ceil(length / 256));
}
//# sourceMappingURL=pending-budget.js.map