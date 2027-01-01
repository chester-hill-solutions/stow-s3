import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { generateReferences, parseArguments } from "./generate-api-reference.mjs";

const references = generateReferences();
// The archived Go page still has to match its inventory in a filtered export.
references.set("docs/api/go.md", readFileSync("docs/api/go.md", "utf8"));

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

test("both TypeScript exports list checkpointWorkspace overloads once and summarize the broad signature", () => {
  for (const page of ["typescript", "workspace"]) {
    const markdown = references.get(`docs/api/${page}.md`);
    const sections = markdown.split("\n## checkpointWorkspace\n");
    assert.equal(sections.length, 2, page);
    const section = sections[1].split("\n## ")[0];
    const code = section.split("```ts\n")[1].split("```")[0].replaceAll(/\s+/g, " ").trim();
    const signatures = code.split("checkpointWorkspace(options: WorkspaceCheckpointOptions").map((s) => s.trim());
    assert.equal(signatures.length, 5, page);
    assert.equal(signatures[0], "");
    assert.equal(signatures[1], "& { preview: true; }): Promise<WorkspaceCheckpointPreview>");
    assert.equal(signatures[2], "& { requestKey: string; }): Promise<WorkspaceCheckpointRequest>");
    assert.match(signatures[3], /^& \{ preview\?: false(?: \| undefined)?; requestKey\?: undefined; \}\): Promise<WorkspaceCheckpoint>$/);
    const union = signatures[4].match(/^\): Promise<(.+)>$/)[1];
    assert.deepEqual(union.split(" | ").sort(), ["WorkspaceCheckpoint", "WorkspaceCheckpointPreview", "WorkspaceCheckpointRequest"]);
    assert.ok(section.includes("| `options` | `WorkspaceCheckpointOptions` | Yes |"));
    assert.ok(section.includes(`Returns: \`Promise<${union}>\`.`));
  }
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

test("active API index omits the retired Go reference while preserving its frozen inventory", () => {
  const apiIndex = references.get("docs/api/README.md");
  assert.doesNotMatch(apiIndex, /\[Go API\]/);
  const inventory = JSON.parse(references.get("docs/api/inventory.json"));
  assert.ok(inventory.some((page) => page.path === "docs/api/go.md"));
});

test("native-only check preserves the Go inventory entry and checks every other generated document", () => {
  const native = generateReferences();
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
