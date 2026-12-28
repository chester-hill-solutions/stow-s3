#!/usr/bin/env node
import { readFileSync, readdirSync, statSync, writeFileSync } from "node:fs";
import { basename, join, relative, resolve, sep } from "node:path";
import { readPreviousBaseline, readPreviousFile, resolveBaselineRef } from "./baseline-history.mjs";
import { compareIdentities } from "./ratchet.mjs";

const repoRoot = resolve(import.meta.dirname, "..");
const baselinePath = resolve(repoRoot, "scripts/baselines/file-size.json");

// The root list is shared with the Go quality ratchet through
// config/scan-roots.json. The two each had their own and they disagreed:
// tools/ and scripts/ were in neither, so the code that checks the code was
// itself unchecked, and a gate with a list nobody cross-checks is a list that
// drifts.
const roots = JSON.parse(readFileSync(resolve(repoRoot, "config/scan-roots.json"), "utf8")).size;
const maximum = 500;
const countLines = (text) => {
  if (text.length === 0) return 0;
  const lines = text.split(/\r\n|\n|\r/).length;
  return /(?:\r\n|\n|\r)$/.test(text) ? lines - 1 : lines;
};
const violations = [];
const inherited = [];
const generated = new Set([".blood", ".stow", "target"].map((name) => join(repoRoot, "blood", name)));

function visit(path) {
  const stat = statSync(path);
  if (stat.isDirectory()) {
    if (generated.has(path) || ["node_modules", "dist", "coverage"].includes(basename(path))) return;
    for (const entry of readdirSync(path)) visit(join(path, entry));
    return;
  }
  if (!/\.(go|ts|tsx|mjs|py|blood)$/.test(path) || path.endsWith(".d.ts")) return;
  const lines = countLines(readFileSync(path, "utf8"));
  if (lines <= maximum) return;
  const file = relative(repoRoot, path).split(sep).join("/");
  if (file.endsWith(".blood")) inherited.push({ file, lines });
  else violations.push({ identity: `${file}:${lines}`, lines });
}
for (const root of roots) {
  const path = resolve(repoRoot, root);
  if (statSync(path, { throwIfNoEntry: false })?.isDirectory()) visit(path);
}
violations.sort((a, b) => a.identity.localeCompare(b.identity));

const baseline = JSON.parse(readFileSync(baselinePath, "utf8"));
let previous = null;
try {
  const ref = resolveBaselineRef(repoRoot);
  previous = readPreviousBaseline(repoRoot, "scripts/baselines/file-size.json", ref);
  // Blood predates coverage by this gate. A shrinking file automatically
  // tightens its own ceiling; a new path cannot inherit another's size.
  for (const { file, lines } of inherited) {
    const prior = readPreviousFile(repoRoot, file, ref);
    const ceiling = Math.max(maximum, prior === null ? 0 : countLines(prior));
    if (lines > ceiling) {
      console.error(`Blood file grew past its ceiling: ${file}:${lines} > ${ceiling}`);
      process.exitCode = 1;
    }
  }
} catch (error) {
  console.error(error.message);
  process.exit(2);
}
const allowed = baseline.violations.map((item) => item.identity);
const expanded = compareIdentities(allowed, (previous?.violations ?? []).map((item) => item.identity));
if (baseline.maximum !== maximum || (previous && maximum > previous.maximum) || expanded.added.length) {
  console.error(`File-size baseline expanded or invalid: maximum ${baseline.maximum}; new entries: ${expanded.added.join(", ")}`);
  process.exit(1);
}
const { added, stale } = compareIdentities(
  violations.map((item) => item.identity),
  allowed,
);
const update = process.argv.includes("--baseline");
if (added.length || (!update && stale.length)) {
  console.error("File-size ratchet violation");
  for (const item of added) console.error(`  new oversized file: ${item}`);
  for (const item of stale) console.error(`  stale baseline entry: ${item}`);
  process.exitCode = 1;
}
if (process.exitCode) process.exit(process.exitCode);
if (update) writeFileSync(baselinePath, `${JSON.stringify({ maximum, violations }, null, 2)}\n`);
console.log(`File-size ratchet OK (${violations.length} baseline entries; ${inherited.length} inherited Blood files; maximum ${maximum} lines)`);
