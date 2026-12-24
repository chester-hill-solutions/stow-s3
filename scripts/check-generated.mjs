import { createHash } from "node:crypto";
import { execFileSync } from "node:child_process";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, resolve } from "node:path";

const root = resolve(import.meta.dirname, "..");
const packageRoot = join(root, "packages/stow-s3");
const outputRoot = join(packageRoot, "dist");

const wasmName = "stow-runtime.wasm";
const wasmExports = ["memory", "blood_alloc", "blood_free", "stow_open", "stow_open_host", "stow_dispatch"];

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
  const bytes = readFileSync(path);
  if (!WebAssembly.validate(bytes)) return false;
  const exported = new Set(WebAssembly.Module.exports(new WebAssembly.Module(bytes)).map((entry) => entry.name));
  return wasmExports.every((name) => exported.has(name));
}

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
