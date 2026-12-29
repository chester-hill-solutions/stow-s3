import assert from "node:assert/strict";
import { resolveStowBinaryDetailed } from "../dist/bin.js";
import { runSharedCorpus } from "./shared-corpus.js";

// A platform carrier wins over STOW_BIN. Never qualify it in place of the archive.
assert.deepEqual(resolveStowBinaryDetailed(), { source: "environment", path: process.argv[2] });
await runSharedCorpus("filesystem");
console.log("PASS TestSharedCorpus");
