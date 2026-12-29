import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { isNativeExport } from "./lib/native-export.mjs";
import { generateReferences, parseArguments } from "./generate-api-reference.mjs";

const nativeOnly = isNativeExport(process.cwd());
const references = generateReferences({ nativeOnly });
// The archived Go page still has to match its inventory in a filtered export.
if (nativeOnly) references.set("docs/api/go.md", readFileSync("docs/api/go.md", "utf8"));

test("reference preserves nullable results and exposes public methods without implementation bodies", () => {
  const project = references.get("docs/api/project.md");
  assert.match(project, /migrationProgress\(token: string\): Promise<string \| undefined>/);
  assert.match(project, /readonly retentionLimit: number/);
  assert.doesNotMatch(project, /constructor\([^;\n]+\):/);
  assert.doesNotMatch(project, /private constructor|this\.storage|private readonly/);
  const worker = references.get("docs/api/worker.md");
  assert.match(worker, /putObjectStream\(/);
  assert.match(worker, /discardAbandonedStage\(/);
  assert.match(worker, /\| `source` \|/);
});

test("native aliases include public methods and typed constants; Python retains keyword defaults", () => {
  const go = references.get("docs/api/go.md");
  assert.match(go, /const BackendMemory Backend = "memory"/);
  assert.match(go, /func \(a Authority\) With\(ops \.\.\.Operation\) Authority/);
  assert.match(go, /## ErrMutationCommitted/);
  const mcp = references.get("docs/api/mcp.md");
  assert.match(mcp, /## stow_object_save/);
  assert.match(mcp, /"request_key"/);
  assert.match(mcp, /## stow_handoff_adopt/);
  const python = references.get("docs/api/python.md");
  assert.match(python, /### Session\.s3_client/);
  assert.match(python, /\| `max_concurrent_requests` \| `int \\?\| None`/);
  assert.match(python, /\| `max_bytes` \| `int` \| No \| DEFAULT_SESSION_MAX_BYTES \|/);
});

test("saved reference includes every current public entry point and matches the current declarations", () => {
  for (const [path, text] of references) assert.equal(readFileSync(path, "utf8"), text, `${path} must be regenerated`);
  const inventory = JSON.parse(references.get("docs/api/inventory.json"));
  assert.equal(inventory.length, 12);
  for (const page of inventory) {
    const markdown = references.get(page.path);
    for (const symbol of page.symbols) assert.ok(markdown.includes(`## ${symbol}\n`), `${page.path}: ${symbol}`);
    for (const member of page.members) assert.ok(markdown.includes(`### ${member}\n`), `${page.path}: ${member}`);
  }
});

test("native-only check preserves the Go inventory entry and checks every other generated document", () => {
  const native = generateReferences({
    nativeOnly: true,
    readGoSymbols() {
      assert.fail("native-only mode must not invoke the Go API generator");
    },
  });
  assert.equal(native.has("docs/api/go.md"), false);
  const existing = JSON.parse(readFileSync("docs/api/inventory.json", "utf8"));
  assert.deepEqual(
    JSON.parse(native.get("docs/api/inventory.json")).find((page) => page.path === "docs/api/go.md"),
    existing.find((page) => page.path === "docs/api/go.md"),
  );
  for (const [path, text] of native) {
    assert.equal(readFileSync(path, "utf8"), text, `${path} must be current in native-only mode`);
  }
});

test("API reference modes accept only the default, full check, and explicit native-only check", () => {
  assert.deepEqual(parseArguments([]), { check: false, nativeOnly: false });
  assert.deepEqual(parseArguments(["--check"]), { check: true, nativeOnly: false });
  assert.deepEqual(
    parseArguments(["--native-only", "--check"]),
    { check: true, nativeOnly: true },
  );
  assert.deepEqual(
    parseArguments(["--check", "--native-only"]),
    { check: true, nativeOnly: true },
  );
  for (const args of [
    ["--native-only"],
    ["--write"],
    ["--check", "--check"],
    ["--native-only", "--check", "--other"],
  ]) {
    assert.throws(() => parseArguments(args), /usage: node scripts\/generate-api-reference\.mjs/);
  }
});
