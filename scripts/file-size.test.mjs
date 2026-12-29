import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { test } from "node:test";

const baseline = "scripts/baselines/file-size.json";

function fixture(t) {
  const cwd = mkdtempSync(join(tmpdir(), "stow-size-"));
  t.after(() => rmSync(cwd, { recursive: true, force: true }));
  const env = { ...process.env, GIT_CONFIG_NOSYSTEM: "1", GIT_CONFIG_GLOBAL: "/dev/null" };
  for (const name of ["GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "STOW_BASELINE_REF"]) delete env[name];
  const git = (...args) => execFileSync("git", args, { cwd, env, encoding: "utf8" }).trim();
  const path = (name) => join(cwd, name);
  for (const name of [baseline, "config/scan-roots.json", "scripts/check-file-size.mjs",
    "scripts/baseline-history.mjs", "scripts/ratchet.mjs"]) {
    mkdirSync(dirname(path(name)), { recursive: true });
    copyFileSync(join(import.meta.dirname, "..", name), path(name));
  }
  git("init", "-q");
  const write = (name, lines, trailingLF = false) => {
    mkdirSync(dirname(path(name)), { recursive: true });
    writeFileSync(path(name), `${"// fixture\n".repeat(lines - 1)}// fixture${trailingLF ? "\n" : ""}`);
  };
  const snapshot = () => {
    git("add", ".");
    git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "fixture");
    return git("rev-parse", "HEAD");
  };
  const gate = (ref, ...args) => spawnSync(process.execPath, ["scripts/check-file-size.mjs", ...args], {
    cwd, env: { ...env, STOW_BASELINE_REF: ref }, encoding: "utf8",
  });
  return { path, write, snapshot, gate };
}

test("the size check covers Blood and TSX without scanning compiler output", (t) => {
  const { write, snapshot, gate, path } = fixture(t);
  const base = snapshot();
  const before = readFileSync(path(baseline), "utf8");
  for (const dir of [".blood", ".stow", "target"]) write(`blood/${dir}/lib.blood`, 800);
  for (const name of ["blood/app/foo.blood", "extensions/stow/explorer/view.tsx"]) {
    write(name, 500);
    const accepted = gate(base);
    assert.equal(accepted.status, 0, accepted.stderr);
    write(name, 501);
    for (const attempt of [gate(base), gate(base, "--baseline")]) {
      assert.equal(attempt.status, 1, attempt.stderr);
      assert.ok(attempt.stderr.includes(`${name}:501`), attempt.stderr);
      assert.equal(readFileSync(path(baseline), "utf8"), before);
    }
    write(name, 500);
  }
  assert.equal(gate("missing-ref").status, 2);
});

test("the 500-line limit is independent of a trailing LF for new and inherited files", (t) => {
  const { write, snapshot, gate } = fixture(t);
  const base = snapshot();
  for (const trailingLF of [false, true]) {
    write("extensions/stow/new.tsx", 500);
    write("blood/core/new.blood", 500);
    for (const name of ["extensions/stow/new.tsx", "blood/core/new.blood"]) {
      write(name, 500, trailingLF);
      const accepted = gate(base);
      assert.equal(accepted.status, 0, `${name}, trailingLF=${trailingLF}: ${accepted.stderr}`);
      write(name, 501, trailingLF);
      const rejected = gate(base);
      assert.equal(rejected.status, 1, `${name}, trailingLF=${trailingLF}: ${rejected.stderr}`);
      assert.match(rejected.stderr, new RegExp(`${name.replaceAll(".", "\\.")}:501`));
      write(name, 500);
    }
  }

  for (const trailingLF of [false, true]) {
    const name = "blood/core/inherited.blood";
    write(name, 500, trailingLF);
    const inheritedBase = snapshot();
    assert.equal(gate(inheritedBase).status, 0);
    write(name, 501, trailingLF);
    const rejected = gate(inheritedBase);
    assert.equal(rejected.status, 1, `inherited trailingLF=${trailingLF}: ${rejected.stderr}`);
    assert.match(rejected.stderr, /inherited\.blood:501 > 500/);
  }
});

test("oversized Blood sources may shrink but cannot grow, move or hide behind an intermediate commit", (t) => {
  const { write, snapshot, gate, path } = fixture(t);
  const file = "blood/core/existing.blood";
  write(file, 720);
  const base = snapshot();
  assert.equal(gate(base).status, 0);
  write(file, 721);
  snapshot();
  write(file, 719);
  const smaller = snapshot();
  assert.equal(gate(base).status, 0);
  write(file, 720);
  assert.equal(gate(smaller).status, 1);
  write(file, 721);
  assert.equal(gate("HEAD^").status, 0);
  const violation = gate(base);
  assert.equal(violation.status, 1);
  assert.match(violation.stderr, /existing\.blood:721 > 720/);
  renameSync(path(file), path("blood/core/new.blood"));
  assert.match(gate(base).stderr, /new\.blood:721 > 500/);
});

test("baseline updates can retire old entries but cannot move or raise their allowance", (t) => {
  const { path, gate, snapshot, write } = fixture(t);
  const manifest = (identity, maximum = 500) => {
    const violations = identity ? [{ identity, lines: 501 }] : [];
    writeFileSync(path(baseline), JSON.stringify({ maximum, violations }));
  };
  manifest("extensions/stow/old.tsx:501");
  const base = snapshot();
  write("extensions/stow/other.tsx", 501);
  manifest("extensions/stow/other.tsx:501");
  assert.equal(gate(base, "--baseline").status, 1);
  write("extensions/stow/other.tsx", 500);
  manifest(null, 501);
  assert.equal(gate(base).status, 1);
  manifest("extensions/stow/old.tsx:501");
  assert.equal(gate(base).status, 1);
  assert.equal(gate(base, "--baseline").status, 0);
  assert.deepEqual(JSON.parse(readFileSync(path(baseline), "utf8")), { maximum: 500, violations: [] });
});
