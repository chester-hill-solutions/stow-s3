import { EmbeddedStowError } from "./embedded.js";
import { PendingBudget } from "./pending-budget.js";

export interface OperationQueues { tail: Promise<void>; syncTail: Promise<void>; pending: PendingBudget }
const owners = new WeakMap<object, Map<string, OperationQueues>>();
const budgets = new WeakMap<object, PendingBudget>();
export function operationQueues(owner: object, key: string, backing = owner): OperationQueues {
  let queues = owners.get(owner);
  if (!queues) { queues = new Map(); owners.set(owner, queues); }
  let queue = queues.get(key);
  if (!queue) {
    let pending = budgets.get(backing);
    if (!pending) { pending = new PendingBudget(); budgets.set(backing, pending); }
    queue = { tail: Promise.resolve(), syncTail: Promise.resolve(), pending };
    queues.set(key, queue);
  }
  return queue;
}

/** Admit descriptors first, then charge the entire payload before taking any copies. */
export function enqueueSnapshot<T>(
  queue: OperationQueues, items: number,
  capture: (reserve: (bytes: number) => void) => () => Promise<T>,
  signal?: AbortSignal,
): Promise<T> {
  const { pending } = queue;
  const full = () => new EmbeddedStowError("backpressure", "pending snapshot limit reached");
  if (!pending.reserve(0, items)) return Promise.reject(full());
  let bytes = 0;
  let operation: (() => Promise<T>) | undefined;
  const discard = () => {
    // The queue node still exists. Keep its item charge until it drains.
    operation = undefined;
    pending.release(bytes, 0);
    bytes = 0;
  };
  try {
    operation = capture(size => {
      if (!pending.reserve(size, 0)) throw full();
      bytes += size;
    });
    signal?.throwIfAborted();
    signal?.addEventListener("abort", discard, { once: true });
    return enqueueOperation(queue, "tail", async () => {
      try {
        signal?.removeEventListener("abort", discard);
        if (!operation) throw signal?.reason;
        return await operation();
      } finally { pending.release(bytes, items); }
    });
  } catch (error) {
    pending.release(bytes, items);
    return Promise.reject(error);
  }
}
export function enqueueOperation<T>(queue: OperationQueues, slot: "tail" | "syncTail", operation: () => Promise<T>): Promise<T> {
  const result = queue[slot].then(operation);
  queue[slot] = result.then(() => undefined, () => undefined);
  return result;
}
