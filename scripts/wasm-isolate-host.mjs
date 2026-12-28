// Boots stow's Blood WASM runtime inside a V8 realm shaped like an edge isolate.
//
// An isolate is V8 plus Web APIs: no require, no process, no Buffer, no fs, no
// net, no setImmediate. Node's vm.createContext produces exactly that shape — a
// fresh realm containing only what is put into it. If the runtime needed a Node
// API to boot or to serve an operation, this fails, and that is the finding.
//
// Shared by scripts/wasm-isolate-probe.mjs, which measures boot and the host
// surface, and scripts/wasm-agent-workload.mjs, which measures an agent-shaped
// workload. One implementation of "an isolate" matters here: two harnesses that
// each built their own sandbox would drift, and a measurement from the laxer one
// would be quietly wrong.

import vm from "node:vm";
import { readFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";

export const PROTOCOL_VERSION = 1;

const here = dirname(fileURLToPath(import.meta.url));
export const distDir = join(here, "..", "packages", "stow-s3", "dist");

/** Every import the binary declares, so the host surface is measured not guessed. */
export function importSurface(bytes) {
  let pos = 8;
  const uleb = (d, i) => {
    let r = 0;
    let s = 0;
    for (;;) {
      const b = d[i++];
      r |= (b & 0x7f) << s;
      if (!(b & 0x80)) return [r, i];
      s += 7;
    }
  };
  while (pos < bytes.length) {
    const id = bytes[pos++];
    const [size, next] = uleb(bytes, pos);
    const end = next + size;
    if (id === 2) {
      let [count, p] = uleb(bytes, next);
      const out = {};
      for (let i = 0; i < count; i++) {
        let l;
        [l, p] = uleb(bytes, p);
        const mod = bytes.subarray(p, p + l).toString();
        p += l;
        [l, p] = uleb(bytes, p);
        const name = bytes.subarray(p, p + l).toString();
        p += l;
        const kind = bytes[p++];
        if (kind === 0) [, p] = uleb(bytes, p);
        else if (kind === 1) {
          p++;
          const [f, q] = uleb(bytes, p);
          p = q;
          [, p] = uleb(bytes, p);
          if (f & 1) [, p] = uleb(bytes, p);
        } else if (kind === 2) {
          const [f, q] = uleb(bytes, p);
          p = q;
          [, p] = uleb(bytes, p);
          if (f & 1) [, p] = uleb(bytes, p);
        } else if (kind === 3) p += 2;
        (out[mod] ??= []).push(name);
      }
      return out;
    }
    pos = end;
  }
  return {};
}

async function loadRuntime(sandbox) {
  if (!vm.SourceTextModule) throw new Error("Run this probe with node --experimental-vm-modules");
  const context = vm.createContext(sandbox);
  const modules = new Map();
  function load(specifier) {
    // The browser distribution uses sibling ES modules. No Node loader or globals.
    if (!/^\.\/[\w-]+\.js$/.test(specifier)) throw new Error(`Unsupported isolate import: ${specifier}`);
    if (!modules.has(specifier)) {
      const source = readFile(join(distDir, specifier), "utf8");
      modules.set(specifier, source.then(code => new vm.SourceTextModule(code, { context, identifier: specifier })));
    }
    return modules.get(specifier);
  }
  const entry = await load("./wasm-runtime.js");
  await entry.link(load);
  await entry.evaluate();
  return entry.namespace;
}

/**
 * Boot the runtime and return a handle.
 *
 * The JS loader is evaluated inside the sandbox, with only Web-standard globals
 * present. WebAssembly.instantiate is wrapped only to keep the instance so linear
 * memory can be measured; the runtime never observes the wrapper beyond that.
 */
export async function bootIsolate({ wasmPath } = {}) {
  // Deliberately Web-standard only. If this list is missing something stow needs,
  // the boot fails and the failure names it.
  let instance;
  const sandbox = {
    crypto: globalThis.crypto,
    performance: globalThis.performance,
    Date,
    TextEncoder,
    TextDecoder,
    setTimeout,
    clearTimeout,
    queueMicrotask,
    console: { log() {}, error() {}, warn() {} },
    WebAssembly: {
      instantiate: async (...args) => {
        const result = await WebAssembly.instantiate(...args);
        instance = result.instance;
        return result;
      },
      compile: (...args) => WebAssembly.compile(...args),
      Memory: WebAssembly.Memory,
      Suspending: WebAssembly.Suspending,
      promising: WebAssembly.promising,
    },
    // Absent on purpose, as an isolate has none of them: require, process,
    // Buffer, module, __dirname, global, setImmediate, fs, net.
  };
  sandbox.globalThis = sandbox;
  sandbox.self = sandbox;

  const { instantiateBloodWasm } = await loadRuntime(sandbox);
  const wasmBytes = await readFile(wasmPath ?? join(distDir, "stow-runtime.wasm"));
  const surface = importSurface(wasmBytes);

  const started = performance.now();
  const bridge = await instantiateBloodWasm(wasmBytes);
  const bootMs = performance.now() - started;
  if (instance === undefined) {
    throw new Error("the runtime did not instantiate inside an isolate-like realm");
  }

  const call = (payload) =>
    JSON.parse(bridge.call(JSON.stringify({ version: PROTOCOL_VERSION, ...payload })));
  const settled = () => Promise.resolve({ settled: true, code: null });

  return {
    call,
    bootMs,
    published: true,
    surface,
    wasmBytes,
    sandbox,
    memoryBytes: () => instance.exports.memory.buffer.byteLength,
    stowKeys: () => Object.keys(bridge).sort(),
    exit: () => bridge.exit(),
    close: () => bridge.close(),
    settled,
  };
}

// The bridge carries object bytes as base64 inside a JSON envelope. An earlier
// probe sent raw bytes and its round-trip assertion passed, because the same
// wrong encoding went in and came out and the stored object was three quarters of
// the size that was sent. These helpers are the encoding, used everywhere.
export const b64 = (bytes) => Buffer.from(bytes).toString("base64");
export const unb64 = (text) => Buffer.from(text, "base64");
