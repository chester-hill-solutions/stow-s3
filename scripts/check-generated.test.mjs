import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { test } from "node:test";

import {
  WASM_EXPORTS,
  missingWasmExports,
  wasmExportProblems,
  wasmProblems,
} from "./check-generated.mjs";

const repoRoot = resolve(import.meta.dirname, "..");
const committedWasm = join(repoRoot, "packages/stow-s3/dist/stow-runtime.wasm");

test("the required export set includes the current v1 dispatch and version exports", () => {
  for (const name of [
    "stow_dispatch_v1",
    "stow_check_conditions_v1",
    "stow_close_consumed_version",
    "stow_host_writer_version",
  ]) {
    assert.ok(WASM_EXPORTS.includes(name), `${name} must be required`);
  }
});

test("a module with only the legacy exports is missing the current ABI", () => {
  const legacy = ["memory", "blood_alloc", "blood_free", "stow_open", "stow_open_host", "stow_dispatch"];
  assert.deepEqual(missingWasmExports(legacy), [
    "stow_dispatch_v1",
    "stow_check_conditions_v1",
    "stow_close_consumed_version",
    "stow_host_writer_version",
  ]);
  const problems = wasmExportProblems(legacy);
  assert.ok(problems.some((problem) => /stow_dispatch_v1/.test(problem)), JSON.stringify(problems));
  assert.ok(problems.some((problem) => /stow_host_writer_version/.test(problem)), JSON.stringify(problems));
});

test("each required export is reported when it alone is missing", () => {
  for (const missing of WASM_EXPORTS) {
    const exported = WASM_EXPORTS.filter((name) => name !== missing);
    assert.deepEqual(missingWasmExports(exported), [missing]);
  }
});

test("the committed wasm artifact passes the current export check", () => {
  const problems = wasmProblems(readFileSync(committedWasm));
  assert.deepEqual(problems, []);
});
