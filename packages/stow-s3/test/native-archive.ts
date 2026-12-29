import assert from "node:assert/strict";
import { resolveStowBinaryDetailed } from "../dist/bin.js";
import { runSharedCorpus } from "./shared-corpus.js";

// A platform carrier wins over STOW_BIN. Never qualify it in place of the archive.
assert.deepEqual(resolveStowBinaryDetailed(), { source: "environment", path: process.argv[2] });
const corpus = await runSharedCorpus("filesystem");
assert.equal(corpus.cases, 55);
assert.equal(corpus.expectedErrors, 20);
assert.equal(Object.keys(corpus.operations).length, 13);
console.log("corpus", JSON.stringify(corpus));
console.log("PASS TestSharedCorpus");
