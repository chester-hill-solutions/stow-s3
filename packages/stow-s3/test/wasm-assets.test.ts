import assert from "node:assert/strict";
import { chmod, mkdtemp, stat, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

import { copyWasmAssets } from "../scripts/copy-wasm-assets.mjs";

async function stageAsset(dir: string, name: string, mode: number): Promise<string> {
  const path = join(dir, name);
  await writeFile(path, name);
  await chmod(path, mode);
  return path;
}

function modeOf(path: string): Promise<number> {
  return stat(path).then((info) => info.mode & 0o777);
}

// Build tools disagree about the executable bit on the wasm asset: tarball
// toolchains ship 0755 and module caches 0444. The copy has to produce the
// committed mode from either, or check-generated fails on a fresh checkout and
// passes in the working tree.
test("copied wasm assets take a fixed mode regardless of the source mode", async () => {
  for (const sourceMode of [0o755, 0o444, 0o644]) {
    const dist = await mkdtemp(join(tmpdir(), "stow-dist-"));
    const sources = await mkdtemp(join(tmpdir(), "stow-asset-src-"));
    const wasm = await stageAsset(sources, "stow-runtime.wasm", sourceMode);

    await copyWasmAssets({ dist, wasm });

    const from = `source mode ${sourceMode.toString(8)}`;
    assert.equal(await modeOf(join(dist, "stow-runtime.wasm")), 0o644, `wasm copied from ${from}`);
  }
});
