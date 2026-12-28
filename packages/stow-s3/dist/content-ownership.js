import { BrowserPersistenceError } from "./browser-types.js";
/** One per backing namespace. IndexedDB already excludes other contexts via Web Locks. */
export class ContentWriters {
    owners = new Map();
    acquire(head) {
        this.check(head);
        const token = Symbol();
        this.owners.set(head, token);
        return { token, release: () => {
                if (this.owners.get(head) === token)
                    this.owners.delete(head);
            } };
    }
    check(head, token) {
        if (this.owners.get(head) !== token) {
            throw new BrowserPersistenceError("already_open", "content head has another writer");
        }
    }
}
export async function ownContentNamespace(locks, name, onLost) {
    if (locks === undefined)
        throw new BrowserPersistenceError("persistence_unsupported", "content persistence requires Web Locks for cross-context ownership");
    let release;
    const held = new Promise((resolve) => { release = resolve; });
    let acquired = false;
    let completion;
    await new Promise((resolve, reject) => {
        completion = locks.request(name, { mode: "exclusive", ifAvailable: true }, async (lock) => {
            if (lock === null) {
                reject(new BrowserPersistenceError("already_open", "content namespace already open"));
                return;
            }
            acquired = true;
            resolve();
            await held;
        });
        completion.catch((error) => {
            if (!acquired)
                reject(error);
            else
                onLost?.();
        });
    }).catch((error) => {
        if (error instanceof BrowserPersistenceError)
            throw error;
        throw new BrowserPersistenceError("persistence_denied", "could not acquire content namespace ownership");
    });
    return async () => { release?.(); await completion; };
}
//# sourceMappingURL=content-ownership.js.map