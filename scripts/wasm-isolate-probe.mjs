// Can stow's wasm runtime boot and work inside a V8 isolate with no Node APIs?
//
// This is the proof step for an edge/embedded target. A Worker isolate is V8
// plus Web APIs: no require, no process, no Buffer, no fs, no net, no
// setImmediate. Node's vm.createContext produces exactly that shape — a fresh
// realm containing only what this file puts in it. If stow needs a Node API to
// boot or to serve an operation, this fails, and that is the finding.
//
// It measures three things the "does it work" question hides:
//
//   - the host surface actually required, read out of the binary's own import
//     section rather than assumed;
//   - linear memory after a real workload, which is the number that decides
//     whether this fits a device with hundreds of megabytes or hundreds of
//     kilobytes;
//   - growth per object, so a memory budget can be stated rather than guessed.

import { bootIsolate, b64, unb64 } from "./wasm-isolate-host.mjs";

const iso = await bootIsolate();
const results = {
  booted: iso.published,
  bootMs: +iso.bootMs.toFixed(1),
  afterBootMiB: +(iso.memoryBytes() / 1048576).toFixed(2),
  operations: {},
};

const opened = iso.call({ op: "open", options: { backend: "memory" } });
results.operations.open = opened.ok ? "ok" : opened.error;
if (opened.ok) {
  const handle = opened.result.handle;
  results.capabilities = opened.result.capabilities;

  const created = iso.call({ op: "createBucket", handle, bucket: "edge" });
  results.operations.createBucket = created.ok ? "ok" : created.error;

  // Small objects, to separate per-object overhead from payload. Each result
  // is checked: an unchecked loop reports the attempt count, which is not the
  // same as the success count. Measured before the large object so the two
  // costs are not conflated — base64 through a JSON bridge is the expensive
  // part, and a device budget needs them apart.
  const small = "hello";
  let smallOk = 0;
  let firstSmallError = null;
  for (let i = 0; i < 200; i++) {
    const r = iso.call({ op: "putObject", handle, bucket: "edge", key: `small/${i}.txt`, data: b64(small) });
    if (r.ok) smallOk++;
    else if (!firstSmallError) firstSmallError = r.error;
  }
  results.operations.smallPuts = `${smallOk}/200 succeeded`;
  if (firstSmallError) results.operations.firstSmallError = firstSmallError;

  const afterSmallMiB = iso.memoryBytes() / 1048576;
  results.after200SmallMiB = +afterSmallMiB.toFixed(2);
  results.miBPer200SmallObjects = +(afterSmallMiB - results.afterBootMiB).toFixed(3);
  results.peakOverheadPerSmallObjectBytes = Math.round(
    ((afterSmallMiB - results.afterBootMiB) * 1048576) / 200,
  );

  // 1 MiB of real payload. The gap between what was stored and memory
  // moved is the transport's cost, and it is the number that decides whether
  // this bridge is usable on a device at all.
  const payload = "x".repeat(1024 * 1024);
  const beforeLargeMiB = iso.memoryBytes() / 1048576;
  const put = iso.call({ op: "putObject", handle, bucket: "edge", key: "big.bin", data: b64(payload), contentType: "application/octet-stream" });
  results.operations.putObject = put.ok ? "ok" : put.error;

  const afterLargeMiB = iso.memoryBytes() / 1048576;
  results.afterLargeObjectMiB = +afterLargeMiB.toFixed(2);
  results.miBPer1MiBObject = +(afterLargeMiB - beforeLargeMiB).toFixed(2);

  const got = iso.call({ op: "getObject", handle, bucket: "edge", key: "big.bin" });
  results.operations.getObject = got.ok ? "ok" : got.error;
  results.operations.roundTripMatches = got.ok ? unb64(got.result.data).toString("utf8") === payload : false;
  results.afterReadMiB = +(iso.memoryBytes() / 1048576).toFixed(2);

  const usage = iso.call({ op: "usage", handle });
  results.usage = usage.ok ? usage.result : usage.error;
}

results.stowKeys = iso.stowKeys();
iso.exit();
await iso.close();

let teardownThrew = false;
process.on("uncaughtException", () => {
  teardownThrew = true;
});
process.on("unhandledRejection", () => {});

const timeout = new Promise((resolve) => {
  const timer = setTimeout(() => resolve({ settled: false }), 5000);
  timer.unref?.();
});
const settled = await Promise.race([iso.settled(), timeout]);

console.log(
  JSON.stringify(
    {
      ...results,
      hostSurface: Object.fromEntries(
        Object.entries(iso.surface).map(([m, fns]) => [m, fns.length]),
      ),
      hostFunctionCount: Object.values(iso.surface).reduce((n, f) => n + f.length, 0),
      wasmMiB: +(iso.wasmBytes.length / 1048576).toFixed(2),
      nodeApisVisible: ["require", "process", "Buffer", "module", "setImmediate"].filter((k) => k in iso.sandbox),
      bridgeSettled: settled,
      teardownThrew,
    },
    null,
    2,
  ),
);

if (!iso.published) {
  console.error("FAIL: the runtime never initialized in the isolate-like realm");
  process.exit(1);
}
if (results.operations.roundTripMatches !== true) {
  console.error("FAIL: the round trip did not return identical bytes");
  process.exit(1);
}
