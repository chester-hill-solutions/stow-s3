import { access, chmod, copyFile, mkdir } from "node:fs/promises";
import { dirname, join } from "node:path";
import process from "node:process";
import { fileURLToPath } from "node:url";

const packageRoot = dirname(dirname(fileURLToPath(import.meta.url)));
const distDir = join(packageRoot, "dist");
const wasmSource = join(packageRoot, "..", "..", "bin", "stow-runtime.wasm");

// copyFile carries the source mode across, and build tools disagree about what
// that mode is: a tarball may ship an asset 0755, a module cache 0444. Git
// records only the executable bit, so on a fresh checkout the copy gains it and
// check-generated reports a difference that has nothing to do with the source.
// Set the mode here instead of inheriting it, so the committed mode holds either way.
const ASSET_MODE = 0o644;

export async function copyWasmAssets({ dist, wasm }) {
  const target = join(dist, "stow-runtime.wasm");
  await copyFile(wasm, target);
  await chmod(target, ASSET_MODE);
}

async function main() {
  await mkdir(distDir, { recursive: true });
  try {
    await access(wasmSource);
  } catch {
    process.stdout.write("stow wasm asset not built; skipping package copy\n");
    return;
  }
  await copyWasmAssets({ dist: distDir, wasm: wasmSource });
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  await main();
}
