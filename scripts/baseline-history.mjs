import { execFileSync } from "node:child_process";

export function resolveBaselineRef(repoRoot) {
  const ref = process.env.STOW_BASELINE_REF?.trim() || "HEAD^";
  try {
    return execFileSync("git", ["rev-parse", "--verify", "--end-of-options", `${ref}^{commit}`], {
      cwd: repoRoot,
      encoding: "utf8",
      stdio: ["ignore", "pipe", "ignore"],
    }).trim();
  } catch {
    throw new Error(`Cannot resolve ratchet base ${ref}; check out full history (fetch-depth: 0) or set STOW_BASELINE_REF`);
  }
}

export function readPreviousFile(repoRoot, relativePath, resolved) {
  try {
    return execFileSync("git", ["cat-file", "blob", `${resolved}:${relativePath}`], {
      cwd: repoRoot,
      encoding: "utf8",
      stdio: ["ignore", "pipe", "ignore"],
      maxBuffer: 16 * 1024 * 1024,
    });
  } catch (error) {
    // Only a new path is allowed to have no history. In particular, an
    // unavailable object or a failed read must not disable the ratchet.
    if (execFileSync("git", ["ls-tree", "--name-only", resolved, "--", relativePath], {
      cwd: repoRoot, encoding: "utf8",
    })) throw error;
    return null;
  }
}

export function readPreviousBaseline(repoRoot, relativePath, resolved = resolveBaselineRef(repoRoot)) {
  const data = readPreviousFile(repoRoot, relativePath, resolved);
  return data === null ? null : JSON.parse(data);
}
