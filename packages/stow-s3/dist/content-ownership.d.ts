import { type LockManagerLike } from "./browser-types.js";
/** One per backing namespace. IndexedDB already excludes other contexts via Web Locks. */
export declare class ContentWriters {
    private readonly owners;
    acquire(head: string): {
        token: symbol;
        release: () => void;
    };
    check(head: string, token?: symbol): void;
}
export declare function ownContentNamespace(locks: LockManagerLike | undefined, name: string, onLost?: () => void): Promise<() => Promise<void>>;
//# sourceMappingURL=content-ownership.d.ts.map