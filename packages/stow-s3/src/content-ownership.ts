import { BrowserPersistenceError, type LockManagerLike } from "./browser-types.js";

/** One per backing namespace. IndexedDB already excludes other contexts via Web Locks. */
export class ContentWriters {
  private readonly owners = new Map<string, symbol>();

  acquire(head: string) {
    this.check(head);
    const token = Symbol();
    this.owners.set(head, token);
    return { token, release: () => {
      if (this.owners.get(head) === token) this.owners.delete(head);
    } };
  }

  check(head: string, token?: symbol): void {
    if (this.owners.get(head) !== token) {
      throw new BrowserPersistenceError("already_open", "content head has another writer");
    }
  }
}

export async function ownContentNamespace(locks: LockManagerLike | undefined, name: string, onLost?: () => void): Promise<() => Promise<void>> {
  if (locks === undefined) throw new BrowserPersistenceError("persistence_unsupported", "content persistence requires Web Locks for cross-context ownership");
  let release: (() => void) | undefined;
  const held = new Promise<void>((resolve) => { release = resolve; });
  let acquired = false;
  let completion: Promise<void> | undefined;
  await new Promise<void>((resolve, reject) => {
    completion = locks.request(name, { mode: "exclusive", ifAvailable: true }, async (lock) => {
      if (lock === null) { reject(new BrowserPersistenceError("already_open", "content namespace already open")); return; }
      acquired = true;
      resolve();
      await held;
    });
    completion.catch((error: unknown) => {
      if (!acquired) reject(error);
      else onLost?.();
    });
  }).catch((error: unknown) => {
    if (error instanceof BrowserPersistenceError) throw error;
    throw new BrowserPersistenceError("persistence_denied", "could not acquire content namespace ownership");
  });
  return async () => { release?.(); await completion; };
}
