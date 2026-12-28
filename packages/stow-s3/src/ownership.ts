import { rm, stat } from "node:fs/promises";
import { homedir } from "node:os";
import { join, resolve, sep } from "node:path";

/**
 * The file a stow server writes into a data directory it has initialized.
 *
 * Duplicated in internal/storage/fs/owner.go, which is the writer. If the two
 * drift, every reset would silently refuse, so scripts/check-version.mjs fails
 * when they do.
 */
export const STOW_OWNER_MARKER = ".stow-owner";

/** A reset was refused by the marker or protected-path checks. */
export class StowOwnershipError extends Error {
  readonly code = "ownership";

  constructor(readonly dataDir: string, reason: string) {
    super(`refusing to delete ${dataDir}: ${reason}`);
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
function isAncestorOrSelf(candidate: string, protectedDir: string): boolean {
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
function assertNotProtectedPath(dataDir: string): void {
  const target = resolve(dataDir);
  const home = homedir();
  if (isAncestorOrSelf(target, home)) {
    throw new StowOwnershipError(
      dataDir,
      "it is your home directory or an ancestor of it. Pass a subdirectory stow created.",
    );
  }
  if (isAncestorOrSelf(target, process.cwd())) {
    throw new StowOwnershipError(
      dataDir,
      "it is the current working directory or an ancestor of it. Pass a subdirectory stow created.",
    );
  }
}

async function exists(path: string): Promise<boolean> {
  try {
    await stat(path);
    return true;
  } catch {
    return false;
  }
}

/**
 * Recursively delete the requested directory after path and marker checks.
 * A missing directory needs no reset. The marker records initialization only.
 * Reset can delete unrelated files and active data. Use a dedicated directory
 * only after stopping all users and verifying that every file is disposable.
 */
export async function resetOwnedData(dataDir: string): Promise<void> {
  assertNotProtectedPath(dataDir);

  const target = resolve(dataDir);
  if (!(await exists(target))) {
    return;
  }
  if (!(await exists(join(target, STOW_OWNER_MARKER)))) {
    throw new StowOwnershipError(
      dataDir,
      `it has no ${STOW_OWNER_MARKER} marker, so stow did not create it. ` +
        "Delete it yourself if that is what you want.",
    );
  }

  await rm(target, { recursive: true, force: true });
}
