/**
 * The file a stow server writes into a data directory it has initialized.
 *
 * Retained for older callers. Initialization does not prove exclusive ownership.
 */
export declare const STOW_OWNER_MARKER = ".stow-owner";
/** The requested reset could not prove the path was unused. */
export declare class StowOwnershipError extends Error {
    readonly dataDir: string;
    readonly code = "ownership";
    constructor(dataDir: string, reason: string);
}
/**
 * Require an absent data directory without deleting any files.
 * Existing stores, empty directories and links all require a new path.
 */
export declare function resetOwnedData(dataDir: string): Promise<void>;
//# sourceMappingURL=ownership.d.ts.map