import { createHash } from "node:crypto";
import { execFileSync } from "node:child_process";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, resolve } from "node:path";

const root = resolve(import.meta.dirname, "..");
const packageRoot = join(root, "packages/stow-s3");
const outputRoot = join(packageRoot, "dist");

const wasmName = "stow-runtime.wasm";

// The current host ABI exported by blood/wasm/package.blood. The older list stopped
// at stow_dispatch while the runtime moved to stow_dispatch_v1 and added the v1
// condition, version and writer-version exports.
export const WASM_EXPORTS = [
  "memory",
  "blood_alloc",
  "blood_free",
  "stow_open",
  "stow_open_host",
  "stow_dispatch",
  "stow_dispatch_v1",
  "stow_check_conditions_v1",
  "stow_close_consumed_version",
  "stow_host_writer_version",
];

// The export decision is a pure function of the module's export names so a test can
// exercise a missing export without building a compiler artifact.
export function missingWasmExports(exported) {
  const present = exported instanceof Set ? exported : new Set(exported);
  return WASM_EXPORTS.filter((name) => !present.has(name));
}

export function wasmExportProblems(exported) {
  return missingWasmExports(exported).map((name) => `${wasmName} is missing required export ${name}`);
}

export function wasmProblems(bytes) {
  if (!WebAssembly.validate(bytes)) return [`${wasmName} is not valid WebAssembly`];
  const exported = WebAssembly.Module.exports(new WebAssembly.Module(bytes)).map((entry) => entry.name);
  return wasmExportProblems(exported);
}

function digestTree(directory) {
  const hash = createHash("sha256");
  function visit(current, relative = "") {
    for (const entry of readdirSync(current).sort()) {
      const child = join(current, entry);
      const name = relative ? `${relative}/${entry}` : entry;
      if (name === wasmName) continue;
      if (statSync(child).isDirectory()) visit(child, name);
      else hash.update(name).update("\0").update(readFileSync(child));
    }
  }
  visit(directory);
  return hash.digest("hex");
}

// The host Clang and Blood builds participate in WASM code generation, so the
// same source produces valid but different bytes on macOS and Linux. Keep the
// byte-for-byte comparison for generated TypeScript/JavaScript and validate the
// WASM artifact structurally instead; the WASM tests exercise a fresh build.
function validWasm(path) {
  return wasmProblems(readFileSync(path)).length === 0;
}

function main() {
  // The first digest has to be taken before anything regenerates dist, or it is a
  // digest of a fresh build and the comparison below becomes a build against
  // itself — which passes for a committed artifact that no source produces.
  const committed = digestTree(outputRoot);
  const committedWasmValid = validWasm(join(outputRoot, wasmName));
  execFileSync("npm", ["run", "build"], { cwd: packageRoot, stdio: "inherit" });
  const rebuilt = digestTree(outputRoot);
  const freshWasmValid = validWasm(join(outputRoot, wasmName));
  if (committed !== rebuilt) {
    throw new Error(
      "the committed generated output does not match a fresh build of this tree; " +
        "regenerate it and commit the result, or find out what changed",
    );
  }
  if (!committedWasmValid || !freshWasmValid) {
    throw new Error("the packaged stow-runtime.wasm is missing, invalid, or missing required exports");
  }
  console.log("Generated package output matches a fresh build of this tree");
}

if (process.argv[1] && import.meta.url.endsWith(process.argv[1].split("/").pop())) {
  main();
}
