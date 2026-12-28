// The isolate probe is the evidence for running stow's runtime where there is no
// filesystem, no listener, and no Node. A measurement nobody checks is a
// measurement that rots, so this runs the probe and asserts the properties that
// would change the design if they stopped being true.
//
// What is asserted, and why each one matters:
//
//   - the host surface stays small. A binary that starts importing `fs` or
//     `net` cannot run in an isolate, and the failure would be silent until
//     someone tried to deploy it.
//   - the round trip stays byte-identical. This is the assertion that catches a
//     transport bug rather than a boot bug, and it is the one an earlier version
//     of the probe got wrong by sending raw bytes where the bridge wants base64.
//   - the bridge keeps its shape. Everything in the TypeScript client calls
//     through it, so a rename is a breaking change to every consumer.
//
// The memory figures are printed rather than asserted. A hard ceiling here would
// fail when a compiler release grows linear memory by a page, and the number
// that matters for a device budget is reported for a human to read.

import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import test from "node:test";

const run = promisify(execFile);
const here = dirname(fileURLToPath(import.meta.url));
const probe = join(here, "wasm-isolate-probe.mjs");

async function probeOutput() {
  const { stdout } = await run(process.execPath, ["--experimental-vm-modules", probe], {
    cwd: join(here, ".."),
    maxBuffer: 8 * 1024 * 1024,
  });
  return JSON.parse(stdout);
}

test("the wasm runtime boots and serves operations with no Node APIs present", async () => {
  const result = await probeOutput();

  assert.equal(result.booted, true, "the runtime must initialize in an isolate-like realm");

  // Only Web-standard host functions. A new import module would mean the
  // runtime had started needing something an isolate does not provide.
  assert.deepEqual(
    Object.keys(result.hostSurface),
    ["env"],
    `host surface changed to ${JSON.stringify(result.hostSurface)}`,
  );
  assert.ok(
    result.hostFunctionCount <= 32,
    `host surface grew to ${result.hostFunctionCount} functions; re-check isolate portability`,
  );

  // require, Buffer, module and setImmediate must not be reachable in the
  // sandbox; the runtime runs with only Web-standard globals.
  for (const api of ["require", "Buffer", "module", "setImmediate"]) {
    assert.ok(
      !result.nodeApisVisible.includes(api),
      `${api} was visible in the isolate; the probe is not hermetic`,
    );
  }

  // Every operation is checked, because the probe reports what it attempted
  // alongside what succeeded, and a silent partial failure is the thing this
  // exists to catch. `smallPuts` is a count and `roundTripMatches` is a boolean,
  // so neither is an "ok" string.
  for (const [operation, outcome] of Object.entries(result.operations)) {
    if (operation === "smallPuts") {
      assert.equal(outcome, "200/200 succeeded", `small puts reported ${outcome}`);
      continue;
    }
    if (operation === "roundTripMatches") {
      assert.equal(outcome, true, "a 1 MiB object did not round-trip byte-identically");
      continue;
    }
    assert.equal(outcome, "ok", `operation ${operation} reported ${JSON.stringify(outcome)}`);
  }

  // The object accounting has to match what was written, or the transport is
  // losing or inflating bytes somewhere the round trip would not show it.
  assert.equal(result.usage.objects, 201, "expected one large object plus 200 small ones");
  assert.equal(result.usage.bytes, 1024 * 1024 + 200 * 5, "stored bytes do not match what was written");

  assert.deepEqual(result.stowKeys, ["call", "callBinary", "callBinaryAsync", "close", "exit", "openHost"], "the bridge changed shape");
  assert.equal(result.bridgeSettled.settled, true, "the bridge did not settle after close");
  assert.equal(result.teardownThrew, false, "closing the bridge threw after teardown");
});

test("the bundle fits a current Cloudflare Worker with room to spare", async () => {
  const result = await probeOutput();
  // Cloudflare removed its compressed-bundle limits on 2026-09-04 and now gates
  // only uncompressed size, at 64 MiB on both free and paid plans. Before that
  // change the compressed limit was 3 MB free / 10 MB paid and this binary did
  // not fit either. The assertion encodes the current limit, so a future change
  // to it is a deliberate edit rather than a silent drift.
  const WORKER_UNCOMPRESSED_LIMIT_MIB = 64;
  assert.ok(
    result.wasmMiB < WORKER_UNCOMPRESSED_LIMIT_MIB / 4,
    `wasm is ${result.wasmMiB} MiB, a quarter of the ${WORKER_UNCOMPRESSED_LIMIT_MIB} MiB Worker limit`,
  );
});

test("the base64 JSON bridge memory cost stays bounded", async () => {
  const result = await probeOutput();

  // 200 small objects grow linear memory by committed pages, not per-object
  // allocations once the Vec capacity settles. The ceiling catches an accidental
  // per-object leak while leaving room for a compiler release to add a page.
  assert.ok(
    result.miBPer200SmallObjects < 1,
    `200 small objects cost ${result.miBPer200SmallObjects} MiB; check per-object retention`,
  );
  assert.ok(
    result.peakOverheadPerSmallObjectBytes < 4096,
    `per-small-object overhead grew to ${result.peakOverheadPerSmallObjectBytes} bytes`,
  );

  // The 1 MiB object crosses the JSON bridge base64-encoded and is decoded into
  // linear memory. The measurement is reported; the floor catches a bridge that
  // stopped carrying the payload at all.
  assert.ok(
    result.miBPer1MiBObject >= 1,
    `a 1 MiB object cost only ${result.miBPer1MiBObject} MiB; if a binary transport landed, update this assertion`,
  );
});
