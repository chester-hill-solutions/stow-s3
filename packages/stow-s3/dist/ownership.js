import { lstat } from "node:fs/promises";
import { homedir } from "node:os";
import { resolve, sep } from "node:path";
/**
 * The file a stow server writes into a data directory it has initialized.
 *
 * Retained for older callers. Initialization does not prove exclusive ownership.
 */
export const STOW_OWNER_MARKER = ".stow-owner";
/** The requested reset could not prove the path was unused. */
export class StowOwnershipError extends Error {
    dataDir;
    code = "ownership";
    constructor(dataDir, reason) {
        super(`refusing to reset ${dataDir}: ${reason}`);
        this.dataDir = dataDir;
        this.name = "StowOwnershipError";
    }
}
/**
 * True when candidate is an ancestor of, or equal to, protectedDir.
 *
 * This is what makes the protected-path check hold against `dataDir: ".."`,
 * which resolves to a path that is not literally the home directory but lands
 * on one just the same.
 */
function isAncestorOrSelf(candidate, protectedDir) {
    const normalizedCandidate = resolve(candidate);
    const normalizedProtected = resolve(protectedDir);
    if (normalizedCandidate === normalizedProtected) {
        return true;
    }
    return normalizedProtected.startsWith(normalizedCandidate + sep);
}
/**
 * Check the resolved path spelling against home and the working directory.
 * This check cannot detect aliases or determine who is using the directory.
 */
function assertNotProtectedPath(dataDir) {
    const target = resolve(dataDir);
    const home = homedir();
    if (isAncestorOrSelf(target, home)) {
        throw new StowOwnershipError(dataDir, "it is your home directory or an ancestor of it. Choose a fresh data directory.");
    }
    if (isAncestorOrSelf(target, process.cwd())) {
        throw new StowOwnershipError(dataDir, "it is the current working directory or an ancestor of it. Choose a fresh data directory.");
    }
}
/**
 * Require an absent data directory without deleting any files.
 * Existing stores, empty directories and links all require a new path.
 */
export async function resetOwnedData(dataDir) {
    assertNotProtectedPath(dataDir);
    try {
        await lstat(dataDir);
    }
    catch (error) {
        if (error instanceof Error && "code" in error && error.code === "ENOENT")
            return;
        throw new StowOwnershipError(dataDir, "could not verify that the path is absent");
    }
    throw new StowOwnershipError(dataDir, "the path already exists. Choose a fresh data directory.");
}
//# sourceMappingURL=ownership.js.map