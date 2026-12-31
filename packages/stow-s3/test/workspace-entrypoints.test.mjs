import assert from "node:assert/strict";
import { mkdtemp, readdir, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import process from "node:process";
import { test } from "node:test";
import { setImmediate } from "node:timers/promises";
import * as root from "@chester-hill-solutions/stow-s3";
import { handoffWorkspace, serveWorkspace } from "@chester-hill-solutions/stow-s3";
import * as workspace from "@chester-hill-solutions/stow-s3/workspace";
import {
  adoptWorkspaceHandoff, applyWorkspaceDelta, createWorkspaceDelta, listWorkspaces,
} from "@chester-hill-solutions/stow-s3/workspace";

test("installed package preserves the workspace subpath and root split", () => {
  const shared = [
    "checkpointWorkspace", "collectWorkspaces", "destroyWorkspace", "diffWorkspaces",
    "exportWorkspaceCheckpoint", "handoffWorkspace", "importWorkspaceCheckpoint",
    "prepareWorkspace", "pruneWorkspaces", "restoreWorkspaceCheckpoint", "resumeWorkspace",
    "runWorkspaceCommand", "serveWorkspace",
  ];
  const subpath = { adoptWorkspaceHandoff, applyWorkspaceDelta, createWorkspaceDelta, listWorkspaces };
  assert.deepEqual(Object.keys(root).filter(k => /workspace/i.test(k)).sort(), shared);
  assert.deepEqual(Object.keys(workspace).sort(), [...shared, ...Object.keys(subpath), "decodeWorkspaceJSON"].sort());
  for (const key of shared) assert.equal(root[key], workspace[key]);
  for (const fn of Object.values(subpath)) assert.equal(typeof fn, "function");
});

test("workspace child failures, output bounds and readiness lifetime", async (t) => {
  const dir = await mkdtemp(join(tmpdir(), "workspace-client-"));
  const binary = join(dir, "stow");
  const output = join(dir, "document.json");
  const previous = process.env.STOW_BIN;
  t.after(async () => {
    if (previous === undefined) delete process.env.STOW_BIN;
    else process.env.STOW_BIN = previous;
    await rm(dir, { recursive: true, force: true });
  });
  await writeFile(binary, `#!/usr/bin/env node
const { writeFileSync } = require("node:fs");
const args = process.argv;
const id = args[args.indexOf("--id") + 1];
if (id === "fail") { console.error("child refused"); process.exit(7); }
if (args[3] === "serve") {
  if (id === "ok" || id === "oversize") new (require("node:net").Socket)({ fd: 3 }).end(JSON.stringify({
    version: 1, workspace_id: id, root: id === "ok" ? "/" : "é".repeat(140000), bucket: "test", endpoint: "local",
    region: "test", access_key_id: "test", secret_access_key: "test"
  }) + "\\n");
  setInterval(() => {}, 1000);
} else {
  const bytes = "{}" + " ".repeat(16 * 1024 * 1024 - (id === "exact" ? 2 : 1));
  if (id === "ignore-term") {
    process.on("SIGTERM", () => {});
    process.stderr.on("error", () => {});
    process.stderr.write(bytes);
    setTimeout(() => writeFileSync(__filename + ".survived", ""), 1500);
  } else if (args.includes("--output")) writeFileSync(args[args.indexOf("--output") + 1], bytes);
  else process.stdout.write(bytes);
}
`, { mode: 0o700 });
  process.env.STOW_BIN = binary;
  assert.equal(root.resolveStowBinary(), binary);
  await t.test("cancellation during a failed spawn handles the pending child error", async () => {
    const broken = join(dir, "broken");
    await writeFile(broken, "#!/missing-stow-interpreter\n", { mode: 0o700 });
    process.env.STOW_BIN = broken;
    try {
      const controller = new globalThis.AbortController();
      const pending = serveWorkspace({ id: "wait", signal: controller.signal });
      controller.abort();
      await assert.rejects(pending, /cancelled/);
      await setImmediate();
    } finally {
      process.env.STOW_BIN = binary;
    }
  });
  await assert.rejects(serveWorkspace({ id: "fail" }), /before readiness|before a record/);
  await assert.rejects(serveWorkspace({ id: "wait", timeoutMs: 1 }), /timed out/);
  const server = await serveWorkspace({ id: "ok" });
  await Promise.all([server.close(), server.close()]);
  await t.test("overflow cannot leave a child ignoring SIGTERM running", async () => {
    await assert.rejects(handoffWorkspace("ignore-term"), /stderr maxBuffer/);
    assert.ok(!(await readdir(dir)).includes("stow.survived"));
  });
  await t.test("readiness limit counts UTF-8 bytes", async () => {
    await assert.rejects(async () => {
      const oversized = await serveWorkspace({ id: "oversize" });
      await oversized.close();
    }, /readiness exceeds limit/);
  });
  for (const options of [{}, { output }]) {
    assert.deepEqual(await handoffWorkspace("exact", options), {});
    await assert.rejects(handoffWorkspace("fail", options), { code: 7, stderr: "child refused\n" });
    await assert.rejects(handoffWorkspace("large", options), /maxBuffer|exceeds limit/);
  }
});

test("invalid checkpoint options cannot start an unkeyed capture", async () => {
  const keyed = { requestKey: "key", timeout: "1s" };
  for (const options of [
    { resolve: true }, { timeout: "1s" }, { requestKey: "key" }, { ...keyed, preview: true },
    { preview: true, resolve: true }, { includeSensitive: "false" }, { portable: 1 }, { resolve: 0 }, { preview: null },
    ...["", " ", " key", "key ", "a\0b", "\ud800", "é".repeat(129), null, 1].map(requestKey => ({ ...keyed, requestKey })),
    ...["", "2", "0s", "-1s", ".1ns", "2s junk", "9223372036854775808ns", 1].map(timeout => ({ ...keyed, timeout })),
    ...["build", null, {}, new Set(["x"]), [1], [""], ["a", "a"], ["x\0y"], ["\ud800"], Array(65).fill("a")].map(exclude => ({ exclude })),
  ]) {
    await assert.rejects(root.checkpointWorkspace({ id: "ws", ...options }), TypeError);
  }
});
