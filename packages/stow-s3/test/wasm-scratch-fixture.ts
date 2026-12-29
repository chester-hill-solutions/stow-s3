import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import type { EmbeddedBinaryResponse } from "../src/embedded.js";
import { instantiateBloodWasm } from "../src/wasm-runtime.js";

export const open = JSON.stringify({ version: 2, op: "open", options: {} });

type Pair = [number, number];
type Fault = "zero" | "throw" | "copy" | "free" | "missing" | "noFree" | "wrap" | "invoke" | "reject" | "detach" | "resize" | "fallback" | "nested" | "host" | "closing";

// Replace only the JS-facing exports during instantiation. Never send an
// invalid pointer to the module, even when exercising the old bridge.
export async function fixture(fault: Fault, failAt = 2) {
  const source = await readFile(new URL("../dist/stow-runtime.wasm", import.meta.url));
  const instantiate = WebAssembly.instantiate;
  const promising = Reflect.get(WebAssembly, "promising");
  const allocated: Pair[] = [];
  const freed: Pair[] = [];
  const live = new Map<number, number>();
  let calls = 0;
  let entered = 0;
  let failFree = false, terminal = false;
  let guard: ((box: unknown, check: () => void) => void) | undefined;
  let during: (() => void) | undefined;
  const load = async (bytes: BufferSource, imports: WebAssembly.Imports) => {
    const deliver = imports.env?.stow_deliver;
    if (fault === "nested" && typeof deliver === "function") {
      const env = imports.env;
      assert(env);
      env.stow_deliver = (...args: number[]) => {
        const dispatch = exports.stow_dispatch;
        delete exports.stow_dispatch;
        try { during?.(); }
        finally { if (dispatch) exports.stow_dispatch = dispatch; }
        deliver(...args);
      };
    }
    const { instance } = await instantiate(bytes, imports);
    const real = instance.exports;
    const exports = { ...real };
    if (fault === "closing") {
      guard = (box, check) => {
        const dispatch = exports.stow_dispatch;
        assert(typeof dispatch === "function");
        exports.stow_dispatch = (...args: unknown[]) => {
          if (args[0] === box) throw new Error("attempted entry during close");
          return dispatch(...args);
        };
        try { check(); } finally { exports.stow_dispatch = dispatch; }
      };
    }
    const alloc = real.blood_alloc;
    const free = real.blood_free;
    const start = real.stow_open;
    assert(typeof alloc === "function" && typeof free === "function" && typeof start === "function");
    exports.blood_alloc = (len: number, align: number) => {
      assert.equal(align, 16);
      assert(len > 0);
      if (++calls === failAt) {
        if (fault === "zero") return 0;
        if (fault === "throw") throw new Error("allocator threw");
      }
      const ptr = alloc(len, align) >>> 0;
      assert(ptr);
      assert(!live.has(ptr));
      live.set(ptr, len);
      allocated.push([ptr, len]);
      return ptr;
    };
    exports.blood_free = (ptr: number, len: number) => {
      freed.push([ptr, len]);
      assert.equal(live.get(ptr), len);
      live.delete(ptr);
      free(ptr, len);
      if (terminal) exports.stow_dispatch = () => { throw new Error("unexpected dispatch after close"); };
      if (failFree || fault === "free" && freed.length === 1) {
        failFree = false;
        throw new Error("free threw");
      }
    };
    if (fault === "missing") delete exports.stow_open;
    if (fault === "noFree") delete exports.blood_free;
    if (fault === "copy") delete exports.memory;
    if (fault === "zero" || fault === "noFree" || fault === "free") {
      exports.stow_open = () => { entered++; throw new Error("unexpected entry"); };
    }

    return { instance: { exports } };
  };
  const wrap = (fn: (...args: unknown[]) => unknown) => {
    if (fault === "wrap") throw new Error("wrapper threw");
    if (fault === "invoke") return () => { throw new Error("invoke threw"); };
    if (fault === "reject") return () => Promise.reject(new Error("invoke rejected"));
    const invoke = promising(fn);
    return (...args: unknown[]) => {
      const pending = invoke(...args);
      if (guard && during) guard(args[0], during);
      else if (fault !== "nested") during?.();
      return pending;
    };
  };
  function create() {
    try {
      Reflect.set(WebAssembly, "instantiate", load);
      Reflect.set(WebAssembly, "promising", fault === "fallback" ? undefined : wrap);
      return instantiateBloodWasm(source);
    } finally {
      Reflect.set(WebAssembly, "instantiate", instantiate);
      if (promising === undefined) Reflect.deleteProperty(WebAssembly, "promising");
      else Reflect.set(WebAssembly, "promising", promising);
    }
  }
  function balanced() {
    assert.equal(live.size, 0);
    assert.deepEqual([...freed].sort(), [...allocated].sort());
    assert.equal(entered, fault === "free" ? 1 : 0);
  }
  async function checkedSpan() {
    const bridge = await create();
    return {
      bridge,
      async verify(pending: Promise<EmbeddedBinaryResponse> | EmbeddedBinaryResponse) {
        assert.ok(JSON.parse((await pending).metadata).ok);
        assert.deepEqual(allocated.map(([, n]) => n), [Buffer.byteLength(open), 3]);
        await bridge.close();
        balanced();
      },
    };
  }
  return { create, allocated, freed, balanced, checkedSpan, failFree(last = false) { failFree = true; terminal = last; }, intercept(fn: () => void) { during = () => { during = undefined; fn(); }; } };
}
