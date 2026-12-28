/**
 * The file a stow server writes into a data directory it has initialized.
 *
 * Duplicated in internal/storage/fs/owner.go, which is the writer. If the two
 * drift, every reset would silently refuse, so scripts/check-version.mjs fails
 * when they do.
 */
export declare const STOW_OWNER_MARKER = ".stow-owner";
/** A reset was refused by the marker or protected-path checks. */
export declare class StowOwnershipError extends Error {
    readonly dataDir: string;
    readonly code = "ownership";
    constructor(dataDir: string, reason: string);
}
/**
 * Recursively delete the requested directory after path and marker checks.
 * A missing directory needs no reset. The marker records initialization only.
 * Reset can delete unrelated files and active data. Use a dedicated directory
 * only after stopping all users and verifying that every file is disposable.
 */
export declare function resetOwnedData(dataDir: string): Promise<void>;
//# sourceMappingURL=ownership.d.ts.map