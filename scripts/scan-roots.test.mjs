import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, statSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, resolve } from "node:path";
import { test } from "node:test";
import { isNativeExport } from "./lib/native-export.mjs";

const repoRoot = resolve(import.meta.dirname, "..");
const config = JSON.parse(readFileSync(resolve(repoRoot, "config/scan-roots.json"), "utf8"));

// The size list also covers TypeScript and Python, and the client packages are
// where a generated-looking file tends to be large.
test("the size list covers the native app and client packages", () => {
  for (const root of [
    "blood", "internal", "conformance",
    "extensions/stow",
    "wasm",
    "scripts",
    "packages/stow-s3/src",
    "packages/stow-s3/test",
    "packages/stow-s3-py/src",
    "packages/stow-s3-py/tests",
  ]) {
    assert.ok(config.size.includes(root), `size roots must include ${root}`);
  }
});

// Every root the list names has to exist, or a gate is carrying a path that
// resolves to nothing and quietly checking less than it appears to.
test("every root the list names exists", () => {
  for (const root of config.size) {
    assert.ok(statSync(resolve(repoRoot, root)).isDirectory(), root);
  }
});

test("partial exports retain compatibility checks even outside the production scan roots", (t) => {
  const root = mkdtempSync(resolve(tmpdir(), "stow-layout-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  for (const marker of ["go.mod", "go.sum", "go.work", "go.work.sum", ".go-version", "example.go"]) {
    const path = resolve(root, "nested", marker);
    mkdirSync(path, { recursive: true });
    assert.equal(isNativeExport(root), false, marker);
    rmSync(path, { recursive: true });
    assert.equal(isNativeExport(root), true);
  }
});

test("staged native trees reject the historical benchmark fixtures at any export depth", t => {
  const runner = mkdtempSync(resolve(tmpdir(), "stow-runner-"));
  t.after(() => rmSync(runner, { recursive: true, force: true }));
  const root = resolve(runner, "native-ci/src");
  mkdirSync(resolve(root, "other/variants"), { recursive: true });
  symlinkSync("/usr/bin/find", resolve(runner, "find"));
  const check = expected => {
    for (const tree of [root, runner]) {
      assert.equal(isNativeExport(tree), expected);
      const result = spawnSync("/bin/bash", ["scripts/export-native.sh", "--check", tree],
        { cwd: repoRoot, env: { PATH: runner }, encoding: "utf8" });
      assert.equal(result.status, expected ? 0 : 1, result.stderr);
      if (!expected) assert.match(result.stderr, /Unexpected Go input/);
    }
  };
  check(true);
  for (const marker of ["go.mod", "root.go", "benchmark/variants/before-read-performance.tar.gz",
    "benchmark/variants/before-write-preparation.patch"]) {
    mkdirSync(dirname(resolve(root, marker)), { recursive: true });
    writeFileSync(resolve(root, marker), "stale");
    check(false);
    rmSync(resolve(root, marker.startsWith("benchmark/") ? "benchmark/variants" : marker), { recursive: true });
    check(true);
  }
});
