import { readdirSync } from "node:fs";
import { basename, join } from "node:path";

// A partial checkout still owes the full compatibility checks. Include examples
// and nested modules outside the Go quality scanner's production roots.
export function isNativeExport(root) {
  return readdirSync(root, { withFileTypes: true }).every((entry) => {
    if ([".git", ".board", "node_modules"].includes(entry.name)) return true;
    if (entry.name === "variants" && basename(root) === "benchmark") return false;
    if (/\.go$|^go\.(mod|sum|work|work\.sum)$|^\.go-version$/.test(entry.name)) return false;
    return !entry.isDirectory() || isNativeExport(join(root, entry.name));
  });
}
