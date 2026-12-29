export declare class PendingBudget {
    private readonly maxBytes;
    private readonly maxItems;
    private bytes;
    private items;
    constructor(maxBytes?: number, maxItems?: number);
    reserve(bytes: number, items?: number, idleLimit?: number): boolean;
    release(bytes: number, items?: number): void;
}
export declare function batchSlots(length: number): number;
//# sourceMappingURL=pending-budget.d.ts.map