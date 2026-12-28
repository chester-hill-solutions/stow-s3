// What an agent-shaped workload costs on the wasm runtime.
//
// The deploy-anywhere plan ranked a binary transport as P0 on the strength of two
// 1 MiB-object numbers: 4.5x the payload to store, 7.5x more to read back. An
// agent's turn is not that shape, so scripts/wasm-agent-workload.mjs measures the
// shape that exists and these tests pin the properties that would change the
// transport decision. If one of them stops being true, the plan is wrong and
// should be rewritten rather than the test relaxed.
//
// The three properties, in the order they matter:
//
//   - Repeated reads settle without linear-memory growth. The first read can
//     commit allocator scratch pages; subsequent passes must stop growing.
//   - The Blood runtime's fixed post-boot floor is small, so per-object transport
//     dominates a small-file workload.
//   - Writes do pay a multiple of their payload, which is the one place a
//     transport change would help, and the reason Phase 2 stays on the list rather
//     than being dropped.
//
// The latency numbers are reported, not asserted. A per-call threshold would fail
// on a loaded CI runner and say nothing about the design.

import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import test from "node:test";

const run = promisify(execFile);
const here = dirname(fileURLToPath(import.meta.url));

async function measure() {
  const { stdout } = await run(process.execPath, ["--experimental-vm-modules", join(here, "wasm-agent-workload.mjs")], {
    cwd: join(here, ".."),
    maxBuffer: 8 * 1024 * 1024,
  });
  return JSON.parse(stdout);
}

test("repeated agent working-set reads settle without growing the footprint", async () => {
  const result = await measure();

  assert.equal(result.memory.repeatedReadPasses.length, 20);
  assert.ok(
    result.memory.repeatedReadPasses.slice(-5).every(pass => pass.growthMiB === 0),
    "repeated reads are still committing linear-memory pages after warmup",
  );

  // The harness must still be an isolate. A measurement from a realm that had
  // Node available would not be about the thing the plan is deciding.
  assert.deepEqual(result.nodeApisVisible, [], "the workload ran with Node APIs visible");
  // The Blood runtime imports only the nine env bridge functions.
  assert.equal(result.hostFunctionCount, 9, "the host surface changed");

  // The workload has to be big enough for the ratio to mean something.
  assert.ok(result.workload.files >= 20, "the working set is too small to conclude anything");
  assert.ok(
    result.workload.totalBytes > 400_000,
    `the working set is only ${result.workload.totalBytes} bytes`,
  );
});

test("the transport dominates a small-file workload on the Blood runtime", async () => {
  const result = await measure();

  // Blood's post-boot linear-memory floor is about 1.1 MiB, so per-object bridge
  // and storage growth is now the larger term for a working set of source files.
  assert.ok(
    result.memory.floorShare < 0.5,
    `floor is ${result.memory.floorShare} of the footprint; the transport should dominate, so the transport decision changed`,
  );
  assert.equal(result.dominantTerm, "per-object transport");
});

test("writes pay a multiple of their payload, which is why the transport stays on the list", async () => {
  const result = await measure();

  // The one place a binary transport would help. Seeded here means `workspace
  // prepare` copying a repository in, and the multiple is the base64-in-JSON cost.
  //
  // Note what this number is: linear memory is a high-water mark and does not
  // shrink, so it measures the peak the write path reached, not a steady-state
  // cost per stored byte. The read phase above is what bounds the steady state,
  // and it commits nothing.
  assert.ok(
    result.seed.miBPerMiBStored > 2,
    `seeding cost only ${result.seed.miBPerMiBStored}x its payload; the write path is no longer paying the transport, so Phase 2 should be re-examined`,
  );

  // Reported for a human, since a latency threshold is machine-dependent.
  console.log(
    `agent workload: ${result.workload.files} files / ${result.workload.totalBytes} bytes; ` +
      `read p50 ${result.readWorkingSet.p50Ms}ms p95 ${result.readWorkingSet.p95Ms}ms; ` +
      `seed ${result.seed.miBPerMiBStored}x payload; floor ${result.afterBootMiB} MiB ` +
      `(${result.memory.floorShare} of footprint)`,
  );
});
