import { PendingBudget } from "./pending-budget.js";
export interface OperationQueues {
    tail: Promise<void>;
    syncTail: Promise<void>;
    pending: PendingBudget;
}
export declare function operationQueues(owner: object, key: string, backing?: object): OperationQueues;
/** Admit descriptors first, then charge the entire payload before taking any copies. */
export declare function enqueueSnapshot<T>(queue: OperationQueues, items: number, capture: (reserve: (bytes: number) => void) => () => Promise<T>, signal?: AbortSignal): Promise<T>;
export declare function enqueueOperation<T>(queue: OperationQueues, slot: "tail" | "syncTail", operation: () => Promise<T>): Promise<T>;
//# sourceMappingURL=operation-queue.d.ts.map