import { mkdir, writeFile, readFile } from "node:fs/promises";
import { resolve, join, basename } from "node:path";
import { runS3 } from "./s3.mjs";
import { systemMetadata } from "./resources.mjs";
import { runNodeAgents } from "./node-agents.mjs";

const profileName = process.argv[2];
const out = resolve(process.argv[3]);
if (!["smoke", "comparison", "regression"].includes(profileName)) throw new Error("choose smoke, comparison or regression");
const host = process.env.BENCH_TARGET_HOST;
if (!host || !/^[a-z0-9.-]+$/i.test(host)) throw new Error("BENCH_TARGET_HOST is required");
const profile = JSON.parse(await readFile(`benchmark/profiles/${profileName}.json`, "utf8"));
await mkdir(out, { recursive: true });
await writeFile(join(out, "profile.json"), JSON.stringify(profile, null, 2) + "\n", { flag: "wx" });
const receipt = { version: 2, runId: basename(out), startedAt: new Date().toISOString(), profileName, metadata: await systemMetadata(), complete: false };
await writeFile(join(out, "run.json"), JSON.stringify(receipt, null, 2) + "\n");
try {
  if (profile.nodeAgent) receipt.nodeAgent = await runNodeAgents(profile.nodeAgent, out);
  receipt.s3 = await runS3(profile, join(out, "s3"), host);
  receipt.complete = true;
  console.log(`Saved complete comparison to ${out}`);
} catch (error) { receipt.error = error.message; process.exitCode = 1; }
finally {
  receipt.finishedAt = new Date().toISOString();
  await writeFile(join(out, "run.json"), JSON.stringify(receipt, null, 2) + "\n");
}
