import { existsSync, readdirSync, readFileSync } from "node:fs";
import { resolve } from "node:path";

// Missing one compatibility file must never switch a mixed tree to native checks.
export function isNativeExport(root) {
  if (["go.mod", "go.sum", ".go-version", "go.work"].some((file) => existsSync(resolve(root, file)))) return false;
  const { go } = JSON.parse(readFileSync(resolve(root, "config/scan-roots.json"), "utf8"));
  return go.every((dir) => {
    const path = resolve(root, dir);
    return !existsSync(path) || !readdirSync(path, { recursive: true }).some((file) => file.endsWith(".go"));
  });
}
