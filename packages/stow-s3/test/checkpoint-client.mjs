// Run one public client call for conformance/native/client_checkpoints.py.
import { readFileSync } from "node:fs";
import process from "node:process";
import { inspect } from "node:util";
import { checkpointWorkspace, handoffWorkspace, resolveStowBinary } from "@chester-hill-solutions/stow-s3";
import { adoptWorkspaceHandoff } from "@chester-hill-solutions/stow-s3/workspace";

if (resolveStowBinary() !== process.env.STOW_BIN) throw new Error("unexpected native executable");
const { verb, id, registry_dir: registryDir, request_key: requestKey, checkpoint_id: checkpointId,
  handoff: handoffPath, ...options } = JSON.parse(readFileSync(0, "utf8"));

try {
  let result;
  if (verb === "checkpoint") result = await checkpointWorkspace({ id, registryDir, requestKey, ...options });
  else if (verb === "handoff") result = await handoffWorkspace(id, { registryDir, checkpointId, ...options });
  else if (verb === "adopt") result = await adoptWorkspaceHandoff({ registryDir, handoffPath, ...options });
  else throw new Error("unknown verb");
  process.stdout.write(JSON.stringify({ result }));
} catch (error) {
  if (requestKey && inspect(error, { showHidden: true }).includes(requestKey)) process.exitCode = 1;
  else if (error instanceof SyntaxError) process.stdout.write(JSON.stringify({ lost: true }));
  else if (Number.isInteger(error.code)) process.stdout.write(JSON.stringify({ code: error.code, stderr: error.stderr }));
  else process.exitCode = 2;
}
