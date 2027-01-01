import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";
import { resolveStowBinaryDetailed } from "../dist/bin.js";
import { loadCorpus, runSharedCorpus } from "./shared-corpus.js";

const [binary, plain] = process.argv.slice(2);
assert(binary, "expected native binary path");
if (!plain) process.stdout.write("RUN TestSharedCorpus\n");
const ids = (await loadCorpus(Boolean(plain))).cases.map((c) => c.id);
const variants: string[] = [];

async function check(path: string, backend: "filesystem" | "memory", variant?: string) {
  // A platform carrier wins over STOW_BIN. Never qualify it in place of the supplied executable.
  assert.deepEqual(resolveStowBinaryDetailed(), { source: "environment", path });
  const completed: string[] = [];
  const corpus = await runSharedCorpus(backend, (id) => completed.push(id), Boolean(plain));
  assert.deepEqual(completed, ids);
  assert.equal(corpus.cases, plain ? 61 : 55);
  assert.equal(corpus.expectedErrors, plain ? 23 : 20);
  assert.equal(Object.keys(corpus.operations).length, 13);
  if (variant) {
    variants.push(`${variant}/${backend}`);
    for (const id of completed) process.stdout.write(`PASS TestSharedCorpus/${variant}/${backend}/${id}\n`);
  }
  if (!variant) {
    const sha = createHash("sha256").update(await readFile(path)).digest("hex");
    process.stdout.write(`PROBE TestSharedCorpus ${completed.length} ${sha}\n`);
  }
  process.stdout.write(`corpus ${JSON.stringify(corpus)}\n`);
}

if (plain) {
  assert(!(await readFile(binary)).equals(await readFile(plain)), "plain and ordinary builds are identical");
  for (const [variant, path] of Object.entries({ ordinary: binary, plain })) {
    process.env.STOW_BIN = path;
    await check(path, "filesystem", variant);
    await check(path, "memory", variant);
  }
  assert.deepEqual(variants, ["ordinary/filesystem", "ordinary/memory", "plain/filesystem", "plain/memory"]);
} else {
  await check(binary, "filesystem");
}
process.stdout.write("PASS TestSharedCorpus\n");
